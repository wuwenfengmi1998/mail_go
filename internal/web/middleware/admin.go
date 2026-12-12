package middleware

import (
	"net/http"

	"mail_go/internal/i18n"

	"github.com/gin-gonic/gin"
)

// AdminMiddleware checks that the current user has admin privileges.
// Must be used after AuthMiddleware so that "currentUser" is available.
func AdminMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		lang := i18n.FromAcceptLanguage(c.GetHeader("Accept-Language"))
		if value, ok := c.Get("lang"); ok {
			if s, ok := value.(string); ok && i18n.Supported(s) {
				lang = s
			}
		}
		user := CurrentUser(c)
		if user == nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error": i18n.T(lang, "禁止访问"),
				"code":  "forbidden",
			})
			return
		}
		if !user.IsAdmin {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error": i18n.T(lang, "禁止访问：需要管理员权限"),
				"code":  "forbidden",
			})
			return
		}
		c.Next()
	}
}
