package mailsearch

import (
	"strings"
	"unicode/utf8"

	"mail_go/internal/db"
)

// Snippet 生成包含首个命中关键词的上下文摘要；没有命中位置时回退到
// 普通截断摘要（例如仅附件文件名或邮件头命中）。正文优先纯文本，HTML
// 仅正文通过共享 HTMLToText 转换后参与摘要。
func Snippet(msg *db.Message, terms []string) string {
	if msg == nil {
		return ""
	}
	plain := collapseWhitespace(msg.TextBody)
	htmlText := HTMLToText(msg.HtmlBody)
	if plain == "" && htmlText == "" {
		return ""
	}

	text := plain
	if text == "" {
		text = htmlText
	}

	findHit := func(lowerText string) (int, int) {
		hit, hitLen := -1, 0
		for _, term := range terms {
			lowerTerm := strings.ToLower(term)
			if lowerTerm == "" {
				continue
			}
			if idx := strings.Index(lowerText, lowerTerm); idx >= 0 && (hit < 0 || idx < hit) {
				hit, hitLen = idx, len(lowerTerm)
			}
		}
		return hit, hitLen
	}

	hit, hitLen := -1, 0
	if plain != "" {
		if idx, length := findHit(strings.ToLower(plain)); idx >= 0 {
			text, hit, hitLen = plain, idx, length
		}
	}
	if hit < 0 && htmlText != "" {
		if idx, length := findHit(strings.ToLower(htmlText)); idx >= 0 {
			text, hit, hitLen = htmlText, idx, length
		}
	}

	runes := []rune(text)
	if hit < 0 {
		return truncateRunes(text, 120)
	}

	hitRune := utf8.RuneCountInString(text[:hit])
	// strings.ToLower 可能改变 UTF-8 字节长度；用同一文本的 lower 切片计算
	// 命中字符数即可覆盖常规 Unicode/中文场景。
	lowerText := strings.ToLower(text)
	matchRunes := utf8.RuneCountInString(lowerText[hit : hit+hitLen])
	const (
		before = 40
		width  = 140
	)
	start := hitRune - before
	if start < 0 {
		start = 0
	}
	end := start + width
	if hitRune+matchRunes > end {
		end = hitRune + matchRunes
	}
	if end > len(runes) {
		end = len(runes)
		start = end - width
		if start < 0 {
			start = 0
		}
	}
	snippet := string(runes[start:end])
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(runes) {
		snippet += "…"
	}
	return snippet
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit]) + "…"
}
