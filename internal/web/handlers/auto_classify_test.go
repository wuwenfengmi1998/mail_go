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

func newAutoClassifyTestHandler(t *testing.T) (*gin.Engine, *store.Stores, *db.User) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Mailbox{}, &db.AutoClassifyRule{}); err != nil {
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
	for _, folder := range []db.Mailbox{
		{UserID: user.ID, Name: "INBOX"},
		{UserID: user.ID, Name: "Junk", SpecialUse: "Junk"},
		{UserID: user.ID, Name: "账单", IsSubscribed: true},
		{UserID: user.ID, Name: "工作", IsSubscribed: true},
	} {
		if err := stores.Mailboxes.Create(&folder); err != nil {
			t.Fatalf("create mailbox %s: %v", folder.Name, err)
		}
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewAutoClassifyHandler(stores)
	r.Use(func(c *gin.Context) {
		c.Set("userID", loaded.ID)
		c.Set("currentUser", loaded)
		c.Set("lang", "zh")
		c.Next()
	})
	r.GET("/api/me/auto-classify-rules", h.List)
	r.PUT("/api/me/auto-classify-rules", h.Replace)
	return r, stores, loaded
}

func doAutoClassifyJSON(t *testing.T, r *gin.Engine, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, "/api/me/auto-classify-rules", nil)
	} else {
		req = httptest.NewRequest(method, "/api/me/auto-classify-rules", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

type autoClassifyResponse struct {
	Items []struct {
		ID           uint     `json:"id"`
		MatchType    string   `json:"match_type"`
		MatchSubject string   `json:"match_subject"`
		MatchSenders []string `json:"match_senders"`
		TargetFolder string   `json:"target_folder"`
	} `json:"items"`
}

func TestAutoClassifyRulesSaveAndList(t *testing.T) {
	r, _, _ := newAutoClassifyTestHandler(t)

	w := doAutoClassifyJSON(t, r, http.MethodPut,
		`{"rules":[{"match_type":"subject","match_subject":" 账单 ","target_folder":"账单"},{"match_type":"subject","match_subject":"工作","target_folder":"工作"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
	}
	var saved autoClassifyResponse
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(saved.Items) != 2 || saved.Items[0].MatchSubject != "账单" || saved.Items[0].TargetFolder != "账单" {
		t.Fatalf("unexpected saved rules: %+v", saved.Items)
	}
	if saved.Items[0].ID == 0 {
		t.Fatal("saved rule should have an ID")
	}

	// 重新提交调整后的顺序，列表必须按新顺序返回。
	w = doAutoClassifyJSON(t, r, http.MethodPut,
		`{"rules":[{"match_type":"subject","match_subject":"工作","target_folder":"工作"},{"match_type":"subject","match_subject":"账单","target_folder":"账单"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reorder status = %d: %s", w.Code, w.Body.String())
	}
	w = doAutoClassifyJSON(t, r, http.MethodGet, "")
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(saved.Items) != 2 || saved.Items[0].MatchSubject != "工作" {
		t.Fatalf("unexpected order: %+v", saved.Items)
	}
}

func TestAutoClassifySenderRulesSaveAndList(t *testing.T) {
	r, _, _ := newAutoClassifyTestHandler(t)

	// 缺省 match_type 时按默认 sender 处理；地址会规范化并去重。
	w := doAutoClassifyJSON(t, r, http.MethodPut,
		`{"rules":[{"match_senders":[" Alice <A@Example.com> ","a@example.com","b@example.com"],"match_subject":"ignored","target_folder":"账单"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
	}
	var saved autoClassifyResponse
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(saved.Items) != 1 || saved.Items[0].MatchType != "sender" {
		t.Fatalf("unexpected sender rule: %+v", saved.Items)
	}
	if got, want := saved.Items[0].MatchSenders, []string{"A@Example.com", "b@example.com"}; !equalStrings(got, want) {
		t.Fatalf("senders = %v, want %v", got, want)
	}

	// 标题规则与发件地址规则混合保存。
	w = doAutoClassifyJSON(t, r, http.MethodPut,
		`{"rules":[{"match_type":"subject","match_subject":"账单","target_folder":"账单"},{"match_type":"sender","match_senders":["c@example.com"],"target_folder":"工作"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("mixed PUT status = %d: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode mixed response: %v", err)
	}
	if len(saved.Items) != 2 || saved.Items[0].MatchType != "subject" || saved.Items[1].MatchType != "sender" {
		t.Fatalf("unexpected mixed rules: %+v", saved.Items)
	}
}

func TestAutoClassifyLegacySubjectPayload(t *testing.T) {
	r, _, _ := newAutoClassifyTestHandler(t)
	w := doAutoClassifyJSON(t, r, http.MethodPut,
		`{"rules":[{"match_subject":"legacy","target_folder":"账单"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("legacy PUT status = %d: %s", w.Code, w.Body.String())
	}
	var saved autoClassifyResponse
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(saved.Items) != 1 || saved.Items[0].MatchType != "subject" {
		t.Fatalf("legacy payload should be preserved as subject: %+v", saved.Items)
	}
}

func TestAutoClassifyRulesValidation(t *testing.T) {
	r, _, _ := newAutoClassifyTestHandler(t)

	cases := []struct {
		name string
		body string
		want string
	}{
		{"empty subject", `{"rules":[{"match_type":"subject","match_subject":"","target_folder":"账单"}]}`, "请输入匹配标题"},
		{"blank subject", `{"rules":[{"match_type":"subject","match_subject":"   ","target_folder":"账单"}]}`, "请输入匹配标题"},
		{"empty senders", `{"rules":[{"match_type":"sender","match_senders":[],"target_folder":"账单"}]}`, "请输入至少一个发件地址"},
		{"invalid sender", `{"rules":[{"match_type":"sender","match_senders":["not-an-address"],"target_folder":"账单"}]}`, "发件地址无效"},
		{"invalid match type", `{"rules":[{"match_type":"unknown","match_subject":"x","target_folder":"账单"}]}`, "匹配方式无效"},
		{"missing folder", `{"rules":[{"match_type":"subject","match_subject":"x","target_folder":""}]}`, "请选择目标文件夹"},
		{"unknown folder", `{"rules":[{"match_type":"subject","match_subject":"x","target_folder":"不存在"}]}`, "目标文件夹不存在"},
		{"system inbox", `{"rules":[{"match_type":"subject","match_subject":"x","target_folder":"INBOX"}]}`, "目标文件夹必须是自建文件夹"},
		{"system junk", `{"rules":[{"match_type":"subject","match_subject":"x","target_folder":"Junk"}]}`, "目标文件夹必须是自建文件夹"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doAutoClassifyJSON(t, r, http.MethodPut, tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("body = %s, want to contain %q", w.Body.String(), tc.want)
			}
		})
	}

	many := buildAutoClassifyRulesBody(21)
	if w := doAutoClassifyJSON(t, r, http.MethodPut, many); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "自动分类规则数量超出限制") {
		t.Fatalf("too many rules: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAutoClassifyRulesAreUserScoped(t *testing.T) {
	r, stores, _ := newAutoClassifyTestHandler(t)
	if _, err := stores.AutoClassify.ReplaceForUser(2, []db.AutoClassifyRule{
		{MatchType: "subject", MatchSubject: "other", TargetFolder: "other"},
	}); err != nil {
		t.Fatalf("seed other user rules: %v", err)
	}
	w := doAutoClassifyJSON(t, r, http.MethodPut,
		`{"rules":[{"match_type":"subject","match_subject":"mine","target_folder":"账单"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
	}
	other, err := stores.AutoClassify.ListByUser(2)
	if err != nil || len(other) != 1 || other[0].MatchSubject != "other" {
		t.Fatalf("other user rules changed: %+v (err=%v)", other, err)
	}
}

func buildAutoClassifyRulesBody(count int) string {
	var sb strings.Builder
	sb.WriteString(`{"rules":[`)
	for i := 0; i < count; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(fmt.Sprintf(`{"match_type":"subject","match_subject":"s%d","target_folder":"账单"}`, i))
	}
	sb.WriteString("]}")
	return sb.String()
}
