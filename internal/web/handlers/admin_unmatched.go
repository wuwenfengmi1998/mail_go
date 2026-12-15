package handlers

import (
	"log"
	"net/http"
	"strings"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
)

const (
	maxUnmatchedBatchDelete = 1000
	maxUnmatchedQuotaGB     = 1 << 20 // 上限 1 PiB，防止整数溢出
)

type unmatchedAttachmentDTO struct {
	ID          uint   `json:"id"`
	FileName    string `json:"file_name"`
	FileSize    int64  `json:"file_size"`
	ContentType string `json:"content_type"`
}

func toUnmatchedAttachmentDTO(att *db.UnmatchedAttachment) unmatchedAttachmentDTO {
	return unmatchedAttachmentDTO{
		ID:          att.ID,
		FileName:    att.FileName,
		FileSize:    att.FileSize,
		ContentType: att.ContentType,
	}
}

type unmatchedMessageDTO struct {
	ID           uint                     `json:"id"`
	EnvelopeFrom string                   `json:"envelope_from"`
	EnvelopeTo   string                   `json:"envelope_to"`
	Kind         string                   `json:"kind"`
	ClientIP     string                   `json:"client_ip"`
	Helo         string                   `json:"helo"`
	MessageID    string                   `json:"message_id"`
	FromAddr     string                   `json:"from_addr"`
	FromName     string                   `json:"from_name"`
	FromEmail    string                   `json:"from_email"`
	ToAddr       string                   `json:"to_addr"`
	Subject      string                   `json:"subject"`
	SizeBytes    int64                    `json:"size_bytes"`
	AuthSPF      string                   `json:"auth_spf"`
	AuthDKIM     string                   `json:"auth_dkim"`
	AuthDMARC    string                   `json:"auth_dmarc"`
	AuthDetail   string                   `json:"auth_detail"`
	CreatedAt    time.Time                `json:"created_at"`
	TextBody     string                   `json:"text_body,omitempty"`
	HTMLBody     string                   `json:"html_body,omitempty"`
	RawData      string                   `json:"raw_data,omitempty"`
	Attachments  []unmatchedAttachmentDTO `json:"attachments,omitempty"`
}

func toUnmatchedMessageDTO(msg *db.UnmatchedMessage) unmatchedMessageDTO {
	fromName, fromEmail := splitAddress(msg.FromAddr)
	return unmatchedMessageDTO{
		ID:           msg.ID,
		EnvelopeFrom: msg.EnvelopeFrom,
		EnvelopeTo:   msg.EnvelopeTo,
		Kind:         msg.Kind,
		ClientIP:     msg.ClientIP,
		Helo:         msg.Helo,
		MessageID:    msg.MessageID,
		FromAddr:     msg.FromAddr,
		FromName:     fromName,
		FromEmail:    fromEmail,
		ToAddr:       msg.ToAddr,
		Subject:      msg.Subject,
		SizeBytes:    msg.SizeBytes,
		AuthSPF:      msg.AuthSPF,
		AuthDKIM:     msg.AuthDKIM,
		AuthDMARC:    msg.AuthDMARC,
		AuthDetail:   msg.AuthDetail,
		CreatedAt:    msg.CreatedAt,
	}
}

func toUnmatchedDetailDTO(msg *db.UnmatchedMessage, attachments []db.UnmatchedAttachment) unmatchedMessageDTO {
	dto := toUnmatchedMessageDTO(msg)
	dto.TextBody = msg.TextBody
	dto.HTMLBody = msg.HtmlBody
	dto.RawData = msg.RawData
	dto.Attachments = make([]unmatchedAttachmentDTO, 0, len(attachments))
	for i := range attachments {
		dto.Attachments = append(dto.Attachments, toUnmatchedAttachmentDTO(&attachments[i]))
	}
	return dto
}

// ListUnmatchedMails 返回调试邮件列表、筛选结果与开关/配额状态。
func (h *AdminHandler) ListUnmatchedMails(c *gin.Context) {
	page, size := parsePage(c, 20)
	kind := strings.TrimSpace(c.Query("kind"))
	if kind != "" && kind != db.UnmatchedKindUnknownUser &&
		kind != db.UnmatchedKindUnknownDomain && kind != db.UnmatchedKindSenderAuthFailed {
		kind = ""
	}
	filter := store.UnmatchedMessageFilter{
		Query: strings.TrimSpace(c.Query("q")),
		Kind:  kind,
		From:  h.parseDateQuery(c.Query("from")),
		To:    h.parseDateQuery(c.Query("to")),
	}
	if !filter.To.IsZero() {
		filter.To = filter.To.AddDate(0, 0, 1)
	}

	settings, err := h.stores.Unmatched.GetSettings()
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_unmatched_failed", "加载调试邮件设置失败: %v", err)
		return
	}
	messages, total, err := h.stores.Unmatched.List(page, size, filter)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_unmatched_failed", "加载调试邮件失败: %v", err)
		return
	}
	items := make([]unmatchedMessageDTO, 0, len(messages))
	for i := range messages {
		items = append(items, toUnmatchedMessageDTO(&messages[i]))
	}
	ok(c, gin.H{
		"items":       items,
		"total":       total,
		"page":        page,
		"page_size":   size,
		"enabled":     settings.Enabled,
		"quota_bytes": settings.QuotaBytes,
		"used_bytes":  settings.UsedBytes,
	})
}

