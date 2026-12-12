package store

import (
	"mail_go/internal/db"

	"gorm.io/gorm"
)

// AutoReplyStore defines the interface for user auto-reply rules.
type AutoReplyStore interface {
	// ListByUser 返回某用户的全部自动回复规则（按 id 升序）。
	ListByUser(userID uint) ([]db.AutoReplyRule, error)
	// ReplaceForUser 在一个事务内整组替换某用户的自动回复规则。
	// 返回写入后的规则（含新分配的 ID）。
	ReplaceForUser(userID uint, rules []db.AutoReplyRule) ([]db.AutoReplyRule, error)
	// DeleteByUser 删除某用户的全部自动回复规则（用户被删除时清理）。
	DeleteByUser(userID uint) error
}

// autoReplyStoreGorm implements AutoReplyStore using GORM.
type autoReplyStoreGorm struct {
	db *gorm.DB
}

// newAutoReplyStore creates a new GORM-backed AutoReplyStore.
func newAutoReplyStore(database *gorm.DB) AutoReplyStore {
	return &autoReplyStoreGorm{db: database}
}

// ListByUser returns all auto-reply rules of a user ordered by ID.
func (s *autoReplyStoreGorm) ListByUser(userID uint) ([]db.AutoReplyRule, error) {
	var rules []db.AutoReplyRule
	if err := s.db.Where("user_id = ?", userID).Order("id ASC").Find(&rules).Error; err != nil {
		return nil, err
	}
	return rules, nil
}

// ReplaceForUser atomically replaces all auto-reply rules of a user.
func (s *autoReplyStoreGorm) ReplaceForUser(userID uint, rules []db.AutoReplyRule) ([]db.AutoReplyRule, error) {
	saved := make([]db.AutoReplyRule, 0, len(rules))
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&db.AutoReplyRule{}).Error; err != nil {
			return err
		}
		for i := range rules {
			rule := rules[i]
			rule.ID = 0
			rule.UserID = userID
			if rule.StartAt != nil {
				t := rule.StartAt.UTC()
				rule.StartAt = &t
			}
			if rule.EndAt != nil {
				t := rule.EndAt.UTC()
				rule.EndAt = &t
			}
			if err := tx.Create(&rule).Error; err != nil {
				return err
			}
			saved = append(saved, rule)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// DeleteByUser removes all auto-reply rules owned by a user.
func (s *autoReplyStoreGorm) DeleteByUser(userID uint) error {
	return s.db.Where("user_id = ?", userID).Delete(&db.AutoReplyRule{}).Error
}
