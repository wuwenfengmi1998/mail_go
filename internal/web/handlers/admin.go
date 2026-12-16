package handlers

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mail_go/internal/caddycert"
	"mail_go/internal/connhub"
	"mail_go/internal/db"
	"mail_go/internal/dkim"
	"mail_go/internal/i18n"
	"mail_go/internal/outbound"
	"mail_go/internal/storage"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

// AdminHandler handles admin-related JSON APIs.
type AdminHandler struct {
	stores       *store.Stores
	storage      *storage.AttachmentStorage
	tlsDir       string
	caddyDataDir string
	outbound     *outbound.Manager
	// protocolLogKeepDays SMTP/IMAP/POP3 协议日志保留天数（配置文件 [web]）
	protocolLogKeepDays int
	// hub 当前协议连接注册中心（「当前连接」页）
	hub *connhub.Hub
	// tz Web 展示时区（「今日」统计边界、日志日期筛选用），nil 回退本地时区
	tz *time.Location
}

// NewAdminHandler creates a new AdminHandler.
func NewAdminHandler(stores *store.Stores, attStorage *storage.AttachmentStorage, tlsDir string, caddyDataDir string, ob *outbound.Manager, protocolLogKeepDays int, hub *connhub.Hub, tz *time.Location) *AdminHandler {
	return &AdminHandler{stores: stores, storage: attStorage, tlsDir: tlsDir, caddyDataDir: caddyDataDir, outbound: ob, protocolLogKeepDays: protocolLogKeepDays, hub: hub, tz: tz}
}

// displayTZ 返回 Web 展示时区（未配置时回退本地时区）。
func (h *AdminHandler) displayTZ() *time.Location {
	if h.tz != nil {
		return h.tz
	}
	return time.Local
}

// dayStartIn 返回展示时区的「今日零点」，并转换为服务器本地时区。
func (h *AdminHandler) dayStartIn() time.Time {
	now := time.Now().In(h.displayTZ())
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, h.displayTZ()).In(time.Local)
}

// manualBanDuration 管理员手动封禁时长（180 天）。
const manualBanDuration = 180 * 24 * time.Hour

// minPasswordLength 新密码最小长度。
const minPasswordLength = 8

// usernameRe 用户名字符集白名单。
var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

