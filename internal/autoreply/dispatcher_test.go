package autoreply

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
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

func newAutoReplyTest(t *testing.T) (*store.Stores, *db.Domain) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.OutboundMessage{}, &db.AutoReplyRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)
	domain := &db.Domain{Name: "local.test"}
	if err := stores.Domains.Create(domain); err != nil {
		t.Fatalf("create domain: %v", err)
	}
	return stores, domain
}

func createAutoReplyUser(t *testing.T, stores *store.Stores, domainID uint, username string) *db.User {
	t.Helper()
	user := &db.User{Username: username, PasswordHash: "x", DomainID: domainID, IsActive: true}
	if err := stores.Users.Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	loaded, err := stores.Users.GetByID(user.ID)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}
	return loaded
}

func incomingRaw(from, to, subject, messageID string) []byte {
	return []byte("From: " + from + "\r\n" +
		"To: " + to + "\r\n" +
		"Subject: " + subject + "\r\n" +
		"Message-ID: " + messageID + "\r\n" +
		"\r\n" +
		"hello\r\n")
}

func TestRuleActiveSameDayRange(t *testing.T) {
	start := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 13, 23, 59, 59, 999999999, time.UTC)
	rule := &db.AutoReplyRule{StartAt: &start, EndAt: &end}

	if !ruleActive(rule, time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("rule should be active at the start of the same-day range")
	}
	if !ruleActive(rule, time.Date(2026, 12, 13, 1, 23, 0, 0, time.UTC)) {
		t.Fatal("rule should be active during the same-day range")
	}
	if !ruleActive(rule, time.Date(2026, 12, 13, 23, 59, 59, 0, time.UTC)) {
		t.Fatal("rule should be active at the end of the same-day range")
	}
	if ruleActive(rule, time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("rule should be inactive after the range")
	}
}

func TestSelectActiveRulePriority(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	past := now.Add(-24 * time.Hour)
	future := now.Add(24 * time.Hour)

	rules := []db.AutoReplyRule{
		{ID: 1, MatchSubject: "", TextContent: "catch-all"},
		{ID: 2, MatchSubject: "invoice", TextContent: "specific"},
	}
	got := selectActiveRule(rules, "Monthly Invoice", now)
	if got == nil || got.ID != 2 {
		t.Fatalf("expected specific rule 2, got %+v", got)
	}

	// 非空规则过期后回退到全匹配规则。
	rules = []db.AutoReplyRule{
		{ID: 1, MatchSubject: "", TextContent: "catch-all"},
		{ID: 2, MatchSubject: "invoice", TextContent: "expired", EndAt: &past},
	}
	got = selectActiveRule(rules, "Monthly Invoice", now)
	if got == nil || got.ID != 1 {
		t.Fatalf("expected catch-all rule 1 after expiration, got %+v", got)
	}

	// 未开始的规则不参与匹配。
	rules = []db.AutoReplyRule{
		{ID: 1, MatchSubject: "invoice", TextContent: "not started", StartAt: &future},
	}
	if got := selectActiveRule(rules, "Monthly Invoice", now); got != nil {
		t.Fatalf("expected nil for not-started rule, got %+v", got)
	}

	// 没有命中时使用全匹配规则。
	rules = []db.AutoReplyRule{{ID: 1, MatchSubject: "", TextContent: "catch-all"}}
	if got := selectActiveRule(rules, "anything", now); got == nil || got.ID != 1 {
		t.Fatalf("expected catch-all rule, got %+v", got)
	}
}

func TestDispatchExternalReply(t *testing.T) {
	stores, domain := newAutoReplyTest(t)
	user := createAutoReplyUser(t, stores, domain.ID, "alice")
	if _, err := stores.AutoReplies.ReplaceForUser(user.ID, []db.AutoReplyRule{{
		MatchSubject: "hello",
		TextContent:  "I am away.",
		HtmlContent:  "<p>I am <strong>away</strong>.</p>",
	}}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fake := &fakeEnqueuer{enabled: true}
	d := NewDispatcher(stores, fake, nil)

	n := d.Dispatch(user, Message{
		EnvelopeFrom: "sender@remote.test",
		Subject:      "Hello there",
		MessageID:    "<orig@remote.test>",
		RawData:      incomingRaw("sender@remote.test", "alice@local.test", "Hello there", "<orig@remote.test>"),
	})
	if n != 1 {
		t.Fatalf("replies = %d, want 1", n)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("enqueue calls = %d, want 1", len(fake.calls))
	}
	call := fake.calls[0]
	if call.from != "alice@local.test" || call.to != "sender@remote.test" {
		t.Fatalf("envelope = %s -> %s", call.from, call.to)
	}
	text := string(call.raw)
	for _, want := range []string{
		"Auto-Submitted: auto-replied",
		"X-MailGo-Auto-Reply: 1",
		"In-Reply-To: <orig@remote.test>",
		"References: <orig@remote.test>",
		"multipart/alternative",
		"I am away.",
		"I am <strong>away</strong>.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("reply missing %q:\n%s", want, text)
		}
	}
	if !strings.Contains(text, "Subject: ") || !strings.Contains(text, "Auto-Reply") {
		t.Fatalf("reply subject missing localized prefix:\n%s", text)
	}
}

