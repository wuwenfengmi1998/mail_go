package store

import (
	"errors"
	"time"

	"mail_go/internal/db"

	"gorm.io/gorm"
)

// DefaultUnmatchedQuotaBytes 是调试邮件存储的默认配额（5 GiB）。
const DefaultUnmatchedQuotaBytes int64 = 5 * 1024 * 1024 * 1024

// unmatchedStateID 是单行状态记录的主键。
const unmatchedStateID uint = 1

// UnmatchedSettings 是调试邮件存储的开关与配额状态。
type UnmatchedSettings struct {
	Enabled    bool
	QuotaBytes int64
	UsedBytes  int64
}

// UnmatchedMessageFilter 是调试邮件列表的可选筛选条件。
type UnmatchedMessageFilter struct {
	Query string    // 关键字模糊匹配信封发件人/收件人/主题/邮件头/Message-ID
	Kind  string    // unknown_user | unknown_domain，空表示全部
	From  time.Time // 起（含）
	To    time.Time // 止（含）
}

// UnmatchedDeleteResult 是一次删除操作的结果：删除的记录数、释放的计费
// 字节数以及需要从磁盘清理的附件文件路径。
type UnmatchedDeleteResult struct {
	DeletedCount int64
	FreedBytes   int64
	FilePaths    []string
}

// UnmatchedMailStore 封装调试邮件副本的开关/配额、存储与清理操作。
type UnmatchedMailStore interface {
	GetSettings() (*UnmatchedSettings, error)
	UpdateSettings(enabled *bool, quotaBytes *int64) (*UnmatchedSettings, error)
	TryReserveQuota(amount int64) (bool, error)
	RefundQuota(amount int64) error
	ExistsDedupeKey(key string) (bool, error)
	CreateMessage(msg *db.UnmatchedMessage) error
	UpdateMessageSize(id uint, size int64) error
	AddAttachment(att *db.UnmatchedAttachment) error
	List(page, size int, filter UnmatchedMessageFilter) ([]db.UnmatchedMessage, int64, error)
	GetByID(id uint) (*db.UnmatchedMessage, error)
	ListAttachments(messageID uint) ([]db.UnmatchedAttachment, error)
	GetAttachmentByID(id uint) (*db.UnmatchedAttachment, error)
	DeleteMessages(ids []uint) (*UnmatchedDeleteResult, error)
	Clear() (*UnmatchedDeleteResult, error)
}

type unmatchedMailStoreGorm struct {
	db *gorm.DB
}

func newUnmatchedMailStore(database *gorm.DB) UnmatchedMailStore {
	return &unmatchedMailStoreGorm{db: database}
}

