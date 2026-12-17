package dav

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"mail_go/config"
	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"
)

const (
	// maxDavResourceSize 是单个日历对象/联系人卡片允许的最大字节数。
	maxDavResourceSize = 2 << 20
	// maxXMLRequestBody 是 PROPFIND/REPORT 请求体的上限。
	maxXMLRequestBody = 1 << 20
)

// Server 提供挂载在现有 Web 服务上的 CalDAV 与 CardDAV 处理器。
type Server struct {
	stores          *store.Stores
	banCfg          config.BanConfig
	auth            *authCache
	defaults        sync.Map
	maxResourceSize int64

	calHandler  *caldav.Handler
	cardHandler *carddav.Handler
	calHTTP     http.Handler
	cardHTTP    http.Handler
}

// NewServer 创建 DAV 服务。banCfg 用于复用现有的认证失败封禁策略。
func NewServer(stores *store.Stores, banCfg config.BanConfig) *Server {
	if banCfg.MaxFailAttempts <= 0 {
		banCfg.MaxFailAttempts = 5
	}
	if banCfg.BanDurationMin <= 0 {
		banCfg.BanDurationMin = 30
	}
	s := &Server{
		stores:          stores,
		banCfg:          banCfg,
		auth:            newAuthCache(5*time.Minute, 4096),
		maxResourceSize: maxDavResourceSize,
	}
	calBackend := &calBackend{server: s}
	cardBackend := &cardBackend{server: s}
	s.calHandler = &caldav.Handler{Backend: calBackend, Prefix: calPrefix}
	s.cardHandler = &carddav.Handler{Backend: cardBackend, Prefix: cardPrefix}
	s.calHTTP = s.requireAuth(s.wrapDAV(db.DavKindCalendar, s.calHandler))
	s.cardHTTP = s.requireAuth(s.wrapDAV(db.DavKindAddressBook, s.cardHandler))
	return s
}

// CalDAVHandler 返回带认证与扩展属性支持的 CalDAV HTTP 处理器。
func (s *Server) CalDAVHandler() http.Handler { return s.calHTTP }

// CardDAVHandler 返回带认证与扩展属性支持的 CardDAV HTTP 处理器。
func (s *Server) CardDAVHandler() http.Handler { return s.cardHTTP }

func (s *Server) ensureDefaults(userID uint) error {
	key := fmt.Sprintf("%d", userID)
	if _, ok := s.defaults.Load(key); ok {
		return nil
	}
	if err := s.stores.Dav.EnsureDefaultCollections(userID); err != nil {
		return err
	}
	s.defaults.Store(key, struct{}{})
	return nil
}

func (s *Server) storeCollection(userID uint, kind, name string) (*db.DavCollection, error) {
	if err := s.ensureDefaults(userID); err != nil {
		return nil, err
	}
	return s.stores.Dav.GetCollection(userID, kind, name)
}

// bufferedResponse 捕获 go-webdav 生成的响应，便于在写回前补充属性。
type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newBufferedResponse() *bufferedResponse {
	return &bufferedResponse{header: make(http.Header)}
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(code int) {
	if b.status == 0 {
		b.status = code
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(p)
}

func readBodyLimited(r *http.Request, limit int64) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("request body too large")
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	return data, nil
}

func writeBufferedResponse(w http.ResponseWriter, rec *bufferedResponse, body []byte, transformed bool) {
	for k, values := range rec.header {
		if transformed && strings.EqualFold(k, "Content-Length") {
			continue
		}
		w.Header()[k] = append([]string(nil), values...)
	}
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *Server) wrapDAV(kind string, next http.Handler) http.Handler {
	prefix := calPrefix
	if kind == db.DavKindAddressBook {
		prefix = cardPrefix
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != prefix && !strings.HasPrefix(r.URL.Path, prefix+"/") {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case "PROPFIND":
			body, err := readBodyLimited(r, maxXMLRequestBody)
			if err != nil {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			rec := newBufferedResponse()
			next.ServeHTTP(rec, r)
			if rec.status == http.StatusMultiStatus {
				user, _ := userFromContext(r.Context())
				transformed := s.injectPropFindResponse(kind, user, body, rec.body.Bytes())
				writeBufferedResponse(w, rec, transformed, true)
				return
			}
			writeBufferedResponse(w, rec, rec.body.Bytes(), false)

		case "REPORT":
			body, err := readBodyLimited(r, maxXMLRequestBody)
			if err != nil {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			if root, err := parseXMLTree(body); err == nil && root.Name.Local == "sync-collection" {
				user, _ := userFromContext(r.Context())
				s.handleSyncCollection(w, r, kind, user, root)
				return
			}
			next.ServeHTTP(w, r)

		case http.MethodPut:
			r.Body = http.MaxBytesReader(w, r.Body, 2*maxDavResourceSize)
			next.ServeHTTP(w, r)

		default:
			next.ServeHTTP(w, r)
		}
	})
}
