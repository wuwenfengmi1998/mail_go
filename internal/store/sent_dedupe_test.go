package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"mail_go/internal/db"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newSentDedupeTestStores(t *testing.T) (*Stores, *db.User) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := NewStores(gdb)
	user := &db.User{Username: "alice", PasswordHash: "x", IsActive: true, QuotaBytes: 1 << 20}
	if err := stores.Users.Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return stores, user
}

func sentCandidate(userID uint, messageID, to, raw string) *db.Message {
	return &db.Message{
		UserID:    userID,
		MessageID: messageID,
		Folder:    "Sent",
		FromAddr:  `"Alice" <alice@example.com>`,
		ToAddr:    to,
		Subject:   "subject",
		TextBody:  "body",
		RawData:   raw,
		Date:      time.Now().UTC(),
	}
}

func TestSentDedupePreventsDuplicatesAndChargesOnce(t *testing.T) {
	stores, user := newSentDedupeTestStores(t)

	first := sentCandidate(user.ID, "<dup@example.com>", "Bob <bob@example.com>", "raw-1")
	saved1, created, err := stores.Mails.CreateSentWithQuotaIfAbsent(first)
	if err != nil || !created {
		t.Fatalf("first create: created=%v err=%v", created, err)
	}
	if saved1.SentDedupeKey == nil || *saved1.SentDedupeKey == "" {
		t.Fatal("new Sent copy missing dedupe key")
	}
	u, _ := stores.Users.GetByID(user.ID)
	usedAfterFirst := u.UsedBytes
	if usedAfterFirst != saved1.SizeBytes {
		t.Fatalf("used_bytes = %d, want %d", usedAfterFirst, saved1.SizeBytes)
	}

	// 显示名、大小写、地址顺序不同仍应命中同一副本，且不扣配额。
	second := sentCandidate(user.ID, "<dup@example.com>", "BOB@example.com", "raw-2")
	saved2, created, err := stores.Mails.CreateSentWithQuotaIfAbsent(second)
	if err != nil || created {
		t.Fatalf("duplicate create: created=%v err=%v", created, err)
	}
	if saved2.ID != saved1.ID {
		t.Fatalf("duplicate returned id %d, want %d", saved2.ID, saved1.ID)
	}
	if n, _ := stores.Mails.CountByUserAndFolder(user.ID, "Sent"); n != 1 {
		t.Fatalf("Sent count = %d, want 1", n)
	}
	u, _ = stores.Users.GetByID(user.ID)
	if u.UsedBytes != usedAfterFirst {
		t.Fatalf("duplicate charged quota: used = %d, want %d", u.UsedBytes, usedAfterFirst)
	}

	// 同 Message-ID 不同收件人（Gitea 场景）是两封不同的发送记录。
	other := sentCandidate(user.ID, "<dup@example.com>", "other@example.com", "raw-3")
	if _, created, err := stores.Mails.CreateSentWithQuotaIfAbsent(other); err != nil || !created {
		t.Fatalf("different recipient should create: created=%v err=%v", created, err)
	}
	if n, _ := stores.Mails.CountByUserAndFolder(user.ID, "Sent"); n != 2 {
		t.Fatalf("Sent count after different recipient = %d, want 2", n)
	}

	// 空 Message-ID 不参与去重。
	for i := 0; i < 2; i++ {
		noID := sentCandidate(user.ID, "", "noid@example.com", "raw-noid")
		if _, created, err := stores.Mails.CreateSentWithQuotaIfAbsent(noID); err != nil || !created {
			t.Fatalf("empty message-id create %d: created=%v err=%v", i, created, err)
		}
	}
	if n, _ := stores.Mails.CountByUserAndFolder(user.ID, "Sent"); n != 4 {
		t.Fatalf("Sent count with empty message-id = %d, want 4", n)
	}

	dup, err := stores.Mails.FindSentDuplicate(user.ID, "dup@example.com", "alice@example.com", "bob@example.com", "")
	if err != nil || dup.ID != saved1.ID {
		t.Fatalf("FindSentDuplicate = %+v err=%v, want id %d", dup, err, saved1.ID)
	}
	if _, err := stores.Mails.FindSentDuplicate(user.ID, "<dup@example.com>", "alice@example.com", "missing@example.com", ""); !errors.Is(err, ErrRecordNotFound) {
		t.Fatalf("different recipient lookup err = %v, want ErrRecordNotFound", err)
	}
}

