package handlers

import (
	"net/http"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mail_go/internal/db"
	"mail_go/internal/i18n"
	"mail_go/internal/imip"
	"mail_go/internal/mailutil"

	"github.com/gin-gonic/gin"
)

// fail 返回统一的 JSON 错误结构：{error, code}。
func fail(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": message, "code": code})
}

// failKey 用服务端 i18n 目录本地化错误消息。
func failKey(c *gin.Context, status int, code, key string, args ...interface{}) {
	fail(c, status, code, i18n.TF(langOf(c), key, args...))
}

func ok(c *gin.Context, value interface{}) {
	c.JSON(http.StatusOK, value)
}

func created(c *gin.Context, value interface{}) {
	c.JSON(http.StatusCreated, value)
}

func noContent(c *gin.Context) {
	c.Status(http.StatusNoContent)
}

// parseIDParam 解析路径中的 :id，失败时直接写出 400 响应。
func parseIDParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		failKey(c, http.StatusBadRequest, "invalid_id", "无效的ID")
		return 0, false
	}
	return uint(id), true
}

// parsePage 解析 page / page_size 查询参数并做边界限制。
func parsePage(c *gin.Context, defaultSize int) (page, size int) {
	page = 1
	if value, err := strconv.Atoi(c.Query("page")); err == nil && value > 0 {
		page = value
	}
	size = defaultSize
	if value, err := strconv.Atoi(c.Query("page_size")); err == nil && value > 0 && value <= 200 {
		size = value
	}
	return page, size
}

// paginated 构造统一分页响应。
func paginated(items interface{}, total int64, page, size int) gin.H {
	return gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": size,
	}
}

type domainSummaryDTO struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

type userDTO struct {
	ID                 uint             `json:"id"`
	Username           string           `json:"username"`
	Email              string           `json:"email"`
	Domain             domainSummaryDTO `json:"domain"`
	QuotaBytes         int64            `json:"quota_bytes"`
	UsedBytes          int64            `json:"used_bytes"`
	IsActive           bool             `json:"is_active"`
	IsAdmin            bool             `json:"is_admin"`
	MustChangePassword bool             `json:"must_change_password"`
	Language           string           `json:"language"`
	Signature          string           `json:"signature"`
	CreatedAt          time.Time        `json:"created_at"`
}

func toUserDTO(user *db.User) userDTO {
	if user == nil {
		return userDTO{}
	}
	return userDTO{
		ID:                 user.ID,
		Username:           user.Username,
		Email:              user.Username + "@" + user.Domain.Name,
		Domain:             domainSummaryDTO{ID: user.Domain.ID, Name: user.Domain.Name},
		QuotaBytes:         user.QuotaBytes,
		UsedBytes:          user.UsedBytes,
		IsActive:           user.IsActive,
		IsAdmin:            user.IsAdmin,
		MustChangePassword: user.MustChangePassword,
		Language:           user.Language,
		Signature:          user.Signature,
		CreatedAt:          user.CreatedAt,
	}
}

// toAdminUserDTO 输出管理端用户结构：不携带可能内嵌图片的签名，
// 避免用户列表响应体积随签名增大。
func toAdminUserDTO(user *db.User) userDTO {
	dto := toUserDTO(user)
	dto.Signature = ""
	return dto
}