// domainLabelRe 域名标签。
var domainLabelRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?$`)

// validDomainName 校验域名格式。
func validDomainName(name string) bool {
	if name == "" || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) > 63 || !domainLabelRe.MatchString(label) {
			return false
		}
	}
	return true
}

// DisconnectConnection 强制断开指定连接并封禁其 IP。
func (h *AdminHandler) DisconnectConnection(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}

	conn, found := h.hub.Get(uint64(id))
	if !found {
		failKey(c, http.StatusNotFound, "connection_not_found", "连接不存在或已断开")
		return
	}

	if err := h.stores.Bans.BanIP(conn.IP, "管理员手动封禁（连接断开）", manualBanDuration); err != nil {
		failKey(c, http.StatusInternalServerError, "ban_failed", "封禁失败: %v", err)
		return
	}

	n := h.hub.DisconnectByIP(conn.IP)
	log.Printf("admin: 已封禁并断开 IP %s 的 %d 个连接", conn.IP, n)
	noContent(c)
}

type connectionDTO struct {
	ID         uint64    `json:"id"`
	Protocol   string    `json:"protocol"`
	IP         string    `json:"ip"`
	Port       int       `json:"port"`
	User       string    `json:"user"`
	TLS        bool      `json:"tls"`
	Connected  time.Time `json:"connected"`
	LastActive time.Time `json:"last_active"`
}

// ListConnections 返回当前活动连接。
func (h *AdminHandler) ListConnections(c *gin.Context) {
	conns := h.hub.List()
	counts := h.hub.Counts()

	items := make([]connectionDTO, 0, len(conns))
	for _, conn := range conns {
		items = append(items, connectionDTO{
			ID:         conn.ID,
			Protocol:   conn.Protocol,
			IP:         conn.IP,
			Port:       conn.Port,
			User:       conn.User,
			TLS:        conn.TLS,
			Connected:  conn.Connected,
			LastActive: conn.LastActive,
		})
	}

	ok(c, gin.H{
		"items": items,
		"counts": gin.H{
			"total": len(conns),
			"smtp":  counts["smtp"],
			"imap":  counts["imap"],
			"pop3":  counts["pop3"],
		},
	})
}

// Dashboard returns summary statistics.
func (h *AdminHandler) Dashboard(c *gin.Context) {
	_, domainCount, _ := h.stores.Domains.List(1, 1)
	_, userCount, _ := h.stores.Users.ListAll(1, 1)

	totalMails, _ := h.stores.Mails.CountAll()
	inboxCount, _ := h.stores.Mails.CountByFolder("INBOX")
	sentCount, _ := h.stores.Mails.CountByFolder("Sent")
	draftsCount, _ := h.stores.Mails.CountByFolder("Drafts")
	junkCount, _ := h.stores.Mails.CountByFolder("Junk")
	trashCount, _ := h.stores.Mails.CountByFolder("Trash")

	totalSize, _ := h.stores.Mails.TotalSize()
	inboxSize, _ := h.stores.Mails.TotalSizeByFolder("INBOX")
	sentSize, _ := h.stores.Mails.TotalSizeByFolder("Sent")

	todayStart := h.dayStartIn()
	weekStart := time.Now().AddDate(0, 0, -7)

	todayReceived, _ := h.stores.Mails.CountByFolderSince("INBOX", todayStart)
	todaySent, _ := h.stores.Mails.CountByFolderSince("Sent", todayStart)
	weekReceived, _ := h.stores.Mails.CountByFolderSince("INBOX", weekStart)
	weekSent, _ := h.stores.Mails.CountByFolderSince("Sent", weekStart)

	bans, _, _ := h.stores.Bans.List(1, 1000)
	var banCount int64
	for _, b := range bans {
		if b.ExpiresAt.After(time.Now()) {
			banCount++
		}
	}

	ok(c, gin.H{
		"domain_count":   domainCount,
		"user_count":     userCount,
		"total_mails":    totalMails,
		"inbox_count":    inboxCount,
		"sent_count":     sentCount,
		"drafts_count":   draftsCount,
		"junk_count":     junkCount,
		"trash_count":    trashCount,
		"total_size":     totalSize,
		"inbox_size":     inboxSize,
		"sent_size":      sentSize,
		"today_received": todayReceived,
		"today_sent":     todaySent,
		"week_received":  weekReceived,
		"week_sent":      weekSent,
		"ban_count":      banCount,
	})
}

// ListDomains 返回域名列表。
func (h *AdminHandler) ListDomains(c *gin.Context) {
	page, size := parsePage(c, 20)
	domains, total, err := h.stores.Domains.List(page, size)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_domains_failed", "加载域名列表失败: %v", err)
		return
	}
	items := make([]domainDTO, 0, len(domains))
	for i := range domains {
		items = append(items, toDomainDTO(&domains[i], false))
	}
	ok(c, paginated(items, total, page, size))
}

// DomainOptions 返回全部域名（用户表单下拉用）。
func (h *AdminHandler) DomainOptions(c *gin.Context) {
	domains, _, err := h.stores.Domains.List(1, 1000)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_domains_failed", "加载域名列表失败: %v", err)
		return
	}
	items := make([]domainDTO, 0, len(domains))
	for i := range domains {
		items = append(items, toDomainDTO(&domains[i], false))
	}
	ok(c, gin.H{"items": items})
}

type domainPayload struct {
	Name           string `json:"name"`
	SmtpPort       int    `json:"smtp_port"`
	ImapPort       int    `json:"imap_port"`
	Pop3Port       int    `json:"pop3_port"`
	TLSEnabled     bool   `json:"tls_enabled"`
	TLSPrivateKey  string `json:"tls_private_key"`
	TLSPublicCert  string `json:"tls_public_cert"`
	RegenerateDKIM bool   `json:"regenerate_dkim"`
}

// CreateDomain 创建一个域名并自动生成 DKIM 密钥。
func (h *AdminHandler) CreateDomain(c *gin.Context) {
	var req domainPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		failKey(c, http.StatusBadRequest, "domain_required", "请输入域名")
		return
	}
	if !validDomainName(name) {
		failKey(c, http.StatusBadRequest, "invalid_domain", "域名格式无效")
		return
	}

	domain := &db.Domain{
		Name:       name,
		SmtpPort:   defaultPort(req.SmtpPort, 25),
		ImapPort:   defaultPort(req.ImapPort, 143),
		Pop3Port:   defaultPort(req.Pop3Port, 110),
		TlsEnabled: req.TLSEnabled,
	}

	privKey, pubKey, err := dkim.GenerateKeyPair()
	if err != nil {
		log.Printf("DKIM密钥生成失败: %v", err)
	} else {
		domain.DkimSelector = "default"
		domain.DkimPrivateKey = privKey
		domain.DkimPublicKey = pubKey
	}

	if err := h.stores.Domains.Create(domain); err != nil {
		failKey(c, http.StatusBadRequest, "create_domain_failed", "创建域名失败: %v", err)
		return
	}
	created(c, toDomainDTO(domain, true))
}

func defaultPort(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

// GetDomain 返回域名详情（含证书回显）。
func (h *AdminHandler) GetDomain(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	domain, err := h.stores.Domains.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "domain_not_found", "域名不存在")
		return
	}
	ok(c, toDomainDTO(domain, true))
}

// UpdateDomain 更新域名端口、TLS 与 DKIM。
func (h *AdminHandler) UpdateDomain(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	domain, err := h.stores.Domains.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "domain_not_found", "域名不存在")
		return
	}

	var req domainPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}

	domain.SmtpPort = defaultPort(req.SmtpPort, domain.SmtpPort)
	domain.ImapPort = defaultPort(req.ImapPort, domain.ImapPort)
	domain.Pop3Port = defaultPort(req.Pop3Port, domain.Pop3Port)
	domain.TlsEnabled = req.TLSEnabled

	if err := h.handleDomainTLSUpdate(langOf(c), domain, req.TLSPublicCert, req.TLSPrivateKey); err != nil {
		fail(c, http.StatusBadRequest, "tls_update_failed", err.Error())
		return
	}

	if req.RegenerateDKIM {
		privKey, pubKey, err := dkim.GenerateKeyPair()
		if err == nil {
			domain.DkimPrivateKey = privKey
			domain.DkimPublicKey = pubKey
			domain.DkimSelector = "default"
		}
	}

	if err := h.stores.Domains.Update(domain); err != nil {
		failKey(c, http.StatusBadRequest, "update_domain_failed", "更新域名失败: %v", err)
		return
	}
	ok(c, toDomainDTO(domain, true))
}

// DeleteDomain removes a domain by ID.
func (h *AdminHandler) DeleteDomain(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	if err := h.stores.Domains.Delete(id); err != nil {
		failKey(c, http.StatusInternalServerError, "delete_domain_failed", "删除域名失败: %v", err)
		return
	}
	noContent(c)
}

// FetchCaddyCert 从本机 Caddy 证书存储导入该域名的证书与私钥。
func (h *AdminHandler) FetchCaddyCert(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	domain, err := h.stores.Domains.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "domain_not_found", "域名不存在")
		return
	}

	cert, err := caddycert.Fetch(domain.Name, h.caddyCertRoots())
	if err != nil {
		failKey(c, http.StatusBadRequest, "caddy_fetch_failed", "从 Caddy 获取证书失败: %v", err)
		return
	}

	domainTLSDir := filepath.Join(h.tlsDir, strconv.FormatUint(uint64(domain.ID), 10))
	if err := os.MkdirAll(domainTLSDir, 0700); err != nil {
		failKey(c, http.StatusInternalServerError, "create_tls_dir_failed", "创建 TLS 证书目录失败: %v", err)
		return
	}

	certPath := filepath.Join(domainTLSDir, "cert.pem")
	keyPath := filepath.Join(domainTLSDir, "key.pem")
	if err := os.WriteFile(certPath, cert.CertPEM, 0644); err != nil {
		failKey(c, http.StatusInternalServerError, "save_cert_failed", "保存 TLS 公钥证书失败: %v", err)
		return
	}
	if err := os.WriteFile(keyPath, cert.KeyPEM, 0600); err != nil {
		failKey(c, http.StatusInternalServerError, "save_key_failed", "保存 TLS 私钥失败: %v", err)
		return
	}

	domain.TlsCertPath = certPath
	domain.TlsKeyPath = keyPath
	domain.TlsEnabled = true
	if err := h.stores.Domains.Update(domain); err != nil {
		failKey(c, http.StatusInternalServerError, "update_domain_failed", "更新域名记录失败: %v", err)
		return
	}

	log.Printf("已从 Caddy 导入域名 %s 的证书 (%s)，热加载生效", domain.Name, cert.Source)
	ok(c, gin.H{"message": i18n.T(langOf(c), "✅ 已从 Caddy 获取证书并保存到域名 TLS 目录，同时已启用该域名的 TLS；证书已热加载，无需重启服务。")})
}

// caddyCertRoots 返回按优先级排列的证书来源目录。
func (h *AdminHandler) caddyCertRoots() []string {
	return []string{
		filepath.Join(filepath.Dir(h.tlsDir), "caddy"),
		h.caddyDataDir,
	}
}

// normalizePEM 统一 PEM 文本的换行为 LF。
func normalizePEM(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

func (h *AdminHandler) handleDomainTLSUpdate(lang string, domain *db.Domain, publicCert, privateKey string) error {
	publicCert = normalizePEM(strings.TrimSpace(publicCert))
	privateKey = normalizePEM(strings.TrimSpace(privateKey))

	if !domain.TlsEnabled {
		return nil
	}

	hasExistingCert := domain.TlsCertPath != "" && domain.TlsKeyPath != ""
	if publicCert == "" && privateKey == "" {
		if hasExistingCert {
			return nil
		}
		return fmt.Errorf("%s", i18n.T(lang, "启用 TLS 时必须填写 TLS 私钥和公钥证书"))
	}
	if hasExistingCert && privateKey == "" && normalizePEM(strings.TrimSpace(readTLSCert(domain.TlsCertPath))) == publicCert {
		return nil
	}
	if publicCert == "" || privateKey == "" {
		return fmt.Errorf("%s", i18n.T(lang, "TLS 私钥和公钥证书必须同时填写"))
	}

	if _, err := tls.X509KeyPair([]byte(publicCert), []byte(privateKey)); err != nil {
		return fmt.Errorf("%s", i18n.TF(lang, "TLS 证书或私钥无效: %v", err))
	}

	domainTLSDir := filepath.Join(h.tlsDir, strconv.FormatUint(uint64(domain.ID), 10))
	if err := os.MkdirAll(domainTLSDir, 0700); err != nil {
		return fmt.Errorf("%s", i18n.TF(lang, "创建 TLS 证书目录失败: %v", err))
	}

	certPath := filepath.Join(domainTLSDir, "cert.pem")
	keyPath := filepath.Join(domainTLSDir, "key.pem")
	if err := os.WriteFile(certPath, []byte(publicCert+"\n"), 0644); err != nil {
		return fmt.Errorf("%s", i18n.TF(lang, "保存 TLS 公钥证书失败: %v", err))
	}
	if err := os.WriteFile(keyPath, []byte(privateKey+"\n"), 0600); err != nil {
		return fmt.Errorf("%s", i18n.TF(lang, "保存 TLS 私钥失败: %v", err))
	}

	domain.TlsCertPath = certPath
	domain.TlsKeyPath = keyPath
	return nil
}

// DNSHint returns DNS records for a domain.
func (h *AdminHandler) DNSHint(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	domain, err := h.stores.Domains.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "domain_not_found", "域名不存在")
		return
	}

	dkimRecord := ""
	if domain.DkimPublicKey != "" {
		dkimRecord = dkim.GetDKIMDNSRecord(domain.DkimPublicKey)
	}

	ok(c, gin.H{
		"domain": toDomainDTO(domain, false),
		"mx":     fmt.Sprintf("@ IN MX 10 mail.%s.", domain.Name),
		"spf":    `@ IN TXT "v=spf1 mx -all"`,
		"dkim":   dkimRecord,
		"dmarc":  fmt.Sprintf(`_dmarc.%s. IN TXT "v=DMARC1; p=none; rua=mailto:postmaster@%s"`, domain.Name, domain.Name),
	})
}

// ListUsers 返回用户列表。
func (h *AdminHandler) ListUsers(c *gin.Context) {
	page, size := parsePage(c, 20)
	users, total, err := h.stores.Users.ListAll(page, size)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_users_failed", "加载用户列表失败: %v", err)
		return
	}
	items := make([]userDTO, 0, len(users))
	for i := range users {
		items = append(items, toAdminUserDTO(&users[i]))
	}
	ok(c, paginated(items, total, page, size))
}

// GetUser returns a single user.
func (h *AdminHandler) GetUser(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	user, err := h.stores.Users.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "user_not_found", "用户不存在")
		return
	}
	ok(c, toAdminUserDTO(user))
}

type userPayload struct {
	Username string `json:"username"`
	Password string `json:"password"`
	DomainID uint   `json:"domain_id"`
	QuotaGB  int    `json:"quota_gb"`
	IsActive bool   `json:"is_active"`
	IsAdmin  bool   `json:"is_admin"`
	Language string `json:"language"`
}

// CreateUser creates a mailbox user.
func (h *AdminHandler) CreateUser(c *gin.Context) {
	var req userPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	if req.Username == "" || req.Password == "" || req.DomainID == 0 {
		failKey(c, http.StatusBadRequest, "required_fields", "请填写所有必填字段")
		return
	}
	if !usernameRe.MatchString(req.Username) {
		failKey(c, http.StatusBadRequest, "invalid_username", "用户名格式无效（仅限字母、数字与 . _ -）")
		return
	}
	if len(req.Password) < minPasswordLength {
		failKey(c, http.StatusBadRequest, "password_too_short", "密码长度至少为 8 个字符")
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "password_hash_failed", "密码加密失败")
		return
	}

	quotaGB := req.QuotaGB
	if quotaGB <= 0 {
		quotaGB = 5
	}

	user := &db.User{
		Username:     req.Username,
		PasswordHash: string(hashedPassword),
		DomainID:     req.DomainID,
		QuotaBytes:   int64(quotaGB) * 1024 * 1024 * 1024,
		UsedBytes:    0,
		IsActive:     true,
		IsAdmin:      req.IsAdmin,
		Language:     normLang(req.Language),
	}

	if err := h.stores.Users.Create(user); err != nil {
		failKey(c, http.StatusBadRequest, "create_user_failed", "创建用户失败: %v", err)
		return
	}
	created(c, toAdminUserDTO(user))
}

// UpdateUser updates an existing mailbox user.
func (h *AdminHandler) UpdateUser(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	user, err := h.stores.Users.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "user_not_found", "用户不存在")
		return
	}

	var req userPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}

	if req.Username != "" {
		if !usernameRe.MatchString(req.Username) {
			failKey(c, http.StatusBadRequest, "invalid_username", "用户名格式无效（仅限字母、数字与 . _ -）")
			return
		}
		user.Username = req.Username
	}
	if req.DomainID > 0 {
		user.DomainID = req.DomainID
	}
	quotaGB := req.QuotaGB
	if quotaGB <= 0 {
		quotaGB = int(user.QuotaBytes / (1024 * 1024 * 1024))
	}
	user.QuotaBytes = int64(quotaGB) * 1024 * 1024 * 1024
	user.IsActive = req.IsActive
	user.IsAdmin = req.IsAdmin
	if req.Language != "" {
		user.Language = normLang(req.Language)
	}

	if req.Password != "" {
		if len(req.Password) < minPasswordLength {
			failKey(c, http.StatusBadRequest, "password_too_short", "密码长度至少为 8 个字符")
			return
		}
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			failKey(c, http.StatusInternalServerError, "password_hash_failed", "密码加密失败")
			return
		}
		user.PasswordHash = string(hashedPassword)
		user.MustChangePassword = true
	}

	if err := h.stores.Users.Update(user); err != nil {
		failKey(c, http.StatusBadRequest, "update_user_failed", "更新用户失败: %v", err)
		return
	}
	// 管理员重置密码或禁用账号时撤销该用户全部 Web 会话，避免旧
	// cookie 在密码/状态变更后继续有效。
	if req.Password != "" || !user.IsActive {
		if err := h.stores.WebSessions.DeleteByUser(user.ID); err != nil {
			log.Printf("web: 撤销用户 %d 的会话失败: %v", user.ID, err)
		}
	}
	// 重新读取以带回 Domain 关联
	updated, err := h.stores.Users.GetByID(id)
	if err != nil {
		ok(c, toAdminUserDTO(user))
		return
	}
	ok(c, toAdminUserDTO(updated))
}

// DeleteUser removes a user by ID.
func (h *AdminHandler) DeleteUser(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	currentUser, _ := c.Get("currentUser")
	if user, ok := currentUser.(*db.User); ok && user.ID == id {
		failKey(c, http.StatusBadRequest, "cannot_delete_self", "不能删除自己的账户")
		return
	}
	if err := h.stores.Users.Delete(id); err != nil {
		failKey(c, http.StatusInternalServerError, "delete_user_failed", "删除用户失败: %v", err)
		return
	}
	if err := h.stores.WebSessions.DeleteByUser(id); err != nil {
		log.Printf("web: 删除用户 %d 后清理会话失败: %v", id, err)
	}
	noContent(c)
}

type banItemDTO struct {
	ID        uint      `json:"id"`
	IPAddress string    `json:"ip_address"`
	Reason    string    `json:"reason"`
	FailCount int       `json:"fail_count"`
	BanCount  int       `json:"ban_count"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Active    bool      `json:"active"`
}

