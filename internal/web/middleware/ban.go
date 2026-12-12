package middleware

import (
	"net/http"

	"mail_go/internal/i18n"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
)

// BanMiddleware checks if the client IP is currently banned and returns a
// structured JSON 403 response. SPA pages/assets are not affected so the
// banned page itself can still load.
func BanMiddleware(stores *store.Stores) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		banned, entry := stores.Bans.IsBanned(ip)
		if !banned {
			c.Next()
			return
		}

		lang := i18n.FromAcceptLanguage(c.GetHeader("Accept-Language"))
		payload := gin.H{
			"error": i18n.T(lang, "访问被禁止"),
			"code":  "banned",
		}
		if entry != nil {
			payload["ban"] = gin.H{
				"ip_address": entry.IPAddress,
				"reason":     entry.Reason,
				"fail_count": entry.FailCount,
				"ban_count":  entry.BanCount,
				"expires_at": entry.ExpiresAt,
			}
		}
		c.AbortWithStatusJSON(http.StatusForbidden, payload)
	}
}
