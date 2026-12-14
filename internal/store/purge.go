package store

import (
	"log"

	"mail_go/internal/db"
	"mail_go/internal/storage"

	"gorm.io/gorm"
)

// PurgeMessages 永久删除一批邮件：逐封删除附件文件并回退其占用的配额、
// 删除附件记录，最后批量删除邮件记录。Web 删除/清空、IMAP EXPUNGE、
// POP3 删除共用本入口，保证磁盘文件、配额与数据库三者一致。
// att 为 nil 时跳过文件清理（仍回退配额并删除记录，测试与降级场景使用）。
func (s *Stores) PurgeMessages(att *storage.AttachmentStorage, userID uint, msgs []db.Message) error {
	ids := make([]uint, 0, len(msgs))
	for i := range msgs {
		// 邮件记录本身占用的配额（RawData + 正文）。历史邮件 SizeBytes=0，
		// 当初未按正文计费，此处自然不退，避免 used_bytes 变负。
		if msgs[i].SizeBytes > 0 {
			_ = s.Users.UpdateUsedBytes(userID, -msgs[i].SizeBytes)
		}
		attachments, err := s.Attachments.ListByMessage(msgs[i].ID)
		if err != nil {
			log.Printf("store: 查询附件失败 msg=%d: %v", msgs[i].ID, err)
		}
		for _, a := range attachments {
			if att != nil {
				_ = att.Delete(a.FilePath)
			}
			_ = s.Users.UpdateUsedBytes(userID, -a.FileSize)
		}
		if err := s.Attachments.DeleteByMessage(msgs[i].ID); err != nil {
			log.Printf("store: 删除附件记录失败 msg=%d: %v", msgs[i].ID, err)
		}
		ids = append(ids, msgs[i].ID)
	}
	if len(ids) == 0 {
		return nil
	}
	return s.Mails.DeleteMany(ids)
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
		if ownerID != 0 && att.FileSize > 0 {
			return tx.Model(&db.User{}).Where("id = ?", ownerID).
				Update("used_bytes", gorm.Expr(
					"CASE WHEN used_bytes >= ? THEN used_bytes - ? ELSE 0 END",
					att.FileSize, att.FileSize,
				)).Error
		}
		return nil
	})
}
