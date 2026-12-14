package store

import (
	"mail_go/internal/db"

	"gorm.io/gorm"
)

// AttachmentStore defines the interface for attachment data operations.
type AttachmentStore interface {
	Create(att *db.Attachment) error
	GetByID(id uint) (*db.Attachment, error)
	ListByMessage(messageID uint) ([]db.Attachment, error)
	// ListNamesByMessages 批量查询多封邮件的附件文件名（搜索匹配用）。
	ListNamesByMessages(messageIDs []uint) (map[uint][]string, error)
	Delete(id uint) error
	DeleteByMessage(messageID uint) error
}

// attachmentStoreGorm implements AttachmentStore using GORM.
type attachmentStoreGorm struct {
	db *gorm.DB
}

// newAttachmentStore creates a new GORM-backed AttachmentStore.
func newAttachmentStore(database *gorm.DB) AttachmentStore {
	return &attachmentStoreGorm{db: database}
}

// Create inserts a new attachment record.
func (s *attachmentStoreGorm) Create(att *db.Attachment) error {
	return s.db.Create(att).Error
}

// GetByID retrieves an attachment by primary key.
func (s *attachmentStoreGorm) GetByID(id uint) (*db.Attachment, error) {
	var att db.Attachment
	if err := s.db.First(&att, id).Error; err != nil {
		return nil, err
	}
	return &att, nil
}

// ListByMessage retrieves all attachments for a given message.
func (s *attachmentStoreGorm) ListByMessage(messageID uint) ([]db.Attachment, error) {
	var attachments []db.Attachment
	if err := s.db.Where("message_id = ?", messageID).Find(&attachments).Error; err != nil {
		return nil, err
	}
	return attachments, nil
}

// ListNamesByMessages 批量查询多封邮件的附件文件名。按 500 个 ID 分批，
// 避免 SQLite 变量数量上限；返回 messageID -> 文件名列表。
func (s *attachmentStoreGorm) ListNamesByMessages(messageIDs []uint) (map[uint][]string, error) {
	result := make(map[uint][]string)
	const batchSize = 500
	type row struct {
		MessageID uint
		FileName  string
	}
	for start := 0; start < len(messageIDs); start += batchSize {
		end := start + batchSize
		if end > len(messageIDs) {
			end = len(messageIDs)
		}
		var rows []row
		if err := s.db.Table("attachments").
			Select("message_id, file_name").
			Where("message_id IN ?", messageIDs[start:end]).
			Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			result[r.MessageID] = append(result[r.MessageID], r.FileName)
		}
	}
	return result, nil
}

// Delete removes an attachment by ID.
func (s *attachmentStoreGorm) Delete(id uint) error {
	return s.db.Delete(&db.Attachment{}, id).Error
}

// DeleteByMessage removes all attachments for a given message.
func (s *attachmentStoreGorm) DeleteByMessage(messageID uint) error {
	return s.db.Where("message_id = ?", messageID).Delete(&db.Attachment{}).Error
}
