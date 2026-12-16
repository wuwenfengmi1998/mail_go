package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mail_go/config"
	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newSignatureTestRouter(t *testing.T) (*gin.Engine, *store.Stores, *db.User) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}); err != nil {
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
	h := NewAuthHandler(stores, config.AuthConfig{}, config.BanConfig{}, "UTC")
	r.Use(func(c *gin.Context) {
		c.Set("userID", loaded.ID)
		c.Set("currentUser", loaded)
		c.Set("lang", "zh")
		c.Next()
	})
	r.PUT("/api/me/signature", h.UpdateSignature)
	r.GET("/api/me", h.Me)
	return r, stores, loaded
}

func doSignatureJSON(t *testing.T, r *gin.Engine, method, path, signature string) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	if method != http.MethodGet {
		var err error
		body, err = json.Marshal(map[string]string{"signature": signature})
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestUpdateSignatureSaveAndClear(t *testing.T) {
	r, stores, loaded := newSignatureTestRouter(t)

	sig := `  <p>Alice<br><img src="data:image/png;base64,AAAA"></p>  `
	w := doSignatureJSON(t, r, http.MethodPut, "/api/me/signature", sig)
	if w.Code != http.StatusNoContent {
		t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
	}
	saved, err := stores.Users.GetByID(loaded.ID)
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	want := `<p>Alice<br><img src="data:image/png;base64,AAAA"></p>`
	if saved.Signature != want {
		t.Fatalf("signature = %q, want %q", saved.Signature, want)
	}

	w = doSignatureJSON(t, r, http.MethodGet, "/api/me", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/me status = %d: %s", w.Code, w.Body.String())
	}
	var me struct {
		Signature string `json:"signature"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode /api/me: %v", err)
	}
	if me.Signature != want {
		t.Fatalf("/api/me signature = %q, want %q", me.Signature, want)
	}

	// 空富文本结构（Quill 空内容）保存为空串，即清除签名。
	w = doSignatureJSON(t, r, http.MethodPut, "/api/me/signature", "<p><br></p>")
	if w.Code != http.StatusNoContent {
		t.Fatalf("clear status = %d: %s", w.Code, w.Body.String())
	}
	saved, err = stores.Users.GetByID(loaded.ID)
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if saved.Signature != "" {
		t.Fatalf("cleared signature = %q, want empty", saved.Signature)
	}

	// 仅含图片的签名应视为有效内容。
	imageOnly := `<p><img src="data:image/png;base64,BBBB"></p>`
	w = doSignatureJSON(t, r, http.MethodPut, "/api/me/signature", imageOnly)
	if w.Code != http.StatusNoContent {
		t.Fatalf("image-only status = %d: %s", w.Code, w.Body.String())
	}
	saved, err = stores.Users.GetByID(loaded.ID)
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if saved.Signature != imageOnly {
		t.Fatalf("image-only signature = %q, want %q", saved.Signature, imageOnly)
	}
}

func TestUpdateSignatureRejectsOversizedValue(t *testing.T) {
	r, stores, loaded := newSignatureTestRouter(t)

	w := doSignatureJSON(t, r, http.MethodPut, "/api/me/signature", "<p>keep</p>")
	if w.Code != http.StatusNoContent {
		t.Fatalf("initial PUT status = %d", w.Code)
	}
	tooLong := strings.Repeat("a", maxSignatureBytes+1)
	w = doSignatureJSON(t, r, http.MethodPut, "/api/me/signature", tooLong)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("oversized PUT status = %d, want 400", w.Code)
	}
	saved, err := stores.Users.GetByID(loaded.ID)
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if saved.Signature != "<p>keep</p>" {
		t.Fatalf("signature changed after oversized request: %q", saved.Signature)
	}
}

func TestAdminUserDTOOmitsSignature(t *testing.T) {
	dto := toAdminUserDTO(&db.User{
		Username:  "alice",
		Signature: "<p>secret signature</p>",
		Domain:    db.Domain{Name: "example.com"},
	})
	if dto.Signature != "" {
		t.Fatalf("admin DTO signature = %q, want empty", dto.Signature)
	}
}
