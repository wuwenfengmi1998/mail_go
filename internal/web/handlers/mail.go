package handlers

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"net/mail"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"mail_go/internal/autoclassify"
	"mail_go/internal/autoreply"
	"mail_go/internal/dav"
	"mail_go/internal/db"
	"mail_go/internal/forwarding"
	"mail_go/internal/imap_server"
	"mail_go/internal/outbound"
	"mail_go/internal/storage"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// pendingAttachment holds an uploaded attachment while the message is built.
type pendingAttachment struct {
	filename    string
	contentType string
	data        []byte
}

// mailQuotaLedger 记录本次写信中按用户预扣和落库的邮件及附件字节数。
// 任何提前退出路径都通过 reconcile 退还「预扣 - 落库」的差额，避免配额泄漏。
type mailQuotaLedger struct {
	reserved map[uint]int64
	stored   map[uint]int64
}

func newMailQuotaLedger() *mailQuotaLedger {
	return &mailQuotaLedger{
		reserved: make(map[uint]int64),
		stored:   make(map[uint]int64),
	}
}

func (l *mailQuotaLedger) reserve(stores *store.Stores, userID uint, amount int64) (bool, error) {
	if amount <= 0 {
		return true, nil
	}
	ok, err := stores.Users.TryReserveQuota(userID, amount)
	if err != nil || !ok {
		return ok, err
	}
	l.reserved[userID] += amount
	return true, nil
}

func (l *mailQuotaLedger) addStored(userID uint, amount int64) {
	if amount > 0 {
		l.stored[userID] += amount
	}
}

func (l *mailQuotaLedger) reconcile(stores *store.Stores) {
	for userID, reserved := range l.reserved {
		if refund := reserved - l.stored[userID]; refund > 0 {
			_ = stores.Users.UpdateUsedBytes(userID, -refund)
		}
	}
}

// saveMessageAttachments 为一封邮件保存附件文件与记录，返回实际落库字节数。
// 每封邮件（收件箱副本 / Sent 副本）都保存独立文件：PurgeMessages 按消息
// 删除文件并回退所属用户配额，共享路径会导致删除一方后另一方附件失效。
func (h *MailHandler) saveMessageAttachments(messageID uint, attachments []pendingAttachment) int64 {
	var stored int64
	for _, att := range attachments {
		relPath, err := h.storage.Save(att.filename, att.data)
		if err != nil {
			log.Printf("web: 保存附件失败 %q: %v", att.filename, err)
			continue
		}
		record := &db.Attachment{
			MessageID:   messageID,
			FileName:    att.filename,
			FilePath:    relPath,
			ContentType: att.contentType,
			FileSize:    int64(len(att.data)),
		}
		if err := h.stores.Attachments.Create(record); err != nil {
			log.Printf("web: 创建附件记录失败 %q: %v", att.filename, err)
			_ = h.storage.Delete(relPath)
			continue
		}
		stored += record.FileSize
	}
	return stored
}

// base64LineWrap encodes data as base64 wrapped at 76 columns (RFC 2045).
func base64LineWrap(data []byte) string {
	enc := base64.StdEncoding.EncodeToString(data)
	if len(enc) <= 76 {
		return enc
	}
	var sb strings.Builder
	for len(enc) > 76 {
		sb.WriteString(enc[:76])
		sb.WriteString("\r\n")
		enc = enc[76:]
	}
	sb.WriteString(enc)
	return sb.String()
}

// MailHandler handles mail-related JSON APIs.
type MailHandler struct {
	stores   *store.Stores
	storage  *storage.AttachmentStorage
	outbound *outbound.Manager
	// svc 邮箱服务层（IMAP 层共用）：文件夹目录与消息操作同源。
	svc *imap_server.MailboxService
	// pusher 邮件状态变化推送（IMAP 客户端实时同步），可空
	pusher imap_server.Pusher
	// forwarder 用户转发规则执行器（本地投递成功后触发），可空。
	forwarder *forwarding.Forwarder
	// autoReplier 用户自动回复规则执行器（本地投递成功后触发），可空。
	autoReplier *autoreply.Dispatcher
	// classifier 自动分类规则执行器（投递前决定目标文件夹）。
	classifier *autoclassify.Classifier
	// authServID 本地提交写入 Authentication-Results 时使用的 authserv-id。
	authServID string
}

// NewMailHandler creates a new MailHandler.
func NewMailHandler(stores *store.Stores, attStorage *storage.AttachmentStorage, ob *outbound.Manager, svc *imap_server.MailboxService, pusher imap_server.Pusher, authServID string) *MailHandler {
	h := &MailHandler{stores: stores, storage: attStorage, outbound: ob, svc: svc, pusher: pusher, authServID: authServID}
	var enqueuer forwarding.Enqueuer
	if ob != nil {
		enqueuer = ob
	}
	h.forwarder = forwarding.NewForwarder(stores, attStorage, enqueuer, pusher)
	h.autoReplier = autoreply.NewDispatcher(stores, enqueuer, pusher)
	h.classifier = autoclassify.NewClassifier(stores)
	return h
}

type folderDTO struct {
	Name       string `json:"name"`
	SpecialUse string `json:"special_use"`
	Subscribed bool   `json:"subscribed"`
	Total      int64  `json:"total"`
	Unseen     int64  `json:"unseen"`
}

// folderInput 是文件夹创建/重命名的请求体。
type folderInput struct {
	Name string `json:"name"`
}

// moveMessagesInput 是批量移动邮件的请求体。
type moveMessagesInput struct {
	IDs    []uint `json:"ids"`
	Folder string `json:"folder"`
}

// recipientDTO 是写信收件人补全建议。
type recipientDTO struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// recipientCandidate 汇总同一地址的历史使用情况、通讯录与站内目录信息。
type recipientCandidate struct {
	Name        string
	Email       string
	LastUsed    time.Time
	Count       int
	HasHistory  bool
	InContacts  bool
	InCollected bool
	InDirectory bool
}

