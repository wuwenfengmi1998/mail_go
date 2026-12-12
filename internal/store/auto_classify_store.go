package store

import (
	"mail_go/internal/db"

	"gorm.io/gorm"
)

// AutoClassifyStore defines the interface for user auto-classification rules.
type AutoClassifyStore interface {
	// ListByUser 返回某用户的全部自动分类规则（按 id 升序，
	// 即规则优先级：第一条命中的规则生效）。
	ListByUser(userID uint) ([]db.AutoClassifyRule, error)
	// ReplaceForUser 在一个事务内整组替换某用户的自动分类规则。
	// 输入数组的顺序决定写入后的 ID 顺序，从而决定匹配优先级。
	ReplaceForUser(userID uint, rules []db.AutoClassifyRule) ([]db.AutoClassifyRule, error)
	// DeleteByUser 删除某用户的全部自动分类规则（用户被删除时清理）。
	DeleteByUser(userID uint) error
}

// autoClassifyStoreGorm implements AutoClassifyStore using GORM.
type autoClassifyStoreGorm struct {
	db *gorm.DB
}

// newAutoClassifyStore creates a new GORM-backed AutoClassifyStore.
func newAutoClassifyStore(database *gorm.DB) AutoClassifyStore {
	return &autoClassifyStoreGorm{db: database}
}

// ListByUser returns all auto-classification rules of a user ordered by ID.
func (s *autoClassifyStoreGorm) ListByUser(userID uint) ([]db.AutoClassifyRule, error) {
	var rules []db.AutoClassifyRule
	if err := s.db.Where("user_id = ?", userID).Order("id ASC").Find(&rules).Error; err != nil {
		return nil, err
	}
	return rules, nil
}

// ReplaceForUser atomically replaces all auto-classification rules of a user.
func (s *autoClassifyStoreGorm) ReplaceForUser(userID uint, rules []db.AutoClassifyRule) ([]db.AutoClassifyRule, error) {
	saved := make([]db.AutoClassifyRule, 0, len(rules))
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&db.AutoClassifyRule{}).Error; err != nil {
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

// DeleteByUser removes all auto-classification rules owned by a user.
func (s *autoClassifyStoreGorm) DeleteByUser(userID uint) error {
	return s.db.Where("user_id = ?", userID).Delete(&db.AutoClassifyRule{}).Error
}
