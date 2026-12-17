package web

import (
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mail_go/config"
	"mail_go/internal/connhub"
	"mail_go/internal/dav"
	"mail_go/internal/events"
	"mail_go/internal/imap_server"
	"mail_go/internal/outbound"
	"mail_go/internal/storage"
	"mail_go/internal/store"
	"mail_go/internal/web/handlers"
	"mail_go/internal/web/middleware"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
)

// WebServer wraps the Gin engine and its dependencies.
type WebServer struct {
	engine       *gin.Engine
	stores       *store.Stores
	storage      *storage.AttachmentStorage
	cfg          config.WebConfig
	storageCfg   config.StorageConfig
	authCfg      config.AuthConfig
	banCfg       config.BanConfig
	caddyDataDir string
	outbound     *outbound.Manager
	hub          *connhub.Hub
	// spaFS 内嵌前端产物根目录（dist）
	spaFS fs.FS
	// spaBuilt 标记前端是否已构建（存在 index.html）
	spaBuilt bool
	// spaIndex 是 index.html 内容（History 路由回退直接输出，避免
	// http.FileServer 对 index.html 做 301 重定向）。
	spaIndex []byte
	// pusher 邮件状态变化推送（IMAP 客户端实时同步），可空
	pusher imap_server.Pusher
	// eventHub 是 Web SSE 实时推送中心，可空。
	eventHub *events.Hub
	// smtpDomain 是入站校验器使用的 authserv-id。
	smtpDomain string
}

// webTZ 是 Web 界面显示时间使用的时区（默认 Asia/Shanghai）。
var webTZ = time.Local

// fixedTimezone 解析 "+08:00"/"UTC+8" 形式的固定偏移时区；解析失败返回 nil。
func fixedTimezone(s string) *time.Location {
	s = strings.TrimSpace(s)
	sign := 1
	rest := s
	if strings.HasPrefix(rest, "+") {
		rest = rest[1:]
	} else if strings.HasPrefix(rest, "-") {
		sign = -1
		rest = rest[1:]
	}
	if strings.HasPrefix(strings.ToUpper(rest), "UTC") {
		rest = strings.TrimSpace(rest[3:])
	}
	parts := strings.SplitN(rest, ":", 2)
	h, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || h < 0 || h > 23 {
		return nil
	}
	m := 0
	if len(parts) == 2 {
		if m, err = strconv.Atoi(strings.TrimSpace(parts[1])); err != nil || m < 0 || m > 59 {
			return nil
		}
	}
	offset := sign * (h*3600 + m*60)
	return time.FixedZone("UTC"+strconv.Itoa(offset/3600), offset)
}

// displayTimezoneName 返回可供前端 Intl 使用的时区名称。
func displayTimezoneName(cfg config.WebConfig) string {
	if cfg.Timezone != "" {
		return cfg.Timezone
	}
	name := time.Local.String()
	if name == "" || name == "Local" {
		return "UTC"
	}
	return name
}

