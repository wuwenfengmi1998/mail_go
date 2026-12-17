// Package forwarding implements per-user mail forwarding rules.
//
// 规则在邮件成功投递到用户收件箱后执行：按标题关键字（空=全部）匹配，
// 命中的接收地址取并集去重后逐个转发。外部地址进入现有外发队列（DKIM、
// 重试、退信、限速沿用外发逻辑），本站地址直接写入对方收件箱并按附件
// 核算配额。转发为尽力而为：任何转发失败都只记日志，不影响原邮件投递。
package forwarding

import (
	"bytes"
	"fmt"
	"log"
	"net/mail"
	"sort"
	"strings"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/storage"
	"mail_go/internal/store"

	"github.com/google/uuid"
)

const (
	// MaxRulesPerUser 限制单个用户可保存的转发规则数。
	MaxRulesPerUser = 20
	// MaxRecipientsPerRule 限制单条规则可保存的接收地址数。
	MaxRecipientsPerRule = 20
	// MaxSubjectLength 限制匹配标题的字符数。
	MaxSubjectLength = 255

	// forwardedHeader 标记本系统已经转发过的报文，防止转发循环。
	forwardedHeader = "X-MailGo-Forwarded"
)

// Attachment 是转发时需要一并投递的附件数据。
type Attachment struct {
	FileName    string
	ContentType string
	Data        []byte
}

