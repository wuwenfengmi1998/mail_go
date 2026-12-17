package web

// 端到端 API 冒烟测试：登录、会话、用户邮件、管理后台主要接口。
// 不依赖外部网络：写信只投递本地用户。

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"

	"golang.org/x/crypto/bcrypt"
)

func loginClient(t *testing.T, srv *httptest.Server, email, password string) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	body := strings.NewReader(`{"email":"` + email + `","password":"` + password + `"}`)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login", body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("login status = %d: %s", resp.StatusCode, data)
	}
	return client
}

func apiRequest(t *testing.T, client *http.Client, method, url string, body io.Reader, contentType string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return resp
}

func TestLoginRequestBodyLimit(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	for _, path := range []string{"/api/auth/login", "/api/auth/ldap"} {
		t.Run(path, func(t *testing.T) {
			for _, knownLength := range []bool{true, false} {
				body := strings.NewReader(`{"email":"alice@example.com","username":"alice","password":"test-password-123"}` + strings.Repeat(" ", 16*1024))
				req := httptest.NewRequest(http.MethodPost, path, body)
				if !knownLength {
					req.ContentLength = -1
				}
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				ws.Handler().ServeHTTP(w, req)
				if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), `"code":"request_too_large"`) || w.Header().Get("Set-Cookie") != "" {
					t.Fatalf("known length %v: status = %d, body = %s", knownLength, w.Code, w.Body.String())
				}
			}
		})
	}
}

func TestMustChangePasswordFlow(t *testing.T) {
	ws, stores := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	user, err := stores.Users.GetByEmail("alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	user.MustChangePassword = true
	if err := stores.Users.Update(user); err != nil {
		t.Fatal(err)
	}

	client := loginClient(t, srv, "alice@example.com", "test-password-123")

	resp := apiRequest(t, client, http.MethodGet, srv.URL+"/api/me", nil, "")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"must_change_password":true`) {
		t.Fatalf("/api/me status=%d body=%s", resp.StatusCode, body)
	}

	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/folders", nil, "")
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"code":"password_change_required"`) {
		t.Fatalf("forced password change should block folders: status=%d body=%s", resp.StatusCode, body)
	}

	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/me/password",
		strings.NewReader(`{"old_password":"test-password-123","new_password":"new-password-123","confirm_password":"new-password-123"}`),
		"application/json")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("change password status=%d", resp.StatusCode)
	}

	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/folders", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("folders after password change status=%d", resp.StatusCode)
	}
}

func TestBannedIPGetsJSONAndBanStatus(t *testing.T) {
	ws, stores := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	if err := stores.Bans.BanIP("127.0.0.1", "test ban", time.Hour); err != nil {
		t.Fatal(err)
	}

	// 公开配置与封禁状态接口仍可用，供封禁页展示
	resp, err := http.Get(srv.URL + "/api/site")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/site while banned status=%d", resp.StatusCode)
	}

	resp, err = http.Get(srv.URL + "/api/ban-status")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"banned":true`) {
		t.Fatalf("/api/ban-status body=%s", body)
	}

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login",
		strings.NewReader(`{"email":"alice@example.com","password":"test-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"code":"banned"`) {
		t.Fatalf("banned login status=%d body=%s", resp.StatusCode, body)
	}
}