// NewWebServer creates a new WebServer, initializes the Gin engine,
// configures sessions, middleware, and registers all routes.
func NewWebServer(cfg config.WebConfig, stores *store.Stores, attStorage *storage.AttachmentStorage, storageCfg config.StorageConfig, authCfg config.AuthConfig, banCfg config.BanConfig, caddyCfg config.CaddyConfig, ob *outbound.Manager, hub *connhub.Hub, pusher imap_server.Pusher, eventHub *events.Hub, smtpDomain string) (*WebServer, error) {
	if err := config.ValidateSecretKey(cfg.SecretKey); err != nil {
		return nil, err
	}

	if cfg.Timezone != "" {
		if loc, err := time.LoadLocation(cfg.Timezone); err == nil {
			webTZ = loc
		} else if loc2 := fixedTimezone(cfg.Timezone); loc2 != nil {
			webTZ = loc2
		} else {
			return nil, fmt.Errorf("无效的 Web 时区配置 %q: %v", cfg.Timezone, err)
		}
	}

	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(gin.Logger())
	engine.Use(gin.Recovery())

	// 仅信任本机回环上的反向代理（Caddy/Nginx）。
	if err := engine.SetTrustedProxies([]string{"127.0.0.1", "::1"}); err != nil {
		return nil, fmt.Errorf("设置可信代理失败: %w", err)
	}

	// cookie 只保存经签名的 sessionID；会话状态在 web_sessions 表，
	// 退出/改密可在服务端立即撤销被复制的 cookie。
	cookieStore := cookie.NewStore([]byte(cfg.SecretKey))
	cookieStore.Options(sessions.Options{
		HttpOnly: true,
		SameSite: 3, // SameSiteStrictMode
		Secure:   cfg.CookieSecure,
		MaxAge:   86400,
		Path:     "/",
	})
	engine.Use(sessions.Sessions("mail_go_session", cookieStore))

	spaSub, err := fs.Sub(spaDist, "dist")
	if err != nil {
		return nil, fmt.Errorf("加载内嵌前端资源失败: %w", err)
	}
	indexData, indexErr := fs.ReadFile(spaSub, "index.html")

	ws := &WebServer{
		engine:       engine,
		stores:       stores,
		storage:      attStorage,
		cfg:          cfg,
		storageCfg:   storageCfg,
		authCfg:      authCfg,
		banCfg:       banCfg,
		caddyDataDir: caddyCfg.DataDir,
		outbound:     ob,
		hub:          hub,
		spaFS:        spaSub,
		spaBuilt:     indexErr == nil,
		spaIndex:     indexData,
		pusher:       pusher,
		eventHub:     eventHub,
		smtpDomain:   smtpDomain,
	}

	ws.registerRoutes()
	return ws, nil
}