// Message 是一封待转发邮件的完整内容（由 SMTP/Web 投递路径提供）。
type Message struct {
	MessageID    string
	FromAddr     string
	ToAddr       string
	CcAddr       string
	Subject      string
	TextBody     string
	HtmlBody     string
	Date         time.Time
	RawData      []byte
	AuthSPF      string
	AuthDKIM     string
	AuthDMARC    string
	AuthDetail   string
	VerifiedFrom string
	Attachments  []Attachment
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

// Forwarder 执行用户转发规则。
type Forwarder struct {
	stores   *store.Stores
	storage  *storage.AttachmentStorage
	outbound Enqueuer
	pusher   Pusher
}

// NewForwarder creates a Forwarder. outbound and pusher may be nil.
func NewForwarder(stores *store.Stores, attStorage *storage.AttachmentStorage, outbound Enqueuer, pusher Pusher) *Forwarder {
	return &Forwarder{stores: stores, storage: attStorage, outbound: outbound, pusher: pusher}
}

// Dispatch 对已成功投递到 user 收件箱的邮件执行转发规则。返回成功转发的
// 接收地址数量。同一封邮件只会转发一跳：已带标记的报文直接跳过。
func (f *Forwarder) Dispatch(user *db.User, msg Message) int {
	if f == nil || user == nil || len(msg.RawData) == 0 {
		return 0
	}
	if alreadyForwarded(msg.RawData) {
		return 0
	}

	rules, err := f.stores.Forwarding.ListByUser(user.ID)
	if err != nil {
		log.Printf("forwarding: 加载用户 %d 的转发规则失败: %v", user.ID, err)
		return 0
	}
	selfEmail := f.emailOf(user)
	recipients := matchRecipients(rules, msg.Subject, selfEmail)
	if len(recipients) == 0 {
		return 0
	}

	now := time.Now()
	from := selfEmail
	forwarded := 0
	for _, rcpt := range recipients {
		raw := buildForwardedRaw(msg.RawData, from, rcpt, now)

		if localUser, err := f.stores.Users.GetByEmail(rcpt); err == nil && localUser != nil {
			if f.deliverLocal(localUser, msg, raw) {
				forwarded++
			}
			continue
		}

		if f.outbound == nil || !f.outbound.Enabled() {
			log.Printf("forwarding: 外部投递未启用，跳过转发 %s -> %s", from, rcpt)
			continue
		}
		if _, err := f.outbound.Enqueue(user, from, rcpt, raw); err != nil {
			log.Printf("forwarding: 转发 %s -> %s 入队失败: %v", from, rcpt, err)
			continue
		}
		log.Printf("forwarding: 已转发 %s -> %s", from, rcpt)
		forwarded++
	}
	return forwarded
}

// matchRecipients 返回所有命中规则的接收地址（忽略大小写去重，排除自己）。
// 同一地址被多条规则命中时只返回一次。
func matchRecipients(rules []db.ForwardingRule, subject, selfEmail string) []string {
	subjectLower := strings.ToLower(subject)
	selfLower := strings.ToLower(strings.TrimSpace(selfEmail))
	seen := make(map[string]bool)
	result := make([]string, 0)
	for _, rule := range rules {
		keyword := strings.ToLower(strings.TrimSpace(rule.MatchSubject))
		if keyword != "" && !strings.Contains(subjectLower, keyword) {
			continue
		}
		for _, rawAddr := range rule.Recipients {
			addr := strings.TrimSpace(rawAddr)
			if addr == "" {
				continue
			}
			key := strings.ToLower(addr)
			if key == selfLower || seen[key] {
				continue
			}
			seen[key] = true
			result = append(result, addr)
		}
	}
	sort.Strings(result)
	return result
}

// alreadyForwarded 判断报文是否已由本系统转发过。
func alreadyForwarded(raw []byte) bool {
	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	return strings.TrimSpace(parsed.Header.Get(forwardedHeader)) != ""
}

// buildForwardedRaw 在原报文前插入 Resent-* 与防循环标记头。
// 保留原始 From/正文/附件/Authentication-Results 不变。
func buildForwardedRaw(raw []byte, from, to string, now time.Time) []byte {
	resentID := fmt.Sprintf("<%s@%s>", uuid.NewString(), domainOf(from))
	var sb strings.Builder
	sb.WriteString("Resent-From: " + sanitizeHeaderValue(from) + "\r\n")
	sb.WriteString("Resent-To: " + sanitizeHeaderValue(to) + "\r\n")
	sb.WriteString("Resent-Date: " + now.Format(time.RFC1123Z) + "\r\n")
	sb.WriteString("Resent-Message-ID: " + resentID + "\r\n")
	sb.WriteString(forwardedHeader + ": 1\r\n")
	sb.WriteString("Auto-Submitted: auto-forwarded\r\n")
	return append([]byte(sb.String()), raw...)
}

func sanitizeHeaderValue(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	return strings.ReplaceAll(value, "\x00", "")
}

func domainOf(addr string) string {
	if at := strings.LastIndex(addr, "@"); at >= 0 && at < len(addr)-1 {
		return addr[at+1:]
	}
	return "mailgo.local"
}

// emailOf 返回用户的完整邮箱地址；Domain 未预加载时回退查询数据库。
func (f *Forwarder) emailOf(user *db.User) string {
	domain := user.Domain.Name
	if domain == "" && user.DomainID != 0 {
		if d, err := f.stores.Domains.GetByID(user.DomainID); err == nil {
			domain = d.Name
		}
	}
	return user.Username + "@" + domain
}

// deliverLocal 把转发副本直接写入本站用户的收件箱，并分别计费邮件和附件。
func (f *Forwarder) deliverLocal(user *db.User, msg Message, raw []byte) bool {
	var attTotal int64
	for _, att := range msg.Attachments {
		attTotal += int64(len(att.Data))
	}
	if len(msg.Attachments) > 0 && f.storage == nil {
		log.Printf("forwarding: 附件存储未初始化，跳过本地转发到用户 %d", user.ID)
		return false
	}

	if attTotal > 0 {
		ok, err := f.stores.Users.TryReserveQuota(user.ID, attTotal)
		if err != nil {
			log.Printf("forwarding: 预扣用户 %d 附件配额失败: %v", user.ID, err)
			return false
		}
		if !ok {
			log.Printf("forwarding: 用户 %d 配额不足，跳过本地转发", user.ID)
			return false
		}
	}

	date := msg.Date
	if date.IsZero() {
		date = time.Now()
	}
	stored := &db.Message{
		UserID:       user.ID,
		MessageID:    msg.MessageID,
		Folder:       "INBOX",
		FromAddr:     msg.FromAddr,
		ToAddr:       msg.ToAddr,
		CcAddr:       msg.CcAddr,
		Subject:      msg.Subject,
		TextBody:     msg.TextBody,
		HtmlBody:     msg.HtmlBody,
		RawData:      string(raw),
		AuthSPF:      msg.AuthSPF,
		AuthDKIM:     msg.AuthDKIM,
		AuthDMARC:    msg.AuthDMARC,
		AuthDetail:   msg.AuthDetail,
		VerifiedFrom: msg.VerifiedFrom,
		Date:         date,
		IsRead:       false,
	}
	if err := f.stores.Mails.CreateWithQuota(stored); err != nil {
		if attTotal > 0 {
			_ = f.stores.Users.UpdateUsedBytes(user.ID, -attTotal)
		}
		log.Printf("forwarding: 写入用户 %d 收件箱失败: %v", user.ID, err)
		return false
	}

	var savedBytes int64
	for _, att := range msg.Attachments {
		relPath, err := f.storage.Save(att.FileName, att.Data)
		if err != nil {
			log.Printf("forwarding: 保存附件 %q 失败: %v", att.FileName, err)
			continue
		}
		record := &db.Attachment{
			MessageID:   stored.ID,
			FileName:    att.FileName,
			FilePath:    relPath,
			ContentType: att.ContentType,
			FileSize:    int64(len(att.Data)),
		}
		if err := f.stores.Attachments.Create(record); err != nil {
			log.Printf("forwarding: 创建附件记录 %q 失败: %v", att.FileName, err)
			_ = f.storage.Delete(relPath)
			continue
		}
		savedBytes += int64(len(att.Data))
	}
	if refund := attTotal - savedBytes; refund > 0 {
		_ = f.stores.Users.UpdateUsedBytes(user.ID, -refund)
	}

	if f.pusher != nil {
		f.pusher.PushNewMessage(f.emailOf(user), stored)
	}
	log.Printf("forwarding: 已转发到本地用户 %s", f.emailOf(user))
	return true
}
