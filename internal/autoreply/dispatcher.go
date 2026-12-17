// Package autoreply implements per-user automatic replies.
//
// 在邮件成功投递到用户收件箱后执行：按标题关键字（空=全部）和有效期
// 匹配规则，向原始信封发件人自动回复一封邮件。外部地址进入外发队列，
// 本站地址直接写入对方收件箱。自动回复是尽力而为的：失败只记日志，
// 不影响原邮件投递。
package autoreply

import (
	"bytes"
	"fmt"
	"html"
	"log"
	"mime"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/i18n"
	"mail_go/internal/store"

	"github.com/google/uuid"
)

const (
	// MaxRulesPerUser 限制单个用户可保存的自动回复规则数。
	MaxRulesPerUser = 20
	// MaxSubjectLength 限制匹配标题的字符数。
	MaxSubjectLength = 255
	// MaxContentBytes 限制纯文本或 HTML 内容的字节数（HTML 可内嵌 Base64 图片）。
	MaxContentBytes = 512 * 1024

	autoReplyHeader = "X-MailGo-Auto-Reply"
)

// Message 是一封触发自动回复的原始邮件信息。
type Message struct {
	// EnvelopeFrom 是 SMTP MAIL FROM / Return-Path，自动回复发往该地址。
	EnvelopeFrom string
	Subject      string
	MessageID    string
	RawData      []byte
}

// Enqueuer 是外发队列的最小接口，*outbound.Manager 满足该接口。
type Enqueuer interface {
	Enabled() bool
	Enqueue(senderUser *db.User, from, to string, raw []byte) (*db.OutboundMessage, error)
}

// Pusher 是 IMAP 新邮件推送的最小接口。
type Pusher interface {
	PushNewMessage(userEmail string, msg *db.Message)
}

// Dispatcher 执行用户自动回复规则。
type Dispatcher struct {
	stores   *store.Stores
	outbound Enqueuer
	pusher   Pusher
	now      func() time.Time
}

// NewDispatcher creates a Dispatcher. outbound and pusher may be nil.
func NewDispatcher(stores *store.Stores, outbound Enqueuer, pusher Pusher) *Dispatcher {
	return &Dispatcher{stores: stores, outbound: outbound, pusher: pusher, now: time.Now}
}

// Dispatch 对已成功投递到 user 收件箱的邮件执行自动回复规则。
// 返回成功发送的自动回复数量（0 或 1）。
func (d *Dispatcher) Dispatch(user *db.User, msg Message) int {
	if d == nil || user == nil || !user.IsActive || len(msg.RawData) == 0 {
		return 0
	}
	recipient := strings.TrimSpace(msg.EnvelopeFrom)
	if recipient == "" {
		return 0
	}
	parsedRecipient, err := mail.ParseAddress(recipient)
	if err != nil {
		log.Printf("autoreply: 无效的信封发件人 %q: %v", recipient, err)
		return 0
	}
	recipient = parsedRecipient.Address
	userEmail := d.emailOf(user)
	if strings.EqualFold(recipient, userEmail) {
		return 0
	}
	if shouldSkip(msg.RawData) {
		return 0
	}

	rules, err := d.stores.AutoReplies.ListByUser(user.ID)
	if err != nil {
		log.Printf("autoreply: 加载用户 %d 的自动回复规则失败: %v", user.ID, err)
		return 0
	}
	now := d.now()
	rule := selectActiveRule(rules, msg.Subject, now)
	if rule == nil {
		return 0
	}

	reply := buildReply(user, userEmail, recipient, msg, rule, now)
	if reply.raw == "" {
		return 0
	}

	if localUser, err := d.stores.Users.GetByEmail(recipient); err == nil && localUser != nil {
		if d.deliverLocal(localUser, userEmail, recipient, reply, now) {
			log.Printf("autoreply: 已回复本地用户 %s", recipient)
			return 1
		}
		return 0
	}

	if d.outbound == nil || !d.outbound.Enabled() {
		log.Printf("autoreply: 外部投递未启用，跳过自动回复 %s -> %s", userEmail, recipient)
		return 0
	}
	if _, err := d.outbound.Enqueue(user, userEmail, recipient, []byte(reply.raw)); err != nil {
		log.Printf("autoreply: 自动回复 %s -> %s 入队失败: %v", userEmail, recipient, err)
		return 0
	}
	log.Printf("autoreply: 已自动回复 %s -> %s", userEmail, recipient)
	return 1
}

