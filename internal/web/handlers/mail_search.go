package handlers

// Web 邮件搜索适配层：只处理 HTTP 参数校验、加载当前用户的候选邮件与
// 附件名、调用共享 mailsearch 匹配器/摘要并组装分页响应。搜索字段抽取
// 与匹配语义与 IMAP 共用 internal/mailsearch。

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"mail_go/internal/mailsearch"

	"github.com/gin-gonic/gin"
)

const maxSearchQueryRunes = 200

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
	webQuery, err := mailsearch.ParseWebQuery(query)
	if err != nil {
		var queryErr *mailsearch.QueryError
		if errors.As(err, &queryErr) {
			failKey(c, http.StatusBadRequest, "invalid_search_query", queryErr.Key, queryErr.Args...)
			return
		}
		failKey(c, http.StatusBadRequest, "invalid_search_query", "请求无效")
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
	messages, err := h.stores.Mails.ListSearchCandidates(userID, folder, includeTrashJunk)
	if err != nil {
		log.Printf("web: 加载搜索候选邮件失败 user=%d: %v", userID, err)
		failKey(c, http.StatusInternalServerError, "search_failed", "搜索邮件失败: %v", err)
		return
	}

	messageIDs := make([]uint, 0, len(messages))
	for i := range messages {
		messageIDs = append(messageIDs, messages[i].ID)
	}
	attachmentNames, err := h.stores.Attachments.ListNamesByMessages(messageIDs)
	if err != nil {
		log.Printf("web: 加载搜索附件名失败 user=%d: %v", userID, err)
		failKey(c, http.StatusInternalServerError, "search_failed", "搜索邮件失败: %v", err)
		return
	}

	matched := make([]int, 0, len(messages))
	for i := range messages {
		cand := mailsearch.NewCandidate(&messages[i], mailsearch.CandidateOptions{
			Attachments: attachmentNames[messages[i].ID],
		})
		if webQuery.Expr.Match(cand) {
			matched = append(matched, i)
		}
	}

	total := int64(len(matched))
	start := (page - 1) * size
	if start > len(matched) {
		start = len(matched)
	}
	end := start + size
	if end > len(matched) {
		end = len(matched)
	}

	items := make([]messageDTO, 0, end-start)
	for _, idx := range matched[start:end] {
		msg := &messages[idx]
		dto := toMessageSummary(msg)
		dto.Snippet = mailsearch.Snippet(msg, webQuery.Terms)
		items = append(items, dto)
	}
	resp := paginated(items, total, page, size)
	resp["query"] = query
	resp["terms"] = webQuery.Terms
	ok(c, resp)
}