type domainDTO struct {
	ID                uint      `json:"id"`
	Name              string    `json:"name"`
	SmtpPort          int       `json:"smtp_port"`
	ImapPort          int       `json:"imap_port"`
	Pop3Port          int       `json:"pop3_port"`
	TLSEnabled        bool      `json:"tls_enabled"`
	TLSCertPath       string    `json:"tls_cert_path,omitempty"`
	DKIMSelector      string    `json:"dkim_selector,omitempty"`
	DKIMPublicKey     string    `json:"dkim_public_key,omitempty"`
	DKIMConfigured    bool      `json:"dkim_configured"`
	TLSCertConfigured bool      `json:"tls_cert_configured"`
	TLSPublicCert     string    `json:"tls_public_cert,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// toDomainDTO 把域名转换为 API 结构；withSecrets 为 true 时附带
// 公钥证书文本与 DKIM 公钥（仅管理端编辑页需要，私钥永不下发）。
func toDomainDTO(domain *db.Domain, withSecrets bool) domainDTO {
	if domain == nil {
		return domainDTO{}
	}
	dto := domainDTO{
		ID:                domain.ID,
		Name:              domain.Name,
		SmtpPort:          domain.SmtpPort,
		ImapPort:          domain.ImapPort,
		Pop3Port:          domain.Pop3Port,
		TLSEnabled:        domain.TlsEnabled,
		TLSCertPath:       domain.TlsCertPath,
		DKIMSelector:      domain.DkimSelector,
		DKIMConfigured:    domain.DkimPublicKey != "",
		TLSCertConfigured: domain.TlsCertPath != "" && domain.TlsKeyPath != "",
		CreatedAt:         domain.CreatedAt,
		UpdatedAt:         domain.UpdatedAt,
	}
	if withSecrets {
		dto.TLSPublicCert = readTLSCert(domain.TlsCertPath)
		dto.DKIMPublicKey = domain.DkimPublicKey
	}
	return dto
}

type attachmentDTO struct {
	ID          uint   `json:"id"`
	FileName    string `json:"file_name"`
	FileSize    int64  `json:"file_size"`
	ContentType string `json:"content_type"`
}

func toAttachmentDTO(att *db.Attachment) attachmentDTO {
	return attachmentDTO{
		ID:          att.ID,
		FileName:    att.FileName,
		FileSize:    att.FileSize,
		ContentType: att.ContentType,
	}
}

type messageDTO struct {
	ID            uint            `json:"id"`
	UserID        uint            `json:"user_id"`
	Folder        string          `json:"folder"`
	FromAddr      string          `json:"from_addr"`
	FromName      string          `json:"from_name"`
	FromEmail     string          `json:"from_email"`
	ReplyTo       string          `json:"reply_to,omitempty"`
	ToAddr        string          `json:"to_addr"`
	ToName        string          `json:"to_name"`
	ToEmail       string          `json:"to_email"`
	CcAddr        string          `json:"cc_addr"`
	Subject       string          `json:"subject"`
	Snippet       string          `json:"snippet"`
	HasHTML       bool            `json:"has_html"`
	AuthSPF       string          `json:"auth_spf"`
	AuthDKIM      string          `json:"auth_dkim"`
	AuthDMARC     string          `json:"auth_dmarc"`
	AuthDetail    string          `json:"auth_detail"`
	IsRead        bool            `json:"is_read"`
	IsFlagged     bool            `json:"is_flagged"`
	Date          time.Time       `json:"date"`
	OwnerUsername string          `json:"owner_username,omitempty"`
	TextBody      string          `json:"text_body"`
	HTMLBody      string          `json:"html_body"`
	Attachments   []attachmentDTO `json:"attachments"`
	// CalendarInvite 是邮件 text/calendar 部分解析出的 iMIP 邀请，仅详情接口。
	CalendarInvite *imip.Invitation `json:"calendar_invite,omitempty"`
	// ReplyChain 是当前邮件的祖先回复链（最新→最旧），仅详情接口
	// 返回第一批，更多由独立分页接口获取。
	ReplyChain           []messageDTO `json:"reply_chain,omitempty"`
	ReplyChainHasMore    bool         `json:"reply_chain_has_more,omitempty"`
	ReplyChainNextOffset int          `json:"reply_chain_next_offset,omitempty"`
}

func toMessageSummary(message *db.Message) messageDTO {
	fromName, fromEmail := splitAddress(message.FromAddr)
	toName, toEmail := splitAddress(firstAddress(message.ToAddr))
	snippet := ""
	if message.TextBody != "" {
		snippet = truncateRunes(collapseWhitespace(message.TextBody), 120)
	}
	return messageDTO{
		ID:         message.ID,
		UserID:     message.UserID,
		Folder:     message.Folder,
		FromAddr:   message.FromAddr,
		FromName:   fromName,
		FromEmail:  fromEmail,
		ToAddr:     message.ToAddr,
		ToName:     toName,
		ToEmail:    toEmail,
		CcAddr:     message.CcAddr,
		Subject:    message.Subject,
		Snippet:    snippet,
		HasHTML:    message.HtmlBody != "",
		AuthSPF:    message.AuthSPF,
		AuthDKIM:   message.AuthDKIM,
		AuthDMARC:  message.AuthDMARC,
		AuthDetail: message.AuthDetail,
		IsRead:     message.IsRead,
		IsFlagged:  message.IsFlagged,
		Date:       message.Date,
	}
}

func toMessageDetail(message *db.Message, attachments []db.Attachment, ownerUsername string) messageDTO {
	dto := toMessageSummary(message)
	dto.ReplyTo = extractReplyTo(message.RawData)
	dto.TextBody = message.TextBody
	dto.HTMLBody = message.HtmlBody
	dto.OwnerUsername = ownerUsername
	dto.Attachments = make([]attachmentDTO, 0, len(attachments))
	for i := range attachments {
		dto.Attachments = append(dto.Attachments, toAttachmentDTO(&attachments[i]))
	}
	return dto
}

// splitAddress 解析 RFC 5322 地址并解码 RFC 2047 编码字。
func splitAddress(raw string) (name, email string) {
	raw = strings.TrimSpace(raw)
	parser := mail.AddressParser{WordDecoder: mailutil.NewWordDecoder()}
	if addr, err := parser.Parse(raw); err == nil {
		if addr.Name == "" {
			return addr.Address, addr.Address
		}
		return addr.Name, addr.Address
	}
	value := strings.TrimSpace(mailutil.DecodeRFC2047(raw))
	if value == "" {
		return "", ""
	}
	if lt := strings.IndexByte(value, '<'); lt >= 0 {
		name = strings.Trim(strings.TrimSpace(value[:lt]), `"' `)
		if gt := strings.IndexByte(value[lt:], '>'); gt > 0 {
			email = strings.TrimSpace(value[lt+1 : lt+gt])
		}
	}
	if email == "" {
		email = strings.TrimSpace(value)
	}
	if name == "" {
		name = email
	}
	return name, email
}

// firstAddress 取地址列表中的第一个地址（用于 Sent/Drafts 显示收件人）。
func firstAddress(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if index := strings.IndexAny(trimmed, ",;"); index >= 0 {
		return strings.TrimSpace(trimmed[:index])
	}
	return trimmed
}

func collapseWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit]) + "…"
}

// readTLSCert 读取证书文件内容（用于编辑页回显）。
func readTLSCert(path string) string {
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}
