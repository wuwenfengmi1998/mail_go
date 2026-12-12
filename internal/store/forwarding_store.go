package store

import (
	"mail_go/internal/db"

	"gorm.io/gorm"
)

// ForwardingStore defines the interface for user forwarding rules.
type ForwardingStore interface {
	// ListByUser 返回某用户的全部转发规则（按 id 升序）。
	ListByUser(userID uint) ([]db.ForwardingRule, error)
	// ReplaceForUser 在一个事务内整组替换某用户的转发规则。
	// 返回写入后的规则（含新分配的 ID）。
	ReplaceForUser(userID uint, rules []db.ForwardingRule) ([]db.ForwardingRule, error)
	// DeleteByUser 删除某用户的全部转发规则（用户被删除时清理）。
	DeleteByUser(userID uint) error
}

// forwardingStoreGorm implements ForwardingStore using GORM.
type forwardingStoreGorm struct {
	db *gorm.DB
}

// newForwardingStore creates a new GORM-backed ForwardingStore.
func newForwardingStore(database *gorm.DB) ForwardingStore {
	return &forwardingStoreGorm{db: database}
}

// ListByUser returns all forwarding rules of a user ordered by ID.
func (s *forwardingStoreGorm) ListByUser(userID uint) ([]db.ForwardingRule, error) {
	var rules []db.ForwardingRule
	if err := s.db.Where("user_id = ?", userID).Order("id ASC").Find(&rules).Error; err != nil {
		return nil, err
	}
	return rules, nil
}

// ReplaceForUser atomically replaces all forwarding rules of a user.
func (s *forwardingStoreGorm) ReplaceForUser(userID uint, rules []db.ForwardingRule) ([]db.ForwardingRule, error) {
	saved := make([]db.ForwardingRule, 0, len(rules))
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&db.ForwardingRule{}).Error; err != nil {
			return err
		}
		for i := range rules {
			rule := rules[i]
			rule.ID = 0
			rule.UserID = userID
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

// DeleteByUser removes all forwarding rules owned by a user.
func (s *forwardingStoreGorm) DeleteByUser(userID uint) error {
	return s.db.Where("user_id = ?", userID).Delete(&db.ForwardingRule{}).Error
}
