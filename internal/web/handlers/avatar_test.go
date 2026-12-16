package handlers

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"mail_go/config"
	"mail_go/internal/avatar"
	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newAvatarTestPlatform(t *testing.T) (*AvatarHandler, *AuthHandler, *store.Stores) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.AutoMigrate(&db.AvatarSetting{}, &db.User{}, &db.Domain{}); err != nil {
		t.Fatal(err)
	}
	stores := store.NewStores(gdb)
	return NewAvatarHandler(stores), NewAuthHandler(stores, config.AuthConfig{}, config.BanConfig{MaxFailAttempts: 5, BanDurationMin: 30}, "Asia/Shanghai"), stores
}

func newAvatarTestRouter(avatarHandler *AvatarHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("lang", "zh")
		c.Next()
	})
	r.GET("/api/admin/avatar-settings", avatarHandler.GetSettings)
	r.PUT("/api/admin/avatar-settings", avatarHandler.UpdateSettings)
	r.GET("/api/avatar", avatarHandler.Proxy)
	r.GET("/api/site", func(c *gin.Context) {
		avatarHandlerAuth := NewAuthHandler(avatarHandler.stores, config.AuthConfig{}, config.BanConfig{}, "Asia/Shanghai")
		avatarHandlerAuth.SiteConfig(c)
	})
	return r
}

func testAvatarPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{G: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeJSONMap(t *testing.T, body []byte) map[string]interface{} {
	t.Helper()
	var out map[string]interface{}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode json: %v body=%s", err, body)
	}
	return out
}

