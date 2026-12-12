package web

// 回归测试：内嵌 SPA 产物可访问，History 路由回退到 index.html，
// 且未知 API/静态文件不会误返回 HTML。

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestSPAFallbackAndAssets(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	if !ws.spaBuilt {
		t.Skip("前端产物未构建（internal/web/dist/index.html 不存在）")
	}
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	// 前端 History 路由回退
	resp, err := http.Get(srv.URL + "/folder/INBOX")
	if err != nil {
		t.Fatalf("GET /folder/INBOX: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SPA fallback status = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("SPA fallback content-type = %q, want text/html", resp.Header.Get("Content-Type"))
	}
	html := string(body)
	if !strings.Contains(html, `id="app"`) {
		t.Fatalf("SPA fallback should return index.html, got: %.120s", html)
	}

	// index.html 引用的 hashed assets 必须由 go:embed 正常提供
	match := regexp.MustCompile(`/assets/[^"' ]+\.js`).FindString(html)
	if match == "" {
		t.Fatal("index.html should reference a JS asset")
	}
	assetResp, err := http.Get(srv.URL + match)
	if err != nil {
		t.Fatalf("GET %s: %v", match, err)
	}
	assetBody, _ := io.ReadAll(assetResp.Body)
	assetResp.Body.Close()
	if assetResp.StatusCode != http.StatusOK || len(assetBody) < 100 {
		t.Fatalf("GET %s status=%d len=%d", match, assetResp.StatusCode, len(assetBody))
	}
	if !strings.Contains(assetResp.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("hashed asset should be cached immutably, got %q", assetResp.Header.Get("Cache-Control"))
	}

	// 未知 API 返回 JSON 404，而不是 index.html
	apiResp, err := http.Get(srv.URL + "/api/does-not-exist")
	if err != nil {
		t.Fatalf("GET /api/does-not-exist: %v", err)
	}
	apiResp.Body.Close()
	if apiResp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown API status = %d, want 404", apiResp.StatusCode)
	}

	// 带点号的自定义文件夹名也必须回退到 SPA（刷新页面不 404）
	dotResp, err := http.Get(srv.URL + "/folder/work.2026")
	if err != nil {
		t.Fatalf("GET /folder/work.2026: %v", err)
	}
	dotResp.Body.Close()
	if dotResp.StatusCode != http.StatusOK {
		t.Fatalf("dotted folder path status = %d, want 200", dotResp.StatusCode)
	}
}

func TestAPIAuthRequiresSession(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/me")
	if err != nil {
		t.Fatalf("GET /api/me: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/me status = %d, want 401", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), `"code":"unauthenticated"`) {
		t.Fatalf("unauthenticated response missing code: %s", body)
	}
}
