package autoclassify

import (
	"path/filepath"
	"testing"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newClassifierTest(t *testing.T) (*Classifier, *store.Stores) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.Mailbox{}, &db.AutoClassifyRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)
	return NewClassifier(stores), stores
}

func addMailbox(t *testing.T, stores *store.Stores, userID uint, name, specialUse string) {
	t.Helper()
	if err := stores.Mailboxes.Create(&db.Mailbox{
		UserID:       userID,
		Name:         name,
		SpecialUse:   specialUse,
		IsSubscribed: true,
	}); err != nil {
		t.Fatalf("create mailbox %s: %v", name, err)
	}
}

func TestTargetFolderMatchesAndPreservesOrder(t *testing.T) {
	c, stores := newClassifierTest(t)
	const userID = 1
	addMailbox(t, stores, userID, "账单", "")
	addMailbox(t, stores, userID, "工作", "")
	if _, err := stores.AutoClassify.ReplaceForUser(userID, []db.AutoClassifyRule{
		{MatchType: MatchTypeSubject, MatchSubject: "账单", TargetFolder: "账单"},
		{MatchType: MatchTypeSubject, MatchSubject: "invoice", TargetFolder: "工作"},
	}); err != nil {
		t.Fatalf("replace: %v", err)
	}

	if got := c.TargetFolder(userID, "", "本月账单提醒"); got != "账单" {
		t.Fatalf("target = %q, want 账单", got)
	}
	if got := c.TargetFolder(userID, "", "Monthly INVOICE"); got != "工作" {
		t.Fatalf("target = %q, want 工作", got)
	}
	if got := c.TargetFolder(userID, "", "普通邮件"); got != InboxFolder {
		t.Fatalf("target = %q, want INBOX", got)
	}
}

func TestTargetFolderMatchesSenderAddresses(t *testing.T) {
	c, stores := newClassifierTest(t)
	const userID = 1
	addMailbox(t, stores, userID, "工作", "")
	if _, err := stores.AutoClassify.ReplaceForUser(userID, []db.AutoClassifyRule{
		{
			MatchType:    MatchTypeSender,
			MatchSenders: []string{"a@example.com", "b@example.com"},
			TargetFolder: "工作",
		},
	}); err != nil {
		t.Fatalf("replace: %v", err)
	}

	if got := c.TargetFolder(userID, "Alice <A@Example.com>", "anything"); got != "工作" {
		t.Fatalf("target = %q, want 工作 (case-insensitive From header)", got)
	}
	if got := c.TargetFolder(userID, "b@example.com", "anything"); got != "工作" {
		t.Fatalf("target = %q, want 工作 (second sender)", got)
	}
	if got := c.TargetFolder(userID, "c@example.com", "anything"); got != InboxFolder {
		t.Fatalf("target = %q, want INBOX", got)
	}
	if got := c.TargetFolder(userID, "x@other.test, B@example.com", "anything"); got != "工作" {
		t.Fatalf("target = %q, want 工作 (any From address)", got)
	}
}

func TestTargetFolderMixedRulesInOrder(t *testing.T) {
	c, stores := newClassifierTest(t)
	const userID = 1
	addMailbox(t, stores, userID, "A", "")
	addMailbox(t, stores, userID, "B", "")
	if _, err := stores.AutoClassify.ReplaceForUser(userID, []db.AutoClassifyRule{
		{MatchType: MatchTypeSender, MatchSenders: []string{"nobody@example.com"}, TargetFolder: "A"},
		{MatchType: MatchTypeSubject, MatchSubject: "账单", TargetFolder: "B"},
	}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got := c.TargetFolder(userID, "sender@example.com", "本月账单"); got != "B" {
		t.Fatalf("target = %q, want B", got)
	}
}

func TestNormalizeMatchType(t *testing.T) {
	if got := NormalizeMatchType(""); got != MatchTypeSubject {
		t.Fatalf("empty match type = %q, want subject", got)
	}
	if got := NormalizeMatchType("unknown"); got != MatchTypeSubject {
		t.Fatalf("unknown match type = %q, want subject", got)
	}
	if got := NormalizeMatchType("sender"); got != MatchTypeSender {
		t.Fatalf("sender match type = %q", got)
	}
}

func TestTargetFolderSkipsInvalidTargets(t *testing.T) {
	c, stores := newClassifierTest(t)
	const userID = 1
	addMailbox(t, stores, userID, "账单", "")
	addMailbox(t, stores, userID, "垃圾", "Junk")
	addMailbox(t, stores, userID, "Junk", "")
	if _, err := stores.AutoClassify.ReplaceForUser(userID, []db.AutoClassifyRule{
		{MatchType: MatchTypeSubject, MatchSubject: "账单", TargetFolder: "INBOX"},
		{MatchType: MatchTypeSubject, MatchSubject: "账单", TargetFolder: "垃圾"},
		{MatchType: MatchTypeSubject, MatchSubject: "账单", TargetFolder: "Junk"},
		{MatchType: MatchTypeSubject, MatchSubject: "账单", TargetFolder: "不存在"},
		{MatchType: MatchTypeSubject, MatchSubject: "账单", TargetFolder: "账单"},
	}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got := c.TargetFolder(userID, "", "账单通知"); got != "账单" {
		t.Fatalf("target = %q, want 账单 (invalid targets should be skipped)", got)
	}
}

func TestTargetFolderFallsBackWhenNoRules(t *testing.T) {
	c, _ := newClassifierTest(t)
	if got := c.TargetFolder(99, "sender@example.com", "anything"); got != InboxFolder {
		t.Fatalf("target = %q, want INBOX", got)
	}
}

func TestIsSystemMailboxName(t *testing.T) {
	for _, name := range []string{"INBOX", "inbox", "Sent", "Drafts", "Junk", "Trash"} {
		if !IsSystemMailboxName(name) {
			t.Fatalf("%q should be a system mailbox name", name)
		}
	}
	if IsSystemMailboxName("Custom") {
		t.Fatal("Custom should not be a system mailbox name")
	}
}