// shouldSkip 判断原始邮件是否属于不应自动回复的类型。
func shouldSkip(raw []byte) bool {
	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	if v := strings.TrimSpace(parsed.Header.Get("Auto-Submitted")); v != "" && !strings.EqualFold(v, "no") {
		return true
	}
	if strings.TrimSpace(parsed.Header.Get(autoReplyHeader)) != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Header.Get("Precedence"))) {
	case "bulk", "junk", "list":
		return true
	}
	if strings.TrimSpace(parsed.Header.Get("List-Id")) != "" {
		return true
	}
	return false
}

// selectActiveRule 选择第一条生效且命中标题的规则。
// 非空标题规则优先于留空的全匹配规则；同类按列表顺序（创建顺序）。
func selectActiveRule(rules []db.AutoReplyRule, subject string, now time.Time) *db.AutoReplyRule {
	subjectLower := strings.ToLower(subject)
	var catchAll *db.AutoReplyRule
	for i := range rules {
		rule := &rules[i]
		if !ruleActive(rule, now) {
			continue
		}
		keyword := strings.ToLower(strings.TrimSpace(rule.MatchSubject))
		if keyword == "" {
			if catchAll == nil {
				catchAll = rule
			}
			continue
		}
		if strings.Contains(subjectLower, keyword) {
			return rule
		}
	}
	return catchAll
}

// ruleActive 判断规则当前是否在有效期内。
func ruleActive(rule *db.AutoReplyRule, now time.Time) bool {
	if rule.StartAt != nil && now.Before(*rule.StartAt) {
		return false
	}
	if rule.EndAt != nil && now.After(*rule.EndAt) {
		return false
	}
	return true
}

type builtReply struct {
	raw     string
	text    string
	html    string
	subject string
}

func buildReply(user *db.User, from, to string, msg Message, rule *db.AutoReplyRule, now time.Time) builtReply {
	text := strings.TrimSpace(rule.TextContent)
	htmlContent := strings.TrimSpace(rule.HtmlContent)
	if text == "" && htmlContent != "" {
		text = htmlToText(htmlContent)
	}
	if text == "" && htmlContent == "" {
		return builtReply{}
	}

	lang := i18n.Resolve(user.Language, "")
	prefix := i18n.T(lang, "自动回复")
	subject := strings.TrimSpace(msg.Subject)
	if subject == "" {
		subject = prefix
	} else {
		subject = prefix + ": " + subject
	}
	subject = sanitizeHeaderValue(subject)

	domain := domainOf(from)
	messageID := fmt.Sprintf("<%s@%s>", uuid.NewString(), domain)

	var sb strings.Builder
	sb.WriteString("From: " + sanitizeHeaderValue(from) + "\r\n")
	sb.WriteString("To: " + sanitizeHeaderValue(to) + "\r\n")
	sb.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	sb.WriteString("Date: " + now.Format(time.RFC1123Z) + "\r\n")
	sb.WriteString("Message-ID: " + messageID + "\r\n")
	if originalID := sanitizeMessageID(msg.MessageID); originalID != "" {
		sb.WriteString("In-Reply-To: " + originalID + "\r\n")
		sb.WriteString("References: " + originalID + "\r\n")
	}
	sb.WriteString("MIME-Version: 1.0\r\n")
	sb.WriteString("Auto-Submitted: auto-replied\r\n")
	sb.WriteString(autoReplyHeader + ": 1\r\n")

	if htmlContent == "" {
		sb.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
		sb.WriteString("Content-Transfer-Encoding: 8bit\r\n")
		sb.WriteString("\r\n")
		sb.WriteString(normalizeCRLF(text))
		sb.WriteString("\r\n")
	} else {
		boundary := "auto_reply_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		sb.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n")
		sb.WriteString("\r\n")
		sb.WriteString("--" + boundary + "\r\n")
		sb.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
		sb.WriteString("Content-Transfer-Encoding: 8bit\r\n")
		sb.WriteString("\r\n")
		sb.WriteString(normalizeCRLF(text))
		sb.WriteString("\r\n")
		sb.WriteString("--" + boundary + "\r\n")
		sb.WriteString("Content-Type: text/html; charset=utf-8\r\n")
		sb.WriteString("Content-Transfer-Encoding: 8bit\r\n")
		sb.WriteString("\r\n")
		sb.WriteString(normalizeCRLF(wrapHTML(htmlContent)))
		sb.WriteString("\r\n")
		sb.WriteString("--" + boundary + "--\r\n")
	}

	return builtReply{raw: sb.String(), text: text, html: htmlContent, subject: subject}
}

