package smtp_server

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/mailauth"
	"mail_go/internal/store"

	"github.com/emersion/go-smtp"
)

func TestEvaluateInboundSenderPolicy(t *testing.T) {
	isLocal := func(domain string) (bool, error) {
		return domain == "example.com" || strings.HasSuffix(domain, ".example.com"), nil
	}
	cases := []struct {
		name  string
		res   mailauth.Result
		check func(t *testing.T, action inboundSenderAction, err error)
	}{
		{
			name: "external fail stays tag",
			res:  mailauth.Result{FromDomains: []string{"external.test"}},
			check: func(t *testing.T, action inboundSenderAction, err error) {
				if action != inboundSenderAllow || err != nil {
					t.Fatalf("action=%v err=%v, want allow", action, err)
				}
			},
		},
		{
			name: "local unauthenticated rejected",
			res:  mailauth.Result{FromDomains: []string{"example.com"}},
			check: func(t *testing.T, action inboundSenderAction, err error) {
				if action != inboundSenderReject || err != nil {
					t.Fatalf("action=%v err=%v, want reject", action, err)
				}
			},
		},
		{
			name: "local aligned pass allowed",
			res:  mailauth.Result{FromDomains: []string{"sub.example.com"}, AlignedPass: true},
			check: func(t *testing.T, action inboundSenderAction, err error) {
				if action != inboundSenderAllow || err != nil {
					t.Fatalf("action=%v err=%v, want allow", action, err)
				}
			},
		},
		{
			name: "local inconclusive deferred",
			res:  mailauth.Result{FromDomains: []string{"example.com"}, Inconclusive: true},
			check: func(t *testing.T, action inboundSenderAction, err error) {
				if action != inboundSenderTemporary || err != nil {
					t.Fatalf("action=%v err=%v, want temporary", action, err)
				}
			},
		},
		{
			name: "local multiple From rejected",
			res:  mailauth.Result{FromDomains: []string{"example.com", "external.test"}, AlignedPass: true},
			check: func(t *testing.T, action inboundSenderAction, err error) {
				if action != inboundSenderReject || err != nil {
					t.Fatalf("action=%v err=%v, want reject", action, err)
				}
			},
		},
		{
			name: "malformed From rejected",
			res:  mailauth.Result{FromMalformed: true},
			check: func(t *testing.T, action inboundSenderAction, err error) {
				if action != inboundSenderReject || err != nil {
					t.Fatalf("action=%v err=%v, want reject", action, err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, _, err := evaluateInboundSenderPolicy(tc.res, isLocal)
			tc.check(t, action, err)
		})
	}

	action, _, err := evaluateInboundSenderPolicy(mailauth.Result{FromDomains: []string{"example.com"}}, func(string) (bool, error) {
		return false, errors.New("db unavailable")
	})
	if action != inboundSenderTemporary || err == nil {
		t.Fatalf("lookup error: action=%v err=%v, want temporary error", action, err)
	}
}

func assertSenderPolicyError(t *testing.T, err error, code int, enhanced smtp.EnhancedCode) {
	t.Helper()
	var smtpErr *smtp.SMTPError
	if !errors.As(err, &smtpErr) {
		t.Fatalf("expected *smtp.SMTPError, got %v", err)
	}
	if smtpErr.Code != code || smtpErr.EnhancedCode != enhanced {
		t.Fatalf("SMTP error = %d %v, want %d %v", smtpErr.Code, smtpErr.EnhancedCode, code, enhanced)
	}
}

func spoofLocalMessage() []byte {
	return []byte("From: \"MailGo Admin\" <admin@example.com>\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: spoofed local sender\r\n" +
		"Message-ID: <spoof-1@example.com>\r\n" +
		"\r\n" +
		"spoof body\r\n")
}

func enableSpoofResolver(sess *smtpSession) {
	sess.backend.server.authVerifier = mailauth.New("example.com", time.Second, 5)
	sess.backend.server.authVerifier.Resolver = staticResolver{txt: map[string][]string{
		"example.com":        {"v=spf1 ip4:198.51.100.1 -all"},
		"_dmarc.example.com": {"v=DMARC1; p=reject"},
	}}
}

func TestLocalSenderSpoofRejectedAndCapturedInDebug(t *testing.T) {
	sess, stores, _, user := newUnmatchedTestEnv(t, 1<<20)
	sess.from = "admin@example.com"
	enableSpoofResolver(sess)
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatalf("Rcpt: %v", err)
	}

	err := sess.Data(bytes.NewReader(spoofLocalMessage()))
	assertSenderPolicyError(t, err, 550, smtp.EnhancedCode{5, 7, 1})

	inbox, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil || len(inbox) != 0 {
		t.Fatalf("INBOX contains %d messages, err=%v; spoof must not be delivered", len(inbox), err)
	}
	u, err := stores.Users.GetByID(user.ID)
	if err != nil || u.UsedBytes != 0 {
		t.Fatalf("user quota used=%d err=%v, want 0", u.UsedBytes, err)
	}

	items, total, err := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{})
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("debug mailbox total=%d len=%d err=%v, want 1", total, len(items), err)
	}
	msg := items[0]
	if msg.Kind != db.UnmatchedKindSenderAuthFailed {
		t.Fatalf("Kind = %q, want %q", msg.Kind, db.UnmatchedKindSenderAuthFailed)
	}
	if msg.EnvelopeTo != "alice@example.com" {
		t.Fatalf("EnvelopeTo = %q", msg.EnvelopeTo)
	}
	if msg.AuthSPF != mailauth.ResultFail || msg.AuthDKIM != mailauth.ResultNone || msg.AuthDMARC != mailauth.ResultFail {
		t.Fatalf("auth = %q/%q/%q, want fail/none/fail", msg.AuthSPF, msg.AuthDKIM, msg.AuthDMARC)
	}
	if !strings.Contains(msg.RawData, "Authentication-Results:") || !strings.Contains(msg.RawData, "dmarc=fail") {
		t.Fatalf("debug copy missing authentication results:\n%s", msg.RawData)
	}
	settings, _ := stores.Unmatched.GetSettings()
	if settings.UsedBytes != msg.SizeBytes || msg.SizeBytes <= 0 {
		t.Fatalf("debug quota used=%d size=%d", settings.UsedBytes, msg.SizeBytes)
	}
}