// ListBans 返回黑名单。
func (h *AdminHandler) ListBans(c *gin.Context) {
	page, size := parsePage(c, 20)
	bans, total, err := h.stores.Bans.List(page, size)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_bans_failed", "加载黑名单失败: %v", err)
		return
	}
	now := time.Now()
	items := make([]banItemDTO, 0, len(bans))
	for _, ban := range bans {
		items = append(items, banItemDTO{
			ID:        ban.ID,
			IPAddress: ban.IPAddress,
			Reason:    ban.Reason,
			FailCount: ban.FailCount,
			BanCount:  ban.BanCount,
			ExpiresAt: ban.ExpiresAt,
			CreatedAt: ban.CreatedAt,
			UpdatedAt: ban.UpdatedAt,
			Active:    ban.ExpiresAt.After(now),
		})
	}
	ok(c, paginated(items, total, page, size))
}

// UnbanIP removes a ban entry by ID.
func (h *AdminHandler) UnbanIP(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	if err := h.stores.Bans.Delete(id); err != nil {
		failKey(c, http.StatusInternalServerError, "unban_failed", "解封失败: %v", err)
		return
	}
	noContent(c)
}

// ListProtocolLogs 返回协议调用日志（支持筛选）。
func (h *AdminHandler) ListProtocolLogs(c *gin.Context) {
	h.stores.ProtocolLogs.CleanupBefore(time.Now().AddDate(0, 0, -h.protocolLogKeepDays))

	page, size := parsePage(c, 50)

	var success *bool
	switch c.Query("success") {
	case "success":
		v := true
		success = &v
	case "fail":
		v := false
		success = &v
	}

	from := h.parseDateQuery(c.Query("from"))
	to := h.parseDateQuery(c.Query("to"))
	if !to.IsZero() {
		to = to.AddDate(0, 0, 1)
	}

	filter := store.ProtocolLogFilter{
		Protocol: c.Query("protocol"),
		Success:  success,
		IP:       strings.TrimSpace(c.Query("ip")),
		Username: strings.TrimSpace(c.Query("username")),
		From:     from,
		To:       to,
	}

	logs, total, err := h.stores.ProtocolLogs.List(page, size, filter)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_logs_failed", "加载协议日志失败: %v", err)
		return
	}

	dayStart := h.dayStartIn()
	todayStats, _ := h.stores.ProtocolLogs.CountStats(dayStart)
	allStats, _ := h.stores.ProtocolLogs.CountStats(time.Time{})

	ok(c, gin.H{
		"items":       logs,
		"total":       total,
		"page":        page,
		"page_size":   size,
		"keep_days":   h.protocolLogKeepDays,
		"today_stats": normStats(todayStats),
		"all_stats":   normStats(allStats),
	})
}

