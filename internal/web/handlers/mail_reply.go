package handlers

// Web 回复邮件辅助：从原邮件解析 Message-ID / References / Reply-To，
// 为新回复构造 In-Reply-To 与 References 头，使回复正确归入原会话。

import (
	"net/mail"
	"strings"

	"mail_go/internal/db"
	"mail_go/internal/mailutil"
)

const (
	maxReferenceIDs     = 20
	maxReferencesLength = 2000
)

type replyHeaders struct {
	InReplyTo  string
	References string
}

func sanitizeHeaderLine(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	return strings.ReplaceAll(value, "\x00", "")
}

func parseRawMessage(raw string) *mail.Message {
	if raw == "" {
		return nil
	}
	parsed, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return nil
	}
	return parsed
}

// replyHeadersFor 基于原邮件生成回复所需的 In-Reply-To / References。
// 原邮件缺少 Message-ID 时不伪造回复头；References 按父链顺序保留并去重，
// 同时限制数量与总长度，避免恶意长头导致输出超限。
func replyHeadersFor(original *db.Message) replyHeaders {
	if original == nil {
		return replyHeaders{}
	}
	raw := parseRawMessage(original.RawData)
	msgID := mailutil.NormalizeMessageID(original.MessageID)
	if msgID == "" && raw != nil {
		msgID = mailutil.NormalizeMessageID(raw.Header.Get("Message-ID"))
	}
	if msgID == "" {
		return replyHeaders{}
	}

	var refs []string
	if raw != nil {
		refs = mailutil.ExtractMessageIDs(raw.Header.Get("References"))
		if len(refs) == 0 {
			refs = mailutil.ExtractMessageIDs(raw.Header.Get("In-Reply-To"))
		}
	}

	cleaned := make([]string, 0, len(refs)+1)
	seen := make(map[string]bool, len(refs)+1)
	add := func(id string) {
		id = mailutil.NormalizeMessageID(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		cleaned = append(cleaned, id)
	}
	for _, ref := range refs {
		add(ref)
	}
	add(msgID)
	if len(cleaned) > maxReferenceIDs {
		cleaned = cleaned[len(cleaned)-maxReferenceIDs:]
	}
	for len(cleaned) > 1 && len(strings.Join(cleaned, " ")) > maxReferencesLength {
		cleaned = cleaned[1:]
	}
	return replyHeaders{
		InReplyTo:  msgID,
		References: strings.Join(cleaned, " "),
	}
}

// extractReplyTo 解析原邮件 Reply-To 地址；缺失或无效时返回空串。
func extractReplyTo(raw string) string {
	parsed := parseRawMessage(raw)
	if parsed == nil {
		return ""
	}
	value := strings.TrimSpace(parsed.Header.Get("Reply-To"))
	if value == "" {
		return ""
	}
	addrs, err := mail.ParseAddressList(value)
	if err != nil || len(addrs) == 0 {
		addr, errSingle := mail.ParseAddress(value)
		if errSingle != nil || addr == nil {
			return ""
		}
		addrs = []*mail.Address{addr}
	}
	email := sanitizeHeaderLine(strings.TrimSpace(addrs[0].Address))
	if !isLikelyEmail(email) {
		return ""
	}
	return email
}