const (
	// recipientSuggestionLimit 是单次补全返回的最大建议数。
	recipientSuggestionLimit = 8
	// recipientSearchLimit 是每次从历史邮件中扫描的最大候选邮件数。
	recipientSearchLimit = 500
)

// foldersFor 返回当前用户的侧边栏文件夹列表（与 IMAP LIST 同源）。
func (h *MailHandler) foldersFor(userID uint) []imap_server.FolderInfo {
	infos, err := h.svc.List(userID)
	if err != nil {
		log.Printf("web: 加载文件夹列表失败 user=%d: %v", userID, err)
		return nil
	}
	return infos
}

// userEmailOf 从 context 取当前用户完整邮箱（推送用），失败返回空串。
func userEmailOf(c *gin.Context) string {
	if cu, ok := c.Get("currentUser"); ok {
		if u, ok := cu.(*db.User); ok {
			return u.Username + "@" + u.Domain.Name
		}
	}
	return ""
}

// seqOfFolder 返回消息在文件夹中的序号（1 基，与 IMAP 序号排序一致）。
func (h *MailHandler) seqOfFolder(userID uint, folder string, msgID uint) uint32 {
	msgs, err := h.stores.Mails.ListAllByUserAndFolder(userID, folder)
	if err != nil {
		return 0
	}
	for i := range msgs {
		if msgs[i].ID == msgID {
			return uint32(i + 1)
		}
	}
	return 0
}

// purgeMessages 永久删除邮件（含附件文件与配额回退）。
func (h *MailHandler) purgeMessages(c *gin.Context, userID uint, msgs []db.Message) bool {
	if err := h.stores.PurgeMessages(h.storage, userID, msgs); err != nil {
		log.Printf("web: 删除邮件失败: %v", err)
		failKey(c, http.StatusInternalServerError, "delete_failed", "删除失败")
		return false
	}
	return true
}

// failMailboxError 把邮箱服务层错误映射为统一的 HTTP 响应。
func failMailboxError(c *gin.Context, err error, fallbackCode, fallbackKey string) {
	switch {
	case errors.Is(err, store.ErrMailboxInvalid):
		failKey(c, http.StatusBadRequest, "invalid_folder_name", "文件夹名称无效")
	case errors.Is(err, store.ErrMailboxExists):
		failKey(c, http.StatusConflict, "folder_exists", "文件夹已存在")
	case errors.Is(err, store.ErrMailboxNotFound):
		failKey(c, http.StatusNotFound, "folder_not_found", "邮箱不存在")
	case errors.Is(err, store.ErrMailboxSystem):
		failKey(c, http.StatusForbidden, "folder_system", "系统文件夹不能删除或重命名")
	case errors.Is(err, store.ErrMailboxNotEmpty):
		failKey(c, http.StatusConflict, "folder_not_empty", "文件夹不为空，无法删除")
	default:
		log.Printf("web: 文件夹操作失败: %v", err)
		failKey(c, http.StatusInternalServerError, fallbackCode, fallbackKey)
	}
}

// Folders 返回当前用户的文件夹及未读统计。
func (h *MailHandler) Folders(c *gin.Context) {
	userID := c.GetUint("userID")
	infos := h.foldersFor(userID)
	items := make([]folderDTO, 0, len(infos))
	for _, info := range infos {
		items = append(items, folderDTO{
			Name:       info.Name,
			SpecialUse: info.SpecialUse,
			Subscribed: info.Subscribed,
			Total:      info.Total,
			Unseen:     info.Unseen,
		})
	}
	ok(c, gin.H{"items": items})
}

// CreateFolder 创建自定义文件夹。
func (h *MailHandler) CreateFolder(c *gin.Context) {
	userID := c.GetUint("userID")
	var input folderInput
	if err := c.ShouldBindJSON(&input); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求无效")
		return
	}
	name := strings.TrimSpace(input.Name)
	if err := h.svc.Create(userID, name); err != nil {
		failMailboxError(c, err, "create_folder_failed", "创建文件夹失败")
		return
	}
	created(c, gin.H{"name": name})
}

// RenameFolder 重命名自定义文件夹（其中的邮件随文件夹迁移）。
func (h *MailHandler) RenameFolder(c *gin.Context) {
	userID := c.GetUint("userID")
	var input folderInput
	if err := c.ShouldBindJSON(&input); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求无效")
		return
	}
	newName := strings.TrimSpace(input.Name)
	if err := h.svc.Rename(userID, c.Param("name"), newName); err != nil {
		failMailboxError(c, err, "rename_folder_failed", "重命名文件夹失败")
		return
	}
	ok(c, gin.H{"name": newName})
}

// DeleteFolder 删除自定义文件夹：其中的邮件先移入 Trash 再删除文件夹。
// 系统文件夹拒绝删除。IMAP DELETE 仍保持仅允许空文件夹的语义。
func (h *MailHandler) DeleteFolder(c *gin.Context) {
	userID := c.GetUint("userID")
	name, valid := h.svc.Canonical(userID, c.Param("name"))
	if !valid {
		failKey(c, http.StatusNotFound, "folder_not_found", "邮箱不存在")
		return
	}

	// 记录删除前的序号，用于向已选中该文件夹的 IMAP 会话推送 EXPUNGE。
	messages, err := h.stores.Mails.ListAllByUserAndFolder(userID, name)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "delete_folder_failed", "删除文件夹失败")
		return
	}

	if err := h.svc.DeleteAndMoveToTrash(userID, name); err != nil {
		failMailboxError(c, err, "delete_folder_failed", "删除文件夹失败")
		return
	}

	if h.pusher != nil && len(messages) > 0 {
		if email := userEmailOf(c); email != "" {
			// 序号必须降序推送，避免前一次 EXPUNGE 使后续序号位移。
			seqs := make([]uint32, 0, len(messages))
			for i := len(messages) - 1; i >= 0; i-- {
				seqs = append(seqs, uint32(i+1))
			}
			h.pusher.PushExpunged(email, name, seqs)
			h.pusher.PushNewMessage(email, &db.Message{UserID: userID, Folder: "Trash"})
		}
	}
	noContent(c)
}