// deliverLocal 把自动回复直接写入本站发件人的收件箱。
func (d *Dispatcher) deliverLocal(recipient *db.User, from, to string, reply builtReply, now time.Time) bool {
	stored := &db.Message{
		UserID:    recipient.ID,
		MessageID: extractMessageID(reply.raw),
		Folder:    "INBOX",
		FromAddr:  from,
		ToAddr:    to,
		Subject:   reply.subject,
		TextBody:  reply.text,
		HtmlBody:  reply.html,
		RawData:   reply.raw,
		Date:      now,
		IsRead:    false,
	}
	if err := d.stores.Mails.CreateWithQuota(stored); err != nil {
		log.Printf("autoreply: 写入用户 %d 收件箱失败: %v", recipient.ID, err)
		return false
	}
	if d.pusher != nil {
		d.pusher.PushNewMessage(d.emailOf(recipient), stored)
	}
	return true
}

// emailOf 返回用户的完整邮箱地址；Domain 未预加载时回退查询数据库。
func (d *Dispatcher) emailOf(user *db.User) string {
	domain := user.Domain.Name
	if domain == "" && user.DomainID != 0 {
		if dm, err := d.stores.Domains.GetByID(user.DomainID); err == nil {
			domain = dm.Name
		}
	}
	return user.Username + "@" + domain
}

func domainOf(addr string) string {
	if at := strings.LastIndex(addr, "@"); at >= 0 && at < len(addr)-1 {
		return addr[at+1:]
	}
	return "mailgo.local"
}

func sanitizeHeaderValue(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	return strings.ReplaceAll(value, "\x00", "")
}

func sanitizeMessageID(value string) string {
	value = sanitizeHeaderValue(strings.TrimSpace(value))
	if value == "" {
		return ""
	}
	if !strings.HasPrefix(value, "<") {
		value = "<" + value
	}
	if !strings.HasSuffix(value, ">") {
		value += ">"
	}
	return value
}

func extractMessageID(raw string) string {
	parsed, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Header.Get("Message-ID"))
}

func normalizeCRLF(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	return strings.ReplaceAll(value, "\n", "\r\n")
}

func wrapHTML(content string) string {
	lower := strings.ToLower(content)
	if strings.Contains(lower, "<html") {
		return content
	}
	return "<html><body>" + content + "</body></html>"
}

var htmlTagRe = regexp.MustCompile(`<[^>]*>`)

// htmlToText 为仅提交 HTML 的规则生成一个简单的纯文本回退内容。
func htmlToText(value string) string {
	text := htmlTagRe.ReplaceAllString(value, " ")
	text = html.UnescapeString(text)
	return strings.Join(strings.Fields(text), " ")
}
