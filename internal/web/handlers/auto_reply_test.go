package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail_go/internal/autoreply"
	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newAutoReplyTestHandler(t *testing.T) (*gin.Engine, *store.Stores, *db.User) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.AutoReplyRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)
	domain := &db.Domain{Name: "example.com"}
	if err := stores.Domains.Create(domain); err != nil {
		t.Fatalf("create domain: %v", err)
	}
	user := &db.User{Username: "alice", PasswordHash: "x", DomainID: domain.ID, IsActive: true}
	if err := stores.Users.Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	loaded, err := stores.Users.GetByID(user.ID)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewAutoReplyHandler(stores, time.UTC)
	r.Use(func(c *gin.Context) {
		c.Set("userID", loaded.ID)
		c.Set("currentUser", loaded)
		c.Set("lang", "zh")
		c.Next()
	})
	r.GET("/api/me/auto-reply-rules", h.List)
	r.PUT("/api/me/auto-reply-rules", h.Replace)
	return r, stores, loaded
}

func doAutoReplyJSON(t *testing.T, r *gin.Engine, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, "/api/me/auto-reply-rules", nil)
	} else {
		req = httptest.NewRequest(method, "/api/me/auto-reply-rules", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

type autoReplyResponse struct {
	Items []struct {
		ID           uint   `json:"id"`
		MatchSubject string `json:"match_subject"`
		TextContent  string `json:"text_content"`
		HtmlContent  string `json:"html_content"`
		Permanent    bool   `json:"permanent"`
		StartDate    string `json:"start_date"`
		EndDate      string `json:"end_date"`
		Expired      bool   `json:"expired"`
		NotStarted   bool   `json:"not_started"`
		Active       bool   `json:"active"`
	} `json:"items"`
}

func TestAutoReplyRulesSaveAndList(t *testing.T) {
	r, _, _ := newAutoReplyTestHandler(t)
	now := time.Now().In(time.UTC)
	past := now.AddDate(0, 0, -2).Format("2006-01-02")
	start := now.AddDate(0, 0, 1).Format("2006-01-02")
	end := now.AddDate(0, 0, 5).Format("2006-01-02")

	body := fmt.Sprintf(`{"rules":[
		{"match_subject":"  账单  ","text_content":"您好","html_content":"<p>您好</p>","permanent":true,"start_date":"","end_date":""},
		{"match_subject":"过期","text_content":"旧","html_content":"","permanent":false,"start_date":"%s","end_date":"%s"},
		{"match_subject":"未来","text_content":"新","html_content":"","permanent":false,"start_date":"%s","end_date":"%s"}
	]}`, past, past, start, end)
	w := doAutoReplyJSON(t, r, http.MethodPut, body)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
	}
	var saved autoReplyResponse
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(saved.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(saved.Items))
	}
	if saved.Items[0].MatchSubject != "账单" || !saved.Items[0].Permanent || !saved.Items[0].Active {
		t.Fatalf("unexpected permanent rule: %+v", saved.Items[0])
	}
	if saved.Items[1].StartDate != past || saved.Items[1].EndDate != past || !saved.Items[1].Expired || saved.Items[1].Active {
		t.Fatalf("unexpected expired rule: %+v", saved.Items[1])
	}
	if saved.Items[2].StartDate != start || saved.Items[2].EndDate != end || !saved.Items[2].NotStarted || saved.Items[2].Expired {
		t.Fatalf("unexpected not-started rule: %+v", saved.Items[2])
	}

	w = doAutoReplyJSON(t, r, http.MethodGet, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", w.Code, w.Body.String())
	}
	var listed autoReplyResponse
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Items) != 3 || listed.Items[0].TextContent != "您好" || listed.Items[0].HtmlContent != "<p>您好</p>" {
		t.Fatalf("unexpected list: %+v", listed.Items)
	}

	// 清空规则。
	w = doAutoReplyJSON(t, r, http.MethodPut, `{"rules":[]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear status = %d: %s", w.Code, w.Body.String())
	}
	w = doAutoReplyJSON(t, r, http.MethodGet, "")
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list after clear: %v", err)
	}
	if len(listed.Items) != 0 {
		t.Fatalf("items after clear = %d, want 0", len(listed.Items))
	}
}

func TestAutoReplyRulesValidation(t *testing.T) {
	r, _, _ := newAutoReplyTestHandler(t)

	cases := []struct {
		name string
		body string
		want string
	}{
		{"empty content", `{"rules":[{"match_subject":"x","text_content":"","html_content":"","permanent":true}]}`, "自动回复内容不能为空"},
		{"empty html", `{"rules":[{"match_subject":"x","text_content":"","html_content":"<p><br></p>","permanent":true}]}`, "自动回复内容不能为空"},
		{"missing dates", `{"rules":[{"match_subject":"x","text_content":"hello","permanent":false,"start_date":"","end_date":""}]}`, "请选择开始日期和结束日期"},
		{"invalid date", `{"rules":[{"match_subject":"x","text_content":"hello","permanent":false,"start_date":"bad","end_date":"2026-12-31"}]}`, "自动回复日期无效"},
		{"reversed range", `{"rules":[{"match_subject":"x","text_content":"hello","permanent":false,"start_date":"2026-12-31","end_date":"2026-01-01"}]}`, "开始日期不能晚于结束日期"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doAutoReplyJSON(t, r, http.MethodPut, tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("body = %s, want to contain %q", w.Body.String(), tc.want)
			}
		})
	}

	// 仅有 HTML 内容也应允许保存。
	w := doAutoReplyJSON(t, r, http.MethodPut,
		`{"rules":[{"match_subject":"x","text_content":"","html_content":"<p>HTML only</p>","permanent":true}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("HTML-only rule status = %d: %s", w.Code, w.Body.String())
	}

	// 规则数量超限。
	many := buildAutoReplyRulesBody(21)
	if w := doAutoReplyJSON(t, r, http.MethodPut, many); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "自动回复规则数量超出限制") {
		t.Fatalf("too many rules: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAutoReplyRulesSameDayRangeIsActive(t *testing.T) {
	r, _, _ := newAutoReplyTestHandler(t)
	today := time.Now().In(time.UTC).Format("2006-01-02")
	body := `{"rules":[{"match_subject":"today","text_content":"hello","permanent":false,"start_date":"` +
		today + `","end_date":"` + today + `"}]}`
	w := doAutoReplyJSON(t, r, http.MethodPut, body)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
	}
	var saved autoReplyResponse
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(saved.Items) != 1 || !saved.Items[0].Active || saved.Items[0].Expired || saved.Items[0].NotStarted {
		t.Fatalf("same-day range should be active: %+v", saved.Items)
	}
}

func TestAutoReplyRulesAreUserScoped(t *testing.T) {
	r, stores, _ := newAutoReplyTestHandler(t)
	if _, err := stores.AutoReplies.ReplaceForUser(2, []db.AutoReplyRule{
		{MatchSubject: "other", TextContent: "other"},
	}); err != nil {
		t.Fatalf("seed other user rules: %v", err)
	}
	w := doAutoReplyJSON(t, r, http.MethodPut,
		`{"rules":[{"match_subject":"mine","text_content":"hello","permanent":true}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
	}
	other, err := stores.AutoReplies.ListByUser(2)
	if err != nil || len(other) != 1 || other[0].MatchSubject != "other" {
		t.Fatalf("other user rules changed: %+v (err=%v)", other, err)
	}
}

func TestAutoReplyRulesImageOnlyContent(t *testing.T) {
	r, _, _ := newAutoReplyTestHandler(t)
	body, err := json.Marshal(map[string]any{
		"rules": []map[string]any{{
			"match_subject": "",
			"text_content":  "",
			"html_content":  `<p><img src="data:image/png;base64,AAAA"></p>`,
			"permanent":     true,
		}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	w := doAutoReplyJSON(t, r, http.MethodPut, string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("image-only rule status = %d: %s", w.Code, w.Body.String())
	}
}

func TestAutoReplyRulesContentSizeLimit(t *testing.T) {
	r, _, _ := newAutoReplyTestHandler(t)

	// 新上限高于旧 64KB，允许内嵌 Base64 图片。
	withinLimit, err := json.Marshal(map[string]any{
		"rules": []map[string]any{{
			"match_subject": "large",
			"text_content":  strings.Repeat("a", 100*1024),
			"permanent":     true,
		}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if w := doAutoReplyJSON(t, r, http.MethodPut, string(withinLimit)); w.Code != http.StatusOK {
		t.Fatalf("100KB content status = %d: %s", w.Code, w.Body.String())
	}

	tooLong, err := json.Marshal(map[string]any{
		"rules": []map[string]any{{
			"match_subject": "huge",
			"text_content":  strings.Repeat("a", autoreply.MaxContentBytes+1),
			"permanent":     true,
		}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	w := doAutoReplyJSON(t, r, http.MethodPut, string(tooLong))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "自动回复内容过长") {
		t.Fatalf("oversized content: status=%d body=%s", w.Code, w.Body.String())
	}
}

func buildAutoReplyRulesBody(count int) string {
	var sb strings.Builder
	sb.WriteString(`{"rules":[`)
	for i := 0; i < count; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(fmt.Sprintf(`{"match_subject":"s%d","text_content":"hello","permanent":true}`, i))
	}
	sb.WriteString("]}")
	return sb.String()
}
