package db

import (
	"time"
)

// User represents a mail user in the system.
type User struct {
	ID           uint   `gorm:"primaryKey" json:"id"`
	Username     string `gorm:"size:64;not null" json:"username"`
	PasswordHash string `gorm:"size:255;not null" json:"-"`
	DomainID     uint   `gorm:"index" json:"domain_id"`
	Domain       Domain `gorm:"foreignKey:DomainID" json:"domain"`
	QuotaBytes   int64  `gorm:"default:5368709120" json:"quota_bytes"`
	UsedBytes    int64  `gorm:"default:0" json:"used_bytes"`
	IsActive     bool   `gorm:"default:true" json:"is_active"`
	IsAdmin      bool   `gorm:"default:false" json:"is_admin"`
	// MustChangePassword 为 true 时该用户（通常是初始管理员或被重置密码的
	// 用户）在首次登录后必须修改密码。
	MustChangePassword bool `gorm:"default:false" json:"-"`
	// Language 界面语言偏好：auto（跟随浏览器 Accept-Language）| en | zh | ja。
	// 默认 auto，浏览器语言无法识别时回退英语。
	Language string `gorm:"size:8;default:auto" json:"language"`
	// Signature 邮件签名（Quill 富文本 HTML），新建邮件时自动插入正文底部。
	Signature string    `gorm:"type:mediumtext" json:"signature"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName specifies the table name for User.
func (User) TableName() string {
	return "users"
}

// Domain represents a mail domain in the system.
type Domain struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	Name           string    `gorm:"size:255;uniqueIndex;not null" json:"name"`
	SmtpPort       int       `gorm:"default:25" json:"smtp_port"`
	ImapPort       int       `gorm:"default:143" json:"imap_port"`
	Pop3Port       int       `gorm:"default:110" json:"pop3_port"`
	TlsCertPath    string    `gorm:"size:512" json:"tls_cert_path"`
	TlsKeyPath     string    `gorm:"size:512" json:"tls_key_path"`
	TlsEnabled     bool      `gorm:"default:false" json:"tls_enabled"`
	DkimSelector   string    `gorm:"size:64;default:default" json:"dkim_selector"`
	DkimPrivateKey string    `gorm:"size:4096" json:"-"`
	DkimPublicKey  string    `gorm:"size:1024" json:"-"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// TableName specifies the table name for Domain.
func (Domain) TableName() string {
	return "domains"
}

// Message represents an email message in the system.
type Message struct {
	ID        uint   `gorm:"primaryKey" json:"id"`
	UserID    uint   `gorm:"index;index:idx_messages_user_folder_date,priority:1;not null" json:"user_id"`
	User      User   `gorm:"foreignKey:UserID" json:"user"`
	MessageID string `gorm:"size:255;index" json:"message_id"`
	// SentDedupeKey 是 Sent 副本的去重键（用户 + Message-ID + 地址集合哈希）。
	// 仅新写入的 Sent 副本填充；历史邮件保持 NULL（不做回填），唯一索引在
	// SQLite/MySQL 下都允许多个 NULL。
	SentDedupeKey *string `gorm:"size:64;uniqueIndex" json:"-"`
	Folder        string  `gorm:"size:64;default:INBOX;index;index:idx_messages_user_folder_date,priority:2" json:"folder"`
	FromAddr      string  `gorm:"size:512;not null" json:"from_addr"`
	ToAddr        string  `gorm:"size:2048;not null" json:"to_addr"`
	CcAddr        string  `gorm:"size:2048" json:"cc_addr"`
	Subject       string  `gorm:"size:1024" json:"subject"`
	TextBody      string  `gorm:"type:mediumtext" json:"text_body"`
	HtmlBody      string  `gorm:"type:mediumtext" json:"html_body"`
	RawData       string  `gorm:"type:mediumtext" json:"raw_data"`
	// SizeBytes 是本邮件记录占用的配额字节数（RawData + TextBody +
	// HtmlBody）；附件按 Attachment.FileSize 单独计量。历史邮件为 0
	// 表示未按正文计费，删除时不退正文配额。
	SizeBytes int64 `gorm:"default:0" json:"size_bytes"`
	// 入站发件人认证结果（SPF/DKIM/DMARC），认证提交与历史邮件为空。
	AuthSPF    string `gorm:"size:16" json:"auth_spf"`
	AuthDKIM   string `gorm:"size:16" json:"auth_dkim"`
	AuthDMARC  string `gorm:"size:16" json:"auth_dmarc"`
	AuthDetail string `gorm:"size:512" json:"auth_detail"`
	// VerifiedFrom is populated at trusted delivery, never from an authentication-results header.
	VerifiedFrom string `gorm:"size:320" json:"-"`
	IsRead       bool   `gorm:"default:false" json:"is_read"`
	IsFlagged    bool   `gorm:"default:false" json:"is_flagged"`
	// IsAnswered / IsDraft 持久化 IMAP \Answered / \Draft 系统标志。
	IsAnswered bool `gorm:"default:false" json:"is_answered"`
	IsDraft    bool `gorm:"default:false" json:"is_draft"`
	// IsDeleted 持久化 IMAP \Deleted 标记（STORE +FLAGS \Deleted 写入，
	// EXPUNGE/UID EXPUNGE 时按此删除）。此前该标记只存于内存会话
	// （imapMailbox.deleted map），重选文件夹/重连即丢失，导致客户端
	// COPY→Trash 后 EXPUNGE 删不掉原邮件（垃圾桶只有副本）。
	IsDeleted bool      `gorm:"default:false;index" json:"is_deleted"`
	Date      time.Time `gorm:"index:idx_messages_user_folder_date,priority:3" json:"date"`
	CreatedAt time.Time `json:"created_at"`
}

// TableName specifies the table name for Message.
func (Message) TableName() string {
	return "messages"
}

// MessageContentBytes counts the persisted original message and decoded bodies.
func MessageContentBytes(raw, text, html string) int64 {
	return int64(len(raw)) + int64(len(text)) + int64(len(html))
}

// Outbound message delivery statuses.
const (
	OutboundStatusPending  = "pending"  // 等待发送
	OutboundStatusSending  = "sending"  // 发送中
	OutboundStatusSent     = "sent"     // 已送达
	OutboundStatusDeferred = "deferred" // 临时失败，等待重试
	OutboundStatusFailed   = "failed"   // 永久失败/超过重试上限
	OutboundStatusCanceled = "canceled" // 管理员取消
)

// OutboundMessage represents a message queued for delivery to an external domain.
type OutboundMessage struct {
	ID            uint       `gorm:"primaryKey" json:"id"`
	MessageID     string     `gorm:"size:255;index" json:"message_id"`
	UserID        uint       `gorm:"index" json:"user_id"` // 发件用户 ID（Web/SMTP 提交用户）
	FromAddr      string     `gorm:"size:512;not null" json:"from_addr"`
	ToAddr        string     `gorm:"size:512;not null" json:"to_addr"`
	RecipientDom  string     `gorm:"size:255;index" json:"recipient_dom"`
	RawData       string     `gorm:"type:mediumtext" json:"-"` // DKIM 签名后的完整邮件
	Status        string     `gorm:"size:32;default:pending;index" json:"status"`
	Attempts      int        `gorm:"default:0" json:"attempts"`
	NextAttemptAt time.Time  `gorm:"index" json:"next_attempt_at"`
	LastResponse  string     `gorm:"size:1024" json:"last_response"`
	LastError     string     `gorm:"size:1024" json:"last_error"`
	CompletedAt   *time.Time `json:"completed_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// TableName specifies the table name for OutboundMessage.
func (OutboundMessage) TableName() string {
	return "outbound_messages"
}

// BanEntry represents an IP address that has been banned due to excessive login failures.
type BanEntry struct {
	ID uint `gorm:"primaryKey" json:"id"`
	// IPAddress 唯一索引：每 IP 恰好一条记录（观察计数与封禁状态共用），
	// 防止并发写入产生重复行导致计数与档位读写错位。
	IPAddress string `gorm:"size:45;uniqueIndex;not null" json:"ip_address"`
	Reason    string `gorm:"size:255" json:"reason"`
	FailCount int    `gorm:"default:0" json:"fail_count"`
	// BanCount 是该 IP 累计达到失败阈值的次数（含未封禁的前几次）。
	// 阶段封禁依据：前 3 次只计数不封禁，第 4 次起按档位递增时长。
	// 成功登录或管理员解封会删除记录，次数随之清零。
	BanCount  int       `gorm:"default:0" json:"ban_count"`
	ExpiresAt time.Time `gorm:"index" json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName specifies the table name for BanEntry.
func (BanEntry) TableName() string { return "ban_entries" }

// Protocol log statuses.
const (
	ProtocolSMTP = "smtp"
	ProtocolIMAP = "imap"
	ProtocolPOP3 = "pop3"
)

// ProtocolLog records one SMTP/IMAP/POP3 connection session: auth result,
// failure reason and source IP, for admin analysis of attacks/abuse.
type ProtocolLog struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	Protocol   string    `gorm:"size:16;index;not null" json:"protocol"` // smtp | imap | pop3
	Port       int       `json:"port"`                                   // 25/465/587/143/993/110/995
	ClientIP   string    `gorm:"size:64;index;not null" json:"client_ip"`
	Username   string    `gorm:"size:255;index" json:"username"`
	Success    bool      `gorm:"index" json:"success"`
	FailReason string    `gorm:"size:512" json:"fail_reason"`
	Detail     string    `gorm:"size:2048" json:"detail"`
	MsgCount   int       `json:"msg_count"`
	DurationMs int64     `json:"duration_ms"`
	CreatedAt  time.Time `gorm:"index" json:"created_at"`
}

// TableName specifies the table name for ProtocolLog.
func (ProtocolLog) TableName() string {
	return "protocol_logs"
}

// WebSession 是 Web 登录会话的服务端记录。cookie 只保存随机的 ID，
// 退出/改密/禁用时删除对应记录即可让被复制的 cookie 立即失效。
// LoginAt 是首次登录时间，RenewedAt 是最近滑动续期时间（不改变
// ExpiresAt，从而保证滑动续期无法延长绝对有效期）。
type WebSession struct {
	ID        string    `gorm:"primaryKey;size:64" json:"id"`
	UserID    uint      `gorm:"index;not null" json:"user_id"`
	LoginAt   time.Time `gorm:"not null" json:"login_at"`
	RenewedAt time.Time `gorm:"not null" json:"renewed_at"`
	ExpiresAt time.Time `gorm:"index;not null" json:"expires_at"`
}

// TableName specifies the table name for WebSession.
func (WebSession) TableName() string { return "web_sessions" }

// Attachment represents a file attached to an email message.
// 注意：不声明 Message 关联（避免 GORM 外键名 MessageID 与
// Message.MessageID 字符串字段冲突，导致 AutoMigrate 生成错误外键）。
type Attachment struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	MessageID   uint      `gorm:"index;not null" json:"message_id"`
	FileName    string    `gorm:"size:255;not null" json:"file_name"`
	FilePath    string    `gorm:"size:512;not null" json:"file_path"`
	ContentType string    `gorm:"size:128" json:"content_type"`
	FileSize    int64     `json:"file_size"`
	CreatedAt   time.Time `json:"created_at"`
}

