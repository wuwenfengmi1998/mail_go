package store

import (
	"errors"
	"time"

	"mail_go/internal/avatar"
	"mail_go/internal/db"

	"gorm.io/gorm"
)

// avatarSettingsID 是外部头像配置单行记录的主键。
const avatarSettingsID uint = 1

// AvatarSettings 是外部头像的总开关、URL 模板与代理开关。
type AvatarSettings struct {
	Enabled     bool
	URLTemplate string
	Proxy       bool
}

// AvatarStore 封装外部头像配置的读写。
type AvatarStore interface {
	GetSettings() (*AvatarSettings, error)
	UpdateSettings(enabled *bool, urlTemplate *string, proxy *bool) (*AvatarSettings, error)
}

type avatarStoreGorm struct {
	db *gorm.DB
}

func newAvatarStore(database *gorm.DB) AvatarStore {
	return &avatarStoreGorm{db: database}
}

// ensureState 读取单行配置；不存在时创建默认配置（关闭、Gravatar、不代理）。
func (s *avatarStoreGorm) ensureState() (*db.AvatarSetting, error) {
	var state db.AvatarSetting
	err := s.db.First(&state, avatarSettingsID).Error
	if err == nil {
		return &state, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	state = db.AvatarSetting{
		ID:          avatarSettingsID,
		Enabled:     false,
		URLTemplate: avatar.DefaultURLTemplate,
		Proxy:       false,
	}
	if err := s.db.Create(&state).Error; err != nil {
		var existing db.AvatarSetting
		if err2 := s.db.First(&existing, avatarSettingsID).Error; err2 == nil {
			return &existing, nil
		}
		return nil, err
	}
	return &state, nil
}

// GetSettings 返回当前外部头像配置。
func (s *avatarStoreGorm) GetSettings() (*AvatarSettings, error) {
	state, err := s.ensureState()
	if err != nil {
		return nil, err
	}
	return &AvatarSettings{
		Enabled:     state.Enabled,
		URLTemplate: state.URLTemplate,
		Proxy:       state.Proxy,
	}, nil
}

// UpdateSettings 更新总开关、URL 模板和/或代理开关，返回更新后的配置。
func (s *avatarStoreGorm) UpdateSettings(enabled *bool, urlTemplate *string, proxy *bool) (*AvatarSettings, error) {
	if _, err := s.ensureState(); err != nil {
		return nil, err
	}
	updates := map[string]interface{}{}
	if enabled != nil {
		updates["enabled"] = *enabled
	}
	if urlTemplate != nil {
		updates["url_template"] = *urlTemplate
	}
	if proxy != nil {
		updates["proxy"] = *proxy
	}
	if len(updates) > 0 {
		updates["updated_at"] = time.Now()
		if err := s.db.Model(&db.AvatarSetting{}).
			Where("id = ?", avatarSettingsID).
			Updates(updates).Error; err != nil {
			return nil, err
		}
	}
	return s.GetSettings()
}