// Recipients 返回写信收件人补全建议：当前用户的历史联系人、收到的发件人
// 与站内活跃用户。只读，不修改任何邮件状态。
func (h *MailHandler) Recipients(c *gin.Context) {
	userID := c.GetUint("userID")
	query := strings.TrimSpace(c.Query("q"))
	if runes := []rune(query); len(runes) > 100 {
		query = string(runes[:100])
	}

	searchLimit := recipientSearchLimit
	if query == "" {
		searchLimit = 100
	}
	sent, err := h.stores.Mails.SearchSentRecipients(userID, query, searchLimit)
	if err != nil {
		log.Printf("web: 加载已发送收件人失败 user=%d: %v", userID, err)
		failKey(c, http.StatusInternalServerError, "load_recipients_failed", "加载收件人建议失败")
		return
	}
	inbox, err := h.stores.Mails.SearchInboxSenders(userID, query, searchLimit)
	if err != nil {
		log.Printf("web: 加载收件箱发件人失败 user=%d: %v", userID, err)
		failKey(c, http.StatusInternalServerError, "load_recipients_failed", "加载收件人建议失败")
		return
	}
	directory, err := h.stores.Users.SearchActiveUsers(query, 50)
	if err != nil {
		log.Printf("web: 加载站内用户目录失败 user=%d: %v", userID, err)
		failKey(c, http.StatusInternalServerError, "load_recipients_failed", "加载收件人建议失败")
		return
	}

	candidates := make(map[string]*recipientCandidate)
	for i := range sent {
		when := messageTime(&sent[i])
		for _, raw := range []string{sent[i].ToAddr, sent[i].CcAddr} {
			for _, recipient := range parseRecipientList(raw) {
				addHistoryCandidate(candidates, recipient, when)
			}
		}
	}
	for i := range inbox {
		when := messageTime(&inbox[i])
		for _, recipient := range parseRecipientList(inbox[i].FromAddr) {
			addHistoryCandidate(candidates, recipient, when)
		}
	}
	for i := range directory {
		user := &directory[i]
		if user.ID == userID || user.Domain.Name == "" {
			continue
		}
		email := user.Username + "@" + user.Domain.Name
		key := strings.ToLower(email)
		if candidate, exists := candidates[key]; exists {
			candidate.InDirectory = true
			continue
		}
		candidates[key] = &recipientCandidate{Email: email, InDirectory: true}
	}

	// 合并默认通讯录与集合通讯录中的邮箱；读取失败不影响历史/目录补全。
	pim := dav.NewPIMService(h.stores)
	if contacts, err := pim.ListContacts(userID, query); err != nil {
		log.Printf("web: 加载通讯录收件人建议失败 user=%d: %v", userID, err)
	} else {
		addContactCandidates(candidates, contacts, query, false)
	}
	if collected, err := pim.ListContactsInBook(userID, dav.AddressBookCollected, query); err != nil {
		log.Printf("web: 加载集合通讯录收件人建议失败 user=%d: %v", userID, err)
	} else {
		addContactCandidates(candidates, collected, query, true)
	}

	ok(c, gin.H{"items": rankRecipients(candidates, query)})
}

// addContactCandidates 把通讯录联系人的所有邮箱加入候选表；仅当联系人
// 姓名或邮箱匹配查询关键字时加入，避免因电话/备注命中带入无关邮箱。
func addContactCandidates(candidates map[string]*recipientCandidate, contacts []dav.ContactDTO, query string, collected bool) {
	lowerQuery := strings.ToLower(strings.TrimSpace(query))
	for _, contact := range contacts {
		name := strings.TrimSpace(contact.FN)
		for _, field := range contact.Emails {
			email := strings.TrimSpace(field.Value)
			if !isLikelyEmail(email) {
				continue
			}
			emailLower := strings.ToLower(email)
			nameLower := strings.ToLower(name)
			if lowerQuery != "" && !strings.Contains(emailLower, lowerQuery) && !strings.Contains(nameLower, lowerQuery) {
				continue
			}
			key := emailLower
			candidate, exists := candidates[key]
			if !exists {
				candidate = &recipientCandidate{Email: email, Name: name}
				candidates[key] = candidate
			} else if candidate.Name == "" && name != "" {
				candidate.Name = name
			}
			if collected {
				candidate.InCollected = true
			} else {
				candidate.InContacts = true
			}
		}
	}
}

// messageTime 返回邮件排序/最近使用时间，Date 缺失时回退到入库时间。
func messageTime(message *db.Message) time.Time {
	if !message.Date.IsZero() {
		return message.Date
	}
	return message.CreatedAt
}

// parseRecipientList 解析地址列表，优先按 RFC 5322 解析（支持带引号
// 的显示名），失败时回退到按逗号/分号拆分。
func parseRecipientList(raw string) []recipientDTO {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if addresses, err := mail.ParseAddressList(raw); err == nil {
		items := make([]recipientDTO, 0, len(addresses))
		for _, address := range addresses {
			if address.Address == "" {
				continue
			}
			items = append(items, recipientDTO{Name: address.Name, Email: address.Address})
		}
		return items
	}

	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	})
	items := make([]recipientDTO, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, email := splitAddress(part)
		email = strings.TrimSpace(email)
		if !isLikelyEmail(email) {
			continue
		}
		if strings.EqualFold(name, email) {
			name = ""
		}
		items = append(items, recipientDTO{Name: name, Email: email})
	}
	return items
}

// isLikelyEmail 做轻量校验，过滤掉历史邮件头里的非地址文本。
func isLikelyEmail(value string) bool {
	at := strings.IndexByte(value, '@')
	if at <= 0 || at == len(value)-1 {
		return false
	}
	return !strings.ContainsAny(value, " \t\r\n,;<>")
}

