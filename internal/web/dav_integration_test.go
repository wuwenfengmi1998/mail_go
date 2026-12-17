package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDAVWellKnownAndWebRoutes(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewTLSServer(ws.Handler())
	defer srv.Close()

	client := srv.Client()
	noRedirect := &http.Client{Transport: client.Transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	for _, tc := range []struct {
		path, location string
	}{
		{"/.well-known/caldav", "/dav/cal/"},
		{"/.well-known/carddav", "/dav/card/"},
	} {
		resp, err := noRedirect.Get(srv.URL + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMovedPermanently || resp.Header.Get("Location") != tc.location {
			t.Fatalf("GET %s -> status=%d location=%q, want 301 %s", tc.path, resp.StatusCode, resp.Header.Get("Location"), tc.location)
		}
	}

	// 无凭证访问 DAV 路由返回 401（不会被 SPA 回退吞掉）
	req, _ := http.NewRequest("PROPFIND", srv.URL+"/dav/cal/", nil)
	req.Header.Set("Depth", "0")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated PROPFIND status=%d, want 401", resp.StatusCode)
	}

	// 登录用户的 PROPFIND 发现 principal
	req, _ = http.NewRequest("PROPFIND", srv.URL+"/dav/cal/", strings.NewReader(
		`<?xml version="1.0"?><D:propfind xmlns:D="DAV:"><D:prop><D:current-user-principal/></D:prop></D:propfind>`))
	req.Header.Set("Content-Type", "application/xml")
	req.Header.Set("Depth", "0")
	req.SetBasicAuth("alice@example.com", "test-password-123")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus || !strings.Contains(string(body), "/dav/cal/alice@example.com/") {
		t.Fatalf("PROPFIND status=%d body=%s", resp.StatusCode, body)
	}

	// PUT 事件，验证 Gin 路由与 SecurityHeaders 不影响 WebDAV 方法
	event := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\nBEGIN:VEVENT\r\nUID:web-evt\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260102T100000Z\r\nDTEND:20260102T110000Z\r\nSUMMARY:Web Event\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	req, _ = http.NewRequest(http.MethodPut, srv.URL+"/dav/cal/alice@example.com/calendars/default/web.ics", strings.NewReader(event))
	req.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	req.SetBasicAuth("alice@example.com", "test-password-123")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT status=%d body=%s", resp.StatusCode, body)
	}

	// GET 读回
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/dav/cal/alice@example.com/calendars/default/web.ics", nil)
	req.SetBasicAuth("alice@example.com", "test-password-123")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "SUMMARY:Web Event") {
		t.Fatalf("GET status=%d body=%s", resp.StatusCode, body)
	}
}
