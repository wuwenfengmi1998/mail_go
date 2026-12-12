package middleware

import (
	"net/http"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/i18n"
	"mail_go/internal/store"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

const (
	// sessionAbsoluteMaxAge 会话绝对过期时间：超过后强制重新登录。
	sessionAbsoluteMaxAge = 7 * 24 * time.Hour
	// sessionSlidingRefresh 滑动续期阈值：距上次刷新超过该时长则更新
	// loginAt 并写回 cookie，保持活跃用户不中断（约 12 小时写回一次）。
	sessionSlidingRefresh = 12 * time.Hour
)

// sessionInt64 兼容不同底层 session store 解码出的整数类型。
func sessionInt64(v interface{}) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case uint:
		return int64(n), true
	case uint64:
		return int64(n), true
	case float64:
		return int64(n), true
	default:
		return 0, false
	}
}

func unauthenticated(c *gin.Context, lang string) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
		"error": i18n.T(lang, "未登录"),
		"code":  "unauthenticated",
	})
}

// AuthMiddleware checks for a valid session and loads the current user
// into the Gin context. API requests receive JSON 401 instead of a redirect.
func AuthMiddleware(stores *store.Stores) gin.HandlerFunc {
	return func(c *gin.Context) {
		lang := i18n.FromAcceptLanguage(c.GetHeader("Accept-Language"))
		session := sessions.Default(c)
		userID := session.Get("userID")
		if userID == nil {
			unauthenticated(c, lang)
			return
		}

		if loginAt, ok := sessionInt64(session.Get("loginAt")); ok {
			elapsed := time.Since(time.Unix(loginAt, 0))
			if elapsed > sessionAbsoluteMaxAge {
				session.Clear()
				_ = session.Save()
				unauthenticated(c, lang)
				return
			}
			if elapsed > sessionSlidingRefresh {
				session.Set("loginAt", time.Now().Unix())
				_ = session.Save()
			}
		}

		var id uint
		switch v := userID.(type) {
		case uint:
			id = v
		case int:
			id = uint(v)
		case int64:
			id = uint(v)
		case float64:
			id = uint(v)
		default:
			session.Clear()
			_ = session.Save()
			unauthenticated(c, lang)
			return
		}

		user, err := stores.Users.GetByID(id)
		if err != nil {
			session.Clear()
			_ = session.Save()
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