// addHistoryCandidate 将一条历史地址合并到候选表（按小写邮箱去重）。
func addHistoryCandidate(candidates map[string]*recipientCandidate, recipient recipientDTO, when time.Time) {
	email := strings.TrimSpace(recipient.Email)
	if !isLikelyEmail(email) {
		return
	}
	key := strings.ToLower(email)
	name := strings.TrimSpace(recipient.Name)
	if strings.EqualFold(name, email) {
		name = ""
	}
	if candidate, exists := candidates[key]; exists {
		candidate.Count++
		candidate.HasHistory = true
		if candidate.Name == "" && name != "" {
			candidate.Name = name
		}
		if candidate.LastUsed.IsZero() || when.After(candidate.LastUsed) {
			candidate.LastUsed = when
		}
		return
	}
	candidates[key] = &recipientCandidate{
		Name:       name,
		Email:      email,
		LastUsed:   when,
		Count:      1,
		HasHistory: true,
	}
}

// rankRecipients 排序并截断建议：精确/前缀匹配优先，其次历史联系人、
// 最近使用时间、使用次数，最后用地址字母序兜底。
func rankRecipients(candidates map[string]*recipientCandidate, query string) []recipientDTO {
	lowerQuery := strings.ToLower(query)
	list := make([]*recipientCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if lowerQuery != "" {
			emailLower := strings.ToLower(candidate.Email)
			nameLower := strings.ToLower(candidate.Name)
			if !strings.Contains(emailLower, lowerQuery) && !strings.Contains(nameLower, lowerQuery) {
				continue
			}
		}
		list = append(list, candidate)
	}

	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if lowerQuery != "" {
			aExact := strings.EqualFold(a.Email, lowerQuery)
			bExact := strings.EqualFold(b.Email, lowerQuery)
			if aExact != bExact {
				return aExact
			}
			aPrefix := strings.HasPrefix(strings.ToLower(a.Email), lowerQuery) ||
				(a.Name != "" && strings.HasPrefix(strings.ToLower(a.Name), lowerQuery))
			bPrefix := strings.HasPrefix(strings.ToLower(b.Email), lowerQuery) ||
				(b.Name != "" && strings.HasPrefix(strings.ToLower(b.Name), lowerQuery))
			if aPrefix != bPrefix {
				return aPrefix
			}
		}
		if a.HasHistory != b.HasHistory {
			return a.HasHistory
		}
		if !a.LastUsed.Equal(b.LastUsed) {
			return a.LastUsed.After(b.LastUsed)
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.InContacts != b.InContacts {
			return a.InContacts
		}
		if a.InCollected != b.InCollected {
			return a.InCollected
		}
		if a.InDirectory != b.InDirectory {
			return a.InDirectory
		}
		return strings.ToLower(a.Email) < strings.ToLower(b.Email)
	})

	if len(list) > recipientSuggestionLimit {
		list = list[:recipientSuggestionLimit]
	}
	items := make([]recipientDTO, 0, len(list))
	for _, candidate := range list {
		items = append(items, recipientDTO{Name: candidate.Name, Email: candidate.Email})
	}
	return items
}

// Folder 返回某文件夹的分页邮件列表。
func (h *MailHandler) Folder(c *gin.Context) {
	userID := c.GetUint("userID")
	name, valid := h.svc.Canonical(userID, c.Param("name"))
	if !valid {
		failKey(c, http.StatusNotFound, "folder_not_found", "邮箱不存在")
		return
	}

	page, size := parsePage(c, 20)
	messages, total, err := h.svc.Messages(userID, name, page, size)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_messages_failed", "加载邮件列表失败: %v", err)
		return
	}

	items := make([]messageDTO, 0, len(messages))
	for i := range messages {
		items = append(items, toMessageSummary(&messages[i]))
	}
	ok(c, paginated(items, total, page, size))
}

// View 返回邮件详情（自动标记已读）。
func (h *MailHandler) View(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}

	message, err := h.stores.Mails.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "message_not_found", "邮件不存在")
		return
	}
	if message.UserID != userID {
		failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
		return
	}

	attachments, _ := h.stores.Attachments.ListByMessage(id)

	if !message.IsRead {
		if err := h.stores.Mails.MarkRead(id); err != nil {
			log.Printf("web: 标记已读失败 msg=%d: %v", id, err)
		} else {
			message.IsRead = true
			if h.pusher != nil {
				if email := userEmailOf(c); email != "" {
					h.pusher.PushFlagsChanged(email, message.Folder, message)
				}
			}
		}
	}

	detail := toMessageDetail(message, attachments, "")
	h.attachCalendarInvite(c, userID, message, &detail)
	chain, hasMore, nextOffset := h.replyChainPage(userID, message, 0, replyChainPageSize)
	detail.ReplyChain = make([]messageDTO, 0, len(chain))
	for i := range chain {
		detail.ReplyChain = append(detail.ReplyChain, toMessageDetail(&chain[i], nil, ""))
	}
	detail.ReplyChainHasMore = hasMore
	detail.ReplyChainNextOffset = nextOffset
	ok(c, detail)
}

const maxComposeBodyBytes = 64 * 1024 * 1024

