package handlers

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"mail_go/config"
	"mail_go/internal/auth"
	"mail_go/internal/avatar"
	"mail_go/internal/db"
	"mail_go/internal/i18n"
	"mail_go/internal/store"
	"mail_go/internal/websession"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

// AuthHandler handles authentication-related JSON APIs.
type AuthHandler struct {
	stores   *store.Stores
	authCfg  config.AuthConfig
	banCfg   config.BanConfig
	timezone string
}

// NewAuthHandler creates a new AuthHandler.
func NewAuthHandler(stores *store.Stores, authCfg config.AuthConfig, banCfg config.BanConfig, timezone string) *AuthHandler {
	return &AuthHandler{stores: stores, authCfg: authCfg, banCfg: banCfg, timezone: timezone}
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type ldapLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

const maxLoginBodyBytes = 16 * 1024

// Read the complete bounded request before decoding or checking credentials.
// This also enforces the limit for chunked requests and trailing whitespace.
func readLoginJSON(c *gin.Context, dst any) error {
	if c.Request.ContentLength > maxLoginBodyBytes {
		return &http.MaxBytesError{Limit: maxLoginBodyBytes}
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxLoginBodyBytes)
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func failLoginBody(c *gin.Context, err error, message string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		failKey(c, http.StatusRequestEntityTooLarge, "request_too_large", "请求体过大")
		return
	}
	failKey(c, http.StatusBadRequest, "invalid_request", message)
}

type passwordUpdateRequest struct {
	OldPassword     string `json:"old_password"`
	NewPassword     string `json:"new_password"`
	ConfirmPassword string `json:"confirm_password"`
}

type languageUpdateRequest struct {
	Language string `json:"language"`
}

type signatureUpdateRequest struct {
	Signature string `json:"signature"`
}

// maxSignatureBytes 限制签名 HTML（含内嵌 data URL 图片）的最大字节数。
const maxSignatureBytes = 512 * 1024

type banDTO struct {
	IPAddress string    `json:"ip_address"`
	Reason    string    `json:"reason"`
	FailCount int       `json:"fail_count"`
	BanCount  int       `json:"ban_count"`
	ExpiresAt time.Time `json:"expires_at"`
}

func toBanDTO(entry *db.BanEntry) *banDTO {
	if entry == nil {
		return nil
	}
	return &banDTO{
		IPAddress: entry.IPAddress,
		Reason:    entry.Reason,
		FailCount: entry.FailCount,
		BanCount:  entry.BanCount,
		ExpiresAt: entry.ExpiresAt,
	}
}

func failBanned(c *gin.Context, entry *db.BanEntry) {
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
		"error": i18n.T(langOf(c), "访问被禁止"),
		"code":  "banned",
		"ban":   toBanDTO(entry),
	})
}

// writeSessionCookie 把服务端会话 ID 与用户信息写入 cookie（先清空旧
// 状态，防止残留值）。数据库中的会话记录才是权威状态。
func (h *AuthHandler) writeSessionCookie(c *gin.Context, user *db.User, sess *db.WebSession) error {
	session := sessions.Default(c)
	session.Clear()
	session.Set(websession.CookieKey, sess.ID)
	session.Set("userID", user.ID)
	session.Set("userEmail", user.Username+"@"+user.Domain.Name)
	session.Set("isAdmin", user.IsAdmin)
	session.Set("loginAt", sess.LoginAt.Unix())
	session.Set("renewedAt", sess.RenewedAt.Unix())
	return session.Save()
}

// setLoginSession 创建服务端会话并写入 cookie；同一浏览器的旧会话记录
// 会被删除，其他设备/浏览器不受影响。
func (h *AuthHandler) setLoginSession(c *gin.Context, user *db.User) error {
	session := sessions.Default(c)
	oldID, _ := session.Get(websession.CookieKey).(string)

	sess, err := h.stores.WebSessions.Create(user.ID)
	if err != nil {
		return err
	}
	if err := h.writeSessionCookie(c, user, sess); err != nil {
		_ = h.stores.WebSessions.Delete(sess.ID)
		return err
	}
	if oldID != "" && oldID != sess.ID {
		_ = h.stores.WebSessions.Delete(oldID)
	}
	return nil
}