// registerRoutes sets up all HTTP routes with their handlers and middleware.
func (ws *WebServer) registerRoutes() {
	timezone := displayTimezoneName(ws.cfg)
	authHandler := handlers.NewAuthHandler(ws.stores, ws.authCfg, ws.banCfg, timezone)
	mailHandler := handlers.NewMailHandler(ws.stores, ws.storage, ws.outbound, imap_server.NewMailboxService(ws.stores), ws.pusher, ws.smtpDomain)
	forwardingHandler := handlers.NewForwardingHandler(ws.stores)
	autoReplyHandler := handlers.NewAutoReplyHandler(ws.stores, webTZ)
	autoClassifyHandler := handlers.NewAutoClassifyHandler(ws.stores)
	eventHandler := handlers.NewEventHandler(ws.eventHub)
	avatarHandler := handlers.NewAvatarHandler(ws.stores)
	pimHandler := handlers.NewPIMHandler(ws.stores, ws.outbound, ws.pusher, ws.smtpDomain)
	adminHandler := handlers.NewAdminHandler(ws.stores, ws.storage, filepath.Join(ws.storageCfg.BaseDir, "tls", "domains"), ws.caddyDataDir, ws.outbound, ws.cfg.ProtocolLogKeepDays, ws.hub, webTZ)

	ws.engine.Use(middleware.SecurityHeaders())
	ws.engine.Use(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/assets/") {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		}
		c.Next()
	})

	// 静态资源：Vite 产物带内容哈希，长缓存。
	assetsFS, err := fs.Sub(ws.spaFS, "assets")
	if err == nil {
		ws.engine.StaticFS("/assets", http.FS(assetsFS))
	}
	ws.engine.GET("/theme-init.js", ws.serveRootFile)
	ws.engine.GET("/favicon.ico", ws.serveRootFile)

	// 公开接口（不受 IP 封禁影响，封禁页需要读取自身状态）
	ws.engine.GET("/api/site", authHandler.SiteConfig)
	ws.engine.GET("/api/ban-status", authHandler.BanStatus)
	ws.engine.GET("/api/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "time": time.Now()})
	})

	// 其余 API 全部经过封禁检查
	api := ws.engine.Group("/api")
	api.Use(middleware.BanMiddleware(ws.stores))

	api.POST("/auth/login", authHandler.Login)
	api.POST("/auth/ldap", authHandler.LDAPLogin)

	authed := api.Group("")
	authed.Use(middleware.AuthMiddleware(ws.stores))
	{
		authed.POST("/auth/logout", authHandler.Logout)
		authed.GET("/me", authHandler.Me)
		authed.GET("/events", eventHandler.Stream)
		authed.PUT("/me/password", authHandler.UpdatePassword)
		authed.PUT("/me/language", authHandler.UpdateLanguage)
		authed.PUT("/me/signature", authHandler.UpdateSignature)
		authed.GET("/me/forwarding-rules", forwardingHandler.List)
		authed.PUT("/me/forwarding-rules", forwardingHandler.Replace)
		authed.GET("/me/auto-reply-rules", autoReplyHandler.List)
		authed.PUT("/me/auto-reply-rules", autoReplyHandler.Replace)
		authed.GET("/me/auto-classify-rules", autoClassifyHandler.List)
		authed.PUT("/me/auto-classify-rules", autoClassifyHandler.Replace)

		authed.GET("/folders", mailHandler.Folders)
		authed.POST("/folders", mailHandler.CreateFolder)
		authed.PUT("/folders/:name", mailHandler.RenameFolder)
		authed.DELETE("/folders/:name", mailHandler.DeleteFolder)
		authed.GET("/recipients", mailHandler.Recipients)
		authed.GET("/search/messages", mailHandler.Search)
		authed.GET("/folders/:name/messages", mailHandler.Folder)
		authed.POST("/folders/:name/empty", mailHandler.EmptyFolder)
		authed.PUT("/messages/move", mailHandler.MoveMessages)
		authed.GET("/messages/:id", mailHandler.View)
		authed.GET("/messages/:id/reply-chain", mailHandler.ReplyChain)
		authed.POST("/messages/:id/calendar-invite/respond", mailHandler.RespondInvitation)
		authed.DELETE("/messages/:id", mailHandler.Delete)
		authed.POST("/messages/:id/restore", mailHandler.Restore)
		authed.DELETE("/messages/:id/permanent", mailHandler.Purge)
		authed.POST("/messages/:id/read", mailHandler.MarkRead)
		authed.POST("/messages", mailHandler.DoSend)
		authed.GET("/attachments/:id", mailHandler.DownloadAttachment)
		authed.GET("/attachments/:id/preview", mailHandler.PreviewAttachment)
		authed.GET("/avatar", avatarHandler.Proxy)

		// 通讯录 / 日历事件 / 待办事项（与 CalDAV / CardDAV 共用数据）
		authed.GET("/contacts", pimHandler.ListContacts)
		authed.POST("/contacts", pimHandler.CreateContact)
		authed.GET("/contacts/export", pimHandler.ExportContacts)
		authed.POST("/contacts/import", pimHandler.ImportContacts)
		authed.POST("/contacts/dedupe", pimHandler.DeduplicateContacts)
		authed.POST("/contacts/batch-delete", pimHandler.BatchDeleteContacts)
		authed.GET("/contacts/:id", pimHandler.GetContact)
		authed.PUT("/contacts/:id", pimHandler.UpdateContact)
		authed.DELETE("/contacts/:id", pimHandler.DeleteContact)

		authed.GET("/calendar/events", pimHandler.ListEvents)
		authed.POST("/calendar/events", pimHandler.CreateEvent)
		authed.GET("/calendar/events/:id", pimHandler.GetEvent)
		authed.PUT("/calendar/events/:id", pimHandler.UpdateEvent)
		authed.DELETE("/calendar/events/:id", pimHandler.DeleteEvent)

		authed.GET("/calendar/todos", pimHandler.ListTodos)
		authed.POST("/calendar/todos", pimHandler.CreateTodo)
		authed.GET("/calendar/todos/:id", pimHandler.GetTodo)
		authed.PUT("/calendar/todos/:id", pimHandler.UpdateTodo)
		authed.DELETE("/calendar/todos/:id", pimHandler.DeleteTodo)

		admin := authed.Group("/admin")
		admin.Use(middleware.AdminMiddleware())
		{
			admin.GET("/dashboard", adminHandler.Dashboard)
			admin.GET("/domains", adminHandler.ListDomains)
			admin.GET("/domain-options", adminHandler.DomainOptions)
			admin.POST("/domains", adminHandler.CreateDomain)
			admin.GET("/domains/:id", adminHandler.GetDomain)
			admin.PUT("/domains/:id", adminHandler.UpdateDomain)
			admin.DELETE("/domains/:id", adminHandler.DeleteDomain)
			admin.POST("/domains/:id/fetch-caddy-cert", adminHandler.FetchCaddyCert)
			admin.GET("/domains/:id/dns", adminHandler.DNSHint)

			admin.GET("/users", adminHandler.ListUsers)
			admin.POST("/users", adminHandler.CreateUser)
			admin.GET("/users/:id", adminHandler.GetUser)
			admin.PUT("/users/:id", adminHandler.UpdateUser)
			admin.DELETE("/users/:id", adminHandler.DeleteUser)

			admin.GET("/mails", adminHandler.ListMails)
			admin.GET("/mails/:id", adminHandler.AdminViewMail)
			admin.GET("/attachments", adminHandler.ListAdminAttachments)
			admin.GET("/attachments/:id", adminHandler.AdminDownloadAttachment)
			admin.GET("/attachments/:id/preview", adminHandler.AdminPreviewAttachment)
			admin.DELETE("/attachments/:id", adminHandler.DeleteAdminAttachment)
			admin.POST("/users/recalculate-usage", adminHandler.RecalculateUserUsage)

			admin.GET("/outbound", adminHandler.ListOutbound)
			admin.POST("/outbound/:id/retry", adminHandler.RetryOutbound)
			admin.POST("/outbound/:id/cancel", adminHandler.CancelOutbound)

			admin.GET("/bans", adminHandler.ListBans)
			admin.DELETE("/bans/:id", adminHandler.UnbanIP)

			admin.GET("/protocol-logs", adminHandler.ListProtocolLogs)
			admin.POST("/protocol-logs/cleanup", adminHandler.CleanupProtocolLogs)

			admin.GET("/unmatched-mails", adminHandler.ListUnmatchedMails)
			admin.GET("/unmatched-mails/:id", adminHandler.GetUnmatchedMail)
			admin.DELETE("/unmatched-mails/:id", adminHandler.DeleteUnmatchedMail)
			admin.POST("/unmatched-mails/batch-delete", adminHandler.BatchDeleteUnmatchedMails)
			admin.POST("/unmatched-mails/clear", adminHandler.ClearUnmatchedMails)
			admin.PUT("/unmatched-mails/settings", adminHandler.UpdateUnmatchedSettings)
			admin.GET("/unmatched-mail-attachments/:id", adminHandler.AdminDownloadUnmatchedAttachment)
			admin.GET("/unmatched-mail-attachments/:id/preview", adminHandler.AdminPreviewUnmatchedAttachment)

			admin.GET("/connections", adminHandler.ListConnections)
			admin.POST("/connections/:id/disconnect", adminHandler.DisconnectConnection)

			admin.GET("/avatar-settings", avatarHandler.GetSettings)
			admin.PUT("/avatar-settings", avatarHandler.UpdateSettings)
		}
	}

	// OAuth2 服务端跳转：保留旧路径，避免已配置的回调地址失效。
	ws.engine.GET("/auth/oauth2", authHandler.OAuth2Start)
	ws.engine.GET("/auth/oauth2/callback", authHandler.OAuth2Callback)

	// CalDAV / CardDAV：复用现有 Web 端口，使用 HTTP Basic 认证。
	davServer := dav.NewServer(ws.stores, ws.banCfg)
	serveDAV := func(h http.Handler) gin.HandlerFunc {
		return func(c *gin.Context) {
			req := c.Request.WithContext(dav.WithClientIP(c.Request.Context(), c.ClientIP()))
			h.ServeHTTP(c.Writer, req)
		}
	}
	calDAV := serveDAV(davServer.CalDAVHandler())
	cardDAV := serveDAV(davServer.CardDAVHandler())
	// Gin 的 Any 不包含 WebDAV 方法（PROPFIND/REPORT/MKCOL 等），需逐个注册。
	davMethods := []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodDelete, http.MethodOptions, http.MethodPatch,
		"PROPFIND", "PROPPATCH", "REPORT", "MKCOL", "COPY", "MOVE",
	}
	registerDAV := func(path string, h gin.HandlerFunc) {
		for _, method := range davMethods {
			ws.engine.Handle(method, path, h)
		}
	}
	registerDAV("/dav/cal", calDAV)
	registerDAV("/dav/cal/*path", calDAV)
	registerDAV("/dav/card", cardDAV)
	registerDAV("/dav/card/*path", cardDAV)
	wellKnownCal := func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/dav/cal/")
	}
	wellKnownCard := func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/dav/card/")
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions, "PROPFIND"} {
		ws.engine.Handle(method, "/.well-known/caldav", wellKnownCal)
		ws.engine.Handle(method, "/.well-known/carddav", wellKnownCard)
	}

	// SPA History 路由回退
	ws.engine.NoRoute(ws.serveSPA)
}