// DoSend 处理网页写信：本地投递 + 外发入队 + Sent 副本 + 附件落库。
func (h *MailHandler) DoSend(c *gin.Context) {
	userID := c.GetUint("userID")
	currentUserVal, _ := c.Get("currentUser")
	currentUser, _ := currentUserVal.(*db.User)
	if currentUser == nil {
		failKey(c, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	if c.Request.ContentLength > maxComposeBodyBytes {
		failKey(c, http.StatusRequestEntityTooLarge, "request_too_large", "请求体过大")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxComposeBodyBytes)
	var form *multipart.Form
	err := c.Request.ParseForm()
	if err == nil {
		form, err = c.MultipartForm()
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || errors.Is(err, multipart.ErrMessageTooLarge) {
		failKey(c, http.StatusRequestEntityTooLarge, "request_too_large", "请求体过大")
		return
	}
	if err != nil && !errors.Is(err, http.ErrNotMultipart) {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求无效")
		return
	}

	to := c.PostForm("to")
	subject := c.PostForm("subject")
	body := c.PostForm("body")
	htmlBody := c.PostForm("html_body")
	cc := c.PostForm("cc")

	if strings.TrimSpace(to) == "" {
		failKey(c, http.StatusBadRequest, "recipient_required", "请输入收件人")
		return
	}

	var replyTarget *db.Message
	if replyToID := strings.TrimSpace(c.PostForm("reply_to_id")); replyToID != "" {
		id, err := strconv.ParseUint(replyToID, 10, 64)
		if err != nil || id == 0 {
			failKey(c, http.StatusBadRequest, "invalid_reply_target", "回复的原邮件无效")
			return
		}
		original, err := h.stores.Mails.GetByID(uint(id))
		if err != nil {
			failKey(c, http.StatusNotFound, "message_not_found", "邮件不存在")
			return
		}
		if original.UserID != userID {
			failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
			return
		}
		replyTarget = original
	}

	attachments := make([]pendingAttachment, 0)
	var attachmentTotal int64
	if form != nil {
		for _, file := range form.File["attachments"] {
			f, err := file.Open()
			if err != nil {
				continue
			}
			buf, readErr := io.ReadAll(f)
			f.Close()
			if readErr != nil {
				continue
			}

			contentType := "application/octet-stream"
			ext := strings.ToLower(filepath.Ext(file.Filename))
			if ct, ok := mimeTypes[ext]; ok {
				contentType = ct
			}

			attachments = append(attachments, pendingAttachment{
				filename:    file.Filename,
				contentType: contentType,
				data:        buf,
			})
			attachmentTotal += int64(len(buf))
		}
	}

	fromAddr := fmt.Sprintf("%s@%s", currentUser.Username, currentUser.Domain.Name)
	messageID, rawMessage := buildOutgoingMessage(
		fromAddr, to, cc, subject, body, htmlBody, attachments, replyHeadersFor(replyTarget),
	)
	now := time.Now()

	allRecipients := append(parseAddressInput(to), parseAddressInput(cc)...)
	localUsers := make([]*db.User, 0, len(allRecipients))
	var externalRecipients []string
	for _, rcpt := range allRecipients {
		user, err := h.stores.Users.GetByEmail(rcpt)
		if err != nil {
			externalRecipients = append(externalRecipients, rcpt)
			continue
		}
		localUsers = append(localUsers, user)
	}

	// 本地投递：用发件域 DKIM 私钥现签并写入可信 Authentication-Results。
	if len(localUsers) > 0 {
		domName := strings.ToLower(currentUser.Domain.Name)
		if dom, err := h.stores.Domains.GetByName(domName); err != nil {
			log.Printf("web: 本地提交查不到发件域 %q: %v", domName, err)
		} else if stamped, err := outbound.SignAndStampLocalSubmission([]byte(rawMessage), fromAddr, dom, h.authServID); err != nil {
			log.Printf("web: 本地提交签名/标记失败，按未认证处理: %v", err)
		} else {
			rawMessage = string(stamped)
		}
	}

	messageBytes := db.MessageContentBytes(rawMessage, body, htmlBody)
	copyBytes := messageBytes + attachmentTotal
	ledger := newMailQuotaLedger()
	defer ledger.reconcile(h.stores)
	reserved, err := ledger.reserve(h.stores, userID, copyBytes)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "quota_check_failed", "配额检查失败，请稍后重试")
		return
	}
	if !reserved {
		user, _ := h.stores.Users.GetByID(userID)
		usedBytes, quotaBytes := currentUser.UsedBytes, currentUser.QuotaBytes
		if user != nil {
			usedBytes, quotaBytes = user.UsedBytes, user.QuotaBytes
		}
		failKey(c, http.StatusBadRequest, "quota_exceeded",
			"邮件超出配额限制。已用 %s / 总配额 %s", formatBytes(usedBytes), formatBytes(quotaBytes))
		return
	}

	// 每个本地收件人的副本都计费。任一收件人配额不足时退出并退款。
	if len(localUsers) > 0 {
		copies := make(map[uint]int, len(localUsers))
		userByID := make(map[uint]*db.User, len(localUsers))
		for _, user := range localUsers {
			copies[user.ID]++
			if _, exists := userByID[user.ID]; !exists {
				userByID[user.ID] = user
			}
		}
		for uid, count := range copies {
			need := copyBytes * int64(count)
			ok, err := ledger.reserve(h.stores, uid, need)
			if err != nil {
				failKey(c, http.StatusInternalServerError, "quota_check_failed", "配额检查失败，请稍后重试")
				return
			}
			if !ok {
				recipient := ""
				if user := userByID[uid]; user != nil {
					recipient = user.Username + "@" + user.Domain.Name
				}
				failKey(c, http.StatusBadRequest, "recipient_quota_exceeded",
					"收件人 %s 邮箱配额不足，无法投递邮件", recipient)
				return
			}
		}
	}

	// 先入队外发收件人，失败时不产生本地副本。
	if len(externalRecipients) > 0 {
		ob := h.outbound
		if ob == nil || !ob.Enabled() {
			failKey(c, http.StatusBadRequest, "outbound_disabled", "外部投递未启用")
			return
		}
		if maxRcpt := ob.MaxRecipients(); maxRcpt > 0 && len(externalRecipients) > maxRcpt {
			failKey(c, http.StatusBadRequest, "too_many_recipients", "外部收件人过多：最多 %d 个", maxRcpt)
			return
		}
		for _, rcpt := range externalRecipients {
			if _, err := ob.Enqueue(currentUser, fromAddr, rcpt, []byte(rawMessage)); err != nil {
				failKey(c, http.StatusBadRequest, "enqueue_failed", "外发邮件入队失败 (%s): %v", rcpt, err)
				return
			}
		}
	}

	forwardedLocal := make(map[uint]bool, len(localUsers))
	autoRepliedLocal := make(map[uint]bool, len(localUsers))
	for _, rcptUser := range localUsers {
		folder := autoclassify.InboxFolder
		if h.classifier != nil {
			folder = h.classifier.TargetFolder(rcptUser.ID, fromAddr, subject)
		}
		inboxMsg := &db.Message{
			UserID:       rcptUser.ID,
			MessageID:    messageID,
			Folder:       folder,
			FromAddr:     fromAddr,
			VerifiedFrom: fromAddr,
			ToAddr:       to,
			CcAddr:       cc,
			Subject:      subject,
			TextBody:     body,
			HtmlBody:     htmlBody,
			RawData:      rawMessage,
			SizeBytes:    messageBytes,
			Date:         now,
			IsRead:       false,
		}
		if createErr := h.stores.Mails.Create(inboxMsg); createErr != nil {
			failKey(c, http.StatusInternalServerError, "deliver_failed", "投递邮件失败: %v", createErr)
			return
		}
		ledger.addStored(rcptUser.ID, inboxMsg.SizeBytes)
		if len(attachments) > 0 {
			stored := h.saveMessageAttachments(inboxMsg.ID, attachments)
			ledger.addStored(rcptUser.ID, stored)
		}
		if h.pusher != nil {
			h.pusher.PushNewMessage(rcptUser.Username+"@"+rcptUser.Domain.Name, inboxMsg)
		}
		if h.forwarder != nil && !forwardedLocal[rcptUser.ID] {
			forwardedLocal[rcptUser.ID] = true
			fwdAttachments := make([]forwarding.Attachment, 0, len(attachments))
			for _, att := range attachments {
				fwdAttachments = append(fwdAttachments, forwarding.Attachment{
					FileName:    att.filename,
					ContentType: att.contentType,
					Data:        att.data,
				})
			}
			h.forwarder.Dispatch(rcptUser, forwarding.Message{
				MessageID:    messageID,
				FromAddr:     fromAddr,
				ToAddr:       to,
				CcAddr:       cc,
				Subject:      subject,
				TextBody:     body,
				HtmlBody:     htmlBody,
				Date:         now,
				RawData:      []byte(rawMessage),
				VerifiedFrom: fromAddr,
				Attachments:  fwdAttachments,
			})
		}
		if h.autoReplier != nil && !autoRepliedLocal[rcptUser.ID] {
			autoRepliedLocal[rcptUser.ID] = true
			h.autoReplier.Dispatch(rcptUser, autoreply.Message{
				EnvelopeFrom: fromAddr,
				Subject:      subject,
				MessageID:    messageID,
				RawData:      []byte(rawMessage),
			})
		}
	}

	// Save to Sent folder
	msg := &db.Message{
		UserID:    userID,
		MessageID: messageID,
		Folder:    "Sent",
		FromAddr:  fromAddr,
		ToAddr:    to,
		CcAddr:    cc,
		Subject:   subject,
		TextBody:  body,
		HtmlBody:  htmlBody,
		RawData:   rawMessage,
		SizeBytes: messageBytes,
		Date:      now,
		IsRead:    true,
	}
	if createErr := h.stores.Mails.Create(msg); createErr != nil {
		failKey(c, http.StatusInternalServerError, "save_failed", "保存邮件失败: %v", createErr)
		return
	}
	ledger.addStored(userID, msg.SizeBytes)

	if len(attachments) > 0 {
		stored := h.saveMessageAttachments(msg.ID, attachments)
		ledger.addStored(userID, stored)
	}

	// 回复成功后把原邮件标记为 \Answered 并推送标志变化。
	if replyTarget != nil {
		if err := h.stores.Mails.SetAnsweredStates([]uint{replyTarget.ID}, true); err != nil {
			log.Printf("web: 标记原邮件已回复失败 msg=%d: %v", replyTarget.ID, err)
		} else {
			replyTarget.IsAnswered = true
			if h.pusher != nil {
				if email := userEmailOf(c); email != "" {
					h.pusher.PushFlagsChanged(email, replyTarget.Folder, replyTarget)
				}
			}
		}
	}

	created(c, gin.H{"id": msg.ID, "message_id": messageID})
}

func parseAddressInput(input string) []string {
	parts := strings.FieldsFunc(input, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r' || r == '\t' || r == ' '
	})
	addresses := make([]string, 0, len(parts))
	for _, part := range parts {
		addr := strings.TrimSpace(part)
		if addr != "" {
			addresses = append(addresses, addr)
		}
	}
	return addresses
}