func TestDispatchSkipsAutomaticAndEmptyEnvelope(t *testing.T) {
	stores, domain := newAutoReplyTest(t)
	user := createAutoReplyUser(t, stores, domain.ID, "alice")
	if _, err := stores.AutoReplies.ReplaceForUser(user.ID, []db.AutoReplyRule{
		{MatchSubject: "", TextContent: "away"},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fake := &fakeEnqueuer{enabled: true}
	d := NewDispatcher(stores, fake, nil)

	autoRaw := append([]byte("Auto-Submitted: auto-replied\r\n"),
		incomingRaw("sender@remote.test", "alice@local.test", "hello", "<auto@remote.test>")...)
	if n := d.Dispatch(user, Message{
		EnvelopeFrom: "sender@remote.test",
		Subject:      "hello",
		RawData:      autoRaw,
	}); n != 0 {
		t.Fatalf("automatic mail should not be replied to, got %d", n)
	}

	markerRaw := append([]byte("X-MailGo-Auto-Reply: 1\r\n"),
		incomingRaw("sender@remote.test", "alice@local.test", "hello", "<reply@remote.test>")...)
	if n := d.Dispatch(user, Message{
		EnvelopeFrom: "sender@remote.test",
		Subject:      "hello",
		RawData:      markerRaw,
	}); n != 0 {
		t.Fatalf("auto-reply marker should be skipped, got %d", n)
	}

	bulkRaw := append([]byte("Precedence: bulk\r\n"),
		incomingRaw("sender@remote.test", "alice@local.test", "hello", "<bulk@remote.test>")...)
	if n := d.Dispatch(user, Message{
		EnvelopeFrom: "sender@remote.test",
		Subject:      "hello",
		RawData:      bulkRaw,
	}); n != 0 {
		t.Fatalf("bulk mail should be skipped, got %d", n)
	}

	listRaw := append([]byte("List-Id: <list.example.com>\r\n"),
		incomingRaw("sender@remote.test", "alice@local.test", "hello", "<list@remote.test>")...)
	if n := d.Dispatch(user, Message{
		EnvelopeFrom: "sender@remote.test",
		Subject:      "hello",
		RawData:      listRaw,
	}); n != 0 {
		t.Fatalf("mailing list mail should be skipped, got %d", n)
	}

	if n := d.Dispatch(user, Message{
		EnvelopeFrom: "",
		Subject:      "hello",
		RawData:      incomingRaw("sender@remote.test", "alice@local.test", "hello", "<no-envelope@remote.test>"),
	}); n != 0 {
		t.Fatalf("empty envelope sender should be skipped, got %d", n)
	}
	if n := d.Dispatch(user, Message{
		EnvelopeFrom: "alice@local.test",
		Subject:      "hello",
		RawData:      incomingRaw("alice@local.test", "alice@local.test", "hello", "<self@local.test>"),
	}); n != 0 {
		t.Fatalf("self mail should be skipped, got %d", n)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("enqueue calls = %d, want 0", len(fake.calls))
	}
}

func TestDispatchSkipsExpiredRule(t *testing.T) {
	stores, domain := newAutoReplyTest(t)
	user := createAutoReplyUser(t, stores, domain.ID, "alice")
	past := time.Now().Add(-time.Hour)
	if _, err := stores.AutoReplies.ReplaceForUser(user.ID, []db.AutoReplyRule{
		{MatchSubject: "", TextContent: "expired", EndAt: &past},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fake := &fakeEnqueuer{enabled: true}
	d := NewDispatcher(stores, fake, nil)
	if n := d.Dispatch(user, Message{
		EnvelopeFrom: "sender@remote.test",
		Subject:      "hello",
		RawData:      incomingRaw("sender@remote.test", "alice@local.test", "hello", "<expired@remote.test>"),
	}); n != 0 {
		t.Fatalf("expired rule should not reply, got %d", n)
	}
}

func TestDispatchLocalReply(t *testing.T) {
	stores, domain := newAutoReplyTest(t)
	alice := createAutoReplyUser(t, stores, domain.ID, "alice")
	bob := createAutoReplyUser(t, stores, domain.ID, "bob")
	if _, err := stores.AutoReplies.ReplaceForUser(alice.ID, []db.AutoReplyRule{
		{MatchSubject: "", TextContent: "I am away."},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fake := &fakeEnqueuer{enabled: true}
	d := NewDispatcher(stores, fake, nil)
	if n := d.Dispatch(alice, Message{
		EnvelopeFrom: "bob@local.test",
		Subject:      "hello",
		MessageID:    "<local-orig@local.test>",
		RawData:      incomingRaw("bob@local.test", "alice@local.test", "hello", "<local-orig@local.test>"),
	}); n != 1 {
		t.Fatalf("replies = %d, want 1", n)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("local recipient must not be enqueued externally, calls = %d", len(fake.calls))
	}
	msgs, total, err := stores.Mails.ListByUserAndFolder(bob.ID, "INBOX", 1, 10)
	if err != nil || total != 1 || len(msgs) != 1 {
		t.Fatalf("bob inbox = %d (err=%v), want 1", total, err)
	}
	if msgs[0].FromAddr != "alice@local.test" || msgs[0].Subject != "Auto-Reply: hello" {
		t.Fatalf("unexpected local reply: %+v", msgs[0])
	}
	if !bytes.Contains([]byte(msgs[0].RawData), []byte("X-MailGo-Auto-Reply: 1")) {
		t.Fatalf("local reply missing auto-reply marker:\n%s", msgs[0].RawData)
	}
}

func TestDispatchHtmlOnlyReply(t *testing.T) {
	stores, domain := newAutoReplyTest(t)
	user := createAutoReplyUser(t, stores, domain.ID, "alice")
	if _, err := stores.AutoReplies.ReplaceForUser(user.ID, []db.AutoReplyRule{{
		MatchSubject: "",
		HtmlContent:  "<p>HTML only content</p>",
	}}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	fake := &fakeEnqueuer{enabled: true}
	d := NewDispatcher(stores, fake, nil)
	if n := d.Dispatch(user, Message{
		EnvelopeFrom: "sender@remote.test",
		Subject:      "hello",
		RawData:      incomingRaw("sender@remote.test", "alice@local.test", "hello", "<html-only@remote.test>"),
	}); n != 1 {
		t.Fatalf("replies = %d, want 1", n)
	}
	if len(fake.calls) != 1 || !bytes.Contains(fake.calls[0].raw, []byte("HTML only content")) ||
		!bytes.Contains(fake.calls[0].raw, []byte("multipart/alternative")) {
		t.Fatalf("HTML-only reply not built correctly: %s", fake.calls)
	}
}

func TestDispatchUsesFirstMatchingRuleContent(t *testing.T) {
	stores, domain := newAutoReplyTest(t)
	user := createAutoReplyUser(t, stores, domain.ID, "alice")
	if _, err := stores.AutoReplies.ReplaceForUser(user.ID, []db.AutoReplyRule{
		{MatchSubject: "hello", TextContent: "first"},
		{MatchSubject: "hello", TextContent: "second"},
	}); err != nil {
		t.Fatalf("create rules: %v", err)
	}
	fake := &fakeEnqueuer{enabled: true}
	d := NewDispatcher(stores, fake, nil)
	d.Dispatch(user, Message{
		EnvelopeFrom: "sender@remote.test",
		Subject:      "hello",
		RawData:      incomingRaw("sender@remote.test", "alice@local.test", "hello", "<first@remote.test>"),
	})
	if len(fake.calls) != 1 || !bytes.Contains(fake.calls[0].raw, []byte("first")) ||
		bytes.Contains(fake.calls[0].raw, []byte("second")) {
		t.Fatalf("expected only the first matching rule content, calls=%d raw=%s", len(fake.calls), fake.calls)
	}
}
