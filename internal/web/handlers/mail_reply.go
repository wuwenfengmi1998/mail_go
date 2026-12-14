package handlers

// Web 回复邮件辅助：从原邮件解析 Message-ID / References / Reply-To，
// 为新回复构造 In-Reply-To 与 References 头，使回复正确归入原会话。

import (
	"net/mail"
	"regexp"
	"strings"

	"mail_go/internal/db"
)

const (
	maxReferenceIDs     = 20
	maxMessageIDLength  = 500
	maxReferencesLength = 2000
)

var messageIDRe = regexp.MustCompile(`<[^<>\s]{1,500}>`)

type replyHeaders struct {
	InReplyTo  string
	References string
}

func sanitizeHeaderLine(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	return strings.ReplaceAll(value, "\x00", "")
}

func normalizeMessageID(value string) string {
	value = strings.TrimSpace(sanitizeHeaderLine(value))
	if value == "" {
		return ""
	}
	if matches := messageIDRe.FindAllString(value, -1); len(matches) > 0 {
		id := matches[0]
		if len(id) <= maxMessageIDLength {
			return id
		}
		return ""
	}
	if strings.ContainsAny(value, " \t,;") || len(value) > maxMessageIDLength {
		return ""
	}
	if !strings.HasPrefix(value, "<") {
		value = "<" + value
	}
	if !strings.HasSuffix(value, ">") {
		value += ">"
	}
	if len(value) > maxMessageIDLength {
		return ""
	}
	return value
}

func extractMessageIDs(headerValue string) []string {
	matches := messageIDRe.FindAllString(headerValue, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if id := normalizeMessageID(match); id != "" {
			out = append(out, id)
		}
	}
	return out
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
	msgID := normalizeMessageID(original.MessageID)
	if msgID == "" && raw != nil {
		msgID = normalizeMessageID(raw.Header.Get("Message-ID"))
	}
	if msgID == "" {
		return replyHeaders{}
	}

	var refs []string
	if raw != nil {
		refs = extractMessageIDs(raw.Header.Get("References"))
		if len(refs) == 0 {
			refs = extractMessageIDs(raw.Header.Get("In-Reply-To"))
		}
	}

	cleaned := make([]string, 0, len(refs)+1)
	seen := make(map[string]bool, len(refs)+1)
	add := func(id string) {
		id = normalizeMessageID(id)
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

// replyParentMessageID 从邮件 RawData 中解析直接父邮件的 Message-ID：
// 优先 In-Reply-To，缺失时取 References 最后一条。
func replyParentMessageID(raw string) string {
	parsed := parseRawMessage(raw)
	if parsed == nil {
		return ""
	}
	if id := normalizeMessageID(parsed.Header.Get("In-Reply-To")); id != "" {
		return id
	}
	refs := extractMessageIDs(parsed.Header.Get("References"))
	if len(refs) == 0 {
		return ""
	}
	return refs[len(refs)-1]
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