func normStats(source map[string]map[string]int64) map[string]map[string]int {
	out := make(map[string]map[string]int, len(source))
	for protocol, counts := range source {
		out[protocol] = map[string]int{
			"success": int(counts["success"]),
			"fail":    int(counts["fail"]),
		}
	}
	return out
}

// CleanupProtocolLogs 手动清理超出保留天数的协议日志。
func (h *AdminHandler) CleanupProtocolLogs(c *gin.Context) {
	_, _ = h.stores.ProtocolLogs.CleanupBefore(time.Now().AddDate(0, 0, -h.protocolLogKeepDays))
	noContent(c)
}

// parseDateQuery 按 Web 展示时区解析 YYYY-MM-DD 日期。
func (h *AdminHandler) parseDateQuery(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.ParseInLocation("2006-01-02", s, h.displayTZ())
	if err != nil {
		return time.Time{}
	}
	return t.In(time.Local)
}

// ListMails 返回全部用户的邮件列表。
func (h *AdminHandler) ListMails(c *gin.Context) {
	page, size := parsePage(c, 20)
	folder := c.Query("folder")

	var messages []db.Message
	var total int64
	var err error
	if folder != "" {
		messages, total, err = h.stores.Mails.ListAllByFolder(folder, page, size)
	} else {
		messages, total, err = h.stores.Mails.ListAll(page, size)
	}
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_mails_failed", "加载邮件列表失败: %v", err)
		return
	}

	items := make([]messageDTO, 0, len(messages))
	for i := range messages {
		dto := toMessageSummary(&messages[i])
		if messages[i].User.ID != 0 {
			dto.OwnerUsername = messages[i].User.Username
		}
		items = append(items, dto)
	}
	ok(c, paginated(items, total, page, size))
}