// sanitizeHeaderField removes CR/LF/NUL from a value destined for an RFC 5322 header.
func sanitizeHeaderField(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\x00", "")
	return s
}

// encodeSubject prepares a subject for safe inclusion as a message header.
func encodeSubject(s string) string {
	return mime.QEncoding.Encode("utf-8", sanitizeHeaderField(s))
}

// formatContentDisposition builds a Content-Disposition header value.
func formatContentDisposition(filename string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": filename})
}

// buildOutgoingMessage constructs the raw RFC 5322 message.
func buildOutgoingMessage(from, to, cc, subject, body, htmlBody string, attachments []pendingAttachment, reply replyHeaders) (messageID, raw string) {
	now := time.Now()
	messageID = fmt.Sprintf("<%s@mail_go>", uuid.New().String())

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("From: %s\r\n", sanitizeHeaderField(from)))
	sb.WriteString(fmt.Sprintf("To: %s\r\n", sanitizeHeaderField(to)))
	if cc != "" {
		sb.WriteString(fmt.Sprintf("Cc: %s\r\n", sanitizeHeaderField(cc)))
	}
	sb.WriteString(fmt.Sprintf("Subject: %s\r\n", encodeSubject(subject)))
	sb.WriteString(fmt.Sprintf("Message-ID: %s\r\n", messageID))
	if reply.InReplyTo != "" {
		sb.WriteString(fmt.Sprintf("In-Reply-To: %s\r\n", sanitizeHeaderField(reply.InReplyTo)))
	}
	if reply.References != "" {
		sb.WriteString(fmt.Sprintf("References: %s\r\n", sanitizeHeaderField(reply.References)))
	}
	sb.WriteString(fmt.Sprintf("Date: %s\r\n", now.Format(time.RFC1123Z)))
	sb.WriteString("MIME-Version: 1.0\r\n")

	outerBoundary := ""
	hasAttachments := len(attachments) > 0
	if hasAttachments {
		outerBoundary = fmt.Sprintf("----=_Mixed_%s", uuid.New().String())
		sb.WriteString(fmt.Sprintf("Content-Type: multipart/mixed; boundary=\"%s\"\r\n", outerBoundary))
		sb.WriteString("\r\n")
		sb.WriteString(fmt.Sprintf("--%s\r\n", outerBoundary))
	}

	if htmlBody != "" {
		boundary := fmt.Sprintf("----=_Part_%s", uuid.New().String())
		sb.WriteString(fmt.Sprintf("Content-Type: multipart/alternative; boundary=\"%s\"\r\n", boundary))
		sb.WriteString("\r\n")
		sb.WriteString(fmt.Sprintf("--%s\r\n", boundary))
		sb.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\n")
		sb.WriteString(body)
		sb.WriteString(fmt.Sprintf("\r\n--%s\r\n", boundary))
		sb.WriteString("Content-Type: text/html; charset=utf-8\r\n\r\n")
		sb.WriteString(htmlBody)
		sb.WriteString(fmt.Sprintf("\r\n--%s--\r\n", boundary))
	} else {
		sb.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
		sb.WriteString("\r\n")
		sb.WriteString(body)
		sb.WriteString("\r\n")
	}

	for _, att := range attachments {
		contentType := mime.FormatMediaType(att.contentType, map[string]string{"name": att.filename})
		sb.WriteString(fmt.Sprintf("--%s\r\n", outerBoundary))
		sb.WriteString(fmt.Sprintf("Content-Type: %s\r\n", contentType))
		sb.WriteString("Content-Transfer-Encoding: base64\r\n")
		sb.WriteString(fmt.Sprintf("Content-Disposition: %s\r\n\r\n", formatContentDisposition(att.filename)))
		sb.WriteString(base64LineWrap(att.data))
		sb.WriteString("\r\n")
	}
	if hasAttachments {
		sb.WriteString(fmt.Sprintf("--%s--\r\n", outerBoundary))
	}

	return messageID, sb.String()
}

