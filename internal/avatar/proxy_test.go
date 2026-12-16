package avatar

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFetcherSuccessAndCache(t *testing.T) {
	data := testPNG(t)
	var hits int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(data)
	}))
	defer upstream.Close()

	f := NewFetcher()
	for i := 0; i < 2; i++ {
		img, err := f.Fetch(context.Background(), upstream.URL+"/avatar.png")
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		if img.ContentType != "image/png" {
			t.Fatalf("content type = %q", img.ContentType)
		}
		if !bytes.Equal(img.Data, data) {
			t.Fatal("fetched data mismatch")
		}
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("upstream hits = %d, want 1 (second should hit cache)", got)
	}
}

func TestFetcherRejectsNonImageAndLarge(t *testing.T) {
	f := NewFetcher()

	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png") // 声明为图片但内容为 HTML
		_, _ = w.Write([]byte("<html><script>alert(1)</script></html>"))
	}))
	defer htmlSrv.Close()
	if _, err := f.Fetch(context.Background(), htmlSrv.URL); err == nil {
		t.Fatal("non-image response should be rejected")
	}

	svgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	}))
	defer svgSrv.Close()
	if _, err := f.Fetch(context.Background(), svgSrv.URL); err == nil {
		t.Fatal("svg response should be rejected")
	}

	large := bytes.Repeat([]byte{0x89}, MaxImageBytes+10)
	pngHeader := testPNG(t)
	largeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(pngHeader)
		_, _ = w.Write(large)
	}))
	defer largeSrv.Close()
	if _, err := f.Fetch(context.Background(), largeSrv.URL); err == nil {
		t.Fatal("oversized response should be rejected")
	}

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer failSrv.Close()
	if _, err := f.Fetch(context.Background(), failSrv.URL); err == nil {
		t.Fatal("non-200 response should fail")
	}
}

func TestFetcherCachesNotFoundAndFailure(t *testing.T) {
	var notFoundHits, failureHits int32
	notFound := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&notFoundHits, 1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer notFound.Close()
	failure := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&failureHits, 1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer failure.Close()

	f := NewFetcher()
	for i := 0; i < 2; i++ {
		if _, err := f.Fetch(context.Background(), notFound.URL); !errors.Is(err, ErrNotFound) {
			t.Fatalf("not found fetch error = %v, want ErrNotFound", err)
		}
		if _, err := f.Fetch(context.Background(), failure.URL); err == nil {
			t.Fatal("failure fetch should return error")
		}
	}
	if got := atomic.LoadInt32(&notFoundHits); got != 1 {
		t.Fatalf("not found upstream hits = %d, want 1", got)
	}
	if got := atomic.LoadInt32(&failureHits); got != 1 {
		t.Fatalf("failure upstream hits = %d, want 1", got)
	}
}

func TestFetcherRejectsUnsupportedScheme(t *testing.T) {
	f := NewFetcher()
	if _, err := f.Fetch(context.Background(), "file:///etc/passwd"); err == nil {
		t.Fatal("file scheme should be rejected")
	}
	if _, err := f.Fetch(context.Background(), "/relative/{hash}"); err == nil {
		t.Fatal("relative url should be rejected")
	}
}