func TestLocalSenderSpoofNotCapturedWhenDebugUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, stores *store.Stores)
	}{
		{
			name: "disabled",
			setup: func(t *testing.T, stores *store.Stores) {
				enabled := false
				if _, err := stores.Unmatched.UpdateSettings(&enabled, nil); err != nil {
					t.Fatalf("disable debug: %v", err)
				}
			},
		},
		{
			name: "quota exhausted",
			setup: func(t *testing.T, stores *store.Stores) {
				quota := int64(1)
				if _, err := stores.Unmatched.UpdateSettings(nil, &quota); err != nil {
					t.Fatalf("shrink debug quota: %v", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess, stores, _, user := newUnmatchedTestEnv(t, 1<<20)
			tc.setup(t, stores)
			sess.from = "admin@example.com"
			enableSpoofResolver(sess)
			if err := sess.Rcpt("alice@example.com", nil); err != nil {
				t.Fatalf("Rcpt: %v", err)
			}

			err := sess.Data(bytes.NewReader(spoofLocalMessage()))
			assertSenderPolicyError(t, err, 550, smtp.EnhancedCode{5, 7, 1})

			if inbox, _ := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX"); len(inbox) != 0 {
				t.Fatalf("spoof delivered to INBOX: %d", len(inbox))
			}
			if _, total, _ := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{}); total != 0 {
				t.Fatalf("debug capture total=%d, want 0", total)
			}
		})
	}
}

