package store

import (
	"path/filepath"
	"testing"
	"time"

	"mail_go/internal/db"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newMailSearchTestStore(t *testing.T) *mailStoreGorm {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "search.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.AutoMigrate(&db.Message{}, &db.Attachment{}); err != nil {
		t.Fatal(err)
	}
	return &mailStoreGorm{db: gdb}
}

func TestListSearchCandidatesScopeOrderAndProjection(t *testing.T) {
	s := newMailSearchTestStore(t)
	now := time.Now().UTC()
	seed := func(userID uint, folder, subject string, offset time.Duration) *db.Message {
		t.Helper()
		msg := &db.Message{
			UserID:  userID,
			Folder:  folder,
			Subject: subject, TextBody: subject + " body",
			RawData: "From: a@b\r\n\r\n" + subject,
			Date:    now.Add(-offset),
		}
		if err := s.Create(msg); err != nil {
			t.Fatal(err)
		}
		return msg
	}
	inbox := seed(1, "INBOX", "inbox older", 2*time.Hour)
	sent := seed(1, "Sent", "sent newer", time.Hour)
	trash := seed(1, "Trash", "trash", 3*time.Hour)
	junk := seed(1, "Junk", "junk", 4*time.Hour)
	other := seed(2, "INBOX", "other user", 0)

	subjects := func(msgs []db.Message) []string {
		out := make([]string, 0, len(msgs))
		for i := range msgs {
			out = append(out, msgs[i].Subject)
		}
		return out
	}

	// 默认跨文件夹：只含当前用户非 Trash/Junk 邮件，按日期倒序，不加载 RawData
	msgs, err := s.ListSearchCandidates(1, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := subjects(msgs), []string{sent.Subject, inbox.Subject}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("default candidates = %v, want %v", got, want)
	}
	for i := range msgs {
		if msgs[i].RawData != "" {
			t.Fatalf("candidate %d loaded raw_data", msgs[i].ID)
		}
		if msgs[i].TextBody == "" {
			t.Fatalf("candidate %d missing text_body", msgs[i].ID)
		}
	}

	// includeTrashJunk：包含 Trash/Junk，仍排除其他用户
	msgs, err = s.ListSearchCandidates(1, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := subjects(msgs), []string{sent.Subject, inbox.Subject, trash.Subject, junk.Subject}; len(got) != len(want) {
		t.Fatalf("include candidates = %v, want %v", got, want)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("include candidates = %v, want %v", got, want)
			}
		}
	}

	// 指定文件夹（含 Trash）只返回该文件夹
	msgs, err = s.ListSearchCandidates(1, "Trash", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].ID != trash.ID {
		t.Fatalf("folder Trash candidates = %v, want only %d", subjects(msgs), trash.ID)
	}

	// 其他用户看不到 user 1 的邮件
	msgs, err = s.ListSearchCandidates(2, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].ID != other.ID {
		t.Fatalf("user 2 candidates = %v, want only %d", subjects(msgs), other.ID)
	}
}