// GetUnmatchedMail 返回单封调试邮件详情。
func (h *AdminHandler) GetUnmatchedMail(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	msg, err := h.stores.Unmatched.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "unmatched_mail_not_found", "邮件不存在")
		return
	}
	attachments, err := h.stores.Unmatched.ListAttachments(id)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_unmatched_failed", "加载调试邮件失败: %v", err)
		return
	}
	ok(c, toUnmatchedDetailDTO(msg, attachments))
}

func (h *AdminHandler) removeUnmatchedFiles(paths []string) {
	if h.storage == nil {
		return
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		if err := h.storage.Delete(path); err != nil {
			log.Printf("admin: 删除调试邮件附件文件失败 %s: %v", path, err)
		}
	}
}

// DeleteUnmatchedMail 删除单封调试邮件及其附件。
func (h *AdminHandler) DeleteUnmatchedMail(c *gin.Context) {
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	if _, err := h.stores.Unmatched.GetByID(id); err != nil {
		failKey(c, http.StatusNotFound, "unmatched_mail_not_found", "邮件不存在")
		return
	}
	result, err := h.stores.Unmatched.DeleteMessages([]uint{id})
	if err != nil {
		failKey(c, http.StatusInternalServerError, "delete_unmatched_failed", "删除调试邮件失败: %v", err)
		return
	}
	h.removeUnmatchedFiles(result.FilePaths)
	noContent(c)
}

type unmatchedBatchDeletePayload struct {
	IDs []uint `json:"ids"`
}

// BatchDeleteUnmatchedMails 批量删除选中的调试邮件。
func (h *AdminHandler) BatchDeleteUnmatchedMails(c *gin.Context) {
	var req unmatchedBatchDeletePayload
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	seen := make(map[uint]bool, len(req.IDs))
	ids := make([]uint, 0, len(req.IDs))
	for _, id := range req.IDs {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		failKey(c, http.StatusBadRequest, "invalid_request", "请选择要删除的邮件")
		return
	}
	if len(ids) > maxUnmatchedBatchDelete {
		failKey(c, http.StatusBadRequest, "too_many_ids", "单次最多删除 %d 封邮件", maxUnmatchedBatchDelete)
		return
	}
	result, err := h.stores.Unmatched.DeleteMessages(ids)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "delete_unmatched_failed", "删除调试邮件失败: %v", err)
		return
	}
	h.removeUnmatchedFiles(result.FilePaths)
	ok(c, gin.H{
		"deleted":     result.DeletedCount,
		"freed_bytes": result.FreedBytes,
	})
}

// ClearUnmatchedMails 一键清空全部调试邮件及附件。
func (h *AdminHandler) ClearUnmatchedMails(c *gin.Context) {
	result, err := h.stores.Unmatched.Clear()
	if err != nil {
		failKey(c, http.StatusInternalServerError, "clear_unmatched_failed", "清空调试邮件失败: %v", err)
		return
	}
	h.removeUnmatchedFiles(result.FilePaths)
	log.Printf("admin: 已清空 %d 封调试邮件，释放 %d 字节", result.DeletedCount, result.FreedBytes)
	ok(c, gin.H{
		"deleted":     result.DeletedCount,
		"freed_bytes": result.FreedBytes,
	})
}

type unmatchedSettingsPayload struct {
	Enabled *bool  `json:"enabled"`
	QuotaGB *int64 `json:"quota_gb"`
}

// UpdateUnmatchedSettings 更新调试邮件捕获开关与/或存储配额。
func (h *AdminHandler) UpdateUnmatchedSettings(c *gin.Context) {
	var req unmatchedSettingsPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	if req.Enabled == nil && req.QuotaGB == nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "缺少要更新的设置项")
		return
	}
	var quotaBytes *int64
	if req.QuotaGB != nil {
		if *req.QuotaGB <= 0 || *req.QuotaGB > maxUnmatchedQuotaGB {
			failKey(c, http.StatusBadRequest, "invalid_quota", "存储配额必须为正整数（GB）")
			return
		}
		value := *req.QuotaGB * 1024 * 1024 * 1024
		quotaBytes = &value
	}
	settings, err := h.stores.Unmatched.UpdateSettings(req.Enabled, quotaBytes)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "update_unmatched_failed", "更新调试邮件设置失败: %v", err)
		return
	}
	ok(c, gin.H{
		"enabled":     settings.Enabled,
		"quota_bytes": settings.QuotaBytes,
		"used_bytes":  settings.UsedBytes,
	})
}

func (h *AdminHandler) unmatchedAttachment(c *gin.Context) *db.UnmatchedAttachment {
	id, valid := parseIDParam(c)
	if !valid {
		return nil
	}
	attachment, err := h.stores.Unmatched.GetAttachmentByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "attachment_not_found", "附件不存在")
		return nil
	}
	return attachment
}

// AdminDownloadUnmatchedAttachment 下载调试邮件的附件。
func (h *AdminHandler) AdminDownloadUnmatchedAttachment(c *gin.Context) {
	attachment := h.unmatchedAttachment(c)
	if attachment == nil {
		return
	}
	serveAttachmentFile(c, h.storage, &db.Attachment{
		FileName:    attachment.FileName,
		FilePath:    attachment.FilePath,
		ContentType: attachment.ContentType,
	}, false)
}

// AdminPreviewUnmatchedAttachment 以图片形式内联预览调试邮件附件。
func (h *AdminHandler) AdminPreviewUnmatchedAttachment(c *gin.Context) {
	attachment := h.unmatchedAttachment(c)
	if attachment == nil {
		return
	}
	serveAttachmentFile(c, h.storage, &db.Attachment{
		FileName:    attachment.FileName,
		FilePath:    attachment.FilePath,
		ContentType: attachment.ContentType,
	}, true)
}
