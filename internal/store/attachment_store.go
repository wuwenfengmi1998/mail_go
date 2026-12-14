package store

import (
	"time"

	"mail_go/internal/db"

	"gorm.io/gorm"
)

// AttachmentListItem 是管理端附件列表的一行：附件本身信息加上所属邮件
// 与用户信息（联表查询得到）。关联邮件已被删除时 MessageExists 为 false，
// 所属用户字段为空。
type AttachmentListItem struct {
	ID             uint
	MessageID      uint
	FileName       string
	FileSize       int64
	ContentType    string
	CreatedAt      time.Time
	MessageExists  bool
	MessageSubject string
	UserID         uint
	Username       string
	DomainName     string
}

// AttachmentStore defines the interface for attachment data operations.
type AttachmentStore interface {
	Create(att *db.Attachment) error
	GetByID(id uint) (*db.Attachment, error)
	ListByMessage(messageID uint) ([]db.Attachment, error)
	// ListNamesByMessages 批量查询多封邮件的附件文件名（搜索匹配用）。
	ListNamesByMessages(messageIDs []uint) (map[uint][]string, error)
	// ListForAdmin 分页查询全部附件（管理端文件管理页），可按文件名、
	// 所属用户、邮件主题或域名模糊筛选。
	ListForAdmin(page, size int, query string) ([]AttachmentListItem, int64, error)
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

// ListForAdmin 分页查询全部附件（管理端文件管理页）。query 非空时模糊
// 匹配文件名、用户名、域名或邮件主题。
func (s *attachmentStoreGorm) ListForAdmin(page, size int, query string) ([]AttachmentListItem, int64, error) {
	type row struct {
		ID             uint
		MessageID      uint
		FileName       string
		FileSize       int64
		ContentType    string
		CreatedAt      time.Time
		MessageRef     uint
		MessageSubject string
		UserID         uint
		Username       string
		DomainName     string
	}

	base := func() *gorm.DB {
		q := s.db.Table("attachments AS a").
			Joins("LEFT JOIN messages AS m ON m.id = a.message_id").
			Joins("LEFT JOIN users AS u ON u.id = m.user_id").
			Joins("LEFT JOIN domains AS d ON d.id = u.domain_id")
		if query != "" {
			like := "%" + query + "%"
			q = q.Where(
				"a.file_name LIKE ? OR u.username LIKE ? OR d.name LIKE ? OR m.subject LIKE ?",
				like, like, like, like,
			)
		}
		return q
	}

	var total int64
	if err := base().Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * size
	if offset < 0 {
		offset = 0
	}
	var rows []row
	if err := base().
		Select(`a.id, a.message_id, a.file_name, a.file_size, a.content_type,
			a.created_at, COALESCE(m.id, 0) AS message_ref, m.subject AS message_subject,
			COALESCE(u.id, 0) AS user_id, u.username AS username,
			COALESCE(d.name, '') AS domain_name`).
		Order("a.created_at DESC, a.id DESC").
		Offset(offset).Limit(size).
		Scan(&rows).Error; err != nil {
		return nil, 0, err
	}

	items := make([]AttachmentListItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, AttachmentListItem{
			ID:             r.ID,
			MessageID:      r.MessageID,
			FileName:       r.FileName,
			FileSize:       r.FileSize,
			ContentType:    r.ContentType,
			CreatedAt:      r.CreatedAt,
			MessageExists:  r.MessageRef != 0,
			MessageSubject: r.MessageSubject,
			UserID:         r.UserID,
			Username:       r.Username,
			DomainName:     r.DomainName,
		})
	}
	return items, total, nil
}

// Delete removes an attachment by ID.
func (s *attachmentStoreGorm) Delete(id uint) error {
	return s.db.Delete(&db.Attachment{}, id).Error
}

// DeleteByMessage removes all attachments for a given message.
func (s *attachmentStoreGorm) DeleteByMessage(messageID uint) error {
	return s.db.Where("message_id = ?", messageID).Delete(&db.Attachment{}).Error
}