// AdminViewMail 返回管理员视角的邮件详情。
func (h *AdminHandler) AdminViewMail(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	message, err := h.stores.Mails.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "message_not_found", "邮件不存在")
		return
	}
	attachments, _ := h.stores.Attachments.ListByMessage(id)

	owner := ""
	if user, err := h.stores.Users.GetByID(message.UserID); err == nil {
		owner = user.Username
	}
	ok(c, toMessageDetail(message, attachments, owner))
}

type adminAttachmentDTO struct {
	ID             uint      `json:"id"`
	MessageID      uint      `json:"message_id"`
	MessageExists  bool      `json:"message_exists"`
	MessageSubject string    `json:"message_subject"`
	UserID         uint      `json:"user_id"`
	OwnerUsername  string    `json:"owner_username"`
	OwnerEmail     string    `json:"owner_email"`
	FileName       string    `json:"file_name"`
	FileSize       int64     `json:"file_size"`
	ContentType    string    `json:"content_type"`
	CreatedAt      time.Time `json:"created_at"`
}

// ListAdminAttachments 返回全部用户的附件列表（支持分页与关键字筛选）。
func (h *AdminHandler) ListAdminAttachments(c *gin.Context) {
	page, size := parsePage(c, 20)
	query := strings.TrimSpace(c.Query("q"))

	rows, total, err := h.stores.Attachments.ListForAdmin(page, size, query)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_attachments_failed", "加载附件列表失败: %v", err)
		return
	}

	items := make([]adminAttachmentDTO, 0, len(rows))
	for _, row := range rows {
		ownerEmail := row.Username
		if row.Username != "" && row.DomainName != "" {
			ownerEmail = row.Username + "@" + row.DomainName
		}
		items = append(items, adminAttachmentDTO{
			ID:             row.ID,
			MessageID:      row.MessageID,
			MessageExists:  row.MessageExists,
			MessageSubject: row.MessageSubject,
			UserID:         row.UserID,
			OwnerUsername:  row.Username,
			OwnerEmail:     ownerEmail,
			FileName:       row.FileName,
			FileSize:       row.FileSize,
			ContentType:    row.ContentType,
			CreatedAt:      row.CreatedAt,
		})
	}
	ok(c, paginated(items, total, page, size))
}

