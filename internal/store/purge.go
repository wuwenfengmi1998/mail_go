package store

import (
	"log"

	"mail_go/internal/db"
	"mail_go/internal/storage"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PurgeMessages deletes the current records and refunds their quota together.
// Attachment files are removed only after the transaction succeeds.
func (s *Stores) PurgeMessages(att *storage.AttachmentStorage, userID uint, msgs []db.Message) error {
	ids := make([]uint, 0, len(msgs))
	for _, msg := range msgs {
		ids = append(ids, msg.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	var files []string
	if err := s.database.Transaction(func(tx *gorm.DB) error {
		var refund int64
		const batchSize = 500
		for start := 0; start < len(ids); start += batchSize {
			var current []db.Message
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "size_bytes").
				Where("user_id = ? AND id IN ?", userID, ids[start:min(start+batchSize, len(ids))]).Find(&current).Error; err != nil {
				return err
			}
			deletedIDs := make([]uint, 0, len(current))
			for _, msg := range current {
				deletedIDs = append(deletedIDs, msg.ID)
				refund += msg.SizeBytes
			}
			if len(deletedIDs) == 0 {
				continue
			}
			var attachments []db.Attachment
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("file_path", "file_size").
				Where("message_id IN ?", deletedIDs).Find(&attachments).Error; err != nil {
				return err
			}
			for _, a := range attachments {
				files = append(files, a.FilePath)
				refund += a.FileSize
			}
			if err := tx.Where("message_id IN ?", deletedIDs).Delete(&db.Attachment{}).Error; err != nil {
				return err
			}
			if err := newMailStore(tx).DeleteMany(deletedIDs); err != nil {
				return err
			}
		}
		return refundMailQuota(tx, userID, refund)
	}); err != nil {
		return err
	}
	if att != nil {
		for _, file := range files {
			if err := att.Delete(file); err != nil {
				log.Printf("store: 删除附件文件 %q 失败: %v", file, err)
			}
		}
	}
	return nil
}

// DeleteAttachment 删除附件记录并回退所属用户的附件配额（事务内完成）。
// 记录已不存在（并发删除）时返回 ErrRecordNotFound，不重复回退配额；
// 回退时不会把 used_bytes 扣成负数，避免历史脏数据导致负数显示。
func (s *Stores) DeleteAttachment(att *db.Attachment, ownerID uint) error {
	if att == nil {
		return ErrRecordNotFound
	}
	return s.database.Transaction(func(tx *gorm.DB) error {
		res := tx.Delete(&db.Attachment{}, att.ID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrRecordNotFound
		}
		return refundMailQuota(tx, ownerID, att.FileSize)
	})
}

func refundMailQuota(tx *gorm.DB, userID uint, size int64) error {
	if userID == 0 || size <= 0 {
		return nil
	}
	return tx.Model(&db.User{}).Where("id = ?", userID).
		Update("used_bytes", gorm.Expr("CASE WHEN used_bytes >= ? THEN used_bytes - ? ELSE 0 END", size, size)).Error
}
