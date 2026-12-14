package mailthread

import (
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
)

func rawMessage(messageID, references, inReplyTo, subject string) string {
	var sb strings.Builder
	if messageID != "" {
		sb.WriteString("Message-ID: " + messageID + "\r\n")
	}
	if references != "" {
		sb.WriteString("References: " + references + "\r\n")
	}
	if inReplyTo != "" {
		sb.WriteString("In-Reply-To: " + inReplyTo + "\r\n")
	}
	sb.WriteString("Subject: " + subject + "\r\n")
	sb.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\nbody")
	return sb.String()
}

func TestBuildChainsSiblingsAndOrdering(t *testing.T) {
	day := func(d int) time.Time {
		return time.Date(2026, 1, d, 10, 0, 0, 0, time.UTC)
	}
	root := db.Message{
		ID: 1, MessageID: "<root@x>", Subject: "项目报告", Date: day(1), IsRead: true,
		RawData: rawMessage("<root@x>", "", "", "项目报告"),
	}
	reply1 := db.Message{
		ID: 2, MessageID: "<r1@x>", Subject: "Re: 项目报告", Date: day(3),
		RawData: rawMessage("<r1@x>", "<root@x>", "<root@x>", "Re: 项目报告"),
	}
	reply2 := db.Message{
		ID: 3, MessageID: "<r2@x>", Subject: "Re: 项目报告", Date: day(2), IsRead: true,
		RawData: rawMessage("<r2@x>", "<root@x> <r1@x>", "<r1@x>", "Re: 项目报告"),
	}
	sibling := db.Message{
		ID: 4, MessageID: "<s1@x>", Subject: "Re: 项目报告", Date: day(4),
		RawData: rawMessage("<s1@x>", "<root@x>", "<root@x>", "Re: 项目报告"),
	}
	unrelated := db.Message{
		ID: 5, MessageID: "<other@x>", Subject: "其他邮件", Date: day(5), IsRead: true,
		RawData: rawMessage("<other@x>", "", "", "其他邮件"),
	}

	// 乱序输入：线程构建不能依赖到达/输入顺序
	threads := Build([]db.Message{reply2, sibling, root, unrelated, reply1})
	if len(threads) != 2 {
		t.Fatalf("threads = %d, want 2", len(threads))
	}
	if threads[0].Latest.ID != unrelated.ID {
		t.Fatalf("thread order latest = %d, want unrelated %d", threads[0].Latest.ID, unrelated.ID)
	}
	chain := threads[1]
	if len(chain.Messages) != 4 || chain.Latest.ID != sibling.ID {
		t.Fatalf("chain messages = %d latest=%d, want 4/%d", len(chain.Messages), chain.Latest.ID, sibling.ID)
	}
	if got, want := chain.Subject, "项目报告"; got != want {
		t.Fatalf("thread subject = %q, want %q", got, want)
	}
	if chain.UnreadCount != 2 { // reply1 + sibling 未读
		t.Fatalf("unread = %d, want 2", chain.UnreadCount)
	}
	for i := 1; i < len(chain.Messages); i++ {
		if chain.Messages[i-1].Date.Before(chain.Messages[i].Date) {
			t.Fatalf("messages not sorted desc: %d then %d", chain.Messages[i-1].ID, chain.Messages[i].ID)
		}
	}
	if len(chain.ID) != 24 {
		t.Fatalf("thread id = %q, want 24-char hash", chain.ID)
	}
}

func TestBuildOrphanReferencesAndFallbackHeaders(t *testing.T) {
	// 根邮件不在当前文件夹：两个回复共享同一个外部引用链
	a := db.Message{
		ID: 10, Subject: "Re: 外部会话", Date: time.Now(),
		RawData: rawMessage("", "<ext-root@x>", "<ext-root@x>", "Re: 外部会话"),
	}
	b := db.Message{
		ID: 11, Subject: "Re: 外部会话", MessageID: "<b@x>", Date: time.Now().Add(time.Hour),
		RawData: rawMessage("<b@x>", "<ext-root@x>", "<ext-root@x>", "Re: 外部会话"),
	}
	// 无任何 Message-ID 关联的邮件保持独立
	c := db.Message{ID: 12, Subject: "Separate", Date: time.Now().Add(2 * time.Hour)}
	d := db.Message{ID: 13, Subject: "Separate", Date: time.Now().Add(3 * time.Hour)}

	threads := Build([]db.Message{a, b, c, d})
	if len(threads) != 3 {
		t.Fatalf("threads = %d, want 3", len(threads))
	}
	var orphan *Thread
	singles := 0
	for i := range threads {
		switch len(threads[i].Messages) {
		case 1:
			singles++
		case 2:
			orphan = &threads[i]
		}
	}
	if singles != 2 || orphan == nil {
		t.Fatalf("grouping = singles:%d orphan:%v", singles, orphan)
	}
	if orphan.Subject != "外部会话" {
		t.Fatalf("orphan subject = %q", orphan.Subject)
	}
	if orphan.Latest.ID != b.ID {
		t.Fatalf("orphan latest = %d, want %d", orphan.Latest.ID, b.ID)
	}
}

func TestBuildDeduplicatesReferences(t *testing.T) {
	root := db.Message{
		ID: 20, MessageID: "<root@x>", Date: time.Now().Add(-time.Hour),
		RawData: rawMessage("<root@x>", "", "", "root"),
	}
	reply := db.Message{
		ID: 21, MessageID: "<reply@x>", Date: time.Now(),
		RawData: rawMessage("<reply@x>", "<root@x> <root@x> <root@x>", "<root@x>", "Re: root"),
	}
	threads := Build([]db.Message{root, reply})
	if len(threads) != 1 || len(threads[0].Messages) != 2 {
		t.Fatalf("dedupe grouping = %d threads, want 1 thread with 2 messages", len(threads))
	}
}

func TestThreadIDStableAcrossInsertionOrder(t *testing.T) {
	root := db.Message{
		ID: 30, MessageID: "<stable-root@x>", Date: time.Now().Add(-2 * time.Hour),
		RawData: rawMessage("<stable-root@x>", "", "", "stable"),
	}
	reply := db.Message{
		ID: 31, MessageID: "<stable-r1@x>", Date: time.Now().Add(-time.Hour),
		RawData: rawMessage("<stable-r1@x>", "<stable-root@x>", "<stable-root@x>", "Re: stable"),
	}
	t1 := Build([]db.Message{root, reply})
	t2 := Build([]db.Message{reply, root})
	if len(t1) != 1 || len(t2) != 1 || t1[0].ID != t2[0].ID {
		t.Fatalf("thread id unstable: %q vs %q", t1[0].ID, t2[0].ID)
	}
}

func TestThreadMessagesKeepFullMetadata(t *testing.T) {
	msg := db.Message{
		ID: 40, UserID: 7, Folder: "INBOX", MessageID: "<meta@x>",
		FromAddr: "Alice <alice@example.com>", ToAddr: "bob@example.com",
		Subject: "meta", TextBody: "snippet", Date: time.Now(),
	}
	threads := Build([]db.Message{msg})
	if len(threads) != 1 {
		t.Fatalf("threads = %d", len(threads))
	}
	got := threads[0].Latest
	if got.FromAddr != msg.FromAddr || got.ToAddr != msg.ToAddr || got.Folder != "INBOX" {
		t.Fatalf("latest metadata lost: %+v", got)
	}
}
