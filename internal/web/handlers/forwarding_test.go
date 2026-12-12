package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newForwardingTestHandler(t *testing.T) (*gin.Engine, *store.Stores, *db.User) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.ForwardingRule{}); err != nil {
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
	h := NewForwardingHandler(stores)
	r.Use(func(c *gin.Context) {
		c.Set("userID", loaded.ID)
		c.Set("currentUser", loaded)
		c.Set("lang", "zh")
		c.Next()
	})
	r.GET("/api/me/forwarding-rules", h.List)
	r.PUT("/api/me/forwarding-rules", h.Replace)
	return r, stores, loaded
}

func doForwardingJSON(t *testing.T, r *gin.Engine, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, "/api/me/forwarding-rules", nil)
	} else {
		req = httptest.NewRequest(method, "/api/me/forwarding-rules", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

type forwardingResponse struct {
	Items []struct {
		ID           uint     `json:"id"`
		MatchSubject string   `json:"match_subject"`
		Recipients   []string `json:"recipients"`
	} `json:"items"`
}

func TestForwardingRulesSaveAndList(t *testing.T) {
	r, _, _ := newForwardingTestHandler(t)

	w := doForwardingJSON(t, r, http.MethodPut, `{"rules":[{"match_subject":"  账单  ","recipients":[" a@remote.test ","A@REMOTE.TEST","\"Bob\" <bob@remote.test>"]},{"match_subject":"","recipients":["local@example.com"]}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
	}
	var saved forwardingResponse
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(saved.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(saved.Items))
	}
	if saved.Items[0].MatchSubject != "账单" {
		t.Fatalf("subject = %q, want 账单", saved.Items[0].MatchSubject)
	}
	if got, want := saved.Items[0].Recipients, []string{"a@remote.test", "bob@remote.test"}; !equalStrings(got, want) {
		t.Fatalf("recipients = %v, want %v", got, want)
	}
	if saved.Items[0].ID == 0 {
		t.Fatal("saved rule should have an ID")
	}

	w = doForwardingJSON(t, r, http.MethodGet, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", w.Code, w.Body.String())
	}
	var listed forwardingResponse
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Items) != 2 || listed.Items[0].MatchSubject != "账单" {
		t.Fatalf("unexpected list: %+v", listed.Items)
	}

	// 保存空列表即清空全部规则。
	w = doForwardingJSON(t, r, http.MethodPut, `{"rules":[]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear status = %d: %s", w.Code, w.Body.String())
	}
	w = doForwardingJSON(t, r, http.MethodGet, "")
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list after clear: %v", err)
	}
	if len(listed.Items) != 0 {
		t.Fatalf("items after clear = %d, want 0", len(listed.Items))
	}
}

func TestForwardingRulesValidation(t *testing.T) {
	r, _, _ := newForwardingTestHandler(t)

	cases := []struct {
		name string
		body string
		want string
	}{
		{"invalid address", `{"rules":[{"match_subject":"x","recipients":["not-an-address"]}]}`, "转发接收地址无效"},
		{"self address", `{"rules":[{"match_subject":"x","recipients":["alice@example.com"]}]}`, "不能转发到自己的邮箱"},
		{"no recipients", `{"rules":[{"match_subject":"x","recipients":["  "]}]}`, "请至少填写一个转发接收地址"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doForwardingJSON(t, r, http.MethodPut, tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("body = %s, want to contain %q", w.Body.String(), tc.want)
			}
		})
	}

	tooManyRules := buildRulesBody(21, 1)
	if w := doForwardingJSON(t, r, http.MethodPut, tooManyRules); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "转发规则数量超出限制") {
		t.Fatalf("too many rules: status=%d body=%s", w.Code, w.Body.String())
	}

	tooManyRecipients := buildRulesBody(1, 21)
	if w := doForwardingJSON(t, r, http.MethodPut, tooManyRecipients); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "接收地址过多") {
		t.Fatalf("too many recipients: status=%d body=%s", w.Code, w.Body.String())
	}
}

// TestForwardingRulesAreUserScoped 验证用户只能看到并替换自己的规则。
func TestForwardingRulesAreUserScoped(t *testing.T) {
	r, stores, _ := newForwardingTestHandler(t)
	if _, err := stores.Forwarding.ReplaceForUser(2, []db.ForwardingRule{
		{MatchSubject: "other-user", Recipients: []string{"x@remote.test"}},
	}); err != nil {
		t.Fatalf("seed other user rules: %v", err)
	}
	if w := doForwardingJSON(t, r, http.MethodPut, `{"rules":[{"match_subject":"mine","recipients":["y@remote.test"]}]}`); w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
	}
	other, err := stores.Forwarding.ListByUser(2)
	if err != nil || len(other) != 1 || other[0].MatchSubject != "other-user" {
		t.Fatalf("other user rules changed: %+v (err=%v)", other, err)
	}
}

func buildRulesBody(ruleCount, recipientCount int) string {
	var sb strings.Builder
	sb.WriteString(`{"rules":[`)
	for i := 0; i < ruleCount; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(fmt.Sprintf(`{"match_subject":"s%d","recipients":[`, i))
		for j := 0; j < recipientCount; j++ {
			if j > 0 {
				sb.WriteString(",")
			}
			sb.WriteString(fmt.Sprintf(`"u%d-%d@remote.test"`, i, j))
		}
		sb.WriteString("]}")
	}
	sb.WriteString("]}")
	return sb.String()
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
