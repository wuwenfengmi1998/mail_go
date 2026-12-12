// Package autoclassify implements per-user mail classification rules.
//
// 在本地投递前按标题关键字（必填、包含匹配、忽略大小写）选择目标文件夹：
// 按规则列表顺序取第一条命中且目标仍为自建文件夹的规则；未命中或目标
// 失效时回退收件箱。目标文件夹只能由规则设置页选择，不能是系统文件夹。
package autoclassify

import (
	"log"
	"net/mail"
	"strings"

	"mail_go/internal/db"
	"mail_go/internal/store"
)

const (
	// MatchTypeSender 按邮件头 From 发件地址匹配。
	MatchTypeSender = "sender"
	// MatchTypeSubject 按邮件标题关键字匹配。
	MatchTypeSubject = "subject"

	// MaxRulesPerUser 限制单个用户可保存的自动分类规则数。
	MaxRulesPerUser = 20
	// MaxSubjectLength 限制匹配标题的字符数。
	MaxSubjectLength = 255
	// MaxSendersPerRule 限制单条规则的发件地址数量。
	MaxSendersPerRule = 20
	// InboxFolder 是未命中规则时的默认投递文件夹。
	InboxFolder = "INBOX"
)

// Classifier 根据用户规则选择邮件投递目标文件夹。
type Classifier struct {
	stores *store.Stores
}

// NewClassifier creates a Classifier.
func NewClassifier(stores *store.Stores) *Classifier {
	return &Classifier{stores: stores}
}

// TargetFolder 返回邮件应投递到的文件夹。
// 按规则列表顺序取第一条命中且目标文件夹有效的规则；否则返回 INBOX。
// sender 为邮件头 From 原始值，可能包含显示名或多个地址。
func (c *Classifier) TargetFolder(userID uint, sender, subject string) string {
	if c == nil {
		return InboxFolder
	}
	rules, err := c.stores.AutoClassify.ListByUser(userID)
	if err != nil {
		log.Printf("autoclassify: 加载用户 %d 的分类规则失败: %v", userID, err)
		return InboxFolder
	}
	senders := senderAddressSet(sender)
	subjectLower := strings.ToLower(subject)
	for i := range rules {
		rule := &rules[i]
		if !ruleMatches(rule, senders, subjectLower) {
			continue
		}
		target := strings.TrimSpace(rule.TargetFolder)
		if target == "" {
			continue
		}
		if c.isCustomFolder(userID, target) {
			return target
		}
		log.Printf("autoclassify: 规则 %d 的目标文件夹 %q 不存在或不是自建文件夹，跳过", rule.ID, target)
	}
	return InboxFolder
}

// NormalizeMatchType 规整匹配方式：未知/空值按 subject 处理（兼容旧规则）。
func NormalizeMatchType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case MatchTypeSender:
		return MatchTypeSender
	default:
		return MatchTypeSubject
	}
}

// ruleMatches 判断规则是否命中当前邮件。
func ruleMatches(rule *db.AutoClassifyRule, senders map[string]bool, subjectLower string) bool {
	switch NormalizeMatchType(rule.MatchType) {
	case MatchTypeSender:
		if len(rule.MatchSenders) == 0 {
			return false
		}
		for _, rawAddr := range rule.MatchSenders {
			if senders[strings.ToLower(strings.TrimSpace(rawAddr))] {
				return true
			}
		}
		return false
	default:
		keyword := strings.ToLower(strings.TrimSpace(rule.MatchSubject))
		return keyword != "" && strings.Contains(subjectLower, keyword)
	}
}

// senderAddressSet 解析邮件头 From 为小写地址集合。
func senderAddressSet(raw string) map[string]bool {
	result := make(map[string]bool)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return result
	}
	if list, err := mail.ParseAddressList(raw); err == nil {
		for _, addr := range list {
			if address := strings.ToLower(strings.TrimSpace(addr.Address)); address != "" {
				result[address] = true
			}
		}
		return result
	}
	if addr, err := mail.ParseAddress(raw); err == nil {
		if address := strings.ToLower(strings.TrimSpace(addr.Address)); address != "" {
			result[address] = true
		}
		return result
	}
	result[strings.ToLower(raw)] = true
	return result
}

// isCustomFolder 判断目标文件夹当前存在且为自建文件夹。
func (c *Classifier) isCustomFolder(userID uint, name string) bool {
	mb, err := c.stores.Mailboxes.GetByName(userID, name)
	if err != nil {
		return false
	}
	return mb.SpecialUse == "" && !IsSystemMailboxName(mb.Name)
}

// IsSystemMailboxName 判断名称是否属于系统文件夹（含 Junk）。
// 供 API 校验与测试复用。
func IsSystemMailboxName(name string) bool {
	for _, def := range db.SystemMailboxes {
		if strings.EqualFold(def.Name, name) {
			return true
		}
	}
	return false
}
