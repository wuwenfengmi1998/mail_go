package middleware

import (
	"errors"
	"log"
	"net/http"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/i18n"
	"mail_go/internal/store"
	"mail_go/internal/websession"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

func unauthenticated(c *gin.Context, lang string) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
		"error": i18n.T(lang, "未登录"),
		"code":  "unauthenticated",
	})
}

// AuthMiddleware checks for a valid server-side session and loads the current
// user into the Gin context. API requests receive JSON 401 instead of a
// redirect.
//
// 会话的绝对过期时间只看数据库中的 LoginAt/ExpiresAt；滑动续期只更新
// RenewedAt，永远不会延长绝对有效期。服务端不存在该会话（已退出、改密
// 撤销、过期清理）时，被复制的 cookie 也立即失效。
func AuthMiddleware(stores *store.Stores) gin.HandlerFunc {
	return func(c *gin.Context) {
		lang := i18n.FromAcceptLanguage(c.GetHeader("Accept-Language"))
		session := sessions.Default(c)

		clearSession := func() {
			session.Clear()
			_ = session.Save()
		}

		userIDValue := session.Get("userID")
		if userIDValue == nil {
			unauthenticated(c, lang)
			return
		}

		var id uint
		switch v := userIDValue.(type) {
		case uint:
			id = v
		case int:
			id = uint(v)
		case int64:
			id = uint(v)
		case float64:
			id = uint(v)
		default:
			clearSession()
			unauthenticated(c, lang)
			return
		}

		sessionID, _ := session.Get(websession.CookieKey).(string)
		if sessionID == "" {
			clearSession()
			unauthenticated(c, lang)
			return
		}

		webSession, err := stores.WebSessions.Get(sessionID)
		if err != nil {
			if errors.Is(err, store.ErrWebSessionNotFound) {
				clearSession()
				unauthenticated(c, lang)
				return
			}
			// 数据库故障不能把所有人误登出，交给上层返回 500。
			log.Printf("web: 查询会话失败: %v", err)
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
				"error": i18n.T(lang, "会话保存失败，请重试"),
				"code":  "session_check_failed",
			})
			return
		}
		if webSession.UserID != id {
			_ = stores.WebSessions.Delete(sessionID)
			clearSession()
			unauthenticated(c, lang)
			return
		}

		now := time.Now()
		if !now.Before(webSession.ExpiresAt) {
			_ = stores.WebSessions.Delete(sessionID)
			clearSession()
			unauthenticated(c, lang)
			return
		}
		if now.Sub(webSession.RenewedAt) > websession.SlidingRefresh {
			if err := stores.WebSessions.Touch(sessionID, now); err != nil {
				log.Printf("web: 更新会话续期时间失败: %v", err)
			} else {
				session.Set("renewedAt", now.Unix())
				_ = session.Save()
			}
		}

		user, err := stores.Users.GetByID(id)
		if err != nil {
			_ = stores.WebSessions.Delete(sessionID)
			clearSession()
			unauthenticated(c, lang)
			return
		}
		if !user.IsActive {
			_ = stores.WebSessions.Delete(sessionID)
			clearSession()
			unauthenticated(c, lang)
			return
		}

		resolvedLang := i18n.Resolve(user.Language, c.GetHeader("Accept-Language"))

		// 首次登录/密码被重置的用户必须先修改密码；仅放行读取自身信息、
		// 修改密码与退出登录接口。
		if user.MustChangePassword && !isPasswordChangeAllowedPath(c.Request.URL.Path) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error": i18n.T(resolvedLang, "请先修改密码"),
				"code":  "password_change_required",
			})
			return
		}

		c.Set("lang", resolvedLang)
		c.Set("currentUser", user)
		c.Set("userID", id)
		c.Next()
	}
}

// isPasswordChangeAllowedPath 返回强制改密期间仍可访问的 API 路径。
func isPasswordChangeAllowedPath(path string) bool {
	switch path {
	case "/api/me", "/api/me/password", "/api/auth/logout", "/api/site", "/api/ban-status":
		return true
	default:
		return false
	}
}

// CurrentUser 从 context 取当前用户（供中间件/处理函数复用）。
func CurrentUser(c *gin.Context) *db.User {
	if value, exists := c.Get("currentUser"); exists {
		if user, ok := value.(*db.User); ok {
			return user
		}
	}
	return nil
}
