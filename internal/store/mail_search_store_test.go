package store

import (
	"path/filepath"
	"slices"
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

func TestParseSearchQuery(t *testing.T) {
	got := ParseSearchQuery(`  foo "bar baz" FOO 合同  `)
	want := []string{"foo", "bar baz", "合同"}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseSearchQuery = %v, want %v", got, want)
	}
	// 引号未闭合也保留为一个短语，空引号被忽略
	if got := ParseSearchQuery(`"open phrase`); !slices.Equal(got, []string{"open phrase"}) {
		t.Fatalf("unclosed quote = %v", got)
	}
	if got := ParseSearchQuery(`""`); len(got) != 0 {
		t.Fatalf("empty quotes = %v, want empty", got)
	}
}

func TestSearchMessagesFieldsScopeAndUserIsolation(t *testing.T) {
	s := newMailSearchTestStore(t)
	now := time.Now().UTC()
	seed := func(msg *db.Message) *db.Message {
		t.Helper()
		if msg.Date.IsZero() {
			msg.Date = now
		}
		if err := s.Create(msg); err != nil {
			t.Fatal(err)
		}
		return msg
	}

	base := seed(&db.Message{
		UserID: 1, Folder: "INBOX",
		FromAddr: "Alice <alice@example.com>",
		ToAddr:   "bob@example.com",
		CcAddr:   "carol@example.com",
		Subject:  "Quarterly Report",
		TextBody: "plain needle content",
		Date:     now.Add(-1 * time.Hour),
	})
	chinese := seed(&db.Message{
		UserID: 1, Folder: "Sent",
		FromAddr: "me@example.com",
		ToAddr:   "客户 <client@partner.com>",
		Subject:  "合同审批",
		TextBody: "请查收附件发票",
		Date:     now.Add(-2 * time.Hour),
	})
	htmlOnly := seed(&db.Message{
		UserID: 1, Folder: "工作",
		FromAddr: "noreply@service.test",
		Subject:  "HTML only",
		HtmlBody: `<html><body><p>Hello <b>HiddenKeyword</b></p><script>menuNoise</script></body></html>`,
		Date:     now.Add(-3 * time.Hour),
	})
	trash := seed(&db.Message{
		UserID: 1, Folder: "Trash",
		FromAddr: "x@example.com",
		Subject:  "needle in trash",
		Date:     now.Add(-4 * time.Hour),
	})
	junk := seed(&db.Message{
		UserID: 1, Folder: "Junk",
		FromAddr: "x@example.com",
		Subject:  "needle in junk",
		Date:     now.Add(-5 * time.Hour),
	})
	otherUser := seed(&db.Message{
		UserID: 2, Folder: "INBOX",
		FromAddr: "x@example.com",
		Subject:  "needle other user",
		Date:     now.Add(-6 * time.Hour),
	})
	withAttachment := seed(&db.Message{
		UserID: 1, Folder: "INBOX",
		FromAddr: "docs@example.com",
		Subject:  "monthly files",
		Date:     now.Add(-7 * time.Hour),
	})
	if err := s.db.Create(&db.Attachment{
		MessageID: withAttachment.ID,
		FileName:  "needle-report.pdf",
		FilePath:  "a/b.pdf",
	}).Error; err != nil {
		t.Fatal(err)
	}

	idsOf := func(msgs ...*db.Message) []uint {
		ids := make([]uint, 0, len(msgs))
		for _, msg := range msgs {
			ids = append(ids, msg.ID)
		}
		slices.Sort(ids)
		return ids
	}
	search := func(opts MessageSearchOptions) []uint {
		t.Helper()
		msgs, _, err := s.SearchMessages(1, opts)
		if err != nil {
			t.Fatalf("SearchMessages(%+v): %v", opts, err)
		}
		ids := make([]uint, 0, len(msgs))
		for i := range msgs {
			ids = append(ids, msgs[i].ID)
		}
		slices.Sort(ids)
		return ids
	}

	// 默认跨文件夹搜索排除 Trash/Junk，并且不返回其他用户的邮件
	got := search(MessageSearchOptions{Query: "needle"})
	want := idsOf(base, withAttachment)
	if !slices.Equal(got, want) {
		t.Fatalf("default needle = %v, want %v (trash=%d junk=%d other=%d)", got, want, trash.ID, junk.ID, otherUser.ID)
	}

	// include_trash_junk 包含垃圾箱与已删除
	got = search(MessageSearchOptions{Query: "needle", IncludeTrashJunk: true})
	want = idsOf(base, withAttachment, trash, junk)
	if !slices.Equal(got, want) {
		t.Fatalf("include trash/junk = %v, want %v", got, want)
	}

	// 指定文件夹搜索（包括 Trash 本身）
	if got := search(MessageSearchOptions{Query: "needle", Folder: "Trash"}); !slices.Equal(got, []uint{trash.ID}) {
		t.Fatalf("folder Trash = %v, want [%d]", got, trash.ID)
	}
	if got := search(MessageSearchOptions{Query: "needle", Folder: "Junk"}); !slices.Equal(got, []uint{junk.ID}) {
		t.Fatalf("folder Junk = %v, want [%d]", got, junk.ID)
	}

	// 检索各字段：from / to / cc / 中文正文 / HTML 正文 / 附件名
	if got := search(MessageSearchOptions{Query: "alice@example.com"}); !slices.Equal(got, []uint{base.ID}) {
		t.Fatalf("from match = %v", got)
	}
	if got := search(MessageSearchOptions{Query: "carol@example.com"}); !slices.Equal(got, []uint{base.ID}) {
		t.Fatalf("cc match = %v", got)
	}
	if got := search(MessageSearchOptions{Query: "client@partner.com"}); !slices.Equal(got, []uint{chinese.ID}) {
		t.Fatalf("to match = %v", got)
	}
	if got := search(MessageSearchOptions{Query: "发票"}); !slices.Equal(got, []uint{chinese.ID}) {
		t.Fatalf("chinese body match = %v", got)
	}
	if got := search(MessageSearchOptions{Query: "hiddenkeyword"}); !slices.Equal(got, []uint{htmlOnly.ID}) {
		t.Fatalf("html body match = %v", got)
	}
	if got := search(MessageSearchOptions{Query: "needle-report"}); !slices.Equal(got, []uint{withAttachment.ID}) {
		t.Fatalf("attachment filename match = %v", got)
	}

	// 多关键词 AND：每个关键词都必须命中（可命中不同字段）
	if got := search(MessageSearchOptions{Query: "quarterly needle"}); !slices.Equal(got, []uint{base.ID}) {
		t.Fatalf("multi-term AND = %v, want base", got)
	}
	if got := search(MessageSearchOptions{Query: "quarterly 发票"}); len(got) != 0 {
		t.Fatalf("multi-term AND should be empty, got %v", got)
	}
	if got := search(MessageSearchOptions{Query: `"plain needle"`}); !slices.Equal(got, []uint{base.ID}) {
		t.Fatalf("quoted phrase = %v, want base", got)
	}
}