// mimeTypes maps common file extensions to MIME types.
var mimeTypes = map[string]string{
	".txt":  "text/plain",
	".html": "text/html",
	".htm":  "text/html",
	".pdf":  "application/pdf",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".zip":  "application/zip",
	".rar":  "application/x-rar-compressed",
	".csv":  "text/csv",
}

// MoveMessages 批量移动邮件到指定文件夹（Web 整理/标记垃圾邮件用）。
// 目标文件夹必须是当前用户已有的文件夹；不属于当前用户的邮件整批拒绝。
func (h *MailHandler) MoveMessages(c *gin.Context) {
	userID := c.GetUint("userID")
	var input moveMessagesInput
	if err := c.ShouldBindJSON(&input); err != nil || len(input.IDs) == 0 {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求无效")
		return
	}

	target, valid := h.svc.Canonical(userID, input.Folder)
	if !valid {
		failKey(c, http.StatusNotFound, "folder_not_found", "邮箱不存在")
		return
	}

	seen := make(map[uint]bool, len(input.IDs))
	msgs := make([]db.Message, 0, len(input.IDs))
	for _, id := range input.IDs {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		msg, err := h.stores.Mails.GetByID(id)
		if err != nil {
			failKey(c, http.StatusNotFound, "message_not_found", "邮件不存在")
			return
		}
		if msg.UserID != userID {
			failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
			return
		}
		if msg.Folder == target {
			continue
		}
		msgs = append(msgs, *msg)
	}
	if len(msgs) == 0 {
		noContent(c)
		return
	}

	// 移动前按来源文件夹记录序号，用于 IMAP EXPUNGE 推送。
	byFolder := make(map[string][]uint)
	for i := range msgs {
		byFolder[msgs[i].Folder] = append(byFolder[msgs[i].Folder], msgs[i].ID)
	}
	seqsByFolder := make(map[string][]uint32, len(byFolder))
	for folder, ids := range byFolder {
		order, err := h.stores.Mails.ListAllByUserAndFolder(userID, folder)
		if err != nil {
			continue
		}
		positions := make(map[uint]int, len(order))
		for i := range order {
			positions[order[i].ID] = i + 1
		}
		seqs := make([]uint32, 0, len(ids))
		for _, id := range ids {
			if pos := positions[id]; pos > 0 {
				seqs = append(seqs, uint32(pos))
			}
		}
		// 降序推送：EXISTS 序号随 EXPUNGE 前移，升序会删除错误的邮件。
		sort.Slice(seqs, func(i, j int) bool { return seqs[i] > seqs[j] })
		seqsByFolder[folder] = seqs
	}

	ids := make([]uint, 0, len(msgs))
	for i := range msgs {
		ids = append(ids, msgs[i].ID)
	}
	if err := h.svc.Move(userID, ids, target); err != nil {
		failMailboxError(c, err, "move_messages_failed", "移动邮件失败")
		return
	}

	if h.pusher != nil {
		if email := userEmailOf(c); email != "" {
			for folder, seqs := range seqsByFolder {
				if len(seqs) > 0 {
					h.pusher.PushExpunged(email, folder, seqs)
				}
			}
			h.pusher.PushNewMessage(email, &db.Message{UserID: userID, Folder: target})
		}
	}
	ok(c, gin.H{"moved": len(msgs)})
}

// Delete 删除邮件（IMAP 语义）：非 Trash 文件夹 → 移入 Trash；
// 已在 Trash → 彻底删除。
func (h *MailHandler) Delete(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}

	message, err := h.stores.Mails.GetByID(id)
	if err != nil || message.UserID != userID {
		failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
		return
	}
	userEmail := userEmailOf(c)

	if message.Folder == "Trash" {
		seq := h.seqOfFolder(userID, message.Folder, message.ID)
		if !h.purgeMessages(c, userID, []db.Message{*message}) {
			return
		}
		if h.pusher != nil && userEmail != "" {
			h.pusher.PushExpunged(userEmail, message.Folder, []uint32{seq})
		}
		ok(c, gin.H{"action": "purged"})
		return
	}

	seq := h.seqOfFolder(userID, message.Folder, message.ID)
	if err := h.svc.Move(userID, []uint{message.ID}, "Trash"); err != nil {
		log.Printf("web: 移入垃圾箱失败 msg=%d: %v", id, err)
		failKey(c, http.StatusInternalServerError, "delete_failed", "删除失败")
		return
	}
	if h.pusher != nil && userEmail != "" {
		h.pusher.PushExpunged(userEmail, message.Folder, []uint32{seq})
		h.pusher.PushNewMessage(userEmail, &db.Message{UserID: userID, Folder: "Trash"})
	}
	ok(c, gin.H{"action": "trashed"})
}

