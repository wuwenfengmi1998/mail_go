package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"mail_go/internal/avatar"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
)

// AvatarHandler 处理外部头像配置管理与服务器代理加载。
type AvatarHandler struct {
	stores   *store.Stores
	fetcher  *avatar.Fetcher
	fallback *avatar.FallbackGenerator
}

// NewAvatarHandler creates a new AvatarHandler.
func NewAvatarHandler(stores *store.Stores) *AvatarHandler {
	return &AvatarHandler{
		stores:   stores,
		fetcher:  avatar.NewFetcher(),
		fallback: avatar.NewFallbackGenerator(),
	}
}

type avatarSettingsDTO struct {
	Enabled     bool   `json:"enabled"`
	URLTemplate string `json:"url_template"`
	Proxy       bool   `json:"proxy"`
}

func toAvatarSettingsDTO(settings *store.AvatarSettings) avatarSettingsDTO {
	if settings == nil {
		return avatarSettingsDTO{}
	}
	return avatarSettingsDTO{
		Enabled:     settings.Enabled,
		URLTemplate: settings.URLTemplate,
		Proxy:       settings.Proxy,
	}
}

// GetSettings 返回外部头像配置（管理员接口）。
func (h *AvatarHandler) GetSettings(c *gin.Context) {
	settings, err := h.stores.Avatar.GetSettings()
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_avatar_settings_failed", "加载外部头像设置失败: %v", err)
		return
	}
	ok(c, toAvatarSettingsDTO(settings))
}

type avatarSettingsPayload struct {
	Enabled     *bool   `json:"enabled"`
	URLTemplate *string `json:"url_template"`
	Proxy       *bool   `json:"proxy"`
}

// UpdateSettings 更新外部头像总开关、URL 模板与代理开关（管理员接口）。
func (h *AvatarHandler) UpdateSettings(c *gin.Context) {
	var req avatarSettingsPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	if req.Enabled == nil && req.URLTemplate == nil && req.Proxy == nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "缺少要更新的设置项")
		return
	}
	var urlTemplate *string
	if req.URLTemplate != nil {
		trimmed := strings.TrimSpace(*req.URLTemplate)
		if err := avatar.ValidateTemplate(trimmed); err != nil {
			var templateErr *avatar.TemplateError
			if errors.As(err, &templateErr) {
				failKey(c, http.StatusBadRequest, "invalid_avatar_url", templateErr.Key, templateErr.Args...)
			} else {
				failKey(c, http.StatusBadRequest, "invalid_avatar_url", "外部头像 URL 模板无效")
			}
			return
		}
		urlTemplate = &trimmed
	}
	settings, err := h.stores.Avatar.UpdateSettings(req.Enabled, urlTemplate, req.Proxy)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "update_avatar_settings_failed", "更新外部头像设置失败: %v", err)
		return
	}
	ok(c, toAvatarSettingsDTO(settings))
}

// Proxy 由服务器代理加载外部头像图片并返回给浏览器。
func (h *AvatarHandler) Proxy(c *gin.Context) {
	settings, err := h.stores.Avatar.GetSettings()
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_avatar_settings_failed", "加载外部头像设置失败: %v", err)
		return
	}
	if !settings.Enabled || !settings.Proxy {
		failKey(c, http.StatusNotFound, "avatar_proxy_disabled", "外部头像代理未启用")
		return
	}
	email := strings.TrimSpace(c.Query("email"))
	if email == "" || len(email) > 320 {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	size := 0
	if value, err := strconv.Atoi(c.Query("size")); err == nil {
		size = value
	}
	upstream, err := avatar.RenderURL(settings.URLTemplate, email, size)
	if err != nil {
		failKey(c, http.StatusBadGateway, "avatar_url_invalid", "外部头像 URL 配置无效")
		return
	}
	image, err := h.fetcher.Fetch(c.Request.Context(), upstream)
	if err != nil {
		generated, genErr := h.fallback.Image(email, size)
		if genErr != nil {
			failKey(c, http.StatusBadGateway, "avatar_generate_failed", "生成默认头像失败: %v", genErr)
			return
		}
		image = generated
	}
	c.Header("Cache-Control", "private, max-age=86400")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, image.ContentType, image.Data)
}