func TestLocalSenderSpoofCapturesMixedRecipients(t *testing.T) {
	sess, stores, _, user := newUnmatchedTestEnv(t, 1<<20)
	sess.from = "admin@example.com"
	enableSpoofResolver(sess)
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatalf("Rcpt alice: %v", err)
	}
	if err := sess.Rcpt("ghost@example.com", nil); err != nil {
		t.Fatalf("Rcpt ghost: %v", err)
	}

	assertSenderPolicyError(t, sess.Data(bytes.NewReader(spoofLocalMessage())), 550, smtp.EnhancedCode{5, 7, 1})
	if inbox, _ := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX"); len(inbox) != 0 {
		t.Fatalf("spoof delivered to INBOX: %d", len(inbox))
	}
	items, total, err := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{})
	if err != nil || total != 2 || len(items) != 2 {
		t.Fatalf("debug total=%d len=%d err=%v, want 2", total, len(items), err)
	}
	for _, msg := range items {
		if msg.Kind != db.UnmatchedKindSenderAuthFailed {
			t.Fatalf("Kind = %q, want %q", msg.Kind, db.UnmatchedKindSenderAuthFailed)
		}
	}
}

func TestExternalSenderAuthFailureStillDeliveredUnderTag(t *testing.T) {
	sess, stores, _, user := newUnmatchedTestEnv(t, 1<<20)
	sess.from = "sender@external.test"
	sess.backend.server.authVerifier = mailauth.New("example.com", time.Second, 5)
	sess.backend.server.authVerifier.Resolver = staticResolver{txt: map[string][]string{
		"external.test":        {"v=spf1 ip4:198.51.100.1 -all"},
		"_dmarc.external.test": {"v=DMARC1; p=reject"},
	}}
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatalf("Rcpt: %v", err)
	}
	raw := []byte("From: Sender <sender@external.test>\r\n" +
		"To: alice@example.com\r\nSubject: external fail\r\n\r\nhello\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}
	inbox, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil || len(inbox) != 1 {
		t.Fatalf("INBOX=%d err=%v, want 1", len(inbox), err)
	}
	if inbox[0].AuthSPF != mailauth.ResultFail || inbox[0].AuthDMARC != mailauth.ResultFail {
		t.Fatalf("auth = %q/%q, want fail/fail", inbox[0].AuthSPF, inbox[0].AuthDMARC)
	}
	if _, total, _ := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{}); total != 0 {
		t.Fatalf("external tag message captured in debug: %d", total)
	}
}

func TestLocalSenderAlignedSPFWithoutDMARCPolicyDelivered(t *testing.T) {
	sess, stores, _, user := newUnmatchedTestEnv(t, 1<<20)
	sess.from = "sender@example.com"
	sess.backend.server.authVerifier = mailauth.New("example.com", time.Second, 5)
	sess.backend.server.authVerifier.Resolver = staticResolver{txt: map[string][]string{
		"example.com": {"v=spf1 ip4:203.0.113.20 -all"},
	}}
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatalf("Rcpt: %v", err)
	}
	raw := []byte("From: sender@example.com\r\nTo: alice@example.com\r\nSubject: legitimate\r\n\r\nhello\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}
	inbox, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil || len(inbox) != 1 {
		t.Fatalf("INBOX=%d err=%v, want 1", len(inbox), err)
	}
	if inbox[0].AuthSPF != mailauth.ResultPass || inbox[0].AuthDMARC != mailauth.ResultNone {
		t.Fatalf("auth = %q/%q, want pass/none", inbox[0].AuthSPF, inbox[0].AuthDMARC)
	}
}

