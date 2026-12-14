package store

import (
	"path/filepath"
	"testing"
	"time"

	"mail_go/internal/db"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newUnmatchedStoreForTest(t *testing.T) *Stores {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.UnmatchedMessage{}, &db.UnmatchedAttachment{}, &db.UnmatchedMailboxState{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewStores(gdb)
}

func unmatchedBoolPtr(v bool) *bool { return &v }

func TestUnmatchedSettingsDefaultsAndUpdate(t *testing.T) {
	stores := newUnmatchedStoreForTest(t)
	settings, err := stores.Unmatched.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if !settings.Enabled {
		t.Fatal("capture should be enabled by default")
	}
	if settings.QuotaBytes != DefaultUnmatchedQuotaBytes {
		t.Fatalf("quota = %d, want %d", settings.QuotaBytes, DefaultUnmatchedQuotaBytes)
	}
	if settings.UsedBytes != 0 {
		t.Fatalf("used = %d, want 0", settings.UsedBytes)
	}

	if _, err := stores.Unmatched.UpdateSettings(unmatchedBoolPtr(false), nil); err != nil {
		t.Fatalf("disable: %v", err)
	}
	settings, err = stores.Unmatched.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.Enabled {
		t.Fatal("capture should be disabled")
	}

	quota := int64(100)
	settings, err = stores.Unmatched.UpdateSettings(nil, &quota)
	if err != nil {
		t.Fatalf("update quota: %v", err)
	}
	if settings.Enabled || settings.QuotaBytes != 100 {
		t.Fatalf("unexpected settings after update: %+v", settings)
	}
}

func TestUnmatchedQuotaReserveRefund(t *testing.T) {
	stores := newUnmatchedStoreForTest(t)
	quota := int64(100)
	if _, err := stores.Unmatched.UpdateSettings(nil, &quota); err != nil {
		t.Fatal(err)
	}

	ok, err := stores.Unmatched.TryReserveQuota(60)
	if err != nil || !ok {
		t.Fatalf("reserve 60: ok=%v err=%v", ok, err)
	}
	ok, err = stores.Unmatched.TryReserveQuota(50)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("reserve over quota should fail")
	}
	settings, _ := stores.Unmatched.GetSettings()
	if settings.UsedBytes != 60 {
		t.Fatalf("used = %d, want 60", settings.UsedBytes)
	}

	if err := stores.Unmatched.RefundQuota(20); err != nil {
		t.Fatal(err)
	}
	ok, err = stores.Unmatched.TryReserveQuota(60)
	if err != nil || !ok {
		t.Fatalf("reserve after refund: ok=%v err=%v", ok, err)
	}
	settings, _ = stores.Unmatched.GetSettings()
	if settings.UsedBytes != 100 {
		t.Fatalf("used = %d, want 100", settings.UsedBytes)
	}
	if err := stores.Unmatched.RefundQuota(200); err != nil {
		t.Fatal(err)
	}
	settings, _ = stores.Unmatched.GetSettings()
	if settings.UsedBytes != 0 {
		t.Fatalf("refund floor failed, used = %d", settings.UsedBytes)
	}
}

func TestUnmatchedListFilterAndDelete(t *testing.T) {
	stores := newUnmatchedStoreForTest(t)
	now := time.Now()
	seed := []*db.UnmatchedMessage{
		{
			EnvelopeFrom: "a@remote.test",
			EnvelopeTo:   "ghost@example.com",
			Kind:         db.UnmatchedKindUnknownUser,
			Subject:      "Invoice 1",
			MessageID:    "<1@remote.test>",
			SizeBytes:    50,
			DedupeKey:    "key1",
			CreatedAt:    now.Add(-2 * time.Hour),
		},
		{
			EnvelopeFrom: "b@remote.test",
			EnvelopeTo:   "someone@unknown.test",
			Kind:         db.UnmatchedKindUnknownDomain,
			Subject:      "Hello",
			MessageID:    "<2@remote.test>",
			SizeBytes:    70,
			DedupeKey:    "key2",
			CreatedAt:    now.Add(-time.Hour),
		},
	}
	for _, m := range seed {
		if err := stores.Unmatched.CreateMessage(m); err != nil {
			t.Fatalf("create message: %v", err)
		}
	}
	att1 := &db.UnmatchedAttachment{UnmatchedMessageID: seed[0].ID, FileName: "a.txt", FilePath: "path-a", FileSize: 10}
	att2 := &db.UnmatchedAttachment{UnmatchedMessageID: seed[1].ID, FileName: "b.txt", FilePath: "path-b", FileSize: 20}
	if err := stores.Unmatched.AddAttachment(att1); err != nil {
		t.Fatal(err)
	}
	if err := stores.Unmatched.AddAttachment(att2); err != nil {
		t.Fatal(err)
	}

	// 预扣与两条记录计费量一致
	if ok, err := stores.Unmatched.TryReserveQuota(120); err != nil || !ok {
		t.Fatalf("reserve: ok=%v err=%v", ok, err)
	}

	exists, err := stores.Unmatched.ExistsDedupeKey("key1")
	if err != nil || !exists {
		t.Fatalf("exists key1: %v err=%v", exists, err)
	}
	exists, _ = stores.Unmatched.ExistsDedupeKey("missing")
	if exists {
		t.Fatal("unexpected dedupe hit")
	}

	items, total, err := stores.Unmatched.List(1, 10, UnmatchedMessageFilter{})
	if err != nil || total != 2 || len(items) != 2 {
		t.Fatalf("list all: total=%d len=%d err=%v", total, len(items), err)
	}
	if items[0].ID != seed[1].ID {
		t.Fatalf("newest first expected id=%d, got %d", seed[1].ID, items[0].ID)
	}
	items, total, err = stores.Unmatched.List(1, 10, UnmatchedMessageFilter{Kind: db.UnmatchedKindUnknownUser})
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != seed[0].ID {
		t.Fatalf("kind filter failed: total=%d items=%v err=%v", total, items, err)
	}
	items, total, err = stores.Unmatched.List(1, 10, UnmatchedMessageFilter{Query: "unknown.test"})
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != seed[1].ID {
		t.Fatalf("query filter failed: total=%d items=%v err=%v", total, items, err)
	}
	items, total, err = stores.Unmatched.List(1, 10, UnmatchedMessageFilter{From: now.Add(-90 * time.Minute)})
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != seed[1].ID {
		t.Fatalf("from filter failed: total=%d err=%v", total, err)
	}
	items, total, err = stores.Unmatched.List(2, 1, UnmatchedMessageFilter{})
	if err != nil || total != 2 || len(items) != 1 || items[0].ID != seed[0].ID {
		t.Fatalf("pagination failed: total=%d items=%v err=%v", total, items, err)
	}

	// 删除第一条，已用量按剩余记录重算
	result, err := stores.Unmatched.DeleteMessages([]uint{seed[0].ID})
	if err != nil {
		t.Fatalf("DeleteMessages: %v", err)
	}
	if result.DeletedCount != 1 || result.FreedBytes != 50 || len(result.FilePaths) != 1 || result.FilePaths[0] != "path-a" {
		t.Fatalf("unexpected delete result: %+v", result)
	}
	settings, _ := stores.Unmatched.GetSettings()
	if settings.UsedBytes != 70 {
		t.Fatalf("used after delete = %d, want 70", settings.UsedBytes)
	}
	atts, err := stores.Unmatched.ListAttachments(seed[1].ID)
	if err != nil || len(atts) != 1 || atts[0].FilePath != "path-b" {
		t.Fatalf("remaining attachments mismatch: %v err=%v", atts, err)
	}
	if _, err := stores.Unmatched.GetByID(seed[0].ID); err == nil {
		t.Fatal("deleted message should not be found")
	}

	clearResult, err := stores.Unmatched.Clear()
	if err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if clearResult.DeletedCount != 1 || clearResult.FreedBytes != 70 || len(clearResult.FilePaths) != 1 || clearResult.FilePaths[0] != "path-b" {
		t.Fatalf("unexpected clear result: %+v", clearResult)
	}
	settings, _ = stores.Unmatched.GetSettings()
	if settings.UsedBytes != 0 {
		t.Fatalf("used after clear = %d, want 0", settings.UsedBytes)
	}
	_, total, err = stores.Unmatched.List(1, 10, UnmatchedMessageFilter{})
	if err != nil || total != 0 {
		t.Fatalf("expected empty store, total=%d err=%v", total, err)
	}
}
