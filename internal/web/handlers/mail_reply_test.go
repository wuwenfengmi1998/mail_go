package handlers

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
)

func newComposeFieldsRequest(t *testing.T, fields map[string]string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for key, value := range fields {
		if err := mw.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/messages", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestDoSendReplySetsThreadHeadersAndMarksAnswered(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	raw := strings.Join([]string{
		"From: Carol <carol@external.test>",
		"To: alice@example.com",
		"Subject: 项目进度",
		"Message-ID: <orig-123@remote.test>",
		"In-Reply-To: <parent-123@remote.test>",
		"References: <root-123@remote.test> <parent-123@remote.test>",
		"Reply-To: Support <support@remote.test>",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"original body",
	}, "\r\n")
	original := &db.Message{
		UserID: 1, Folder: "INBOX",
		FromAddr: "Carol <carol@external.test>", ToAddr: "alice@example.com",
		Subject: "项目进度", MessageID: "<orig-123@remote.test>",
		TextBody: "original body", RawData: raw, Date: time.Now().Add(-time.Hour),
	}
	if err := stores.Mails.Create(original); err != nil {
		t.Fatal(err)
	}
	if got := extractReplyTo(original.RawData); got != "support@remote.test" {
		t.Fatalf("extractReplyTo = %q, want support@remote.test", got)
	}
	if got := toMessageDetail(original, nil, "").ReplyTo; got != "support@remote.test" {
		t.Fatalf("detail reply_to = %q, want support@remote.test", got)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newComposeFieldsRequest(t, map[string]string{
		"to":          "bob@example.com",
		"subject":     "Re: 项目进度",
		"body":        "\nreply body",
		"reply_to_id": "1",
	}))
	if w.Code != http.StatusCreated {
		t.Fatalf("reply send status = %d, body=%s", w.Code, w.Body.String())
	}

	// 原邮件标记为已回复
	updated, err := stores.Mails.GetByID(original.ID)
	if err != nil || !updated.IsAnswered {
		t.Fatalf("original answered = %v err=%v, want true", updated, err)
	}

	wantInReplyTo := "In-Reply-To: <orig-123@remote.test>\r\n"
	wantReferences := "References: <root-123@remote.test> <parent-123@remote.test> <orig-123@remote.test>\r\n"
	checkRaw := func(label, rawData string) {
		t.Helper()
		if !strings.Contains(rawData, wantInReplyTo) {
			t.Fatalf("%s missing In-Reply-To header:\n%s", label, rawData)
		}
		if !strings.Contains(rawData, wantReferences) {
			t.Fatalf("%s missing/references mismatch:\n%s", label, rawData)
		}
	}

	// Sent 副本
	sent, total, err := stores.Mails.ListByUserAndFolder(1, "Sent", 1, 10)
	if err != nil || total != 1 || len(sent) != 1 {
		t.Fatalf("sent copies = %d total=%d err=%v", len(sent), total, err)
	}
	checkRaw("sent copy", sent[0].RawData)

	// 本地收件人副本
	inbox, total, err := stores.Mails.ListByUserAndFolder(2, "INBOX", 1, 10)
	if err != nil || total != 1 || len(inbox) != 1 {
		t.Fatalf("inbox copies = %d total=%d err=%v", len(inbox), total, err)
	}
	checkRaw("inbox copy", inbox[0].RawData)
}

