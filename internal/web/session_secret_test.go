package web

// P0 回归测试：验证会话 cookie 由配置中的 secret_key 签名，
// 且旧版硬编码密钥（源码公开，视为已泄露）无法再伪造有效会话。

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mail_go/config"
	"mail_go/internal/connhub"
	"mail_go/internal/db"
	"mail_go/internal/events"
	"mail_go/internal/storage"
	"mail_go/internal/store"
	"mail_go/internal/websession"

	"github.com/gorilla/securecookie"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newTestStores(t *testing.T) (*store.Stores, *gorm.DB) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}, &db.BanEntry{}, &db.OutboundMessage{}, &db.ProtocolLog{}, &db.Mailbox{}, &db.MailboxState{}, &db.ForwardingRule{}, &db.AutoReplyRule{}, &db.AutoClassifyRule{}, &db.WebSession{}, &db.DavCollection{}, &db.DavResource{}, &db.DavChange{}, &db.DavCollectedState{}, &db.CalendarInviteResponse{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store.NewStores(gdb), gdb
}

func newTestWebServer(t *testing.T, secretKey string) (*WebServer, *store.Stores) {
	t.Helper()
	ws, stores, _ := newTestWebServerWithDB(t, secretKey)
	return ws, stores
}

func newTestWebServerWithDB(t *testing.T, secretKey string) (*WebServer, *store.Stores, *gorm.DB) {
	t.Helper()

	stores, gdb := newTestStores(t)

	domain := &db.Domain{Name: "example.com", SmtpPort: 25, ImapPort: 143, Pop3Port: 110}
	if err := stores.Domains.Create(domain); err != nil {
		t.Fatalf("create domain: %v", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password-123"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.Users.Create(&db.User{
		Username:     "alice",
		PasswordHash: string(hash),
		DomainID:     domain.ID,
		IsActive:     true,
	}); err != nil {
		t.Fatalf("create user: %v", err)
	}

	baseDir := t.TempDir()
	attStorage := storage.NewAttachmentStorage(filepath.Join(baseDir, "attachments"))
	cfg := config.WebConfig{Addr: "127.0.0.1:0", SecretKey: secretKey, CookieSecure: true}

	ws, err := NewWebServer(cfg, stores, attStorage, config.StorageConfig{BaseDir: baseDir},
		config.AuthConfig{}, config.BanConfig{MaxFailAttempts: 100}, config.CaddyConfig{}, nil, connhub.New(), nil, events.NewHub(), "example.com")
	if err != nil {
		t.Fatalf("NewWebServer: %v", err)
	}
	return ws, stores, gdb
}

