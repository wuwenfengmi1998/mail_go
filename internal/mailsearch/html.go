package mailsearch

import (
	stdhtml "html"
	"regexp"
	"strings"
)

var (
	htmlScriptStyleRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	htmlTagRe         = regexp.MustCompile(`(?s)<[^>]+>`)
)

// HTMLToText 粗略去除 HTML 标签/脚本/样式并解码实体，返回压缩空白后的
// 可见正文。Web 搜索、摘要与 IMAP BODY/TEXT 搜索共用同一实现。
func HTMLToText(raw string) string {
	if raw == "" {
		return ""
	}
	text := htmlScriptStyleRe.ReplaceAllString(raw, " ")
	text = htmlTagRe.ReplaceAllString(text, " ")
	text = stdhtml.UnescapeString(text)
	return strings.Join(strings.Fields(text), " ")
}

func collapseWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
