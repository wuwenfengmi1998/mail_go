package handlers

import (
	"net/http"
	"net/mail"
	"strings"
	"unicode/utf8"

	"mail_go/internal/db"
	"mail_go/internal/forwarding"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
)

// ForwardingHandler manages the current user's mail forwarding rules.
type ForwardingHandler struct {
	stores *store.Stores
}

// NewForwardingHandler creates a new ForwardingHandler.
func NewForwardingHandler(stores *store.Stores) *ForwardingHandler {
	return &ForwardingHandler{stores: stores}
}

type forwardingRuleDTO struct {
	ID           uint     `json:"id"`
	MatchSubject string   `json:"match_subject"`
	Recipients   []string `json:"recipients"`
}

type forwardingRuleInput struct {
	MatchSubject string   `json:"match_subject"`
	Recipients   []string `json:"recipients"`
}

type forwardingRulesRequest struct {
	Rules []forwardingRuleInput `json:"rules"`
}

// validationError 携带服务端 i18n 模板 key 与参数。
type forwardingValidationError struct {
	key  string
	args []interface{}
}

func (e *forwardingValidationError) Error() string {
	return e.key
}

func invalidForwardingRule(key string, args ...interface{}) error {
	return &forwardingValidationError{key: key, args: args}
}

func toForwardingRuleDTO(rule *db.ForwardingRule) forwardingRuleDTO {
	recipients := append([]string(nil), rule.Recipients...)
	if recipients == nil {
		recipients = []string{}
	}
	return forwardingRuleDTO{
		ID:           rule.ID,
		MatchSubject: rule.MatchSubject,
		Recipients:   recipients,
	}
}

// List returns all forwarding rules of the current user.
func (h *ForwardingHandler) List(c *gin.Context) {
	userID := c.GetUint("userID")
	rules, err := h.stores.Forwarding.ListByUser(userID)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_forwarding_rules_failed", "加载转发规则失败: %v", err)
		return
	}
	items := make([]forwardingRuleDTO, 0, len(rules))
	for i := range rules {
		items = append(items, toForwardingRuleDTO(&rules[i]))
	}
	ok(c, gin.H{"items": items})
}

// Replace atomically replaces all forwarding rules of the current user.
func (h *ForwardingHandler) Replace(c *gin.Context) {
	userID := c.GetUint("userID")
	selfEmail := userEmailOf(c)
	if selfEmail == "" {
		if user, err := h.stores.Users.GetByID(userID); err == nil {
			selfEmail = user.Username + "@" + user.Domain.Name
		}
	}

	var req forwardingRulesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}

	rules, err := normalizeForwardingRules(req.Rules, selfEmail)
	if err != nil {
		if verr, ok := err.(*forwardingValidationError); ok {
			failKey(c, http.StatusBadRequest, "invalid_forwarding_rule", verr.key, verr.args...)
			return
		}
		failKey(c, http.StatusBadRequest, "invalid_forwarding_rule", "转发规则无效")
		return
	}

	saved, err := h.stores.Forwarding.ReplaceForUser(userID, rules)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "save_forwarding_rules_failed", "保存转发规则失败: %v", err)
		return
	}
	items := make([]forwardingRuleDTO, 0, len(saved))
	for i := range saved {
		items = append(items, toForwardingRuleDTO(&saved[i]))
	}
	ok(c, gin.H{"items": items})
}

// normalizeForwardingRules 校验并规范化客户端提交的规则。
func normalizeForwardingRules(inputs []forwardingRuleInput, selfEmail string) ([]db.ForwardingRule, error) {
	if len(inputs) > forwarding.MaxRulesPerUser {
		return nil, invalidForwardingRule("转发规则数量超出限制（最多 %d 条）", forwarding.MaxRulesPerUser)
	}

	rules := make([]db.ForwardingRule, 0, len(inputs))
	selfLower := strings.ToLower(strings.TrimSpace(selfEmail))
	for _, input := range inputs {
		subject := strings.TrimSpace(input.MatchSubject)
		if utf8.RuneCountInString(subject) > forwarding.MaxSubjectLength {
			return nil, invalidForwardingRule("转发标题过长（最多 %d 个字符）", forwarding.MaxSubjectLength)
		}

		seen := make(map[string]bool, len(input.Recipients))
		recipients := make([]string, 0, len(input.Recipients))
		for _, rawAddr := range input.Recipients {
			addr := strings.TrimSpace(rawAddr)
			if addr == "" {
				continue
			}
			parsed, err := mail.ParseAddress(addr)
			if err != nil {
				return nil, invalidForwardingRule("转发接收地址无效: %s", addr)
			}
			address := strings.TrimSpace(parsed.Address)
			key := strings.ToLower(address)
			if key == selfLower {
				return nil, invalidForwardingRule("不能转发到自己的邮箱")
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			recipients = append(recipients, address)
		}
		if len(recipients) == 0 {
			return nil, invalidForwardingRule("请至少填写一个转发接收地址")
		}
		if len(recipients) > forwarding.MaxRecipientsPerRule {
			return nil, invalidForwardingRule("单条转发规则的接收地址过多（最多 %d 个）", forwarding.MaxRecipientsPerRule)
		}
		rules = append(rules, db.ForwardingRule{
			MatchSubject: subject,
			Recipients:   recipients,
		})
	}
	return rules, nil
}