func TestSessionSignedWithConfiguredSecretKey(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	// 登录成功 -> 返回会话 cookie
	loginReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login",
		strings.NewReader(`{"email":"alice@example.com","password":"test-password-123"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(loginReq)
	if err != nil {
		t.Fatalf("login request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d, want 200", resp.StatusCode)
	}
	var sessionCookie string
	for _, c := range resp.Cookies() {
		if c.Name == "mail_go_session" {
			sessionCookie = c.Value
			if !c.HttpOnly {
				t.Error("session cookie must be HttpOnly")
			}
			if !c.Secure {
				t.Error("session cookie must be Secure")
			}
			if c.SameSite != http.SameSiteStrictMode {
				t.Errorf("session cookie SameSite = %v, want Strict", c.SameSite)
			}
		}
	}
	if sessionCookie == "" {
		t.Fatal("login should set mail_go_session cookie")
	}

	// 合法会话可以访问受保护 API
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/me", nil)
	req.AddCookie(&http.Cookie{Name: "mail_go_session", Value: sessionCookie})
	resp2, err := client.Do(req)
	if err != nil {
		t.Fatalf("me request: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("/api/me with valid session: status = %d, want 200", resp2.StatusCode)
	}
}

func TestLegacyHardcodedKeyCannotForgeSession(t *testing.T) {
	// 服务端使用随机生成的新密钥
	ws, _ := newTestWebServer(t, "9f8e7d6c5b4a39281706f5e4d3c2b1a09f8e7d6c5b4a39281706f5e4d3c2b1a0")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	// 攻击者用旧硬编码密钥（源码中公开）伪造管理员会话
	forger := securecookie.New([]byte(config.InsecureLegacySecretKey), nil)
	forged, err := forger.Encode("mail_go_session", map[interface{}]interface{}{
		"userID":    uint(1),
		"userEmail": "admin@example.com",
		"isAdmin":   true,
	})
	if err != nil {
		t.Fatalf("forge cookie: %v", err)
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/me", nil)
	req.AddCookie(&http.Cookie{Name: "mail_go_session", Value: forged})
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request with forged cookie: %v", err)
	}
	defer resp.Body.Close()

	// 签名校验失败 -> 未认证 401
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("forged legacy-key session must be rejected: status = %d, want 401", resp.StatusCode)
	}
}

func TestNewWebServerRejectsBadSecretKeys(t *testing.T) {
	stores, _ := newTestStores(t)
	baseDir := t.TempDir()
	attStorage := storage.NewAttachmentStorage(filepath.Join(baseDir, "attachments"))

	cases := []struct {
		name string
		key  string
	}{
		{"empty", ""},
		{"legacy default", config.InsecureLegacySecretKey},
		{"too short", "short-key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewWebServer(config.WebConfig{Addr: "127.0.0.1:0", SecretKey: tc.key},
				stores, attStorage, config.StorageConfig{BaseDir: baseDir},
				config.AuthConfig{}, config.BanConfig{}, config.CaddyConfig{}, nil, connhub.New(), nil, events.NewHub(), "example.com")
			if err == nil {
				t.Fatalf("NewWebServer should reject secret key %q", tc.key)
			}
		})
	}
}

// encodeSessionCookie 用配置密钥伪造一个签名合法的会话 cookie。
// 仅用于测试会话治理逻辑（生产密钥不会泄露）。
func encodeSessionCookie(t *testing.T, secretKey string, values map[interface{}]interface{}) string {
	t.Helper()
	sc := securecookie.New([]byte(secretKey), nil)
	enc, err := sc.Encode("mail_go_session", values)
	if err != nil {
		t.Fatalf("encode session: %v", err)
	}
	return enc
}

// authCookieValues 构造 AuthMiddleware 可识别的最小会话内容。
func authCookieValues(userID uint, sessionID string) map[interface{}]interface{} {
	return map[interface{}]interface{}{
		"userID":             userID,
		"userEmail":          "alice@example.com",
		"isAdmin":            false,
		websession.CookieKey: sessionID,
	}
}

// createTestSession 直接写入一条服务端会话记录（绕过登录流程，用于
// 构造绝对过期/滑动续期等时间场景）。
func createTestSession(t *testing.T, gdb *gorm.DB, userID uint, loginAt, renewedAt, expiresAt time.Time) *db.WebSession {
	t.Helper()
	id, err := websession.NewID()
	if err != nil {
		t.Fatal(err)
	}
	sess := &db.WebSession{
		ID:        id,
		UserID:    userID,
		LoginAt:   loginAt,
		RenewedAt: renewedAt,
		ExpiresAt: expiresAt,
	}
	if err := gdb.Create(sess).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}
	return sess
}

// requestWithCookie 使用指定原始 cookie 发起请求，不自动跳转。
func requestWithCookie(t *testing.T, method, url, cookie string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	req.AddCookie(&http.Cookie{Name: "mail_go_session", Value: cookie})
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	return resp
}

// P3 #16：会话绝对过期（7 天）后强制重新登录；即使最近刚续期也不行。
func TestSessionAbsoluteExpiryForcesRelogin(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	ws, _, gdb := newTestWebServerWithDB(t, key)
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	now := time.Now()
	sess := createTestSession(t, gdb, 1,
		now.Add(-8*24*time.Hour), // 首次登录 8 天前
		now.Add(-time.Hour),      // 刚续期过
		now.Add(-24*time.Hour),   // 绝对过期时间已过
	)
	cookie := encodeSessionCookie(t, key, authCookieValues(1, sess.ID))

	resp := requestWithCookie(t, http.MethodGet, srv.URL+"/api/me", cookie)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired session should be rejected with 401, got %d", resp.StatusCode)
	}
	if _, err := ws.stores.WebSessions.Get(sess.ID); err == nil {
		t.Fatal("expired session row should be deleted")
	}
}

// P3 #16：未过期会话（含滑动续期窗口内）正常访问。
func TestSessionWithinExpiryWorks(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	ws, _, gdb := newTestWebServerWithDB(t, key)
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	now := time.Now()
	sess := createTestSession(t, gdb, 1,
		now.Add(-time.Hour),
		now.Add(-time.Hour),
		now.Add(6*24*time.Hour),
	)
	cookie := encodeSessionCookie(t, key, authCookieValues(1, sess.ID))

	resp := requestWithCookie(t, http.MethodGet, srv.URL+"/api/me", cookie)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fresh session should access /api/me, got %d", resp.StatusCode)
	}
}

// 滑动续期只能更新 renewedAt，不能改写 loginAt/expiresAt。
func TestSessionSlidingRenewalKeepsAbsoluteExpiry(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	ws, _, gdb := newTestWebServerWithDB(t, key)
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	now := time.Now()
	loginAt := now.Add(-2 * 24 * time.Hour)
	expiresAt := loginAt.Add(websession.AbsoluteMaxAge)
	renewedAt := now.Add(-13 * time.Hour)
	sess := createTestSession(t, gdb, 1, loginAt, renewedAt, expiresAt)

	cookie := encodeSessionCookie(t, key, authCookieValues(1, sess.ID))
	resp := requestWithCookie(t, http.MethodGet, srv.URL+"/api/me", cookie)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("active session should access /api/me, got %d", resp.StatusCode)
	}

	var got db.WebSession
	if err := gdb.Where("id = ?", sess.ID).First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.LoginAt.Sub(loginAt).Abs() > time.Second {
		t.Fatalf("loginAt changed by renewal: %v -> %v", loginAt, got.LoginAt)
	}
	if got.ExpiresAt.Sub(expiresAt).Abs() > time.Second {
		t.Fatalf("expiresAt changed by renewal: %v -> %v", expiresAt, got.ExpiresAt)
	}
	if !got.RenewedAt.After(renewedAt) {
		t.Fatalf("renewedAt not updated: %v -> %v", renewedAt, got.RenewedAt)
	}
}

// 旧版没有 sessionID 的 cookie 必须被拒绝，不能靠 loginAt 继续使用。
func TestSessionWithoutServerIDRejected(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	ws, _ := newTestWebServer(t, key)
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	cookie := encodeSessionCookie(t, key, map[interface{}]interface{}{
		"userID":    uint(1),
		"userEmail": "alice@example.com",
		"isAdmin":   false,
	})
	resp := requestWithCookie(t, http.MethodGet, srv.URL+"/api/me", cookie)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("cookie without sessionID should be rejected, got %d", resp.StatusCode)
	}
}

// 退出后复用被复制出去的旧 cookie 必须失效。
func TestLogoutRevokesCopiedSession(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	ws, _, _ := newTestWebServerWithDB(t, key)
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	client := loginClient(t, srv, "alice@example.com", "test-password-123")
	u, _ := url.Parse(srv.URL)
	var copied string
	for _, c := range client.Jar.Cookies(u) {
		if c.Name == "mail_go_session" {
			copied = c.Value
		}
	}
	if copied == "" {
		t.Fatal("login should set session cookie")
	}

	resp := apiRequest(t, client, http.MethodPost, srv.URL+"/api/auth/logout", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", resp.StatusCode)
	}

	resp = requestWithCookie(t, http.MethodGet, srv.URL+"/api/me", copied)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("copied cookie should be revoked after logout, got %d", resp.StatusCode)
	}
}

// 改密后其他浏览器/被复制的旧 cookie 失效，当前浏览器换发新会话仍可用。
func TestPasswordChangeRevokesOldSessions(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	ws, _, _ := newTestWebServerWithDB(t, key)
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	clientA := loginClient(t, srv, "alice@example.com", "test-password-123")
	clientB := loginClient(t, srv, "alice@example.com", "test-password-123")

	u, _ := url.Parse(srv.URL)
	var oldA string
	for _, c := range clientA.Jar.Cookies(u) {
		if c.Name == "mail_go_session" {
			oldA = c.Value
		}
	}
	if oldA == "" {
		t.Fatal("login should set session cookie")
	}

	resp := apiRequest(t, clientA, http.MethodPut, srv.URL+"/api/me/password",
		strings.NewReader(`{"old_password":"test-password-123","new_password":"new-password-123","confirm_password":"new-password-123"}`),
		"application/json")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("change password status = %d, want 204", resp.StatusCode)
	}

	resp = apiRequest(t, clientB, http.MethodGet, srv.URL+"/api/me", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("other session should be revoked, got %d", resp.StatusCode)
	}

	resp = apiRequest(t, clientA, http.MethodGet, srv.URL+"/api/me", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("current browser should keep working with rotated session, got %d", resp.StatusCode)
	}

	resp = requestWithCookie(t, http.MethodGet, srv.URL+"/api/me", oldA)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old copied cookie should be revoked after password change, got %d", resp.StatusCode)
	}
}
