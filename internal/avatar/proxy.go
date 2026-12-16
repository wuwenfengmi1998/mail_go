package avatar

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	// MaxImageBytes 是单张代理头像允许的最大字节数（1 MiB）。
	MaxImageBytes = 1 << 20
	// FetchTimeout 是拉取上游头像的总超时。
	FetchTimeout = 5 * time.Second
	// CacheTTL 是内存缓存的默认有效期。
	CacheTTL = 24 * time.Hour
	// NotFoundCacheTTL 是上游返回 404 时的负缓存有效期，避免无头像邮箱重复请求上游。
	NotFoundCacheTTL = 6 * time.Hour
	// FailureCacheTTL 是其他抓取失败的负缓存有效期，用于快速降级到后台生成头像。
	FailureCacheTTL = 30 * time.Second
	// maxCacheEntries 是内存缓存的最大条目数。
	maxCacheEntries = 512
	// maxCacheBytes 是内存缓存的最大总字节数（32 MiB）。
	maxCacheBytes = 32 << 20
	// maxFailureEntries 是负缓存的最大条目数。
	maxFailureEntries = 512
	// maxRedirects 是允许跟随的最大重定向次数。
	maxRedirects = 3
)

// ErrNotFound 表示上游明确返回 404（邮箱未注册头像）。
var ErrNotFound = errors.New("avatar not found")

// allowedImageTypes 是允许代理转发并缓存的位图类型（不含 SVG，
// 避免同源返回可包含脚本的 XML 内容）。
var allowedImageTypes = map[string]bool{
	"image/jpeg":               true,
	"image/png":                true,
	"image/gif":                true,
	"image/webp":               true,
	"image/bmp":                true,
	"image/x-icon":             true,
	"image/vnd.microsoft.icon": true,
}

// CachedImage 是代理获取到的头像图片。
type CachedImage struct {
	Data        []byte
	ContentType string
}

type cacheEntry struct {
	image     CachedImage
	expiresAt time.Time
}

type failureEntry struct {
	err       error
	expiresAt time.Time
}

// Fetcher 负责拉取上游头像图片并做带容量上限的内存缓存。
type Fetcher struct {
	client *http.Client

	mu         sync.Mutex
	cache      map[string]cacheEntry
	failures   map[string]failureEntry
	totalBytes int
	now        func() time.Time
}

// NewFetcher 创建带超时、重定向上限与内存缓存的头像抓取器。
func NewFetcher() *Fetcher {
	return &Fetcher{
		client: &http.Client{
			Timeout: FetchTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > maxRedirects {
					return errors.New("too many redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return errors.New("unsupported redirect scheme")
				}
				return nil
			},
		},
		cache:    make(map[string]cacheEntry),
		failures: make(map[string]failureEntry),
		now:      time.Now,
	}
}

// Fetch 拉取 upstream 指向的头像图片；命中未过期缓存时直接返回。
func (f *Fetcher) Fetch(ctx context.Context, upstream string) (*CachedImage, error) {
	parsed, err := url.Parse(upstream)
	if err != nil {
		return nil, fmt.Errorf("invalid avatar url: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("unsupported avatar url scheme")
	}
	if parsed.Host == "" {
		return nil, errors.New("avatar url missing host")
	}

	now := f.now()
	if cached, ok := f.getCache(upstream, now); ok {
		return &cached, nil
	}
	if cachedErr := f.getFailure(upstream, now); cachedErr != nil {
		return nil, cachedErr
	}

	fail := func(err error) (*CachedImage, error) {
		if ctx.Err() == nil {
			f.setFailure(upstream, err, FailureCacheTTL, now)
		}
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "image/jpeg, image/png, image/gif, image/webp, image/bmp, image/x-icon")
	req.Header.Set("User-Agent", "MailGo-Avatar-Proxy/1.0")

	resp, err := f.client.Do(req)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound {
			notFoundErr := fmt.Errorf("%w: upstream status %d", ErrNotFound, resp.StatusCode)
			f.setFailure(upstream, notFoundErr, NotFoundCacheTTL, now)
			return nil, notFoundErr
		}
		return fail(fmt.Errorf("avatar upstream status %d", resp.StatusCode))
	}
	if resp.ContentLength > MaxImageBytes {
		return fail(errors.New("avatar response too large"))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxImageBytes+1))
	if err != nil {
		return fail(err)
	}
	if len(data) == 0 {
		return fail(errors.New("empty avatar response"))
	}
	if len(data) > MaxImageBytes {
		return fail(errors.New("avatar response too large"))
	}

	contentType := http.DetectContentType(data)
	if !allowedImageTypes[contentType] {
		return fail(fmt.Errorf("unsupported avatar content type %q", contentType))
	}

	image := CachedImage{Data: data, ContentType: contentType}
	f.putCache(upstream, image, now.Add(CacheTTL))
	return &image, nil
}

func (f *Fetcher) getFailure(key string, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.failures[key]
	if !ok {
		return nil
	}
	if !now.Before(entry.expiresAt) {
		delete(f.failures, key)
		return nil
	}
	return entry.err
}

func (f *Fetcher) setFailure(key string, err error, ttl time.Duration, now time.Time) {
	if ttl <= 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failures == nil {
		f.failures = make(map[string]failureEntry)
	}
	if _, exists := f.failures[key]; !exists && len(f.failures) >= maxFailureEntries {
		for k, entry := range f.failures {
			if !now.Before(entry.expiresAt) {
				delete(f.failures, k)
			}
		}
		for k := range f.failures {
			if len(f.failures) < maxFailureEntries {
				break
			}
			delete(f.failures, k)
		}
	}
	f.failures[key] = failureEntry{err: err, expiresAt: now.Add(ttl)}
}

func (f *Fetcher) getCache(key string, now time.Time) (CachedImage, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.cache[key]
	if !ok {
		return CachedImage{}, false
	}
	if !now.Before(entry.expiresAt) {
		delete(f.cache, key)
		f.totalBytes -= len(entry.image.Data)
		return CachedImage{}, false
	}
	return entry.image, true
}

func (f *Fetcher) putCache(key string, image CachedImage, expiresAt time.Time) {
	// 单张图片超过缓存总容量时放弃缓存。
	if len(image.Data) > maxCacheBytes {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if existing, ok := f.cache[key]; ok {
		f.totalBytes -= len(existing.image.Data)
		delete(f.cache, key)
	}

	now := f.now()
	// 先清理过期条目。
	for k, entry := range f.cache {
		if !now.Before(entry.expiresAt) {
			delete(f.cache, k)
			f.totalBytes -= len(entry.image.Data)
		}
	}
	// 超出条目数或总字节上限时淘汰最早过期的条目。
	for len(f.cache) >= maxCacheEntries || f.totalBytes+len(image.Data) > maxCacheBytes {
		var oldestKey string
		var oldestExpiry time.Time
		first := true
		for k, entry := range f.cache {
			if first || entry.expiresAt.Before(oldestExpiry) {
				oldestKey = k
				oldestExpiry = entry.expiresAt
				first = false
			}
		}
		if first {
			break
		}
		f.totalBytes -= len(f.cache[oldestKey].image.Data)
		delete(f.cache, oldestKey)
	}

	f.cache[key] = cacheEntry{image: image, expiresAt: expiresAt}
	f.totalBytes += len(image.Data)
}
