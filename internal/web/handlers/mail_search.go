package handlers

// Web 邮件搜索接口：真正在服务端按当前用户全部邮件（或指定文件夹）检索，
// 覆盖主题、收发件人、正文与附件文件名，并返回命中上下文摘要。

import (
	htmlstd "html"
	"log"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
)

const maxSearchQueryRunes = 200

var (
	htmlScriptStyleRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	htmlTagRe         = regexp.MustCompile(`(?s)<[^>]+>`)
)

// Search 处理 GET /api/search/messages。
func (h *MailHandler) Search(c *gin.Context) {
	userID := c.GetUint("userID")
	query := strings.TrimSpace(c.Query("q"))
	if query == "" {
		failKey(c, http.StatusBadRequest, "search_query_required", "请输入搜索关键词")
		return
	}
	if utf8.RuneCountInString(query) > maxSearchQueryRunes {
		failKey(c, http.StatusBadRequest, "search_query_too_long", "搜索关键词过长（最多 %d 个字符）", maxSearchQueryRunes)
		return
	}
	terms := store.ParseSearchQuery(query)
	if len(terms) == 0 {
		failKey(c, http.StatusBadRequest, "search_query_required", "请输入搜索关键词")
		return
	}

	folder := ""
	if raw := strings.TrimSpace(c.Query("folder")); raw != "" {
		canonical, valid := h.svc.Canonical(userID, raw)
		if !valid {
			failKey(c, http.StatusNotFound, "folder_not_found", "邮箱不存在")
			return
		}
		folder = canonical
	}

	includeTrashJunk := false
	switch strings.ToLower(strings.TrimSpace(c.Query("include_trash_junk"))) {
	case "1", "true", "yes":
		includeTrashJunk = true
	}

	page, size := parsePage(c, 20)
	messages, total, err := h.stores.Mails.SearchMessages(userID, store.MessageSearchOptions{
		Query:            query,
		Folder:           folder,
		IncludeTrashJunk: includeTrashJunk,
		Page:             page,
		Size:             size,
	})
	if err != nil {
		log.Printf("web: 搜索邮件失败 user=%d: %v", userID, err)
		failKey(c, http.StatusInternalServerError, "search_failed", "搜索邮件失败: %v", err)
		return
	}

	items := make([]messageDTO, 0, len(messages))
	for i := range messages {
		dto := toMessageSummary(&messages[i])
		dto.Snippet = buildSearchSnippet(&messages[i], terms)
		items = append(items, dto)
	}
	resp := paginated(items, total, page, size)
	resp["query"] = query
	ok(c, resp)
}

// htmlToSearchText 把 HTML 正文粗略转换为纯文本，用于 HTML-only 邮件的摘要。
func htmlToSearchText(raw string) string {
	if raw == "" {
		return ""
	}
	text := htmlScriptStyleRe.ReplaceAllString(raw, " ")
	text = htmlTagRe.ReplaceAllString(text, " ")
	text = htmlstd.UnescapeString(text)
	return collapseWhitespace(text)
}

// buildSearchSnippet 生成包含首个命中关键词的摘要；没有命中位置时回退到
// 普通截断摘要（例如仅附件文件名命中）。
func buildSearchSnippet(msg *db.Message, terms []string) string {
	text := collapseWhitespace(msg.TextBody)
	if text == "" {
		text = htmlToSearchText(msg.HtmlBody)
	}
	if text == "" {
		return ""
	}

	lower := strings.ToLower(text)
	hit, hitLen := -1, 0
	for _, term := range terms {
		lowerTerm := strings.ToLower(term)
		if lowerTerm == "" {
			continue
		}
		if idx := strings.Index(lower, lowerTerm); idx >= 0 && (hit < 0 || idx < hit) {
			hit, hitLen = idx, len(lowerTerm)
		}
	}
	runes := []rune(text)
	if hit < 0 {
		return truncateRunes(text, 120)
	}

	hitRune := utf8.RuneCountInString(text[:hit])
	matchRunes := utf8.RuneCountInString(lower[hit : hit+hitLen])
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
