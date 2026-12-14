package smtp_server

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/mailauth"
	"mail_go/internal/storage"
	"mail_go/internal/store"

	"github.com/emersion/go-smtp"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newUnmatchedTestEnv(t *testing.T, quotaBytes int64) (*smtpSession, *store.Stores, *storage.AttachmentStorage, *db.User) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(
		&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}, &db.BanEntry{},
		&db.OutboundMessage{}, &db.ProtocolLog{}, &db.ForwardingRule{}, &db.AutoReplyRule{},
		&db.Mailbox{}, &db.AutoClassifyRule{}, &db.UnmatchedMessage{},
		&db.UnmatchedAttachment{}, &db.UnmatchedMailboxState{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)
	attStorage := storage.NewAttachmentStorage(t.TempDir())
	if quotaBytes > 0 {
		quota := quotaBytes
		if _, err := stores.Unmatched.UpdateSettings(nil, &quota); err != nil {
			t.Fatalf("set quota: %v", err)
		}
	}
	domain := &db.Domain{Name: "example.com"}
	if err := stores.Domains.Create(domain); err != nil {
		t.Fatalf("create domain: %v", err)
	}
	user := &db.User{Username: "alice", PasswordHash: "x", DomainID: domain.ID, IsActive: true, QuotaBytes: 1 << 20}
	if err := stores.Users.Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	srv := &SMTPServer{stores: stores, storage: attStorage}
	sess := &smtpSession{
		backend:   &smtpBackend{server: srv, mode: smtpModeInbound},
		mode:      smtpModeInbound,
		clientIP:  "203.0.113.20",
		startedAt: time.Now(),
		port:      25,
		rcpts:     make([]string, 0),
	}
	if err := sess.Mail("sender@external.test", nil); err != nil {
		t.Fatalf("Mail: %v", err)
	}
	return sess, stores, attStorage, user
}

func unmatchedTestMessage(to string) []byte {
	return []byte(fmt.Sprintf("From: sender@external.test\r\n"+
		"To: %s\r\n"+
		"Subject: debug capture\r\n"+
		"Message-ID: <debug-1@external.test>\r\n"+
		"\r\n"+
		"hello debug\r\n", to))
}

func assertRelayDenied451(t *testing.T, err error) {
	t.Helper()
	var smtpErr *smtp.SMTPError
	if !errors.As(err, &smtpErr) {
		t.Fatalf("expected *smtp.SMTPError, got %v", err)
	}
	if smtpErr.Code != 451 || smtpErr.EnhancedCode != (smtp.EnhancedCode{4, 0, 0}) {
		t.Fatalf("code = %d enhanced = %v, want 451 4.0.0", smtpErr.Code, smtpErr.EnhancedCode)
	}
	if !strings.Contains(smtpErr.Message, "relay access denied") {
		t.Fatalf("message = %q, want relay access denied", smtpErr.Message)
	}
}

func TestInboundUnknownUserCapturedWithOriginalRejection(t *testing.T) {
	sess, stores, _, _ := newUnmatchedTestEnv(t, 1<<20)
	if err := sess.Rcpt("ghost@example.com", nil); err != nil {
		t.Fatalf("Rcpt unknown local user should be accepted for capture: %v", err)
	}
	if len(sess.debugRcpts) != 1 || sess.debugRcpts[0].Kind != db.UnmatchedKindUnknownUser {
		t.Fatalf("unexpected debug rcpts: %+v", sess.debugRcpts)
	}

	err := sess.Data(bytes.NewReader(unmatchedTestMessage("ghost@example.com")))
	assertRelayDenied451(t, err)

	items, total, listErr := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{})
	if listErr != nil || total != 1 || len(items) != 1 {
		t.Fatalf("list: total=%d len=%d err=%v", total, len(items), listErr)
	}
	msg := items[0]
	if msg.EnvelopeFrom != "sender@external.test" || msg.EnvelopeTo != "ghost@example.com" {
		t.Fatalf("envelope mismatch: %+v", msg)
	}
	if msg.Kind != db.UnmatchedKindUnknownUser || msg.Subject != "debug capture" || msg.ClientIP != "203.0.113.20" {
		t.Fatalf("unexpected stored message: %+v", msg)
	}
	if msg.SizeBytes <= 0 || !strings.Contains(msg.TextBody, "hello debug") {
		t.Fatalf("body/size mismatch: %+v", msg)
	}
	settings, _ := stores.Unmatched.GetSettings()
	if settings.UsedBytes != msg.SizeBytes {
		t.Fatalf("used = %d, want %d", settings.UsedBytes, msg.SizeBytes)
	}
	if count, _ := stores.Mails.CountAll(); count != 0 {
		t.Fatalf("debug capture must not deliver to user inbox, got %d", count)
	}

	// 451 重试去重：同一封再次投递不新增记录、不重复扣配额
	retry := &smtpSession{
		backend:   sess.backend,
		mode:      smtpModeInbound,
		clientIP:  "203.0.113.20",
		startedAt: time.Now(),
		port:      25,
		rcpts:     make([]string, 0),
	}
	if err := retry.Mail("sender@external.test", nil); err != nil {
		t.Fatal(err)
	}
	if err := retry.Rcpt("ghost@example.com", nil); err != nil {
		t.Fatal(err)
	}
	assertRelayDenied451(t, retry.Data(bytes.NewReader(unmatchedTestMessage("ghost@example.com"))))
	_, total, _ = stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{})
	if total != 1 {
		t.Fatalf("duplicate retry created extra record: total=%d", total)
	}
	settings, _ = stores.Unmatched.GetSettings()
	if settings.UsedBytes != msg.SizeBytes {
		t.Fatalf("duplicate retry charged quota: used=%d want=%d", settings.UsedBytes, msg.SizeBytes)
	}
}

