package forwarding

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/storage"
	"mail_go/internal/store"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type enqueueCall struct {
	from string
	to   string
	raw  []byte
}

type fakeEnqueuer struct {
	enabled bool
	calls   []enqueueCall
}

func (f *fakeEnqueuer) Enabled() bool { return f.enabled }

func (f *fakeEnqueuer) Enqueue(_ *db.User, from, to string, raw []byte) (*db.OutboundMessage, error) {
	f.calls = append(f.calls, enqueueCall{from: from, to: to, raw: raw})
	return &db.OutboundMessage{}, nil
}

func newForwardingTest(t *testing.T) (*store.Stores, *storage.AttachmentStorage, *db.Domain) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{},
		&db.OutboundMessage{}, &db.ForwardingRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)
	domain := &db.Domain{Name: "local.test"}
	if err := stores.Domains.Create(domain); err != nil {
		t.Fatalf("create domain: %v", err)
	}
	return stores, storage.NewAttachmentStorage(t.TempDir()), domain
}

func createUser(t *testing.T, stores *store.Stores, domainID uint, username string, quota int64) *db.User {
	t.Helper()
	user := &db.User{
		Username:     username,
		PasswordHash: "x",
		DomainID:     domainID,
		QuotaBytes:   quota,
		IsActive:     true,
	}
	if err := stores.Users.Create(user); err != nil {
		t.Fatalf("create user %s: %v", username, err)
	}
	loaded, err := stores.Users.GetByID(user.ID)
	if err != nil {
		t.Fatalf("load user %s: %v", username, err)
	}
	return loaded
}

func rawMessage(from, to, subject, body string) []byte {
	return []byte("From: " + from + "\r\n" +
		"To: " + to + "\r\n" +
		"Subject: " + subject + "\r\n" +
		"Message-ID: <test@local.test>\r\n" +
		"\r\n" + body + "\r\n")
}

func TestMatchRecipients(t *testing.T) {
	rules := []db.ForwardingRule{
		{MatchSubject: "Invoice", Recipients: []string{"a@remote.test", "b@remote.test"}},
		{MatchSubject: " inv ", Recipients: []string{"B@remote.test", "c@remote.test"}},
		{MatchSubject: "other", Recipients: []string{"d@remote.test"}},
		{MatchSubject: "", Recipients: []string{"e@remote.test", "alice@local.test"}},
	}
	got := matchRecipients(rules, "Monthly INVOICE notice", "alice@local.test")
	want := []string{"a@remote.test", "b@remote.test", "c@remote.test", "e@remote.test"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("recipients = %v, want %v", got, want)
	}
}

func TestMatchRecipientsEmptyKeywordMatchesAll(t *testing.T) {
	rules := []db.ForwardingRule{{MatchSubject: "  ", Recipients: []string{"a@remote.test"}}}
	if got := matchRecipients(rules, "anything", ""); len(got) != 1 {
		t.Fatalf("recipients = %v, want 1", got)
	}
	if got := matchRecipients(rules, "", ""); len(got) != 1 {
		t.Fatalf("empty subject should match catch-all rule, got %v", got)
	}
}