// SiteConfig 返回公开的前端配置（应用名、时区、外部登录开关、外部头像配置）。
func (h *AuthHandler) SiteConfig(c *gin.Context) {
	avatarConfig := gin.H{
		"enabled":      false,
		"proxy":        false,
		"url_template": avatar.DefaultURLTemplate,
	}
	if h.stores != nil && h.stores.Avatar != nil {
		if settings, err := h.stores.Avatar.GetSettings(); err == nil && settings != nil {
			avatarConfig = gin.H{
				"enabled":      settings.Enabled,
				"proxy":        settings.Proxy,
				"url_template": settings.URLTemplate,
			}
		}
	}
	ok(c, gin.H{
		"name":            "MailGo",
		"timezone":        h.timezone,
		"oauth2_enabled":  h.authCfg.OAuth2Enabled,
		"oauth2_provider": h.authCfg.OAuth2Provider,
		"ldap_enabled":    h.authCfg.LDAPEnabled,
		"avatar":          avatarConfig,
	})
}

// BanStatus 返回当前客户端 IP 的封禁状态（封禁页展示用，允许被封 IP 访问）。
func (h *AuthHandler) BanStatus(c *gin.Context) {
	banned, entry := h.stores.Bans.IsBanned(c.ClientIP())
	if !banned {
		ok(c, gin.H{"banned": false})
		return
	}
	ok(c, gin.H{"banned": true, "ban": toBanDTO(entry)})
}

// Login authenticates an email/password pair and creates a session.
func (h *AuthHandler) Login(c *gin.Context) {
	ip := c.ClientIP()
	if banned, entry := h.stores.Bans.IsBanned(ip); banned {
		failBanned(c, entry)
		return
	}

	var req loginRequest
	if err := readLoginJSON(c, &req); err != nil || req.Email == "" || req.Password == "" {
		failLoginBody(c, err, "请输入邮箱和密码")
		return
	}

	user, err := h.stores.Users.Authenticate(req.Email, req.Password)
	if err != nil {
		knownUser := h.stores.Users.LoginExists(req.Email)
		banned, failCount := h.stores.RecordAuthFailure(ip, h.banCfg.MaxFailAttempts, h.banCfg.BanDurationMin, "登录失败次数过多", knownUser)
		if banned {
			entry, _ := h.stores.Bans.GetByIP(ip)
			failBanned(c, entry)
			return
		}
		remaining := h.banCfg.MaxFailAttempts - failCount
		failKey(c, http.StatusUnauthorized, "invalid_credentials",
			"用户名或密码错误，还剩 %d 次尝试机会", remaining)
		return
	}

	h.stores.Bans.ResetFail(ip)
	if err := h.setLoginSession(c, user); err != nil {
		failKey(c, http.StatusInternalServerError, "session_failed", "会话保存失败，请重试")
		return
	}
	ok(c, gin.H{"user": toUserDTO(user)})
}

// LDAPLogin handles LDAP authentication.
func (h *AuthHandler) LDAPLogin(c *gin.Context) {
	ip := c.ClientIP()
	if banned, entry := h.stores.Bans.IsBanned(ip); banned {
		failBanned(c, entry)
		return
	}

	var req ldapLoginRequest
	if err := readLoginJSON(c, &req); err != nil || req.Username == "" || req.Password == "" {
		failLoginBody(c, err, "请输入LDAP用户名和密码")
		return
	}

	provider := auth.NewLDAPProvider(h.authCfg)
	email, err := provider.Authenticate(map[string]string{
		"username": req.Username,
		"password": req.Password,
	})
	if err != nil {
		log.Printf("LDAP 认证失败: %v", err)
		banned, failCount := h.stores.RecordAuthFailure(ip, h.banCfg.MaxFailAttempts, h.banCfg.BanDurationMin, "LDAP 登录失败次数过多", true)
		if banned {
			entry, _ := h.stores.Bans.GetByIP(ip)
			failBanned(c, entry)
			return
		}
		remaining := h.banCfg.MaxFailAttempts - failCount
		failKey(c, http.StatusUnauthorized, "ldap_failed",
			"LDAP 认证失败，还剩 %d 次尝试机会", remaining)
		return
	}

	user, err := h.stores.Users.GetByEmail(email)
	if err != nil {
		failKey(c, http.StatusForbidden, "user_not_provisioned", "LDAP 账号未接入本系统，请联系管理员")
		return
	}
	if !user.IsActive {
		failKey(c, http.StatusForbidden, "account_disabled", "用户已被禁用")
		return
	}

	h.stores.Bans.ResetFail(ip)
	if err := h.setLoginSession(c, user); err != nil {
		failKey(c, http.StatusInternalServerError, "session_failed", "会话保存失败，请重试")
		return
	}
	ok(c, gin.H{"user": toUserDTO(user)})
}

