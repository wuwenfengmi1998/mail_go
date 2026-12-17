package dav

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"mail_go/internal/db"
)

type ctxKey int

const (
	userKey ctxKey = iota
	clientIPKey
)

// WithClientIP 将 Gin 解析出的真实客户端 IP 放入请求上下文，
// 供 DAV 认证失败计数与封禁判断使用。
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, clientIPKey, ip)
}

func clientIPFromContext(ctx context.Context) string {
	ip, _ := ctx.Value(clientIPKey).(string)
	return ip
}

func withUser(ctx context.Context, user *db.User) context.Context {
	return context.WithValue(ctx, userKey, user)
}

func userFromContext(ctx context.Context) (*db.User, bool) {
	user, ok := ctx.Value(userKey).(*db.User)
	return user, ok && user != nil
}

type authCacheEntry struct {
	userID       uint
	passwordHash string
	expires      time.Time
}

// authCache 缓存最近通过 Basic 认证的凭证，避免每个 WebDAV 请求都执行
// bcrypt。命中后仍会读取用户记录并比对当前 PasswordHash，因此改密、
// 禁用或删除用户会立即失效。
type authCache struct {
	mu      sync.Mutex
	entries map[string]authCacheEntry
	ttl     time.Duration
	max     int
}

func newAuthCache(ttl time.Duration, max int) *authCache {
	return &authCache{entries: make(map[string]authCacheEntry), ttl: ttl, max: max}
}

func authCacheKey(login, password string) string {
	sum := sha256.Sum256([]byte(login + "\x00" + password))
	return hex.EncodeToString(sum[:])
}

func (c *authCache) get(key string) (authCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return authCacheEntry{}, false
	}
	if time.Now().After(entry.expires) {
		delete(c.entries, key)
		return authCacheEntry{}, false
	}
	return entry, true
}

func (c *authCache) put(key string, userID uint, passwordHash string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if len(c.entries) >= c.max {
		for k, entry := range c.entries {
			if now.After(entry.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= c.max {
			c.entries = make(map[string]authCacheEntry)
		}
	}
	c.entries[key] = authCacheEntry{userID: userID, passwordHash: passwordHash, expires: now.Add(c.ttl)}
}

func (c *authCache) delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

const basicAuthRealm = `Basic realm="MailGo", charset="UTF-8"`

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", basicAuthRealm)
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

// Accept TLS directly or a single scheme value from a local reverse proxy.
func isSecureRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(host)
	loopbackProxy := peer.Equal(net.IPv4(127, 0, 0, 1)) || peer.Equal(net.IPv6loopback)
	_, unixProxy := r.Context().Value(http.LocalAddrContextKey).(*net.UnixAddr)
	if !loopbackProxy && !unixProxy {
		return false
	}
	proto := r.Header.Values("X-Forwarded-Proto")
	return len(proto) == 1 && strings.EqualFold(strings.TrimSpace(proto[0]), "https")
}

func (s *Server) requestIP(r *http.Request) string {
	if ip := clientIPFromContext(r.Context()); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// authenticate 返回用户以及本次是否命中凭证缓存。
func (s *Server) authenticate(login, password string) (*db.User, bool, error) {
	key := authCacheKey(login, password)
	if entry, ok := s.auth.get(key); ok {
		user, err := s.stores.Users.GetByID(entry.userID)
		if err == nil && user.IsActive && user.PasswordHash == entry.passwordHash {
			return user, true, nil
		}
		// 用户被删除、禁用或密码已变更：丢弃缓存并重新认证。
		s.auth.delete(key)
	}

	user, err := s.stores.Users.AuthenticateLogin(login, password)
	if err != nil {
		return nil, false, err
	}
	s.auth.put(key, user.ID, user.PasswordHash)
	return user, false, nil
}

// requireAuth 包装 DAV 处理器：检查封禁、要求 HTTPS、校验 HTTP Basic
// 凭证，并将当前用户注入请求上下文。
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := s.requestIP(r)
		if banned, _ := s.stores.Bans.IsBanned(ip); banned {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if !isSecureRequest(r) {
			http.Error(w, "DAV requires HTTPS", http.StatusForbidden)
			return
		}
		login, password, ok := r.BasicAuth()
		if !ok {
			writeUnauthorized(w)
			return
		}
		user, cached, err := s.authenticate(login, password)
		if err != nil {
			known := s.stores.Users.LoginExists(login)
			banned, _ := s.stores.RecordAuthFailure(ip, s.banCfg.MaxFailAttempts, s.banCfg.BanDurationMin, "登录失败次数过多", known)
			if banned {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			writeUnauthorized(w)
			return
		}
		// 仅完整校验成功时清理失败计数；缓存命中时跳过写库。
		if !cached {
			s.stores.Bans.ResetFail(ip)
		}
		next.ServeHTTP(w, r.WithContext(withUser(r.Context(), user)))
	})
}