func TestDispatchSkipsAlreadyForwarded(t *testing.T) {
	stores, attStorage, domain := newForwardingTest(t)
	user := createUser(t, stores, domain.ID, "alice", 1<<20)
	if _, err := stores.Forwarding.ReplaceForUser(user.ID, []db.ForwardingRule{
		{MatchSubject: "", Recipients: []string{"dest@remote.test"}},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fake := &fakeEnqueuer{enabled: true}
	fwd := NewForwarder(stores, attStorage, fake, nil)
	raw := append([]byte("X-MailGo-Forwarded: 1\r\n"), rawMessage("sender@remote.test", "alice@local.test", "hello", "body")...)

	if n := fwd.Dispatch(user, Message{Subject: "hello", RawData: raw}); n != 0 {
		t.Fatalf("forwarded = %d, want 0", n)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("enqueue calls = %d, want 0", len(fake.calls))
	}
}

func TestDispatchEnqueuesExternalWithResentHeaders(t *testing.T) {
	stores, attStorage, domain := newForwardingTest(t)
	user := createUser(t, stores, domain.ID, "alice", 1<<20)
	if _, err := stores.Forwarding.ReplaceForUser(user.ID, []db.ForwardingRule{
		{MatchSubject: "hello", Recipients: []string{"dest@remote.test"}},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fake := &fakeEnqueuer{enabled: true}
	fwd := NewForwarder(stores, attStorage, fake, nil)
	raw := rawMessage("sender@remote.test", "alice@local.test", "hello world", "body")

	if n := fwd.Dispatch(user, Message{Subject: "hello world", RawData: raw}); n != 1 {
		t.Fatalf("forwarded = %d, want 1", n)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("enqueue calls = %d, want 1", len(fake.calls))
	}
	call := fake.calls[0]
	if call.from != "alice@local.test" || call.to != "dest@remote.test" {
		t.Fatalf("envelope = %s -> %s", call.from, call.to)
	}
	text := string(call.raw)
	for _, header := range []string{
		"Resent-From: alice@local.test",
		"Resent-To: dest@remote.test",
		"Resent-Message-ID: <",
		"X-MailGo-Forwarded: 1",
		"Auto-Submitted: auto-forwarded",
	} {
		if !strings.Contains(text, header) {
			t.Fatalf("forwarded raw missing %q:\n%s", header, text)
		}
	}
	if !strings.Contains(text, "From: sender@remote.test") {
		t.Fatalf("original From header should be preserved:\n%s", text)
	}
}

func TestDispatchSkipsExternalWhenOutboundDisabled(t *testing.T) {
	stores, attStorage, domain := newForwardingTest(t)
	user := createUser(t, stores, domain.ID, "alice", 1<<20)
	if _, err := stores.Forwarding.ReplaceForUser(user.ID, []db.ForwardingRule{
		{MatchSubject: "", Recipients: []string{"dest@remote.test"}},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fake := &fakeEnqueuer{enabled: false}
	fwd := NewForwarder(stores, attStorage, fake, nil)

	if n := fwd.Dispatch(user, Message{Subject: "hello", RawData: rawMessage("sender@remote.test", "alice@local.test", "hello", "body")}); n != 0 {
		t.Fatalf("forwarded = %d, want 0", n)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("enqueue calls = %d, want 0", len(fake.calls))
	}
}

func TestDispatchLocalDeliversAndChargesQuota(t *testing.T) {
	stores, attStorage, domain := newForwardingTest(t)
	user := createUser(t, stores, domain.ID, "alice", 1<<20)
	bob := createUser(t, stores, domain.ID, "bob", 1<<20)
	if _, err := stores.Forwarding.ReplaceForUser(user.ID, []db.ForwardingRule{
		{MatchSubject: "", Recipients: []string{"bob@local.test"}},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fake := &fakeEnqueuer{enabled: true}
	fwd := NewForwarder(stores, attStorage, fake, nil)

	raw := rawMessage("sender@remote.test", "alice@local.test", "hello", "body")
	n := fwd.Dispatch(user, Message{
		MessageID: "<test@local.test>",
		FromAddr:  "sender@remote.test",
		ToAddr:    "alice@local.test",
		Subject:   "hello",
		TextBody:  "body",
		Date:      time.Now(),
		RawData:   raw,
		Attachments: []Attachment{
			{FileName: "a.txt", ContentType: "text/plain", Data: []byte("hello")},
		},
	})
	if n != 1 {
		t.Fatalf("forwarded = %d, want 1", n)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("local recipient must not be enqueued externally, calls = %d", len(fake.calls))
	}

	messages, total, err := stores.Mails.ListByUserAndFolder(bob.ID, "INBOX", 1, 10)
	if err != nil || total != 1 || len(messages) != 1 {
		t.Fatalf("bob inbox = %d (err=%v), want 1", total, err)
	}
	if !strings.Contains(messages[0].RawData, "Resent-From: alice@local.test") {
		t.Fatalf("local forwarded raw missing Resent-From:\n%s", messages[0].RawData)
	}
	atts, err := stores.Attachments.ListByMessage(messages[0].ID)
	if err != nil || len(atts) != 1 {
		t.Fatalf("attachments = %d (err=%v), want 1", len(atts), err)
	}
	content, err := attStorage.Read(atts[0].FilePath)
	if err != nil || !bytes.Equal(content, []byte("hello")) {
		t.Fatalf("attachment content = %q (err=%v)", content, err)
	}
	loadedBob, err := stores.Users.GetByID(bob.ID)
	if err != nil {
		t.Fatalf("load bob: %v", err)
	}
	message := messages[0]
	wantMessageBytes := int64(len(message.RawData) + len(message.TextBody) + len(message.HtmlBody))
	if message.SizeBytes != wantMessageBytes || loadedBob.UsedBytes != wantMessageBytes+5 {
		t.Fatalf("size_bytes = %d, used_bytes = %d, want %d and %d", message.SizeBytes, loadedBob.UsedBytes, wantMessageBytes, wantMessageBytes+5)
	}
}

func TestDispatchLocalQuotaExceededSkips(t *testing.T) {
	stores, attStorage, domain := newForwardingTest(t)
	user := createUser(t, stores, domain.ID, "alice", 1<<20)
	bob := createUser(t, stores, domain.ID, "bob", 2)
	if _, err := stores.Forwarding.ReplaceForUser(user.ID, []db.ForwardingRule{
		{MatchSubject: "", Recipients: []string{"bob@local.test"}},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fwd := NewForwarder(stores, attStorage, &fakeEnqueuer{enabled: true}, nil)
	n := fwd.Dispatch(user, Message{
		Subject: "hello",
		RawData: rawMessage("sender@remote.test", "alice@local.test", "hello", "body"),
		Attachments: []Attachment{
			{FileName: "a.txt", ContentType: "text/plain", Data: []byte("hello")},
		},
	})
	if n != 0 {
		t.Fatalf("forwarded = %d, want 0", n)
	}
	if total, _ := stores.Mails.CountByUserAndFolder(bob.ID, "INBOX"); total != 0 {
		t.Fatalf("bob inbox = %d, want 0", total)
	}
	if loaded, err := stores.Users.GetByID(bob.ID); err != nil || loaded.UsedBytes != 0 {
		t.Fatalf("bob used_bytes = %d (err=%v), want 0", loaded.UsedBytes, err)
	}
}
