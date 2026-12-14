package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"mail_go/internal/db"
)

func newThreadsTestRouter(h *MailHandler) http.Handler {
	r := newMailTestRouter(h)
	r.GET("/api/folders/:name/threads", h.Threads)
	return r
}

func rawThreadMessage(messageID, references, inReplyTo, subject string) string {
	raw := "From: sender@example.com\r\nTo: alice@example.com\r\n"
	if messageID != "" {
		raw += "Message-ID: " + messageID + "\r\n"
	}
	if references != "" {
		raw += "References: " + references + "\r\n"
	}
	if inReplyTo != "" {
		raw += "In-Reply-To: " + inReplyTo + "\r\n"
	}
	return raw + "Subject: " + subject + "\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nbody"
}

func TestWebFolderThreadsGroupReplies(t *testing.T) {
	h, stores := newMailTestHandler(t)
	r := newThreadsTestRouter(h)

	base := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	seed := func(msg *db.Message) *db.Message {
		t.Helper()
		if msg.UserID == 0 {
			msg.UserID = 1
		}
		if msg.Folder == "" {
			msg.Folder = "INBOX"
		}
		if err := stores.Mails.Create(msg); err != nil {
			t.Fatal(err)
		}
		return msg
	}
	root := seed(&db.Message{
		MessageID: "<thread-root@x>", Subject: "项目报告", Date: base,
		RawData: rawThreadMessage("<thread-root@x>", "", "", "项目报告"), IsRead: true,
	})
	reply1 := seed(&db.Message{
		MessageID: "<thread-r1@x>", Subject: "Re: 项目报告", Date: base.Add(time.Hour),
		RawData: rawThreadMessage("<thread-r1@x>", "<thread-root@x>", "<thread-root@x>", "Re: 项目报告"),
	})
	reply2 := seed(&db.Message{
		MessageID: "<thread-r2@x>", Subject: "Re: 项目报告", Date: base.Add(2 * time.Hour),
		RawData: rawThreadMessage("<thread-r2@x>", "<thread-root@x> <thread-r1@x>", "<thread-r1@x>", "Re: 项目报告"),
		IsRead:  true,
	})
	single := seed(&db.Message{
		MessageID: "<single@x>", Subject: "其他邮件", Date: base.Add(3 * time.Hour),
		RawData: rawThreadMessage("<single@x>", "", "", "其他邮件"), IsRead: true,
	})
	// 其他文件夹/用户不能出现在当前文件夹线程列表中
	seed(&db.Message{
		Folder: "Sent", MessageID: "<sent@x>", Subject: "Re: 项目报告", Date: base.Add(4 * time.Hour),
		RawData: rawThreadMessage("<sent@x>", "<thread-root@x>", "<thread-root@x>", "Re: 项目报告"),
	})
	seed(&db.Message{
		UserID: 2, Folder: "INBOX", MessageID: "<other-user@x>", Subject: "其他用户",
		Date: base.Add(5 * time.Hour),
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/folders/INBOX/threads?page=1&page_size=20", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("threads status = %d, body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Items []threadDTO `json:"items"`
		Total int64       `json:"total"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 2 || len(body.Items) != 2 {
		t.Fatalf("threads total=%d items=%d, want 2", body.Total, len(body.Items))
	}
	// 新邮件（single）所在线程排第一
	if body.Items[0].LatestMessage.ID != single.ID || body.Items[0].MessageCount != 1 {
		t.Fatalf("first thread = %+v, want single %d", body.Items[0], single.ID)
	}
	chain := body.Items[1]
	if chain.MessageCount != 3 || chain.UnreadCount != 1 || chain.Subject != "项目报告" {
		t.Fatalf("chain thread = %+v, want count=3 unread=1 subject=项目报告", chain)
	}
	if chain.LatestMessage.ID != reply2.ID || len(chain.Messages) != 3 {
		t.Fatalf("chain latest=%d messages=%d, want latest=%d len=3", chain.LatestMessage.ID, len(chain.Messages), reply2.ID)
	}
	found := map[uint]bool{}
	for _, msg := range chain.Messages {
		found[msg.ID] = true
	}
	for _, id := range []uint{root.ID, reply1.ID, reply2.ID} {
		if !found[id] {
			t.Fatalf("chain missing message %d: %+v", id, chain.Messages)
		}
	}

	// 分页按线程计数
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/folders/INBOX/threads?page=2&page_size=1", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("threads page2 status = %d", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 2 || len(body.Items) != 1 {
		t.Fatalf("page2 total=%d items=%d, want total=2 items=1", body.Total, len(body.Items))
	}

	// 不存在文件夹
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/folders/"+url.PathEscape("不存在")+"/threads", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing folder status = %d, want 404", w.Code)
	}
}