// DeleteAdminAttachment 删除指定附件：移除磁盘文件、删除记录并回退所属
// 用户的已用空间；原邮件本身保留。
func (h *AdminHandler) DeleteAdminAttachment(c *gin.Context) {
	attachment := h.adminAttachment(c)
	if attachment == nil {
		return
	}

	var ownerID uint
	if message, err := h.stores.Mails.GetByID(attachment.MessageID); err == nil {
		ownerID = message.UserID
	}

	if h.storage != nil {
		if err := h.storage.Delete(attachment.FilePath); err != nil {
			failKey(c, http.StatusInternalServerError, "delete_attachment_file_failed", "删除附件文件失败: %v", err)
			return
		}
	}
	if err := h.stores.DeleteAttachment(attachment, ownerID); err != nil {
		if errors.Is(err, store.ErrRecordNotFound) {
			failKey(c, http.StatusNotFound, "attachment_not_found", "附件不存在")
			return
		}
		failKey(c, http.StatusInternalServerError, "delete_attachment_failed", "删除附件失败: %v", err)
		return
	}
	log.Printf("admin: 已删除附件 %d（所属用户 %d）", attachment.ID, ownerID)
	noContent(c)
}

// RecalculateUserUsage 按邮件与附件记录重算全部用户的已用空间。
func (h *AdminHandler) RecalculateUserUsage(c *gin.Context) {
	count, err := h.stores.Users.RecalculateUsedBytes()
	if err != nil {
		failKey(c, http.StatusInternalServerError, "recalculate_usage_failed", "重新计算用户占用大小失败: %v", err)
		return
	}
	log.Printf("admin: 已重新计算 %d 位用户的占用大小", count)
	ok(c, gin.H{"updated_users": count})
}

