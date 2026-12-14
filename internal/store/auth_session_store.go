package store

import (
	"mail_go/internal/db"

	"gorm.io/gorm"
)

// UpdatePasswordAndRotateSessions 在一个事务内更新密码并撤销该用户的
// 全部 Web 会话，同时创建一条新会话返回给当前浏览器。这样不会出现
// “密码已改但旧会话仍有效”或“会话被撤销但密码没改”的中间状态。
func (s *Stores) UpdatePasswordAndRotateSessions(userID uint, hashedPassword string) (*db.WebSession, error) {
	sess, err := newWebSession(userID)
	if err != nil {
		return nil, err
	}
	err = s.database.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&db.User{}).Where("id = ?", userID).
			Updates(map[string]interface{}{
				"password_hash":        hashedPassword,
				"must_change_password": false,
			}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", userID).Delete(&db.WebSession{}).Error; err != nil {
			return err
		}
		return tx.Create(sess).Error
	})
	if err != nil {
		return nil, err
	}
	return sess, nil
}