func TestSentDedupeMatchesLegacyCopiesWithoutModifyingThem(t *testing.T) {
	stores, user := newSentDedupeTestStores(t)

	legacy1 := sentCandidate(user.ID, "<legacy@example.com>", "Bob <bob@example.com>", "legacy-raw-1")
	legacy2 := sentCandidate(user.ID, "<legacy@example.com>", "bob@example.com", "legacy-raw-2")
	if err := stores.Mails.Create(legacy1); err != nil {
		t.Fatal(err)
	}
	if err := stores.Mails.Create(legacy2); err != nil {
		t.Fatal(err)
	}

	dup, err := stores.Mails.FindSentDuplicate(user.ID, "legacy@example.com", "alice@example.com", "BOB@example.com", "")
	if err != nil || dup.ID != legacy1.ID {
		t.Fatalf("legacy lookup = %+v err=%v, want earliest id %d", dup, err, legacy1.ID)
	}

	candidate := sentCandidate(user.ID, "legacy@example.com", "bob@example.com", "candidate-raw")
	saved, created, err := stores.Mails.CreateSentWithQuotaIfAbsent(candidate)
	if err != nil || created {
		t.Fatalf("legacy duplicate create: created=%v err=%v", created, err)
	}
	if saved.ID != legacy1.ID {
		t.Fatalf("saved id = %d, want legacy id %d", saved.ID, legacy1.ID)
	}
	if n, _ := stores.Mails.CountByUserAndFolder(user.ID, "Sent"); n != 2 {
		t.Fatalf("legacy Sent count = %d, want 2 (unchanged)", n)
	}
	for _, id := range []uint{legacy1.ID, legacy2.ID} {
		got, err := stores.Mails.GetByID(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.SentDedupeKey != nil {
			t.Fatalf("legacy message %d key was backfilled: %q", id, *got.SentDedupeKey)
		}
	}
	u, _ := stores.Users.GetByID(user.ID)
	if u.UsedBytes != 0 {
		t.Fatalf("deduplicated append charged quota: used = %d", u.UsedBytes)
	}
}

func TestSentDedupeKeySurvivesOnlyInSentAndContentCanBeReplaced(t *testing.T) {
	stores, user := newSentDedupeTestStores(t)

	msg := sentCandidate(user.ID, "<move@example.com>", "bob@example.com", "client-raw")
	msg.IsFlagged = true
	saved, created, err := stores.Mails.CreateSentWithQuotaIfAbsent(msg)
	if err != nil || !created {
		t.Fatalf("create: created=%v err=%v", created, err)
	}
	originalKey := *saved.SentDedupeKey

	updated := sentCandidate(user.ID, "<move@example.com>", "bob@example.com", "server-signed-raw")
	updated.TextBody = "new body"
	updated.AuthDKIM = "pass"
	updated.IsRead = true
	if err := stores.Mails.ReplaceSentCopyContent(saved.ID, updated); err != nil {
		t.Fatalf("ReplaceSentCopyContent: %v", err)
	}
	got, err := stores.Mails.GetByID(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RawData != "server-signed-raw" || got.TextBody != "new body" || got.AuthDKIM != "pass" || !got.IsRead {
		t.Fatalf("content not replaced: %+v", got)
	}
	if !got.IsFlagged {
		t.Fatal("client flag was lost during replacement")
	}
	if got.SentDedupeKey == nil || *got.SentDedupeKey != originalKey {
		t.Fatalf("dedupe key changed: %v -> %v", originalKey, got.SentDedupeKey)
	}

	// 移出 Sent 清空去重键，之后相同 Message-ID 可再次作为 Sent 副本写入。
	if err := stores.Mails.MoveToFolder(saved.ID, "Trash"); err != nil {
		t.Fatal(err)
	}
	got, _ = stores.Mails.GetByID(saved.ID)
	if got.SentDedupeKey != nil {
		t.Fatalf("dedupe key not cleared after moving to Trash: %q", *got.SentDedupeKey)
	}
	again := sentCandidate(user.ID, "<move@example.com>", "bob@example.com", "resent-raw")
	if _, created, err := stores.Mails.CreateSentWithQuotaIfAbsent(again); err != nil || !created {
		t.Fatalf("re-create after move: created=%v err=%v", created, err)
	}
}

func TestSentDedupeCreateIfAbsentWithExternalReservation(t *testing.T) {
	stores, user := newSentDedupeTestStores(t)

	first := sentCandidate(user.ID, "<smtp@example.com>", "bob@example.com", "raw-a")
	first.SizeBytes = db.MessageContentBytes(first.RawData, first.TextBody, first.HtmlBody)
	if ok, err := stores.Users.TryReserveQuota(user.ID, first.SizeBytes); err != nil || !ok {
		t.Fatalf("reserve quota: ok=%v err=%v", ok, err)
	}
	saved, created, err := stores.Mails.CreateSentIfAbsent(first)
	if err != nil || !created {
		t.Fatalf("first CreateSentIfAbsent: created=%v err=%v", created, err)
	}
	if saved.SentDedupeKey == nil {
		t.Fatal("CreateSentIfAbsent did not set dedupe key")
	}

	second := sentCandidate(user.ID, "smtp@example.com", "BOB@example.com", "raw-b")
	dup, created, err := stores.Mails.CreateSentIfAbsent(second)
	if err != nil || created {
		t.Fatalf("duplicate CreateSentIfAbsent: created=%v err=%v", created, err)
	}
	if dup.ID != saved.ID {
		t.Fatalf("duplicate id = %d, want %d", dup.ID, saved.ID)
	}
	if n, _ := stores.Mails.CountByUserAndFolder(user.ID, "Sent"); n != 1 {
		t.Fatalf("Sent count = %d, want 1", n)
	}

	// 唯一索引兜底：绕过查重直接写入同键记录必须被拒绝。
	clash := sentCandidate(user.ID, "smtp@example.com", "BOB@example.com", "raw-c")
	clash.SentDedupeKey = saved.SentDedupeKey
	if err := stores.Mails.Create(clash); err == nil {
		t.Fatal("unique index did not reject duplicate sent_dedupe_key")
	}
}