func TestSearchMessagesEscapesWildcardsAndPaginates(t *testing.T) {
	s := newMailSearchTestStore(t)
	now := time.Now().UTC()

	add := func(subject string, offset time.Duration) *db.Message {
		t.Helper()
		msg := &db.Message{
			UserID: 1, Folder: "INBOX",
			FromAddr: "a@example.com", ToAddr: "b@example.com",
			Subject: subject, Date: now.Add(-offset),
		}
		if err := s.Create(msg); err != nil {
			t.Fatal(err)
		}
		return msg
	}
	percent := add("100% done", 0)
	underscore := add("file_name", time.Minute)
	add("fileXname", 2*time.Minute)
	m3 := add("match item 3", 3*time.Minute)
	m4 := add("match item 4", 4*time.Minute)
	m5 := add("match item 5", 5*time.Minute)

	// LIKE 通配符按字面匹配
	msgs, total, err := s.SearchMessages(1, MessageSearchOptions{Query: "%"})
	if err != nil || total != 1 || len(msgs) != 1 || msgs[0].ID != percent.ID {
		t.Fatalf("%% search = %v total=%d err=%v, want only %d", msgs, total, err, percent.ID)
	}
	msgs, total, err = s.SearchMessages(1, MessageSearchOptions{Query: "_"})
	if err != nil || total != 1 || len(msgs) != 1 || msgs[0].ID != underscore.ID {
		t.Fatalf("_ search = %v total=%d err=%v, want only %d", msgs, total, err, underscore.ID)
	}

	// 分页与日期倒序
	page1, total, err := s.SearchMessages(1, MessageSearchOptions{Query: "match", Page: 1, Size: 2})
	if err != nil || total != 3 || len(page1) != 2 {
		t.Fatalf("page1 len=%d total=%d err=%v, want 2/3", len(page1), total, err)
	}
	if page1[0].ID != m3.ID || page1[1].ID != m4.ID {
		t.Fatalf("page1 order = [%d %d], want [%d %d]", page1[0].ID, page1[1].ID, m3.ID, m4.ID)
	}
	page2, total, err := s.SearchMessages(1, MessageSearchOptions{Query: "match", Page: 2, Size: 2})
	if err != nil || total != 3 || len(page2) != 1 || page2[0].ID != m5.ID {
		t.Fatalf("page2 = %v total=%d err=%v", page2, total, err)
	}
}
