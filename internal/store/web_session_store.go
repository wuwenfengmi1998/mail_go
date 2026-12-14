package store

import (
	"errors"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/websession"

	"gorm.io/gorm"
)

// ErrWebSessionNotFound 表示服务端不存在该会话（已退出/被撤销/过期）。
var ErrWebSessionNotFound = errors.New("web session not found")

// WebSessionStore 管理 Web 登录会话的服务端记录。
type WebSessionStore interface {
	// Create 为指定用户创建新会话（LoginAt/RenewedAt=now，
	// ExpiresAt=now+7d）。
	Create(userID uint) (*db.WebSession, error)
	Get(id string) (*db.WebSession, error)
	// Touch 只更新最近续期时间，不改变 LoginAt/ExpiresAt。
	Touch(id string, renewedAt time.Time) error
	Delete(id string) error
	DeleteByUser(userID uint) error
	DeleteExpired(now time.Time) error
}

type webSessionStoreGorm struct {
	db *gorm.DB
}

func newWebSessionStore(database *gorm.DB) WebSessionStore {
	return &webSessionStoreGorm{db: database}
}

// newWebSession 构造一条待写入的会话记录。
func newWebSession(userID uint) (*db.WebSession, error) {
	id, err := websession.NewID()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	return &db.WebSession{
		ID:        id,
		UserID:    userID,
		LoginAt:   now,
		RenewedAt: now,
		ExpiresAt: now.Add(websession.AbsoluteMaxAge),
	}, nil
}

func (s *webSessionStoreGorm) Create(userID uint) (*db.WebSession, error) {
	sess, err := newWebSession(userID)
	if err != nil {
		return nil, err
	}
	// 顺手清理过期记录；失败不阻断登录（真正校验仍以 ExpiresAt 为准）。
	_ = s.DeleteExpired(time.Now())
	if err := s.db.Create(sess).Error; err != nil {
		return nil, err
	}
	return sess, nil
}

func (s *webSessionStoreGorm) Get(id string) (*db.WebSession, error) {
	var sess db.WebSession
	if err := s.db.Where("id = ?", id).First(&sess).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWebSessionNotFound
		}
		return nil, err
	}
	return &sess, nil
}

func (s *webSessionStoreGorm) Touch(id string, renewedAt time.Time) error {
	return s.db.Model(&db.WebSession{}).Where("id = ?", id).
		Update("renewed_at", renewedAt).Error
}

func (s *webSessionStoreGorm) Delete(id string) error {
	return s.db.Where("id = ?", id).Delete(&db.WebSession{}).Error
}

func (s *webSessionStoreGorm) DeleteByUser(userID uint) error {
	return s.db.Where("user_id = ?", userID).Delete(&db.WebSession{}).Error
}

func (s *webSessionStoreGorm) DeleteExpired(now time.Time) error {
	return s.db.Where("expires_at < ?", now).Delete(&db.WebSession{}).Error
}
