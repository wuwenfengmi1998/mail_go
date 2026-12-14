package mailutil

import (
	"regexp"
	"strings"
)

const maxMessageIDLength = 500

var messageIDRe = regexp.MustCompile(`<[^<>\s]{1,500}>`)

// NormalizeMessageID 规范化邮件 Message-ID：去掉 CR/LF/NUL，提取第一个
// 合法 <...> 形式；无尖括号时按 RFC 形式补齐。非法/超长返回空串。
func NormalizeMessageID(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	value = strings.ReplaceAll(value, "\x00", "")
	value = strings.TrimSpace(value)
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

// ExtractMessageIDs 提取 References / In-Reply-To 头中的所有 Message-ID。
func ExtractMessageIDs(headerValue string) []string {
	matches := messageIDRe.FindAllString(headerValue, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if id := NormalizeMessageID(match); id != "" {
			out = append(out, id)
		}
	}
	return out
}