// ensureState 读取单行状态；不存在时创建默认状态（开启、默认 5G、已用 0）。
func (s *unmatchedMailStoreGorm) ensureState() (*db.UnmatchedMailboxState, error) {
	var state db.UnmatchedMailboxState
	err := s.db.First(&state, unmatchedStateID).Error
	if err == nil {
		return &state, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	state = db.UnmatchedMailboxState{
		ID:         unmatchedStateID,
		Enabled:    true,
		QuotaBytes: DefaultUnmatchedQuotaBytes,
		UsedBytes:  0,
	}
	if err := s.db.Create(&state).Error; err != nil {
		// 并发首次访问可能已由另一连接创建，重读一次。
		var existing db.UnmatchedMailboxState
		if err2 := s.db.First(&existing, unmatchedStateID).Error; err2 == nil {
			return &existing, nil
		}
		return nil, err
	}
	return &state, nil
}

// GetSettings 返回当前开关与配额状态。
func (s *unmatchedMailStoreGorm) GetSettings() (*UnmatchedSettings, error) {
	state, err := s.ensureState()
	if err != nil {
		return nil, err
	}
	return &UnmatchedSettings{
		Enabled:    state.Enabled,
		QuotaBytes: state.QuotaBytes,
		UsedBytes:  state.UsedBytes,
	}, nil
}

// UpdateSettings 更新捕获开关和/或配额，返回更新后的状态。
func (s *unmatchedMailStoreGorm) UpdateSettings(enabled *bool, quotaBytes *int64) (*UnmatchedSettings, error) {
	if _, err := s.ensureState(); err != nil {
		return nil, err
	}
	updates := map[string]interface{}{}
	if enabled != nil {
		updates["enabled"] = *enabled
	}
	if quotaBytes != nil {
		updates["quota_bytes"] = *quotaBytes
	}
	if len(updates) > 0 {
		updates["updated_at"] = time.Now()
		if err := s.db.Model(&db.UnmatchedMailboxState{}).
			Where("id = ?", unmatchedStateID).
			Updates(updates).Error; err != nil {
			return nil, err
		}
	}
	return s.GetSettings()
}

// TryReserveQuota 原子预扣 amount 字节；仅当未超出配额时生效。
func (s *unmatchedMailStoreGorm) TryReserveQuota(amount int64) (bool, error) {
	if amount <= 0 {
		return true, nil
	}
	if _, err := s.ensureState(); err != nil {
		return false, err
	}
	res := s.db.Model(&db.UnmatchedMailboxState{}).
		Where("id = ? AND used_bytes + ? <= quota_bytes", unmatchedStateID, amount).
		UpdateColumn("used_bytes", gorm.Expr("used_bytes + ?", amount))
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// RefundQuota 回退预扣但最终未落库的字节数。
func (s *unmatchedMailStoreGorm) RefundQuota(amount int64) error {
	if amount <= 0 {
		return nil
	}
	return s.db.Model(&db.UnmatchedMailboxState{}).
		Where("id = ?", unmatchedStateID).
		UpdateColumn("used_bytes", gorm.Expr(
			"CASE WHEN used_bytes >= ? THEN used_bytes - ? ELSE 0 END", amount, amount,
		)).Error
}

// ExistsDedupeKey 判断相同指纹的调试邮件是否已保存（用于重试去重）。
func (s *unmatchedMailStoreGorm) ExistsDedupeKey(key string) (bool, error) {
	var count int64
	err := s.db.Model(&db.UnmatchedMessage{}).Where("dedupe_key = ?", key).Count(&count).Error
	return count > 0, err
}

// CreateMessage 插入一条调试邮件记录。
func (s *unmatchedMailStoreGorm) CreateMessage(msg *db.UnmatchedMessage) error {
	return s.db.Create(msg).Error
}

// UpdateMessageSize 在附件落盘后回写该记录的完整计费字节数。
func (s *unmatchedMailStoreGorm) UpdateMessageSize(id uint, size int64) error {
	return s.db.Model(&db.UnmatchedMessage{}).
		Where("id = ?", id).
		UpdateColumn("size_bytes", size).Error
}

// AddAttachment 插入一条调试邮件附件记录。
func (s *unmatchedMailStoreGorm) AddAttachment(att *db.UnmatchedAttachment) error {
	return s.db.Create(att).Error
}

func (s *unmatchedMailStoreGorm) applyFilter(query *gorm.DB, filter UnmatchedMessageFilter) *gorm.DB {
	if filter.Kind != "" {
		query = query.Where("kind = ?", filter.Kind)
	}
	if filter.Query != "" {
		like := "%" + filter.Query + "%"
		query = query.Where(
			"envelope_from LIKE ? OR envelope_to LIKE ? OR subject LIKE ? OR from_addr LIKE ? OR to_addr LIKE ? OR message_id LIKE ?",
			like, like, like, like, like, like,
		)
	}
	if !filter.From.IsZero() {
		query = query.Where("created_at >= ?", filter.From)
	}
	if !filter.To.IsZero() {
		query = query.Where("created_at <= ?", filter.To)
	}
	return query
}

// List 分页返回调试邮件（最新优先）。
func (s *unmatchedMailStoreGorm) List(page, size int, filter UnmatchedMessageFilter) ([]db.UnmatchedMessage, int64, error) {
	var messages []db.UnmatchedMessage
	var total int64

	query := s.applyFilter(s.db.Model(&db.UnmatchedMessage{}), filter)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * size
	if offset < 0 {
		offset = 0
	}
	if err := query.Order("created_at DESC, id DESC").Offset(offset).Limit(size).Find(&messages).Error; err != nil {
		return nil, 0, err
	}
	return messages, total, nil
}

// GetByID 按 ID 读取一条调试邮件。
func (s *unmatchedMailStoreGorm) GetByID(id uint) (*db.UnmatchedMessage, error) {
	var msg db.UnmatchedMessage
	if err := s.db.First(&msg, id).Error; err != nil {
		return nil, err
	}
	return &msg, nil
}

// ListAttachments 返回某条调试邮件的全部附件。
func (s *unmatchedMailStoreGorm) ListAttachments(messageID uint) ([]db.UnmatchedAttachment, error) {
	var attachments []db.UnmatchedAttachment
	if err := s.db.Where("unmatched_message_id = ?", messageID).Order("id ASC").Find(&attachments).Error; err != nil {
		return nil, err
	}
	return attachments, nil
}

// GetAttachmentByID 读取一条调试邮件附件记录。
func (s *unmatchedMailStoreGorm) GetAttachmentByID(id uint) (*db.UnmatchedAttachment, error) {
	var att db.UnmatchedAttachment
	if err := s.db.First(&att, id).Error; err != nil {
		return nil, err
	}
	return &att, nil
}

// recalcUsedBytesInTx 按剩余记录重算已用量，避免计数漂移。
func recalcUsedBytesInTx(tx *gorm.DB) error {
	var total int64
	if err := tx.Model(&db.UnmatchedMessage{}).
		Select("COALESCE(SUM(size_bytes), 0)").
		Scan(&total).Error; err != nil {
		return err
	}
	return tx.Model(&db.UnmatchedMailboxState{}).
		Where("id = ?", unmatchedStateID).
		UpdateColumn("used_bytes", total).Error
}

// DeleteMessages 在事务中删除指定调试邮件及其附件记录，并重算已用量。
// 返回的 FilePaths 由调用方负责删除磁盘文件。
func (s *unmatchedMailStoreGorm) DeleteMessages(ids []uint) (*UnmatchedDeleteResult, error) {
	result := &UnmatchedDeleteResult{FilePaths: []string{}}
	if len(ids) == 0 {
		return result, nil
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var messages []db.UnmatchedMessage
		if err := tx.Where("id IN ?", ids).Find(&messages).Error; err != nil {
			return err
		}
		if len(messages) == 0 {
			return nil
		}
		actualIDs := make([]uint, 0, len(messages))
		for i := range messages {
			actualIDs = append(actualIDs, messages[i].ID)
			result.FreedBytes += messages[i].SizeBytes
		}
		result.DeletedCount = int64(len(messages))

		var attachments []db.UnmatchedAttachment
		if err := tx.Where("unmatched_message_id IN ?", actualIDs).Find(&attachments).Error; err != nil {
			return err
		}
		for i := range attachments {
			if attachments[i].FilePath != "" {
				result.FilePaths = append(result.FilePaths, attachments[i].FilePath)
			}
		}
		if err := tx.Where("unmatched_message_id IN ?", actualIDs).Delete(&db.UnmatchedAttachment{}).Error; err != nil {
			return err
		}
		if err := tx.Where("id IN ?", actualIDs).Delete(&db.UnmatchedMessage{}).Error; err != nil {
			return err
		}
		return recalcUsedBytesInTx(tx)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Clear 清空全部调试邮件及附件记录，已用量归零。
func (s *unmatchedMailStoreGorm) Clear() (*UnmatchedDeleteResult, error) {
	result := &UnmatchedDeleteResult{FilePaths: []string{}}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var messages []db.UnmatchedMessage
		if err := tx.Select("id, size_bytes").Find(&messages).Error; err != nil {
			return err
		}
		result.DeletedCount = int64(len(messages))
		for i := range messages {
			result.FreedBytes += messages[i].SizeBytes
		}
		var attachments []db.UnmatchedAttachment
		if err := tx.Select("id, file_path").Find(&attachments).Error; err != nil {
			return err
		}
		for i := range attachments {
			if attachments[i].FilePath != "" {
				result.FilePaths = append(result.FilePaths, attachments[i].FilePath)
			}
		}
		if err := tx.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&db.UnmatchedAttachment{}).Error; err != nil {
			return err
		}
		if err := tx.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&db.UnmatchedMessage{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&db.UnmatchedMailboxState{}).
			Where("id = ?", unmatchedStateID).
			UpdateColumn("used_bytes", 0).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