// Me returns the currently authenticated user.
func (h *AuthHandler) Me(c *gin.Context) {
	value, _ := c.Get("currentUser")
	user, _ := value.(*db.User)
	if user == nil {
		failKey(c, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	ok(c, toUserDTO(user))
}

// UpdatePassword changes the current user's password.
func (h *AuthHandler) UpdatePassword(c *gin.Context) {
	value, _ := c.Get("currentUser")
	currentUser, _ := value.(*db.User)
	if currentUser == nil {
		failKey(c, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}

	var req passwordUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(currentUser.PasswordHash), []byte(req.OldPassword)); err != nil {
		failKey(c, http.StatusBadRequest, "current_password_wrong", "当前密码不正确")
		return
	}
	if req.NewPassword == "" {
		failKey(c, http.StatusBadRequest, "new_password_required", "新密码不能为空")
		return
	}
	if len(req.NewPassword) < minPasswordLength {
		failKey(c, http.StatusBadRequest, "password_too_short", "密码长度至少为 8 个字符")
		return
	}
	if req.NewPassword != req.ConfirmPassword {
		failKey(c, http.StatusBadRequest, "password_mismatch", "两次输入的密码不一致")
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "password_hash_failed", "密码加密失败")
		return
	}
	// 密码更新与撤销全部旧会话在同一事务内完成：此前被复制的 cookie
	// 立即失效，同时给当前浏览器换发一条新会话。
	sess, err := h.stores.UpdatePasswordAndRotateSessions(currentUser.ID, string(hashedPassword))
	if err != nil {
		failKey(c, http.StatusInternalServerError, "password_update_failed", "密码更新失败")
		return
	}
	currentUser.MustChangePassword = false
	if err := h.writeSessionCookie(c, currentUser, sess); err != nil {
		// 密码已更新、旧会话已撤销；只是当前浏览器 cookie 写入失败。
		// 清空本地会话让用户重新登录，避免继续使用旧 cookie。
		log.Printf("web: 改密后写入新会话 cookie 失败 user=%d: %v", currentUser.ID, err)
		session := sessions.Default(c)
		session.Clear()
		_ = session.Save()
	}
	noContent(c)
}

// UpdateLanguage persists the interface language preference.
func (h *AuthHandler) UpdateLanguage(c *gin.Context) {
	value, _ := c.Get("currentUser")
	currentUser, _ := value.(*db.User)
	if currentUser == nil {
		failKey(c, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}

	var req languageUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	lang := normLang(req.Language)
	if err := h.stores.Users.UpdateLanguage(currentUser.ID, lang); err != nil {
		failKey(c, http.StatusInternalServerError, "language_update_failed", "语言偏好保存失败")
		return
	}
	currentUser.Language = lang
	noContent(c)
}

// signatureHasContent 判断签名 HTML 是否包含实际内容：文字或图片均可，
// 仅含空段落/换行（Quill 空内容 <p><br></p>）视为空。
func signatureHasContent(value string) bool {
	return htmlHasContent(value)
}

// normalizeSignature 归一化签名 HTML：仅空白或空富文本结构保存为空串（清除）。
func normalizeSignature(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || !signatureHasContent(trimmed) {
		return ""
	}
	return trimmed
}

// UpdateSignature persists the current user's mail signature (rich-text HTML).
func (h *AuthHandler) UpdateSignature(c *gin.Context) {
	value, _ := c.Get("currentUser")
	currentUser, _ := value.(*db.User)
	if currentUser == nil {
		failKey(c, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}

	var req signatureUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	signature := normalizeSignature(req.Signature)
	if len([]byte(signature)) > maxSignatureBytes {
		failKey(c, http.StatusBadRequest, "signature_too_long",
			"签名内容过长（最多 %d KB）", maxSignatureBytes/1024)
		return
	}
	if err := h.stores.Users.UpdateSignature(currentUser.ID, signature); err != nil {
		failKey(c, http.StatusInternalServerError, "signature_update_failed", "保存签名失败: %v", err)
		return
	}
	currentUser.Signature = signature
	noContent(c)
}

// OAuth2 state cookie 配置。state 用于防止登录 CSRF / 授权码注入：
// 发起授权时下发随机值，回调时必须原样带回。
//
// 注意 state 不能放进主会话 cookie：主会话是 SameSite=Strict，
// OAuth2 回调是从 IdP 发起的跨站顶级导航，浏览器不会携带 Strict
// cookie，因此使用独立的短期 SameSite=Lax cookie。
const (
	oauth2StateCookie  = "mail_go_oauth2_state"
	oauth2StateMaxAge  = 600 // 秒，10 分钟内完成授权流程
	oauth2StateRandLen = 16  // 随机字节数（hex 编码后 32 字符）
)

// randomOAuth2State generates a hex-encoded cryptographically random state.
func randomOAuth2State() (string, error) {
	buf := make([]byte, oauth2StateRandLen)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成 OAuth2 state 失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func redirectLoginError(c *gin.Context, code string) {
	c.Redirect(http.StatusFound, "/login?error="+code)
}

// OAuth2Start redirects to the OAuth2 provider's authorization page.
func (h *AuthHandler) OAuth2Start(c *gin.Context) {
	if !h.authCfg.OAuth2Enabled {
		failKey(c, http.StatusBadRequest, "oauth2_disabled", "OAuth2 未启用")
		return
	}

	provider := auth.NewOAuth2Provider(h.authCfg)
	state, err := randomOAuth2State()
	if err != nil {
		log.Printf("生成 OAuth2 state 失败: %v", err)
		failKey(c, http.StatusInternalServerError, "oauth2_unavailable", "OAuth2 登录暂不可用，请稍后重试")
		return
	}
	c.SetCookie(oauth2StateCookie, state, oauth2StateMaxAge, "/auth/oauth2", "", true, true)
	c.Redirect(http.StatusFound, provider.GetAuthURL(state))
}

// OAuth2Callback handles the OAuth2 provider's callback after authorization.
func (h *AuthHandler) OAuth2Callback(c *gin.Context) {
	if !h.authCfg.OAuth2Enabled {
		redirectLoginError(c, "oauth_failed")
		return
	}

	cookieState, cookieErr := c.Cookie(oauth2StateCookie)
	reqState := c.Query("state")
	if cookieErr != nil || reqState == "" ||
		subtle.ConstantTimeCompare([]byte(cookieState), []byte(reqState)) != 1 {
		redirectLoginError(c, "oauth_state")
		return
	}
	// state 一次性使用：无论后续成败都立即失效
	c.SetCookie(oauth2StateCookie, "", -1, "/auth/oauth2", "", true, true)

	code := c.Query("code")
	if code == "" {
		redirectLoginError(c, "oauth_failed")
		return
	}

	provider := auth.NewOAuth2Provider(h.authCfg)
	email, err := provider.HandleCallback(code)
	if err != nil {
		log.Printf("OAuth2 回调失败: %v", err)
		redirectLoginError(c, "oauth_failed")
		return
	}

	user, err := h.stores.Users.GetByEmail(email)
	if err != nil {
		redirectLoginError(c, "user_not_provisioned")
		return
	}
	if !user.IsActive {
		redirectLoginError(c, "account_disabled")
		return
	}

	if err := h.setLoginSession(c, user); err != nil {
		redirectLoginError(c, "session_failed")
		return
	}
	c.Redirect(http.StatusFound, "/")
}

// Logout revokes the current server-side session and clears the cookie.
// 被复制出去的旧 cookie 因服务端记录已删除而立即失效，其他设备的会话
// 不受影响。
func (h *AuthHandler) Logout(c *gin.Context) {
	session := sessions.Default(c)
	if id, ok := session.Get(websession.CookieKey).(string); ok && id != "" {
		if err := h.stores.WebSessions.Delete(id); err != nil {
			log.Printf("web: 退出时删除会话失败: %v", err)
		}
	}
	session.Clear()
	_ = session.Save()
	noContent(c)
}