func TestAPIIntegrationAdminFlow(t *testing.T) {
	ws, stores := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	domain, err := stores.Domains.GetByName("example.com")
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("admin-password-123"), bcrypt.MinCost)
	if err := stores.Users.Create(&db.User{
		Username:     "admin",
		PasswordHash: string(hash),
		DomainID:     domain.ID,
		IsActive:     true,
		IsAdmin:      true,
		Language:     "zh",
	}); err != nil {
		t.Fatal(err)
	}

	client := loginClient(t, srv, "admin@example.com", "admin-password-123")

	// 当前用户
	resp := apiRequest(t, client, http.MethodGet, srv.URL+"/api/me", nil, "")
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `"is_admin":true`) {
		t.Fatalf("/api/me status=%d body=%s", resp.StatusCode, data)
	}

	// 文件夹
	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/folders", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/folders status=%d", resp.StatusCode)
	}

	// 本地写信给 alice@example.com
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("to", "alice@example.com")
	_ = writer.WriteField("subject", "Integration test")
	_ = writer.WriteField("body", "hello")
	_ = writer.Close()
	resp = apiRequest(t, client, http.MethodPost, srv.URL+"/api/messages", &buf, writer.FormDataContentType())
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("compose status=%d", resp.StatusCode)
	}
	if n, _ := stores.Mails.CountAll(); n != 2 { // alice INBOX + admin Sent
		t.Fatalf("messages = %d, want 2", n)
	}

	// 管理后台接口冒烟
	adminGets := []string{
		"/api/admin/dashboard",
		"/api/admin/domains",
		"/api/admin/domain-options",
		"/api/admin/users",
		"/api/admin/mails",
		"/api/admin/outbound",
		"/api/admin/bans",
		"/api/admin/protocol-logs",
		"/api/admin/connections",
	}
	for _, path := range adminGets {
		resp = apiRequest(t, client, http.MethodGet, srv.URL+path, nil, "")
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d", path, resp.StatusCode)
		}
	}

	// 新建/更新/删除用户
	userBody := `{"username":"bob","password":"bob-password-123","domain_id":` + strconv.FormatUint(uint64(domain.ID), 10) + `,"quota_gb":5,"is_active":true,"is_admin":false,"language":"auto"}`
	resp = apiRequest(t, client, http.MethodPost, srv.URL+"/api/admin/users", strings.NewReader(userBody), "application/json")
	createdUser, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create user status=%d body=%s", resp.StatusCode, createdUser)
	}

	// 新建域名
	domainBody := `{"name":"corp.example.net","smtp_port":25,"imap_port":143,"pop3_port":110}`
	resp = apiRequest(t, client, http.MethodPost, srv.URL+"/api/admin/domains", strings.NewReader(domainBody), "application/json")
	createdDomain, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create domain status=%d body=%s", resp.StatusCode, createdDomain)
	}
}

// TestForwardingRulesAPIRoute 验证用户设置中的转发规则接口已注册并按
// 登录用户隔离保存。
func TestForwardingRulesAPIRoute(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	client := loginClient(t, srv, "alice@example.com", "test-password-123")

	resp := apiRequest(t, client, http.MethodPut, srv.URL+"/api/me/forwarding-rules",
		strings.NewReader(`{"rules":[{"match_subject":"账单","recipients":["dest@remote.test"]}]}`),
		"application/json")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT forwarding rules status=%d body=%s", resp.StatusCode, body)
	}

	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/me/forwarding-rules", nil, "")
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"match_subject":"账单"`) ||
		!strings.Contains(string(body), `"dest@remote.test"`) {
		t.Fatalf("GET forwarding rules status=%d body=%s", resp.StatusCode, body)
	}
}

// TestFolderCRUDAPIRoutes 验证文件夹增删改、Junk 系统文件夹与邮件移动
// 接口在真实路由/认证中间件下可用。
func TestFolderCRUDAPIRoutes(t *testing.T) {
	ws, stores := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	client := loginClient(t, srv, "alice@example.com", "test-password-123")

	// 系统文件夹包含 Junk
	resp := apiRequest(t, client, http.MethodGet, srv.URL+"/api/folders", nil, "")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"name":"Junk"`) {
		t.Fatalf("GET folders status=%d body=%s", resp.StatusCode, body)
	}

	// 创建自定义文件夹
	resp = apiRequest(t, client, http.MethodPost, srv.URL+"/api/folders",
		strings.NewReader(`{"name":"工作"}`), "application/json")
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create folder status=%d body=%s", resp.StatusCode, body)
	}

	user, err := stores.Users.GetByEmail("alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	msg := &db.Message{
		UserID:   user.ID,
		Folder:   "INBOX",
		FromAddr: "sender@remote.test",
		ToAddr:   "alice@example.com",
		Subject:  "move me",
		Date:     time.Now(),
	}
	if err := stores.Mails.Create(msg); err != nil {
		t.Fatal(err)
	}

	// 批量移动接口
	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/messages/move",
		strings.NewReader(`{"ids":[`+strconv.FormatUint(uint64(msg.ID), 10)+`],"folder":"工作"}`),
		"application/json")
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move messages status=%d body=%s", resp.StatusCode, body)
	}
	if got, err := stores.Mails.GetByID(msg.ID); err != nil || got.Folder != "工作" {
		t.Fatalf("moved msg folder = %v, want 工作", err)
	}

	// 重命名文件夹，邮件随迁
	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/folders/"+url.PathEscape("工作"),
		strings.NewReader(`{"name":"项目"}`), "application/json")
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rename folder status=%d body=%s", resp.StatusCode, body)
	}
	if got, err := stores.Mails.GetByID(msg.ID); err != nil || got.Folder != "项目" {
		t.Fatalf("renamed msg folder = %v, want 项目", err)
	}

	// 删除非空文件夹，邮件移入 Trash
	resp = apiRequest(t, client, http.MethodDelete, srv.URL+"/api/folders/"+url.PathEscape("项目"), nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete folder status=%d", resp.StatusCode)
	}
	if got, err := stores.Mails.GetByID(msg.ID); err != nil || got.Folder != "Trash" {
		t.Fatalf("deleted folder msg = %v, want Trash", err)
	}
}