func TestInboundGB2312DisplayNameDeliveredWithDMARCPass(t *testing.T) {
	sess, stores, _, user := newUnmatchedTestEnv(t, 1<<20)
	sess.from = "wuwenfengmi@outlook.com"
	sess.backend.server.authVerifier = mailauth.New("example.com", time.Second, 5)
	sess.backend.server.authVerifier.Resolver = staticResolver{txt: map[string][]string{
		"outlook.com":        {"v=spf1 ip4:203.0.113.20 -all"},
		"_dmarc.outlook.com": {"v=DMARC1; p=none; sp=quarantine; pct=100"},
	}}
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatalf("Rcpt: %v", err)
	}
	raw := []byte("From: =?gb2312?B?zuIgzsS35Q==?= <wuwenfengmi@outlook.com>\r\n" +
		"To: alice@example.com\r\nSubject: gb2312 from\r\n\r\nhello\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}
	inbox, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil || len(inbox) != 1 {
		t.Fatalf("INBOX=%d err=%v, want 1", len(inbox), err)
	}
	if inbox[0].AuthSPF != mailauth.ResultPass || inbox[0].AuthDMARC != mailauth.ResultPass {
		t.Fatalf("auth = %q/%q, want pass/pass", inbox[0].AuthSPF, inbox[0].AuthDMARC)
	}
	if _, total, _ := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{}); total != 0 {
		t.Fatalf("legitimate message captured in debug: %d", total)
	}
}

func TestLocalSenderGB2312DisplayNameStillRejected(t *testing.T) {
	sess, stores, _, user := newUnmatchedTestEnv(t, 1<<20)
	sess.from = "admin@example.com"
	enableSpoofResolver(sess)
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatalf("Rcpt: %v", err)
	}
	raw := []byte("From: =?gb2312?B?zuIgzsS35Q==?= <admin@example.com>\r\n" +
		"To: alice@example.com\r\nSubject: spoof with gb2312\r\n\r\nspoof\r\n")
	err := sess.Data(bytes.NewReader(raw))
	assertSenderPolicyError(t, err, 550, smtp.EnhancedCode{5, 7, 1})
	if inbox, _ := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX"); len(inbox) != 0 {
		t.Fatalf("spoof delivered to INBOX: %d", len(inbox))
	}
	items, total, err := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{})
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("debug total=%d len=%d err=%v, want 1", total, len(items), err)
	}
	if items[0].AuthSPF != mailauth.ResultFail || items[0].AuthDMARC != mailauth.ResultFail {
		t.Fatalf("auth = %q/%q, want fail/fail (From must be parsed, not malformed)",
			items[0].AuthSPF, items[0].AuthDMARC)
	}
}

type tempFailResolver struct{}

func (tempFailResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	return nil, &net.DNSError{Err: "timeout", Name: name, IsTimeout: true}
}

func (r tempFailResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	return nil, &net.DNSError{Err: "timeout", Name: name, IsTimeout: true}
}

func (r tempFailResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	return nil, &net.DNSError{Err: "timeout", Name: host, IsTimeout: true}
}

func (r tempFailResolver) LookupAddr(_ context.Context, addr string) ([]string, error) {
	return nil, &net.DNSError{Err: "timeout", Name: addr, IsTimeout: true}
}

func TestLocalSenderTempAuthFailureDeferredWithoutCapture(t *testing.T) {
	sess, stores, _, user := newUnmatchedTestEnv(t, 1<<20)
	sess.from = "admin@example.com"
	sess.backend.server.authVerifier = mailauth.New("example.com", 50*time.Millisecond, 5)
	sess.backend.server.authVerifier.Resolver = tempFailResolver{}
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatalf("Rcpt: %v", err)
	}
	err := sess.Data(bytes.NewReader(spoofLocalMessage()))
	assertSenderPolicyError(t, err, 451, smtp.EnhancedCode{4, 7, 1})
	if inbox, _ := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX"); len(inbox) != 0 {
		t.Fatalf("deferred spoof delivered: %d", len(inbox))
	}
	if _, total, _ := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{}); total != 0 {
		t.Fatalf("temporary failure captured in debug: %d", total)
	}
}