func TestReplyHeadersForEdgeCases(t *testing.T) {
	if got := replyHeadersFor(nil); got.InReplyTo != "" || got.References != "" {
		t.Fatalf("nil original headers = %+v, want empty", got)
	}
	if got := replyHeadersFor(&db.Message{}); got.InReplyTo != "" || got.References != "" {
		t.Fatalf("no message-id headers = %+v, want empty", got)
	}

	// DB MessageID 无尖括号自动规范化；无 References 时只含原 Message-ID
	got := replyHeadersFor(&db.Message{MessageID: "abc@example.com"})
	if got.InReplyTo != "<abc@example.com>" || got.References != "<abc@example.com>" {
		t.Fatalf("normalized headers = %+v", got)
	}

	// RawData 中提取 Message-ID / References，去重原 Message-ID
	raw := "From: a@b\r\nMessage-ID: <child@x>\r\nReferences: <root@x> <child@x>\r\n\r\nbody"
	got = replyHeadersFor(&db.Message{RawData: raw})
	if got.InReplyTo != "<child@x>" || got.References != "<root@x> <child@x>" {
		t.Fatalf("deduped headers = %+v", got)
	}

	// 没有 References 时回退 In-Reply-To 链
	raw = "Message-ID: <child@x>\r\nIn-Reply-To: <parent@x>\r\n\r\nbody"
	got = replyHeadersFor(&db.Message{RawData: raw})
	if got.References != "<parent@x> <child@x>" {
		t.Fatalf("fallback In-Reply-To headers = %+v", got)
	}

	// 头部注入被清理，CRLF 不会形成新的邮件头
	got = replyHeadersFor(&db.Message{MessageID: "<safe@x>\r\nBcc: victim@evil.com"})
	if strings.ContainsAny(got.InReplyTo+got.References, "\r\n") || strings.Contains(got.References, "Bcc:") {
		t.Fatalf("header injection leaked: %+v", got)
	}

	// References 过长时限制数量与总长度，保留最近链并包含原 Message-ID
	longRaw := "Message-ID: <last@x>\r\nReferences: "
	refs := make([]string, 0, 40)
	for i := 0; i < 40; i++ {
		refs = append(refs, "<ref-"+strings.Repeat("a", 80)+"-"+string(rune('0'+i%10))+string(rune('a'+i%26))+">")
	}
	longRaw += strings.Join(refs, " ") + "\r\n\r\nbody"
	got = replyHeadersFor(&db.Message{RawData: longRaw})
	if len(got.References) > maxReferencesLength {
		t.Fatalf("References length = %d, want <= %d", len(got.References), maxReferencesLength)
	}
	if count := len(strings.Fields(got.References)); count > maxReferenceIDs {
		t.Fatalf("References count = %d, want <= %d", count, maxReferenceIDs)
	}
	if !strings.HasSuffix(got.References, "<last@x>") {
		t.Fatalf("References should end with original Message-ID: %q", got.References)
	}
}

func TestReplyToExtraction(t *testing.T) {
	raw := "From: a@b\r\nReply-To: \"Support Team\" <support@example.com>, other@example.com\r\n\r\nbody"
	if got := extractReplyTo(raw); got != "support@example.com" {
		t.Fatalf("extractReplyTo = %q", got)
	}
	if got := extractReplyTo("From: a@b\r\n\r\nbody"); got != "" {
		t.Fatalf("missing Reply-To = %q, want empty", got)
	}
	if got := extractReplyTo("From: a@b\r\nReply-To: not-an-email\r\n\r\nbody"); got != "" {
		t.Fatalf("invalid Reply-To = %q, want empty", got)
	}
}