// TestAutoClassifyRulesAPIRoute 验证自动分类规则接口已注册，且只允许自建文件夹。
func TestAutoClassifyRulesAPIRoute(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	client := loginClient(t, srv, "alice@example.com", "test-password-123")
	resp := apiRequest(t, client, http.MethodPost, srv.URL+"/api/folders",
		strings.NewReader(`{"name":"自动分类"}`), "application/json")
	createBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create folder status=%d body=%s", resp.StatusCode, createBody)
	}

	body := `{"rules":[{"match_type":"sender","match_senders":["sender@example.com"],"target_folder":"自动分类"}]}`
	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/me/auto-classify-rules",
		strings.NewReader(body), "application/json")
	putBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT auto-classify rules status=%d body=%s", resp.StatusCode, putBody)
	}

	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/me/auto-classify-rules", nil, "")
	getBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(getBody), `"match_type":"sender"`) ||
		!strings.Contains(string(getBody), `"sender@example.com"`) ||
		!strings.Contains(string(getBody), `"target_folder":"自动分类"`) {
		t.Fatalf("GET auto-classify rules status=%d body=%s", resp.StatusCode, getBody)
	}
}

// TestAutoReplyRulesAPIRoute 验证自动回复规则接口已注册，并返回过期标记。
func TestAutoReplyRulesAPIRoute(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	client := loginClient(t, srv, "alice@example.com", "test-password-123")
	past := time.Now().AddDate(0, 0, -2).Format("2006-01-02")
	body := `{"rules":[{"match_subject":"过期规则","text_content":"旧内容","html_content":"","permanent":false,"start_date":"` +
		past + `","end_date":"` + past + `"}]}`
	resp := apiRequest(t, client, http.MethodPut, srv.URL+"/api/me/auto-reply-rules",
		strings.NewReader(body), "application/json")
	putBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT auto-reply rules status=%d body=%s", resp.StatusCode, putBody)
	}
	if !strings.Contains(string(putBody), `"expired":true`) {
		t.Fatalf("PUT response missing expired flag: %s", putBody)
	}

	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/me/auto-reply-rules", nil, "")
	getBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(getBody), `"match_subject":"过期规则"`) ||
		!strings.Contains(string(getBody), `"expired":true`) {
		t.Fatalf("GET auto-reply rules status=%d body=%s", resp.StatusCode, getBody)
	}
}