// Restore 把垃圾箱/垃圾邮件中的邮件恢复到收件箱。
func (h *MailHandler) Restore(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}

	message, err := h.stores.Mails.GetByID(id)
	if err != nil || message.UserID != userID {
		failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
		return
	}
	source := message.Folder
	if source != "Trash" && source != "Junk" {
		noContent(c)
		return
	}

	seq := h.seqOfFolder(userID, source, message.ID)
	if err := h.svc.Move(userID, []uint{message.ID}, "INBOX"); err != nil {
		log.Printf("web: 恢复邮件失败 msg=%d: %v", id, err)
		failKey(c, http.StatusInternalServerError, "restore_failed", "恢复失败")
		return
	}
	if h.pusher != nil {
		if email := userEmailOf(c); email != "" {
			h.pusher.PushExpunged(email, source, []uint32{seq})
			h.pusher.PushNewMessage(email, &db.Message{UserID: userID, Folder: "INBOX"})
		}
	}
	noContent(c)
}

// Purge 彻底删除一封邮件（任意文件夹）。
func (h *MailHandler) Purge(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}

	message, err := h.stores.Mails.GetByID(id)
	if err != nil || message.UserID != userID {
		failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
		return
	}

	seq := h.seqOfFolder(userID, message.Folder, message.ID)
	if !h.purgeMessages(c, userID, []db.Message{*message}) {
		return
	}
	if h.pusher != nil {
		if email := userEmailOf(c); email != "" {
			h.pusher.PushExpunged(email, message.Folder, []uint32{seq})
		}
	}
	noContent(c)
}

// EmptyFolder 清空文件夹（永久删除其中全部邮件）。
func (h *MailHandler) EmptyFolder(c *gin.Context) {
	userID := c.GetUint("userID")
	name, valid := h.svc.Canonical(userID, c.Param("name"))
	if !valid {
		failKey(c, http.StatusNotFound, "folder_not_found", "邮箱不存在")
		return
	}

	messages, err := h.stores.Mails.ListAllByUserAndFolder(userID, name)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "empty_folder_failed", "清空文件夹失败: %v", err)
		return
	}
	// 降序推送：前一次 EXPUNGE 会让后续序号前移，升序会删错邮件。
	seqs := make([]uint32, 0, len(messages))
	for i := len(messages) - 1; i >= 0; i-- {
		seqs = append(seqs, uint32(i+1))
	}
	if !h.purgeMessages(c, userID, messages) {
		return
	}
	if h.pusher != nil {
		if email := userEmailOf(c); email != "" {
			h.pusher.PushExpunged(email, name, seqs)
		}
	}
	noContent(c)
}

// MarkRead marks a message as read and pushes the flag change.
func (h *MailHandler) MarkRead(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}

	message, err := h.stores.Mails.GetByID(id)
	if err != nil || message.UserID != userID {
		failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
		return
	}

	_ = h.stores.Mails.MarkRead(id)
	if h.pusher != nil {
		message.IsRead = true
		h.pusher.PushFlagsChanged(userEmailOf(c), message.Folder, message)
	}
	noContent(c)
}

// isPreviewableImage 判断附件是否可作为图片在浏览器内预览。
// 仅允许栅格图片：SVG 可能包含脚本，直接访问 inline 响应会带来同源 XSS
// 风险；其他非图片类型同样只允许下载。
func isPreviewableImage(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	switch ct {
	case "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp",
		"image/bmp", "image/avif", "image/x-icon", "image/vnd.microsoft.icon":
		return true
	default:
		return false
	}
}

// serveAttachmentFile 输出附件内容。inline=true 时仅允许安全图片类型，
// 并使用 inline disposition 供 <img>/灯箱直接加载。
func serveAttachmentFile(c *gin.Context, storage *storage.AttachmentStorage, attachment *db.Attachment, inline bool) {
	if inline && !isPreviewableImage(attachment.ContentType) {
		failKey(c, http.StatusUnsupportedMediaType, "attachment_not_previewable", "该附件不支持预览")
		return
	}

	data, err := storage.Read(attachment.FilePath)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "read_attachment_failed", "读取附件失败")
		return
	}

	disposition := "attachment"
	if inline {
		disposition = "inline"
		c.Header("Cache-Control", "private, max-age=300")
	}
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": attachment.FileName}))
	c.Data(http.StatusOK, attachment.ContentType, data)
}

// getOwnedAttachment 读取附件并校验其所属邮件属于当前用户。
func (h *MailHandler) getOwnedAttachment(c *gin.Context) (*db.Attachment, bool) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return nil, false
	}

	attachment, err := h.stores.Attachments.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "attachment_not_found", "附件不存在")
		return nil, false
	}

	message, err := h.stores.Mails.GetByID(attachment.MessageID)
	if err != nil || message.UserID != userID {
		failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
		return nil, false
	}
	return attachment, true
}

// DownloadAttachment serves an attachment file for download.
func (h *MailHandler) DownloadAttachment(c *gin.Context) {
	attachment, valid := h.getOwnedAttachment(c)
	if !valid {
		return
	}
	serveAttachmentFile(c, h.storage, attachment, false)
}

// PreviewAttachment serves an image attachment inline for the lightbox.
func (h *MailHandler) PreviewAttachment(c *gin.Context) {
	attachment, valid := h.getOwnedAttachment(c)
	if !valid {
		return
	}
	serveAttachmentFile(c, h.storage, attachment, true)
}

// formatBytes converts a file size in bytes to a human-readable string.
func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