// TableName specifies the table name for Attachment.
func (Attachment) TableName() string {
	return "attachments"
}

// SystemMailbox 定义一个系统预置文件夹（RFC 6154 SPECIAL-USE 角色）。
type SystemMailbox struct {
	Name       string // 规范名（INBOX 大小写不敏感）
	SpecialUse string // Sent / Drafts / Trash；INBOX 为 ""
}

// SystemMailboxes 是系统预置文件夹清单：IMAP LIST 与 Web 侧边栏
// 共用此定义，保证「IMAP 返回什么，Web 就显示什么」。
var SystemMailboxes = []SystemMailbox{
	{Name: "INBOX", SpecialUse: ""},
	{Name: "Sent", SpecialUse: "Sent"},
	{Name: "Drafts", SpecialUse: "Drafts"},
	{Name: "Junk", SpecialUse: "Junk"},
	{Name: "Trash", SpecialUse: "Trash"},
}

// Mailbox 表示一个用户文件夹（IMAP mailbox / Web 侧边栏条目）。
// 系统文件夹在首次访问时由 MailboxStore.EnsureSystem 幂等创建；
// 自定义文件夹经 IMAP CREATE 创建。
type Mailbox struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	UserID       uint      `gorm:"uniqueIndex:idx_mailbox_user_name;not null" json:"user_id"`
	Name         string    `gorm:"size:64;uniqueIndex:idx_mailbox_user_name;not null" json:"name"`
	SpecialUse   string    `gorm:"size:16" json:"special_use"` // 自定义文件夹为空
	IsSubscribed bool      `gorm:"default:true" json:"is_subscribed"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// TableName specifies the table name for Mailbox.
func (Mailbox) TableName() string {
	return "mailboxes"
}

// MailboxState 记录每个邮箱（用户+文件夹）的持久化 IMAP 状态。
// UidValidity 在首次访问时随机生成并持久化：数据库重建（消息 ID 空间
// 变化）后该值随之改变，客户端（Thunderbird 等）会据此丢弃本地缓存
// 并全量重新同步。此前硬编码为 1，数据库重建后客户端缓存永不失效，
// 导致只显示/下载少量"缺失"邮件。
type MailboxState struct {
	UserID      uint   `gorm:"primaryKey" json:"user_id"`
	Folder      string `gorm:"primaryKey;size:64" json:"folder"`
	UidValidity uint32 `gorm:"not null" json:"uid_validity"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName specifies the table name for MailboxState.
