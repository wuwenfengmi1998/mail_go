package handlers

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"mail_go/internal/db"
)

func newComposeRequestWithSubject(t *testing.T, to, subject string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("to", to); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("subject", subject); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("body", "hello classify"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/messages", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

// TestDoSendClassifiesBySenderAddress 验证按发件地址分类的 Web 本地投递路径。
func TestDoSendClassifiesBySenderAddress(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	if err := stores.Mailboxes.Create(&db.Mailbox{UserID: 2, Name: "同事", IsSubscribed: true}); err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	if _, err := stores.AutoClassify.ReplaceForUser(2, []db.AutoClassifyRule{
		{
			MatchType:    "sender",
			MatchSenders: []string{"alice@example.com"},
			TargetFolder: "同事",
		},
	}); err != nil {
		t.Fatalf("create classify rule: %v", err)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newComposeRequestWithSubject(t, "bob@example.com", "任意标题"))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", w.Code, w.Body.String())
	}

	msgs, total, err := stores.Mails.ListByUserAndFolder(2, "同事", 1, 10)
	if err != nil || total != 1 || len(msgs) != 1 {
		t.Fatalf("target folder messages = %d (err=%v), want 1", total, err)
	}
	if inbox, inboxTotal, err := stores.Mails.ListByUserAndFolder(2, "INBOX", 1, 10); err != nil || inboxTotal != 0 || len(inbox) != 0 {
		t.Fatalf("inbox messages = %d (err=%v), want 0", inboxTotal, err)
	}
}

// TestDoSendClassifiesToRecipientCustomFolder 验证网页写信本地投递时，
// 收件人的自动分类规则把邮件直接放入目标自建文件夹。
func TestDoSendClassifiesToRecipientCustomFolder(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	if err := stores.Mailboxes.Create(&db.Mailbox{UserID: 2, Name: "工作", IsSubscribed: true}); err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	if _, err := stores.AutoClassify.ReplaceForUser(2, []db.AutoClassifyRule{
		{MatchSubject: "项目", TargetFolder: "工作"},
	}); err != nil {
		t.Fatalf("create classify rule: %v", err)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newComposeRequestWithSubject(t, "bob@example.com", "项目进度更新"))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", w.Code, w.Body.String())
	}

	msgs, total, err := stores.Mails.ListByUserAndFolder(2, "工作", 1, 10)
	if err != nil || total != 1 || len(msgs) != 1 {
		t.Fatalf("target folder messages = %d (err=%v), want 1", total, err)
	}
	if inbox, inboxTotal, err := stores.Mails.ListByUserAndFolder(2, "INBOX", 1, 10); err != nil || inboxTotal != 0 || len(inbox) != 0 {
		t.Fatalf("inbox messages = %d (err=%v), want 0", inboxTotal, err)
	}
}