func TestInboundUnknownDomainCapturedWithOriginalRejection(t *testing.T) {
	sess, stores, _, _ := newUnmatchedTestEnv(t, 1<<20)
	if err := sess.Rcpt("someone@unconfigured.test", nil); err != nil {
		t.Fatalf("Rcpt unknown domain should be accepted for capture: %v", err)
	}
	if len(sess.debugRcpts) != 1 || sess.debugRcpts[0].Kind != db.UnmatchedKindUnknownDomain {
		t.Fatalf("unexpected debug rcpts: %+v", sess.debugRcpts)
	}
	assertRelayDenied451(t, sess.Data(bytes.NewReader(unmatchedTestMessage("someone@unconfigured.test"))))

	items, total, err := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{Kind: db.UnmatchedKindUnknownDomain})
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("list: total=%d len=%d err=%v", total, len(items), err)
	}
	if items[0].EnvelopeTo != "someone@unconfigured.test" {
		t.Fatalf("unexpected item: %+v", items[0])
	}

	// 本地域匹配大小写不敏感：大写域名仍归类为 unknown_user
	sess2 := &smtpSession{
		backend: sess.backend, mode: smtpModeInbound, clientIP: "203.0.113.21",
		startedAt: time.Now(), port: 25, rcpts: make([]string, 0),
	}
	if err := sess2.Mail("sender@external.test", nil); err != nil {
		t.Fatal(err)
	}
	if err := sess2.Rcpt("ghost@EXAMPLE.COM", nil); err != nil {
		t.Fatal(err)
	}
	if len(sess2.debugRcpts) != 1 || sess2.debugRcpts[0].Kind != db.UnmatchedKindUnknownUser {
		t.Fatalf("case-insensitive local domain kind = %+v", sess2.debugRcpts)
	}
}

func TestInboundCaptureDisabledRejectsAtRcpt(t *testing.T) {
	sess, stores, _, _ := newUnmatchedTestEnv(t, 1<<20)
	disabled := false
	if _, err := stores.Unmatched.UpdateSettings(&disabled, nil); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"ghost@example.com", "someone@unconfigured.test"} {
		err := sess.Rcpt(addr, nil)
		if err == nil || !strings.Contains(err.Error(), "relay access denied") {
			t.Fatalf("Rcpt(%s) err = %v, want relay access denied", addr, err)
		}
	}
	if len(sess.debugRcpts) != 0 || len(sess.rcpts) != 0 {
		t.Fatalf("disabled capture must not accept rcpts: %+v", sess.debugRcpts)
	}
	if _, total, _ := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{}); total != 0 {
		t.Fatalf("expected 0 stored messages, got %d", total)
	}
}

func TestAuthenticatedSubmissionUnknownLocalUserRejected(t *testing.T) {
	sess, _, _, _ := newUnmatchedTestEnv(t, 1<<20)
	sess.mode = smtpModeSubmission
	sess.authenticated = true
	sess.email = "alice@example.com"

	err := sess.Rcpt("ghost@EXAMPLE.COM", nil)
	var smtpErr *smtp.SMTPError
	if !errors.As(err, &smtpErr) || smtpErr.Code != 550 || smtpErr.EnhancedCode != (smtp.EnhancedCode{5, 1, 1}) {
		t.Fatalf("expected 550 5.1.1, got %v", err)
	}
	if len(sess.debugRcpts) != 0 {
		t.Fatal("authenticated submission must not enter debug capture")
	}
}