// serveRootFile 提供 dist 根目录下的静态文件。
func (ws *WebServer) serveRootFile(c *gin.Context) {
	name := strings.TrimPrefix(path.Clean(c.Request.URL.Path), "/")
	if name == "" || name == "." {
		c.Status(http.StatusNotFound)
		return
	}
	if _, err := fs.Stat(ws.spaFS, name); err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	if strings.HasPrefix(name, "assets/") {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	}
	c.FileFromFS(name, http.FS(ws.spaFS))
}

// serveSPA 对所有非 API/非静态文件路径返回 index.html，支持前端 History 路由。
func (ws *WebServer) serveSPA(c *gin.Context) {
	requestPath := c.Request.URL.Path
	if strings.HasPrefix(requestPath, "/api/") || requestPath == "/api" ||
		strings.HasPrefix(requestPath, "/auth/") || requestPath == "/auth" {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found", "code": "not_found"})
		return
	}
	if !ws.spaBuilt {
		c.String(http.StatusServiceUnavailable,
			"前端资源尚未构建。请运行：cd frontend && npm install && npm run build，然后重新编译 Go 程序。")
		return
	}
	// 其余路径统一回退到 SPA：自定义邮箱名可能包含点号，
	// 不能按扩展名误判为静态文件。
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/html; charset=utf-8", ws.spaIndex)
}

// Handler returns the underlying Gin engine as an http.Handler.
func (ws *WebServer) Handler() http.Handler {
	return ws.engine
}

// Start launches the HTTP server on the configured address.
func (ws *WebServer) Start() error {
	addr := ws.cfg.Addr

	if strings.HasPrefix(addr, "/") {
		os.Remove(addr)

		listener, err := net.Listen("unix", addr)
		if err != nil {
			return fmt.Errorf("监听 Unix socket 失败 %s: %w", addr, err)
		}
		// Only the service owner and its group may assert proxy headers over this socket.
		if err := os.Chmod(addr, 0660); err != nil {
			_ = listener.Close()
			return fmt.Errorf("设置 Unix socket 权限失败 %s: %w", addr, err)
		}

		return ws.engine.RunListener(listener)
	}

	return ws.engine.Run(addr)
}
