package handlers

import (
	"net/http"
	"net/mail"
	"strings"
	"unicode/utf8"

	"mail_go/internal/autoclassify"
	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
)

// AutoClassifyHandler manages the current user's auto-classification rules.
type AutoClassifyHandler struct {
	stores *store.Stores
}

// NewAutoClassifyHandler creates a new AutoClassifyHandler.
func NewAutoClassifyHandler(stores *store.Stores) *AutoClassifyHandler {
	return &AutoClassifyHandler{stores: stores}
}

type autoClassifyRuleDTO struct {
	ID           uint     `json:"id"`
	MatchType    string   `json:"match_type"`
	MatchSubject string   `json:"match_subject"`
	MatchSenders []string `json:"match_senders"`
	TargetFolder string   `json:"target_folder"`
}

type autoClassifyRuleInput struct {
	MatchType    string   `json:"match_type"`
	MatchSubject string   `json:"match_subject"`
	MatchSenders []string `json:"match_senders"`
	TargetFolder string   `json:"target_folder"`
}

type autoClassifyRulesRequest struct {
	Rules []autoClassifyRuleInput `json:"rules"`
}

type autoClassifyValidationError struct {
	key  string
	args []interface{}
}

func (e *autoClassifyValidationError) Error() string { return e.key }

func invalidAutoClassifyRule(key string, args ...interface{}) error {
	return &autoClassifyValidationError{key: key, args: args}
}

func toAutoClassifyRuleDTO(rule *db.AutoClassifyRule) autoClassifyRuleDTO {
	senders := append([]string(nil), rule.MatchSenders...)
	if senders == nil {
		senders = []string{}
	}
	return autoClassifyRuleDTO{
		ID:           rule.ID,
		MatchType:    autoclassify.NormalizeMatchType(rule.MatchType),
		MatchSubject: rule.MatchSubject,
		MatchSenders: senders,
		TargetFolder: rule.TargetFolder,
	}
}

// List returns all auto-classification rules of the current user.
func (h *AutoClassifyHandler) List(c *gin.Context) {
	userID := c.GetUint("userID")
	rules, err := h.stores.AutoClassify.ListByUser(userID)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "load_auto_classify_rules_failed", "加载自动分类规则失败: %v", err)
		return
	}
	items := make([]autoClassifyRuleDTO, 0, len(rules))
	for i := range rules {
		items = append(items, toAutoClassifyRuleDTO(&rules[i]))
	}
	ok(c, gin.H{"items": items})
}

// Replace atomically replaces all auto-classification rules of the current user.
func (h *AutoClassifyHandler) Replace(c *gin.Context) {
	userID := c.GetUint("userID")
	var req autoClassifyRulesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}

	rules, err := h.normalizeRules(userID, req.Rules)
	if err != nil {
		if verr, ok := err.(*autoClassifyValidationError); ok {
			failKey(c, http.StatusBadRequest, "invalid_auto_classify_rule", verr.key, verr.args...)
			return
		}
		failKey(c, http.StatusBadRequest, "invalid_auto_classify_rule", "自动分类规则无效")
		return
	}

	saved, err := h.stores.AutoClassify.ReplaceForUser(userID, rules)
	if err != nil {
		failKey(c, http.StatusInternalServerError, "save_auto_classify_rules_failed", "保存自动分类规则失败: %v", err)
		return
	}
	items := make([]autoClassifyRuleDTO, 0, len(saved))
	for i := range saved {
		items = append(items, toAutoClassifyRuleDTO(&saved[i]))
	}
	ok(c, gin.H{"items": items})
}

// normalizeRules 校验并规范化客户端提交的规则。
func (h *AutoClassifyHandler) normalizeRules(userID uint, inputs []autoClassifyRuleInput) ([]db.AutoClassifyRule, error) {
	if len(inputs) > autoclassify.MaxRulesPerUser {
		return nil, invalidAutoClassifyRule("自动分类规则数量超出限制（最多 %d 条）", autoclassify.MaxRulesPerUser)
	}

	rules := make([]db.AutoClassifyRule, 0, len(inputs))
	for _, input := range inputs {
		matchType := strings.ToLower(strings.TrimSpace(input.MatchType))
		if matchType == "" {
			// 旧版接口只有 match_subject；保留其标题匹配语义。
			if len(input.MatchSenders) == 0 && strings.TrimSpace(input.MatchSubject) != "" {
				matchType = autoclassify.MatchTypeSubject
			} else {
				matchType = autoclassify.MatchTypeSender
			}
		}
		if matchType != autoclassify.MatchTypeSender && matchType != autoclassify.MatchTypeSubject {
			return nil, invalidAutoClassifyRule("匹配方式无效")
		}

		subject := strings.TrimSpace(input.MatchSubject)
		if utf8.RuneCountInString(subject) > autoclassify.MaxSubjectLength {
			return nil, invalidAutoClassifyRule("自动分类标题过长（最多 %d 个字符）", autoclassify.MaxSubjectLength)
		}
		if matchType == autoclassify.MatchTypeSubject && subject == "" {
			return nil, invalidAutoClassifyRule("请输入匹配标题")
		}

		senders, err := normalizeSenderAddresses(input.MatchSenders)
		if err != nil {
			if verr, ok := err.(*autoClassifyValidationError); ok {
				return nil, verr
			}
			return nil, invalidAutoClassifyRule("发件地址无效")
		}
		if matchType == autoclassify.MatchTypeSender && len(senders) == 0 {
			return nil, invalidAutoClassifyRule("请输入至少一个发件地址")
		}

		folder := strings.TrimSpace(input.TargetFolder)
		if folder == "" {
			return nil, invalidAutoClassifyRule("请选择目标文件夹")
		}
		mb, err := h.stores.Mailboxes.GetByName(userID, folder)
		if err != nil {
			return nil, invalidAutoClassifyRule("目标文件夹不存在")
		}
		if mb.SpecialUse != "" || autoclassify.IsSystemMailboxName(mb.Name) {
			return nil, invalidAutoClassifyRule("目标文件夹必须是自建文件夹")
		}
		rules = append(rules, db.AutoClassifyRule{
			MatchType:    matchType,
			MatchSubject: subject,
			MatchSenders: senders,
			TargetFolder: mb.Name,
		})
	}
	return rules, nil
}

// normalizeSenderAddresses 校验、规范化并去重发件地址列表。
func normalizeSenderAddresses(inputs []string) ([]string, error) {
	if len(inputs) > autoclassify.MaxSendersPerRule {
		return nil, invalidAutoClassifyRule("发件地址数量超出限制（最多 %d 个）", autoclassify.MaxSendersPerRule)
	}
	senders := make([]string, 0, len(inputs))
	seen := make(map[string]bool, len(inputs))
	for _, raw := range inputs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		parsed, err := mail.ParseAddress(raw)
		if err != nil {
			return nil, invalidAutoClassifyRule("发件地址无效: %s", raw)
		}
		address := strings.TrimSpace(parsed.Address)
		key := strings.ToLower(address)
		if seen[key] {
			continue
		}
		seen[key] = true
		senders = append(senders, address)
	}
	if len(senders) > autoclassify.MaxSendersPerRule {
		return nil, invalidAutoClassifyRule("发件地址数量超出限制（最多 %d 个）", autoclassify.MaxSendersPerRule)
	}
	return senders, nil
}
