package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
)

func newSearchTestRouter(h *MailHandler) http.Handler {
	r := newMailTestRouter(h)
	r.GET("/api/search/messages", h.Search)
	return r
}

func searchTestURL(query string, extra map[string]string) string {
	params := url.Values{}
	if query != "" {
		params.Set("q", query)
	}
	for key, value := range extra {
		params.Set(key, value)
	}
	if encoded := params.Encode(); encoded != "" {
		return "/api/search/messages?" + encoded
	}
	return "/api/search/messages"
}

func TestWebSearchSharesMatchingWithIMAP(t *testing.T) {
	h, stores := newMailTestHandler(t)
	r := newSearchTestRouter(h)

	msg := &db.Message{
		UserID: 1, Folder: "INBOX",
		FromAddr: "sender@example.com", ToAddr: "alice@example.com",
		Subject:  "HTML 邮件",
		HtmlBody: `<style>.hidden-class { color: red }</style><p>Visible <b>SharedToken</b></p><script>menuNoise</script>`,
		Date:     time.Now(),
	}
	if err := stores.Mails.Create(msg); err != nil {
		t.Fatal(err)
	}
	if err := stores.Attachments.Create(&db.Attachment{
		MessageID: msg.ID,
		FileName:  "发票-2025.pdf",
		FilePath:  "a/invoice.pdf",
	}); err != nil {
		t.Fatal(err)
	}

	totalFor := func(query string) int64 {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, searchTestURL(query, nil), nil))
		if w.Code != http.StatusOK {
			t.Fatalf("search %q status = %d, body=%s", query, w.Code, w.Body.String())
		}
		var body struct {
			Total int64 `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Total
	}

	if got := totalFor("SharedToken"); got != 1 {
		t.Fatalf("visible HTML token total = %d, want 1", got)
	}
	if got := totalFor("发票-2025"); got != 1 {
		t.Fatalf("attachment filename total = %d, want 1", got)
	}
	if got := totalFor("menuNoise"); got != 0 {
		t.Fatalf("script content total = %d, want 0", got)
	}
	if got := totalFor("hidden-class"); got != 0 {
		t.Fatalf("CSS content total = %d, want 0", got)
	}
}

func TestWebSearchValidation(t *testing.T) {
	h, _ := newMailTestHandler(t)
	r := newSearchTestRouter(h)

	for _, tc := range []struct {
		name string
		url  string
		code int
	}{
		{name: "missing query", url: searchTestURL("", nil), code: http.StatusBadRequest},
		{name: "blank query", url: searchTestURL("   ", nil), code: http.StatusBadRequest},
		{name: "too long", url: searchTestURL(strings.Repeat("字", 201), nil), code: http.StatusBadRequest},
		{name: "missing folder", url: searchTestURL("hello", map[string]string{"folder": "不存在"}), code: http.StatusNotFound},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.url, nil))
		if w.Code != tc.code {
			t.Fatalf("%s: status = %d, want %d, body=%s", tc.name, w.Code, tc.code, w.Body.String())
		}
	}
}

func TestWebSearchReturnsSnippetFolderAndScope(t *testing.T) {
	h, stores := newMailTestHandler(t)
	r := newSearchTestRouter(h)

	longBody := strings.Repeat("x", 200) + "深山关键词" + strings.Repeat("y", 200)
	inbox := &db.Message{
		UserID: 1, Folder: "INBOX",
		FromAddr: "Alice <alice@example.com>", ToAddr: "alice@example.com",
		Subject: "项目报告", TextBody: longBody, HtmlBody: "<p>html</p>",
		Date: time.Now().Add(-time.Hour),
	}
	if err := stores.Mails.Create(inbox); err != nil {
		t.Fatal(err)
	}
	trash := &db.Message{
		UserID: 1, Folder: "Trash",
		FromAddr: "b@example.com", ToAddr: "alice@example.com",
		Subject: "深山关键词 in trash", Date: time.Now().Add(-2 * time.Hour),
	}
	if err := stores.Mails.Create(trash); err != nil {
		t.Fatal(err)
	}
	other := &db.Message{
		UserID: 2, Folder: "INBOX",
		FromAddr: "c@example.com", ToAddr: "other@example.com",
		Subject: "深山关键词 other", Date: time.Now().Add(-3 * time.Hour),
	}
	if err := stores.Mails.Create(other); err != nil {
		t.Fatal(err)
	}

	// 默认全局搜索：只返回当前用户非 Trash/Junk 的邮件，摘要围绕命中位置截取
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, searchTestURL("深山关键词", nil), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("search status = %d, body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Items    []messageDTO `json:"items"`
		Total    int64        `json:"total"`
		Page     int          `json:"page"`
		PageSize int          `json:"page_size"`
		Query    string       `json:"query"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 1 || len(body.Items) != 1 || body.Query != "深山关键词" {
		t.Fatalf("search response = %+v", body)
	}
	item := body.Items[0]
	if item.ID != inbox.ID || item.Folder != "INBOX" || item.Subject != "项目报告" || item.FromEmail != "alice@example.com" {
		t.Fatalf("item = %+v", item)
	}
	if !strings.Contains(item.Snippet, "深山关键词") || !strings.HasPrefix(item.Snippet, "…") || !strings.HasSuffix(item.Snippet, "…") {
		t.Fatalf("snippet = %q, want context around keyword", item.Snippet)
	}
	if item.HTMLBody != "" || item.TextBody != "" {
		t.Fatal("search response must not include full body fields")
	}

	// include_trash_junk=1 时包含 Trash（仍不包含其他用户）
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, searchTestURL("深山关键词", map[string]string{"include_trash_junk": "1"}), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("include trash status = %d, body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 2 || len(body.Items) != 2 {
		t.Fatalf("include trash total = %d items = %d, want 2", body.Total, len(body.Items))
	}

	// folder=Trash 限定文件夹
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, searchTestURL("深山关键词", map[string]string{"folder": "Trash"}), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("folder trash status = %d, body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 1 || len(body.Items) != 1 || body.Items[0].ID != trash.ID {
		t.Fatalf("folder trash response = %+v", body)
	}
}