func TestAvatarSettingsAPIAndSiteConfig(t *testing.T) {
	avatarHandler, _, _ := newAvatarTestPlatform(t)
	r := newAvatarTestRouter(avatarHandler)

	w := sendJSON(r, http.MethodGet, "/api/admin/avatar-settings", "")
	if w.Code != http.StatusOK {
		t.Fatalf("get status = %d body=%s", w.Code, w.Body.String())
	}
	data := decodeJSONMap(t, w.Body.Bytes())
	if data["enabled"] != false || data["proxy"] != false || data["url_template"] != avatar.DefaultURLTemplate {
		t.Fatalf("unexpected defaults: %s", w.Body.String())
	}

	// 默认 /api/site 返回关闭状态
	w = sendJSON(r, http.MethodGet, "/api/site", "")
	if w.Code != http.StatusOK {
		t.Fatalf("site status = %d", w.Code)
	}
	site := decodeJSONMap(t, w.Body.Bytes())
	av, ok := site["avatar"].(map[string]interface{})
	if !ok || av["enabled"] != false || av["url_template"] != avatar.DefaultURLTemplate {
		t.Fatalf("unexpected site avatar config: %s", w.Body.String())
	}

	// 更新配置
	w = sendJSON(r, http.MethodPut, "/api/admin/avatar-settings",
		`{"enabled":true,"proxy":true,"url_template":"https://cdn.example.com/{hash}?s={size}"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update status = %d body=%s", w.Code, w.Body.String())
	}
	data = decodeJSONMap(t, w.Body.Bytes())
	if data["enabled"] != true || data["proxy"] != true || data["url_template"] != "https://cdn.example.com/{hash}?s={size}" {
		t.Fatalf("unexpected updated settings: %s", w.Body.String())
	}

	w = sendJSON(r, http.MethodGet, "/api/site", "")
	site = decodeJSONMap(t, w.Body.Bytes())
	av = site["avatar"].(map[string]interface{})
	if av["enabled"] != true || av["proxy"] != true {
		t.Fatalf("site config not updated: %s", w.Body.String())
	}
}

func TestAvatarSettingsValidation(t *testing.T) {
	avatarHandler, _, _ := newAvatarTestPlatform(t)
	r := newAvatarTestRouter(avatarHandler)

	cases := []string{
		`{}`,
		`{"url_template":""}`,
		`{"url_template":"ftp://example.com/{hash}"}`,
		`{"url_template":"https://example.com/no-placeholder"}`,
		`not-json`,
	}
	for _, body := range cases {
		w := sendJSON(r, http.MethodPut, "/api/admin/avatar-settings", body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body %q status = %d, want 400 (resp=%s)", body, w.Code, w.Body.String())
		}
	}
}

func TestAvatarProxy(t *testing.T) {
	avatarHandler, _, stores := newAvatarTestPlatform(t)
	r := newAvatarTestRouter(avatarHandler)
	pngData := testAvatarPNG(t)

	var hits int32
	var gotPath, gotQuery string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		atomic.AddInt32(&hits, 1)
		gotPath = req.URL.Path
		gotQuery = req.URL.RawQuery
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData)
	}))
	defer upstream.Close()

	// 未开启代理时返回 404
	if w := sendJSON(r, http.MethodGet, "/api/avatar?email=user@example.com&size=64", ""); w.Code != http.StatusNotFound {
		t.Fatalf("disabled proxy status = %d, want 404", w.Code)
	}

	enabled, proxy := true, true
	tpl := upstream.URL + "/avatar/{hash}?s={size}"
	if _, err := stores.Avatar.UpdateSettings(&enabled, &tpl, &proxy); err != nil {
		t.Fatal(err)
	}

	w := sendJSON(r, http.MethodGet, "/api/avatar?email=User@Example.com&size=48", "")
	if w.Code != http.StatusOK {
		t.Fatalf("proxy status = %d body=%s", w.Code, w.Body.String())
	}
	if !bytes.Equal(w.Body.Bytes(), pngData) {
		t.Fatal("proxy body mismatch")
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("content type = %q", ct)
	}
	if !strings.Contains(w.Header().Get("Cache-Control"), "private") {
		t.Fatalf("cache-control = %q", w.Header().Get("Cache-Control"))
	}
	wantHash := avatar.HashEmail("user@example.com")
	if gotPath != "/avatar/"+wantHash {
		t.Fatalf("upstream path = %q, want /avatar/%s", gotPath, wantHash)
	}
	if gotQuery != "s=48" {
		t.Fatalf("upstream query = %q, want s=48", gotQuery)
	}

	// 再次请求命中缓存，不再访问上游
	w = sendJSON(r, http.MethodGet, "/api/avatar?email=user@example.com&size=48", "")
	if w.Code != http.StatusOK {
		t.Fatalf("cached proxy status = %d", w.Code)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("upstream hits = %d, want 1", got)
	}

	// 缺少 email 返回 400
	if w := sendJSON(r, http.MethodGet, "/api/avatar", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("missing email status = %d, want 400", w.Code)
	}
}

func TestAvatarProxyFallbackWhenMissing(t *testing.T) {
	avatarHandler, _, stores := newAvatarTestPlatform(t)
	r := newAvatarTestRouter(avatarHandler)

	var hits int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	enabled, proxy := true, true
	tpl := upstream.URL + "/avatar/{hash}?s={size}"
	if _, err := stores.Avatar.UpdateSettings(&enabled, &tpl, &proxy); err != nil {
		t.Fatal(err)
	}

	var firstBody []byte
	for i := 0; i < 2; i++ {
		w := sendJSON(r, http.MethodGet, "/api/avatar?email=none@example.com&size=48", "")
		if w.Code != http.StatusOK {
			t.Fatalf("fallback status = %d body=%s", w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); ct != "image/png" {
			t.Fatalf("fallback content type = %q, want image/png", ct)
		}
		if !strings.Contains(w.Header().Get("Cache-Control"), "private") {
			t.Fatalf("fallback cache-control = %q", w.Header().Get("Cache-Control"))
		}
		decoded, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
		if err != nil {
			t.Fatalf("decode fallback png: %v", err)
		}
		if bounds := decoded.Bounds(); bounds.Dx() != 48 || bounds.Dy() != 48 {
			t.Fatalf("fallback bounds = %v, want 48x48", bounds)
		}
		if i == 0 {
			firstBody = append([]byte(nil), w.Body.Bytes()...)
		} else if !bytes.Equal(firstBody, w.Body.Bytes()) {
			t.Fatal("fallback avatar should be deterministic")
		}
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("upstream hits = %d, want 1 (404 should be negatively cached)", got)
	}
}

func TestAvatarProxyFallbackWhenUpstreamFails(t *testing.T) {
	avatarHandler, _, stores := newAvatarTestPlatform(t)
	r := newAvatarTestRouter(avatarHandler)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()

	enabled, proxy := true, true
	tpl := upstream.URL + "/avatar/{hash}?s={size}"
	if _, err := stores.Avatar.UpdateSettings(&enabled, &tpl, &proxy); err != nil {
		t.Fatal(err)
	}

	w := sendJSON(r, http.MethodGet, "/api/avatar?email=user@example.com&size=64", "")
	if w.Code != http.StatusOK {
		t.Fatalf("fallback status = %d body=%s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("fallback content type = %q, want image/png", ct)
	}
	if _, err := png.Decode(bytes.NewReader(w.Body.Bytes())); err != nil {
		t.Fatalf("decode fallback png: %v", err)
	}
}

func TestAvatarProxyDisabledWhenMasterOff(t *testing.T) {
	avatarHandler, _, stores := newAvatarTestPlatform(t)
	r := newAvatarTestRouter(avatarHandler)
	pngData := testAvatarPNG(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write(pngData)
	}))
	defer upstream.Close()

	enabled, proxy := false, true
	tpl := upstream.URL + "/{hash}"
	if _, err := stores.Avatar.UpdateSettings(&enabled, &tpl, &proxy); err != nil {
		t.Fatal(err)
	}
	if w := sendJSON(r, http.MethodGet, "/api/avatar?email=user@example.com", ""); w.Code != http.StatusNotFound {
		t.Fatalf("master-off status = %d, want 404", w.Code)
	}
}