func (MailboxState) TableName() string {
	return "mailbox_states"
}

// ForwardingRule 是用户配置的邮件转发规则：投递到收件箱的邮件按标题
// 关键字匹配（空关键字匹配全部），转发到多个接收地址。
type ForwardingRule struct {
	ID     uint `gorm:"primaryKey" json:"id"`
	UserID uint `gorm:"index;not null" json:"user_id"`
	// MatchSubject 为空表示全部转发；否则按包含关键字、忽略大小写匹配。
	MatchSubject string `gorm:"size:255" json:"match_subject"`
	// Recipients 以 JSON 数组存储，元素为规范化后的邮箱地址。
	Recipients []string  `gorm:"serializer:json;type:text;not null" json:"recipients"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// TableName specifies the table name for ForwardingRule.
func (ForwardingRule) TableName() string {
	return "forwarding_rules"
}

// AutoReplyRule 是用户配置的自动回复规则：收到邮件时按标题关键字匹配
// （空关键字匹配全部），在有效期内自动给对方回复。
type AutoReplyRule struct {
	ID     uint `gorm:"primaryKey" json:"id"`
	UserID uint `gorm:"index;not null" json:"user_id"`
	// MatchSubject 为空表示匹配全部邮件；否则按包含关键字、忽略大小写匹配。
	MatchSubject string `gorm:"size:255" json:"match_subject"`
	// TextContent 是纯文本回退内容；HtmlContent 是富文本内容。
	TextContent string `gorm:"type:mediumtext" json:"text_content"`
	HtmlContent string `gorm:"type:mediumtext" json:"html_content"`
	// StartAt / EndAt 为空表示永久有效；否则为日期段（含首尾日期）。
	StartAt   *time.Time `json:"start_at"`
	EndAt     *time.Time `json:"end_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// TableName specifies the table name for AutoReplyRule.
func (AutoReplyRule) TableName() string {
	return "auto_reply_rules"
}

// AutoClassifyRule 是用户配置的自动分类规则：收到邮件时按标题关键字匹配，
// 命中后把邮件直接投递到指定的自建文件夹。
type AutoClassifyRule struct {
	ID     uint `gorm:"primaryKey" json:"id"`
	UserID uint `gorm:"index;not null" json:"user_id"`
	// MatchType 匹配方式：sender（发件地址，默认新规则）| subject（匹配标题）。
	// 数据库默认 subject，兼容自动分类功能早期只有标题匹配的规则。
	MatchType string `gorm:"size:16;default:subject" json:"match_type"`
	// MatchSubject 标题匹配关键字；MatchType=subject 时必填。
	MatchSubject string `gorm:"size:255" json:"match_subject"`
	// MatchSenders 发件地址列表；MatchType=sender 时必填，精确匹配邮件头 From。
	MatchSenders []string `gorm:"serializer:json;type:text" json:"match_senders"`
	// TargetFolder 必须是用户的自建文件夹（不能是系统文件夹）。
	TargetFolder string    `gorm:"size:64;not null" json:"target_folder"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// TableName specifies the table name for AutoClassifyRule.
func (AutoClassifyRule) TableName() string {
	return "auto_classify_rules"
}

// 调试捕获邮件类型：本地域但账户不存在 / 未配置的域名 / 入站发件人
// 认证策略拒收。
const (
	UnmatchedKindUnknownUser      = "unknown_user"
	UnmatchedKindUnknownDomain    = "unknown_domain"
	UnmatchedKindSenderAuthFailed = "sender_auth_failed"
)

// UnmatchedMessage 保存仅用于后台调试的未投递邮件副本（收件账户不存在、
// 收件域未配置或发件人认证策略拒收）。这类邮件不会进入任何用户邮箱，
// SMTP 对外仍返回拒绝。
type UnmatchedMessage struct {
	ID           uint   `gorm:"primaryKey" json:"id"`
	EnvelopeFrom string `gorm:"size:512" json:"envelope_from"`
	EnvelopeTo   string `gorm:"size:512;index" json:"envelope_to"`
	Kind         string `gorm:"size:32;index" json:"kind"`
	ClientIP     string `gorm:"size:64" json:"client_ip"`
	Helo         string `gorm:"size:255" json:"helo"`
	MessageID    string `gorm:"size:255;index" json:"message_id"`
	FromAddr     string `gorm:"size:512" json:"from_addr"`
	ToAddr       string `gorm:"size:2048" json:"to_addr"`
	CcAddr       string `gorm:"size:2048" json:"cc_addr"`
	Subject      string `gorm:"size:1024" json:"subject"`
	TextBody     string `gorm:"type:mediumtext" json:"text_body"`
	HtmlBody     string `gorm:"type:mediumtext" json:"html_body"`
	RawData      string `gorm:"type:mediumtext" json:"raw_data"`
	// SizeBytes 是该记录计费的完整存储量（正文列 + 已成功落盘的附件）；
	// 配额已用量按此字段汇总，删除时据此回退/重算。
	SizeBytes  int64  `gorm:"default:0" json:"size_bytes"`
	AuthSPF    string `gorm:"size:16" json:"auth_spf"`
	AuthDKIM   string `gorm:"size:16" json:"auth_dkim"`
	AuthDMARC  string `gorm:"size:16" json:"auth_dmarc"`
	AuthDetail string `gorm:"size:512" json:"auth_detail"`
	// DedupeKey 由信封发件人、信封收件人与原始内容摘要组成，用于识别
	// 4xx 重试造成的重复投递，避免重复占用调试存储配额。
	DedupeKey string    `gorm:"size:64;uniqueIndex" json:"-"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

// TableName specifies the table name for UnmatchedMessage.
func (UnmatchedMessage) TableName() string { return "unmatched_messages" }

// UnmatchedAttachment 是调试邮件副本的附件记录。
type UnmatchedAttachment struct {
	ID                 uint      `gorm:"primaryKey" json:"id"`
	UnmatchedMessageID uint      `gorm:"index;not null" json:"unmatched_message_id"`
	FileName           string    `gorm:"size:255;not null" json:"file_name"`
	FilePath           string    `gorm:"size:512;not null" json:"file_path"`
	ContentType        string    `gorm:"size:128" json:"content_type"`
	FileSize           int64     `json:"file_size"`
	CreatedAt          time.Time `json:"created_at"`
}

// TableName specifies the table name for UnmatchedAttachment.
func (UnmatchedAttachment) TableName() string { return "unmatched_attachments" }

// UnmatchedMailboxState 是调试邮件存储的单行状态（ID 恒为 1），保存捕获
// 开关、存储配额与已用量。配额预扣与用户邮箱一样使用原子条件更新。
type UnmatchedMailboxState struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	Enabled    bool      `gorm:"not null;default:true" json:"enabled"`
	QuotaBytes int64     `gorm:"not null" json:"quota_bytes"`
	UsedBytes  int64     `gorm:"not null;default:0" json:"used_bytes"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// TableName specifies the table name for UnmatchedMailboxState.
func (UnmatchedMailboxState) TableName() string { return "unmatched_mailbox_states" }

// AvatarSetting 是外部头像配置的单行记录（ID 恒为 1），保存总开关、
// URL 模板（默认 Gravatar）与服务器代理开关。
type AvatarSetting struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	Enabled     bool      `gorm:"not null;default:false" json:"enabled"`
	URLTemplate string    `gorm:"size:1024;not null" json:"url_template"`
	Proxy       bool      `gorm:"not null;default:false" json:"proxy"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName specifies the table name for AvatarSetting.
func (AvatarSetting) TableName() string { return "avatar_settings" }

// DAV 集合类型。
const (
	DavKindCalendar    = "calendar"
	DavKindAddressBook = "addressbook"
)

// DavCollection 是用户的日历（CalDAV）或通讯录（CardDAV）集合。
// Revision 在集合内任意资源变更时递增，用作 ctag 与 sync-collection
// 同步令牌的版本号。
type DavCollection struct {
	ID                  uint      `gorm:"primaryKey" json:"id"`
	UserID              uint      `gorm:"not null;uniqueIndex:idx_dav_collections_user_kind_name,priority:1" json:"user_id"`
	Kind                string    `gorm:"size:16;not null;uniqueIndex:idx_dav_collections_user_kind_name,priority:2" json:"kind"`
	Name                string    `gorm:"size:128;not null;uniqueIndex:idx_dav_collections_user_kind_name,priority:3" json:"name"`
	DisplayName         string    `gorm:"size:255" json:"display_name"`
	Description         string    `gorm:"size:1024" json:"description"`
	Color               string    `gorm:"size:32" json:"color"`
	SupportedComponents string    `gorm:"size:255" json:"supported_components"`
	Revision            uint      `gorm:"not null;default:0" json:"revision"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// TableName specifies the table name for DavCollection.
func (DavCollection) TableName() string { return "dav_collections" }

// DavResource 是集合下的一个日历对象（iCalendar）或联系人卡片（vCard）。
// 原始文本整份保存，避免解析再序列化丢失扩展属性。
type DavResource struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	CollectionID uint      `gorm:"not null;uniqueIndex:idx_dav_resources_collection_name,priority:1;index:idx_dav_resources_collection_uid,priority:1" json:"collection_id"`
	ResourceName string    `gorm:"size:255;not null;uniqueIndex:idx_dav_resources_collection_name,priority:2" json:"resource_name"`
	UID          string    `gorm:"size:255;index:idx_dav_resources_collection_uid,priority:2" json:"uid"`
	ETag         string    `gorm:"size:128;not null" json:"etag"`
	ContentType  string    `gorm:"size:64" json:"content_type"`
	Data         string    `gorm:"type:mediumtext;not null" json:"-"`
	Size         int64     `gorm:"not null;default:0" json:"size"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// TableName specifies the table name for DavResource.
func (DavResource) TableName() string { return "dav_resources" }

// DavChange 记录集合的资源变更历史，用于 sync-collection 增量同步。
type DavChange struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	CollectionID uint      `gorm:"not null;index:idx_dav_changes_collection_revision,priority:1" json:"collection_id"`
	Revision     uint      `gorm:"not null;index:idx_dav_changes_collection_revision,priority:2" json:"revision"`
	ResourceName string    `gorm:"size:255;not null" json:"resource_name"`
	Deleted      bool      `gorm:"not null;default:false" json:"deleted"`
	CreatedAt    time.Time `json:"created_at"`
}

// TableName specifies the table name for DavChange.
func (DavChange) TableName() string { return "dav_changes" }

// DavCollectedState 记录每个用户「集合通讯录」已同步到的邮件 ID 水位。
type DavCollectedState struct {
	UserID        uint      `gorm:"primaryKey" json:"user_id"`
	LastMessageID uint      `gorm:"not null;default:0" json:"last_message_id"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// TableName specifies the table name for DavCollectedState.
func (DavCollectedState) TableName() string { return "dav_collected_states" }

// CalendarInviteResponse 记录用户通过 WebUI 对 iMIP 邀请作出的回复。
// 以 user_id + UID 作主键，同一会议（含更新邮件）只保留最新状态。
type CalendarInviteResponse struct {
	UserID        uint      `gorm:"primaryKey;autoIncrement:false" json:"user_id"`
	UID           string    `gorm:"primaryKey;size:255" json:"uid"`
	PartStat      string    `gorm:"column:partstat;size:32;not null" json:"partstat"`
	LastMessageID uint      `gorm:"not null;default:0" json:"last_message_id"`
	Sequence      int       `gorm:"not null;default:0" json:"sequence"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// TableName specifies the table name for CalendarInviteResponse.
func (CalendarInviteResponse) TableName() string { return "calendar_invite_responses" }
