package handlers

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"mail_go/internal/autoreply"
	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
)

// AutoReplyHandler manages the current user's auto-reply rules.
type AutoReplyHandler struct {
	stores *store.Stores
	tz     *time.Location
}

// NewAutoReplyHandler creates a new AutoReplyHandler.
// tz is the Web display timezone used to interpret date-only ranges.
func NewAutoReplyHandler(stores *store.Stores, tz *time.Location) *AutoReplyHandler {
	if tz == nil {
		tz = time.Local
	}
	return &AutoReplyHandler{stores: stores, tz: tz}
}

type autoReplyRuleDTO struct {
	ID           uint   `json:"id"`
	MatchSubject string `json:"match_subject"`
	TextContent  string `json:"text_content"`
	HtmlContent  string `json:"html_content"`
	Permanent    bool   `json:"permanent"`
	StartDate    string `json:"start_date"`
	EndDate      string `json:"end_date"`
	Expired      bool   `json:"expired"`
	NotStarted   bool   `json:"not_started"`
	Active       bool   `json:"active"`
}

type autoReplyRuleInput struct {
	MatchSubject string `json:"match_subject"`
	TextContent  string `json:"text_content"`
	HtmlContent  string `json:"html_content"`
	Permanent    bool   `json:"permanent"`
	StartDate    string `json:"start_date"`
	EndDate      string `json:"end_date"`
}

type autoReplyRulesRequest struct {
	Rules []autoReplyRuleInput `json:"rules"`
}

type autoReplyValidationError struct {
	key  string
	args []interface{}
}

func (e *autoReplyValidationError) Error() string { return e.key }

func invalidAutoReplyRule(key string, args ...interface{}) error {
	return &autoReplyValidationError{key: key, args: args}
}

func (h *AutoReplyHandler) toDTO(rule *db.AutoReplyRule, now time.Time) autoReplyRuleDTO {
	permanent := rule.StartAt == nil && rule.EndAt == nil
	dto := autoReplyRuleDTO{
		ID:           rule.ID,
		MatchSubject: rule.MatchSubject,
		TextContent:  rule.TextContent,
		HtmlContent:  rule.HtmlContent,
		Permanent:    permanent,
	}
	if rule.StartAt != nil {
		dto.StartDate = rule.StartAt.In(h.tz).Format("2006-01-02")
		dto.NotStarted = now.Before(*rule.StartAt)
	}
	if rule.EndAt != nil {
		dto.EndDate = rule.EndAt.In(h.tz).Format("2006-01-02")
		dto.Expired = now.After(*rule.EndAt)
	}
	dto.Active = !dto.Expired && !dto.NotStarted
	return dto
}

// List returns all auto-reply rules of the current user.
func (h *AutoReplyHandler) List(c *gin.Context) {
	userID := c.GetUint("userID")
	rules, err := h.stores.AutoReplies.ListByUser(userID)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_auto_reply_rules_failed", "加载自动回复规则失败: %v", err)
		return
	}
	now := time.Now()
	items := make([]autoReplyRuleDTO, 0, len(rules))
	for i := range rules {
		items = append(items, h.toDTO(&rules[i], now))
	}
	ok(c, gin.H{"items": items})
}

// Replace atomically replaces all auto-reply rules of the current user.
func (h *AutoReplyHandler) Replace(c *gin.Context) {
	userID := c.GetUint("userID")
	var req autoReplyRulesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}

	rules, err := h.normalizeRules(req.Rules)
	if err != nil {
		if verr, ok := err.(*autoReplyValidationError); ok {
			failKey(c, http.StatusBadRequest, "invalid_auto_reply_rule", verr.key, verr.args...)
			return
		}
		failKey(c, http.StatusBadRequest, "invalid_auto_reply_rule", "自动回复规则无效")
		return
	}

	saved, err := h.stores.AutoReplies.ReplaceForUser(userID, rules)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "save_auto_reply_rules_failed", "保存自动回复规则失败: %v", err)
		return
	}
	now := time.Now()
	items := make([]autoReplyRuleDTO, 0, len(saved))
	for i := range saved {
		items = append(items, h.toDTO(&saved[i], now))
	}
	ok(c, gin.H{"items": items})
}

// normalizeRules 校验并规范化客户端提交的规则。
func (h *AutoReplyHandler) normalizeRules(inputs []autoReplyRuleInput) ([]db.AutoReplyRule, error) {
	if len(inputs) > autoreply.MaxRulesPerUser {
		return nil, invalidAutoReplyRule("自动回复规则数量超出限制（最多 %d 条）", autoreply.MaxRulesPerUser)
	}

	rules := make([]db.AutoReplyRule, 0, len(inputs))
	for _, input := range inputs {
		subject := strings.TrimSpace(input.MatchSubject)
		if utf8.RuneCountInString(subject) > autoreply.MaxSubjectLength {
			return nil, invalidAutoReplyRule("自动回复标题过长（最多 %d 个字符）", autoreply.MaxSubjectLength)
		}

		textContent := strings.TrimSpace(input.TextContent)
		htmlContent := strings.TrimSpace(input.HtmlContent)
		if textContent == "" && !htmlHasContent(htmlContent) {
			return nil, invalidAutoReplyRule("自动回复内容不能为空")
		}
		if len([]byte(textContent)) > autoreply.MaxContentBytes || len([]byte(htmlContent)) > autoreply.MaxContentBytes {
			return nil, invalidAutoReplyRule("自动回复内容过长（最多 %d KB）", autoreply.MaxContentBytes/1024)
		}

		rule := db.AutoReplyRule{
			MatchSubject: subject,
			TextContent:  textContent,
			HtmlContent:  htmlContent,
		}
		if !input.Permanent {
			if strings.TrimSpace(input.StartDate) == "" || strings.TrimSpace(input.EndDate) == "" {
				return nil, invalidAutoReplyRule("请选择开始日期和结束日期")
			}
			start, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(input.StartDate), h.tz)
			if err != nil {
				return nil, invalidAutoReplyRule("自动回复日期无效")
			}
			end, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(input.EndDate), h.tz)
			if err != nil {
				return nil, invalidAutoReplyRule("自动回复日期无效")
			}
			start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, h.tz)
			end = time.Date(end.Year(), end.Month(), end.Day(), 23, 59, 59, 999999999, h.tz)
			if start.After(end) {
				return nil, invalidAutoReplyRule("开始日期不能晚于结束日期")
			}
			rule.StartAt = &start
			rule.EndAt = &end
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

// htmlHasContent 判断富文本内容是否包含实际文字或图片
// （Quill 空内容为 <p><br></p>）。
func htmlHasContent(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	if strings.Contains(strings.ToLower(trimmed), "<img") {
		return true
	}
	stripped := htmlTagPattern.ReplaceAllString(trimmed, "")
	stripped = html.UnescapeString(stripped)
	stripped = strings.ReplaceAll(stripped, "\u00a0", " ")
	return strings.TrimSpace(stripped) != ""
}
