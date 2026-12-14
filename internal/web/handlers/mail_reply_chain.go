package handlers

// 回复链分页：沿 In-Reply-To / References 逐级向上查找祖先邮件。
// 单次最多返回 replyChainPageSize 封，前端通过独立接口加载更多。

import (
	"log"
	"net/http"
	"strconv"

	"mail_go/internal/db"

	"github.com/gin-gonic/gin"
)

const (
	replyChainPageSize    = 20
	replyChainMaxMessages = 200
)

// ReplyChain 返回某封邮件的祖先回复链分页（最新→最旧），不改变已读状态。
func (h *MailHandler) ReplyChain(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	message, err := h.stores.Mails.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "message_not_found", "邮件不存在")
		return
	}
	if message.UserID != userID {
		failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
		return
	}

	offset := 0
	if value, err := strconv.Atoi(c.Query("offset")); err == nil && value > 0 {
		offset = value
	}
	limit := replyChainPageSize
	if value, err := strconv.Atoi(c.Query("limit")); err == nil && value > 0 {
		limit = value
	}
	chain, hasMore, nextOffset := h.replyChainPage(userID, message, offset, limit)
	items := make([]messageDTO, 0, len(chain))
	for i := range chain {
		items = append(items, toMessageDetail(&chain[i], nil, ""))
	}
	ok(c, gin.H{
		"items":       items,
		"has_more":    hasMore,
		"next_offset": nextOffset,
	})
}

// replyChainPage 返回从 offset 开始的一页祖先链。
func (h *MailHandler) replyChainPage(userID uint, message *db.Message, offset, limit int) ([]db.Message, bool, int) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > replyChainPageSize {
		limit = replyChainPageSize
	}
	need := offset + limit + 1
	if need > replyChainMaxMessages {
		need = replyChainMaxMessages
	}
	chain := h.collectReplyAncestors(userID, message, need)

	start := offset
	if start > len(chain) {
		start = len(chain)
	}
	end := offset + limit
	if end > len(chain) {
		end = len(chain)
	}
	page := chain[start:end]
	hasMore := len(chain) > offset+limit
	return page, hasMore, offset + len(page)
}

// collectReplyAncestors 沿每封邮件的引用头向上遍历，返回最新→最旧的祖先。
func (h *MailHandler) collectReplyAncestors(userID uint, message *db.Message, max int) []db.Message {
	if message == nil || max <= 0 {
		return nil
	}
	ancestors := make([]db.Message, 0, max)
	seen := make(map[string]bool)
	if id := normalizeMessageID(message.MessageID); id != "" {
		seen[id] = true
	}

	current := message
	for len(ancestors) < max {
		candidates := replyAncestorCandidates(current)
		if len(candidates) == 0 {
			break
		}
		found, err := h.stores.Mails.FindByMessageIDs(userID, candidates)
		if err != nil {
			log.Printf("web: 查询回复链祖先失败 user=%d msg=%d: %v", userID, message.ID, err)
			break
		}
		var next *db.Message
		nextKey := ""
		for _, candidate := range candidates {
			key := normalizeMessageID(candidate)
			if key == "" || seen[key] {
				continue
			}
			if msg := found[key]; msg != nil {
				next = msg
				nextKey = key
				break
			}
		}
		if next == nil {
			break
		}
		seen[nextKey] = true
		if id := normalizeMessageID(next.MessageID); id != "" {
			seen[id] = true
		}
		ancestors = append(ancestors, *next)
		current = next
	}
	return ancestors
}

// replyAncestorCandidates 返回当前邮件的祖先候选 Message-ID（最新→最旧）：
// In-Reply-To 优先，随后是 References 倒序。中间邮件缺失时会继续尝试更早
// 的引用，避免整条链断在第一层。
func replyAncestorCandidates(message *db.Message) []string {
	parsed := parseRawMessage(message.RawData)
	if parsed == nil {
		return nil
	}
	candidates := make([]string, 0)
	seen := make(map[string]bool)
	add := func(value string) {
		id := normalizeMessageID(value)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		candidates = append(candidates, id)
	}
	add(parsed.Header.Get("In-Reply-To"))
	refs := extractMessageIDs(parsed.Header.Get("References"))
	for i := len(refs) - 1; i >= 0; i-- {
		add(refs[i])
	}
	return candidates
}