// AdminDownloadAttachment serves an attachment file for admin.
func (h *AdminHandler) AdminDownloadAttachment(c *gin.Context) {
	attachment := h.adminAttachment(c)
	if attachment == nil {
		return
	}
	serveAttachmentFile(c, h.storage, attachment, false)
}

// AdminPreviewAttachment serves an image attachment inline for the admin lightbox.
func (h *AdminHandler) AdminPreviewAttachment(c *gin.Context) {
	attachment := h.adminAttachment(c)
	if attachment == nil {
		return
	}
	serveAttachmentFile(c, h.storage, attachment, true)
}

func (h *AdminHandler) adminAttachment(c *gin.Context) *db.Attachment {
	id, valid := parseIDParam(c)
	if !valid {
		return nil
	}
	attachment, err := h.stores.Attachments.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "attachment_not_found", "附件不存在")
		return nil
	}
	return attachment
}

// ListOutbound 返回外发队列。
func (h *AdminHandler) ListOutbound(c *gin.Context) {
	page, size := parsePage(c, 20)
	status := c.Query("status")

	items, total, err := h.stores.Outbound.List(page, size, status)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_outbound_failed", "加载外发队列失败: %v", err)
		return
	}

	statusCounts := make(map[string]int64)
	for _, name := range []string{
		db.OutboundStatusPending,
		db.OutboundStatusDeferred,
		db.OutboundStatusSent,
		db.OutboundStatusFailed,
		db.OutboundStatusCanceled,
	} {
		n, _ := h.stores.Outbound.CountByStatus(name)
		statusCounts[name] = n
	}

	ok(c, gin.H{
		"items":         items,
		"total":         total,
		"page":          page,
		"page_size":     size,
		"status_counts": statusCounts,
	})
}

// RetryOutbound resets an outbound queue item for immediate redelivery.
func (h *AdminHandler) RetryOutbound(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	if h.outbound == nil {
		failKey(c, http.StatusInternalServerError, "outbound_unavailable", "外发服务不可用")
		return
	}
	if err := h.outbound.Retry(id); err != nil {
		failKey(c, http.StatusInternalServerError, "retry_failed", "重试失败: %v", err)
		return
	}
	noContent(c)
}

// CancelOutbound cancels a queued outbound message.
func (h *AdminHandler) CancelOutbound(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	if h.outbound == nil {
		failKey(c, http.StatusInternalServerError, "outbound_unavailable", "外发服务不可用")
		return
	}
	if err := h.outbound.Cancel(id); err != nil {
		failKey(c, http.StatusInternalServerError, "cancel_failed", "取消失败: %v", err)
		return
	}
	noContent(c)
}