func TestWebViewIncludesReplySourceWithoutMarkingRead(t *testing.T) {
	h, stores := newMailTestHandler(t)
	r := newMailTestRouter(h)
	r.GET("/api/messages/:id", h.View)

	parent := &db.Message{
		UserID: 1, Folder: "INBOX",
		MessageID: "<parent-view@x>",
		FromAddr:  "Carol <carol@external.test>", ToAddr: "alice@example.com",
		Subject: "原邮件", TextBody: "original body",
		RawData: "Message-ID: <parent-view@x>\r\nSubject: 原邮件\r\n\r\noriginal body",
		Date:    time.Now().Add(-time.Hour), IsRead: false,
	}
	if err := stores.Mails.Create(parent); err != nil {
		t.Fatal(err)
	}
	reply := &db.Message{
		UserID: 1, Folder: "Sent",
		MessageID: "<reply-view@x>",
		FromAddr:  "alice@example.com", ToAddr: "carol@external.test",
		Subject: "Re: 原邮件", TextBody: "reply body",
		RawData: "Message-ID: <reply-view@x>\r\nIn-Reply-To: <parent-view@x>\r\nReferences: <parent-view@x>\r\nSubject: Re: 原邮件\r\n\r\nreply body",
		Date:    time.Now(), IsRead: true,
	}
	if err := stores.Mails.Create(reply); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/messages/"+strconv.FormatUint(uint64(reply.ID), 10), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("view reply status = %d, body=%s", w.Code, w.Body.String())
	}
	var body messageDTO
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ReplySource == nil || body.ReplySource.ID != parent.ID {
		t.Fatalf("reply_source = %+v, want parent %d", body.ReplySource, parent.ID)
	}
	if body.ReplySource.TextBody != "original body" || body.ReplySource.Folder != "INBOX" {
		t.Fatalf("reply_source body = %+v", body.ReplySource)
	}
	// 查看回复只标记当前邮件已读，原邮件保持未读
	storedParent, err := stores.Mails.GetByID(parent.ID)
	if err != nil || storedParent.IsRead {
		t.Fatalf("parent read=%v err=%v, want unread", storedParent, err)
	}

	// 引用其他用户的 Message-ID 时不能泄露其邮件
	other := &db.Message{
		UserID: 2, Folder: "INBOX", MessageID: "<other-parent@x>",
		FromAddr: "other@example.com", ToAddr: "other@example.com",
		Subject: "other", RawData: "Message-ID: <other-parent@x>\r\n\r\nbody",
		Date: time.Now(),
	}
	if err := stores.Mails.Create(other); err != nil {
		t.Fatal(err)
	}
	foreignReply := &db.Message{
		UserID: 1, Folder: "INBOX", MessageID: "<foreign-reply@x>",
		FromAddr: "x@example.com", ToAddr: "alice@example.com",
		Subject: "Re: other",
		RawData: "Message-ID: <foreign-reply@x>\r\nIn-Reply-To: <other-parent@x>\r\n\r\nbody",
		Date:    time.Now(),
	}
	if err := stores.Mails.Create(foreignReply); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/messages/"+strconv.FormatUint(uint64(foreignReply.ID), 10), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("view foreign reply status = %d", w.Code)
	}
	body = messageDTO{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ReplySource != nil {
		t.Fatalf("foreign reply_source must be nil, got %+v", body.ReplySource)
	}

	// 原邮件自身没有引用，不返回 reply_source
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/messages/"+strconv.FormatUint(uint64(parent.ID), 10), nil))
	body = messageDTO{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ReplySource != nil {
		t.Fatalf("parent reply_source should be nil, got %+v", body.ReplySource)
	}
}

func TestDoSendReplyRejectsInvalidReplyTarget(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	other := &db.Message{
		UserID: 2, Folder: "INBOX",
		FromAddr: "x@example.com", ToAddr: "bob@example.com",
		Subject: "other user", Date: time.Now(),
	}
	if err := stores.Mails.Create(other); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		id   string
		code int
		want string
	}{
		{name: "malformed", id: "abc", code: http.StatusBadRequest, want: `"code":"invalid_reply_target"`},
		{name: "missing", id: "99999", code: http.StatusNotFound, want: `"code":"message_not_found"`},
		{name: "other user", id: "1", code: http.StatusForbidden, want: `"code":"forbidden"`},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, newComposeFieldsRequest(t, map[string]string{
			"to":          "bob@example.com",
			"subject":     "Re: test",
			"body":        "hello",
			"reply_to_id": tc.id,
		}))
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatalf("%s: status=%d body=%s, want %d %s", tc.name, w.Code, w.Body.String(), tc.code, tc.want)
		}
	}
	if count, _ := stores.Mails.CountByUserAndFolder(1, "Sent"); count != 0 {
		t.Fatalf("sent copies = %d, want 0 after rejected reply", count)
	}
}