func TestInboundUnmatchedQuotaFullKeepsRejectionWithout452(t *testing.T) {
	sess, stores, _, _ := newUnmatchedTestEnv(t, 10)
	if err := sess.Rcpt("ghost@example.com", nil); err != nil {
		t.Fatalf("Rcpt with tiny quota should be accepted before DATA: %v", err)
	}
	err := sess.Data(bytes.NewReader(unmatchedTestMessage("ghost@example.com")))
	assertRelayDenied451(t, err)
	var smtpErr *smtp.SMTPError
	if errors.As(err, &smtpErr) && smtpErr.Code == 452 {
		t.Fatal("debug-only quota exhaustion must not return 452")
	}
	if _, total, _ := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{}); total != 0 {
		t.Fatalf("over-quota debug message should not be stored, total=%d", total)
	}
	settings, _ := stores.Unmatched.GetSettings()
	if settings.UsedBytes != 0 {
		t.Fatalf("used = %d, want 0 after failed reserve", settings.UsedBytes)
	}

	// 配额已满时 RCPT 阶段即按原错误拒绝
	if ok, err := stores.Unmatched.TryReserveQuota(10); err != nil || !ok {
		t.Fatalf("fill quota: ok=%v err=%v", ok, err)
	}
	next := &smtpSession{
		backend: sess.backend, mode: smtpModeInbound, clientIP: "203.0.113.22",
		startedAt: time.Now(), port: 25, rcpts: make([]string, 0),
	}
	if err := next.Mail("sender@external.test", nil); err != nil {
		t.Fatal(err)
	}
	if err := next.Rcpt("ghost@example.com", nil); err == nil || !strings.Contains(err.Error(), "relay access denied") {
		t.Fatalf("full quota Rcpt err = %v, want relay access denied", err)
	}
}

func TestInboundUnmatchedMixedRecipientsAndQuotaSkip(t *testing.T) {
	sess, stores, _, user := newUnmatchedTestEnv(t, 1<<20)
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatal(err)
	}
	if err := sess.Rcpt("ghost@example.com", nil); err != nil {
		t.Fatal(err)
	}
	if err := sess.Data(bytes.NewReader(unmatchedTestMessage("alice@example.com"))); err != nil {
		t.Fatalf("mixed message should succeed for valid local recipient: %v", err)
	}
	inbox, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil || len(inbox) != 1 {
		t.Fatalf("inbox = %d err=%v, want 1", len(inbox), err)
	}
	items, total, _ := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{})
	if total != 1 || len(items) != 1 || items[0].EnvelopeTo != "ghost@example.com" {
		t.Fatalf("expected 1 captured copy, total=%d items=%v", total, items)
	}

	// 调试配额不足时，混合事务仍投递真实收件人并返回成功，不暂存调试副本
	sess2, stores2, _, user2 := newUnmatchedTestEnv(t, 10)
	if err := sess2.Rcpt("alice@example.com", nil); err != nil {
		t.Fatal(err)
	}
	if err := sess2.Rcpt("ghost@example.com", nil); err != nil {
		t.Fatal(err)
	}
	if err := sess2.Data(bytes.NewReader(unmatchedTestMessage("alice@example.com"))); err != nil {
		t.Fatalf("mixed message with full debug quota should still succeed: %v", err)
	}
	inbox2, err := stores2.Mails.ListAllByUserAndFolder(user2.ID, "INBOX")
	if err != nil || len(inbox2) != 1 {
		t.Fatalf("inbox = %d err=%v, want 1", len(inbox2), err)
	}
	if _, total, _ := stores2.Unmatched.List(1, 10, store.UnmatchedMessageFilter{}); total != 0 {
		t.Fatalf("debug copy should be skipped when debug quota exhausted, total=%d", total)
	}
}

func TestInboundUnmatchedAttachmentsAndAuthResults(t *testing.T) {
	sess, stores, attStorage, _ := newUnmatchedTestEnv(t, 1<<20)
	sess.from = "sender@example.com"
	sess.backend.server.authVerifier = mailauth.New("example.com", time.Second, 5)
	sess.backend.server.authVerifier.Resolver = staticResolver{txt: map[string][]string{
		"example.com": {"v=spf1 ip4:203.0.113.20 -all"},
	}}
	if err := sess.Rcpt("ghost@example.com", nil); err != nil {
		t.Fatal(err)
	}
	data := testMultipartMessage()
	assertRelayDenied451(t, sess.Data(bytes.NewReader(data)))

	items, total, err := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{})
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("list: total=%d err=%v", total, err)
	}
	msg := items[0]
	if msg.AuthSPF != mailauth.ResultPass {
		t.Fatalf("AuthSPF = %q, want pass (detail=%q)", msg.AuthSPF, msg.AuthDetail)
	}
	if !strings.Contains(msg.RawData, "Authentication-Results: example.com; spf=pass") {
		t.Fatalf("captured raw missing Authentication-Results:\n%s", msg.RawData)
	}
	atts, err := stores.Unmatched.ListAttachments(msg.ID)
	if err != nil || len(atts) != 1 {
		t.Fatalf("attachments = %d err=%v, want 1", len(atts), err)
	}
	if content, err := attStorage.Read(atts[0].FilePath); err != nil || !bytes.Equal(content, []byte("hello world")) {
		t.Fatalf("attachment file missing/wrong: %v %q", err, content)
	}
	if msg.SizeBytes <= int64(len(data)) {
		t.Fatalf("size_bytes = %d should include attachment size", msg.SizeBytes)
	}
	settings, _ := stores.Unmatched.GetSettings()
	if settings.UsedBytes != msg.SizeBytes {
		t.Fatalf("used = %d, want %d", settings.UsedBytes, msg.SizeBytes)
	}
}
