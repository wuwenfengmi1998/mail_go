package store

import (
	"errors"
	"strings"
	"time"

	"mail_go/internal/db"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DAV store errors.
var (
	ErrDavNotFound           = errors.New("dav resource not found")
	ErrDavConflict           = errors.New("dav resource conflict")
	ErrDavPreconditionFailed = errors.New("dav precondition failed")
	ErrDavUIDConflict        = errors.New("dav uid conflict")
)

// DavPutInput 是一次 DAV 资源写入所需的信息与条件请求头。
type DavPutInput struct {
	UserID       uint
	Kind         string
	Collection   string
	ResourceName string
	UID          string
	ETag         string
	ContentType  string
	Data         string
	// IfMatch / IfNoneMatch 为请求头原值；空串表示未设置。
	IfMatch     string
	IfNoneMatch string
}

// DavStore 提供 CalDAV/CardDAV 集合与资源的持久化操作。
type DavStore interface {
	// EnsureDefaultCollections 幂等创建用户的默认日历与默认通讯录。
	EnsureDefaultCollections(userID uint) error
	ListCollections(userID uint, kind string) ([]db.DavCollection, error)
	GetCollection(userID uint, kind, name string) (*db.DavCollection, error)
	CreateCollection(coll *db.DavCollection) error
	DeleteCollection(userID uint, kind, name string) error

	ListResources(collectionID uint) ([]db.DavResource, error)
	GetResource(collectionID uint, resourceName string) (*db.DavResource, error)
	GetResourceByUID(collectionID uint, uid string) (*db.DavResource, error)
	// GetResourceByID 按资源 ID 查询并校验所属集合属于 userID，返回资源与集合。
	GetResourceByID(userID uint, kind string, id uint) (*db.DavResource, *db.DavCollection, error)
	// PutResource 在事务内校验条件请求与 UID 唯一性，写入资源并记录变更。
	PutResource(in DavPutInput) (*db.DavResource, error)
	DeleteResource(userID uint, kind, collectionName, resourceName string) error
	DeleteResourceIfUnchanged(userID uint, kind, collectionName string, resource *db.DavResource) error
	// DeleteResources 在一个事务内批量删除集合内资源并记录变更，返回实际删除数量。
	DeleteResources(userID uint, kind, collectionName string, resourceNames []string) (int, error)
	// ListChangesSince 返回集合中 revision 大于 since 的变更，按 revision 升序。
	ListChangesSince(collectionID uint, since uint) ([]db.DavChange, error)

	// ListCorrespondenceHeaders 返回用户 Sent/INBOX 中 id 大于 afterID 的邮件头，
	// 用于增量同步集合通讯录。
	ListCorrespondenceHeaders(userID uint, afterID uint) ([]db.Message, error)
	GetCollectedSyncState(userID uint) (uint, error)
	SetCollectedSyncState(userID uint, lastMessageID uint) error

	// GetCalendarInviteResponse 返回用户对某个日历事件 UID 的最新回复。
	GetCalendarInviteResponse(userID uint, uid string) (partStat string, sequence int, found bool, err error)
	// SetCalendarInviteResponse 幂等保存用户的日历邀请回复。
	SetCalendarInviteResponse(userID uint, uid, partStat string, messageID uint, sequence int) error
}

type davStoreGorm struct {
	db *gorm.DB
}

func newDavStore(database *gorm.DB) DavStore {
	return &davStoreGorm{db: database}
}

func (s *davStoreGorm) EnsureDefaultCollections(userID uint) error {
	defaults := []db.DavCollection{
		{
			UserID:              userID,
			Kind:                db.DavKindCalendar,
			Name:                "default",
			DisplayName:         "Calendar",
			Color:               "#3b82f6",
			SupportedComponents: "VEVENT,VTODO",
		},
		{
			UserID:      userID,
			Kind:        db.DavKindAddressBook,
			Name:        "default",
			DisplayName: "Contacts",
		},
	}
	for _, want := range defaults {
		coll := db.DavCollection{
			UserID: userID,
			Kind:   want.Kind,
			Name:   want.Name,
		}
		err := s.db.Where("user_id = ? AND kind = ? AND name = ?", userID, want.Kind, want.Name).
			Attrs(db.DavCollection{
				DisplayName:         want.DisplayName,
				Color:               want.Color,
				SupportedComponents: want.SupportedComponents,
			}).
			FirstOrCreate(&coll).Error
		if err != nil {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate") {
				// 并发首次访问时另一请求已创建成功，幂等跳过。
				continue
			}
			return err
		}
	}
	return nil
}

func (s *davStoreGorm) ListCollections(userID uint, kind string) ([]db.DavCollection, error) {
	var colls []db.DavCollection
	err := s.db.Where("user_id = ? AND kind = ?", userID, kind).Order("name ASC").Find(&colls).Error
	return colls, err
}

func (s *davStoreGorm) GetCollection(userID uint, kind, name string) (*db.DavCollection, error) {
	var coll db.DavCollection
	if err := s.db.Where("user_id = ? AND kind = ? AND name = ?", userID, kind, name).First(&coll).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDavNotFound
		}
		return nil, err
	}
	return &coll, nil
}

func (s *davStoreGorm) CreateCollection(coll *db.DavCollection) error {
	var count int64
	if err := s.db.Model(&db.DavCollection{}).
		Where("user_id = ? AND kind = ? AND name = ?", coll.UserID, coll.Kind, coll.Name).
		Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrDavConflict
	}
	if err := s.db.Create(coll).Error; err != nil {
		// 并发创建时唯一索引冲突统一映射为冲突错误。
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return ErrDavConflict
		}
		return err
	}
	return nil
}

func (s *davStoreGorm) DeleteCollection(userID uint, kind, name string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var coll db.DavCollection
		if err := tx.Where("user_id = ? AND kind = ? AND name = ?", userID, kind, name).First(&coll).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDavNotFound
			}
			return err
		}
		if err := tx.Where("collection_id = ?", coll.ID).Delete(&db.DavChange{}).Error; err != nil {
			return err
		}
		if err := tx.Where("collection_id = ?", coll.ID).Delete(&db.DavResource{}).Error; err != nil {
			return err
		}
		return tx.Delete(&db.DavCollection{}, coll.ID).Error
	})
}

func (s *davStoreGorm) ListResources(collectionID uint) ([]db.DavResource, error) {
	var resources []db.DavResource
	err := s.db.Where("collection_id = ?", collectionID).Order("resource_name ASC").Find(&resources).Error
	return resources, err
}

func (s *davStoreGorm) GetResource(collectionID uint, resourceName string) (*db.DavResource, error) {
	var res db.DavResource
	if err := s.db.Where("collection_id = ? AND resource_name = ?", collectionID, resourceName).First(&res).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDavNotFound
		}
		return nil, err
	}
	return &res, nil
}

func (s *davStoreGorm) GetResourceByUID(collectionID uint, uid string) (*db.DavResource, error) {
	var res db.DavResource
	if err := s.db.Where("collection_id = ? AND uid = ?", collectionID, uid).First(&res).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDavNotFound
		}
		return nil, err
	}
	return &res, nil
}

func (s *davStoreGorm) GetResourceByID(userID uint, kind string, id uint) (*db.DavResource, *db.DavCollection, error) {
	var res db.DavResource
	if err := s.db.First(&res, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrDavNotFound
		}
		return nil, nil, err
	}
	var coll db.DavCollection
	if err := s.db.Where("id = ? AND user_id = ? AND kind = ?", res.CollectionID, userID, kind).First(&coll).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrDavNotFound
		}
		return nil, nil, err
	}
	return &res, &coll, nil
}

// etagHeaderMatches 判断 If-Match/If-None-Match 头是否与当前 ETag 匹配。
// 支持 "*"、弱校验前缀 W/ 与逗号分隔的多个标签。
func etagHeaderMatches(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if header == "*" {
		return true
	}
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(part)
		tag = strings.TrimPrefix(tag, "W/")
		tag = strings.Trim(tag, `"`)
		if tag == etag && tag != "" {
			return true
		}
	}
	return false
}

func (s *davStoreGorm) PutResource(in DavPutInput) (*db.DavResource, error) {
	var (
		result *db.DavResource
		coll   db.DavCollection
	)
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ? AND kind = ? AND name = ?", in.UserID, in.Kind, in.Collection).First(&coll).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDavNotFound
			}
			return err
		}

		var existing db.DavResource
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("collection_id = ? AND resource_name = ?", coll.ID, in.ResourceName).First(&existing).Error
		exists := err == nil
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		if in.IfNoneMatch != "" && exists && etagHeaderMatches(in.IfNoneMatch, existing.ETag) {
			return ErrDavPreconditionFailed
		}
		if in.IfMatch != "" {
			if !exists {
				return ErrDavPreconditionFailed
			}
			if in.IfMatch != "*" && !etagHeaderMatches(in.IfMatch, existing.ETag) {
				return ErrDavPreconditionFailed
			}
		}

		if in.UID != "" {
			var conflict int64
			if err := tx.Model(&db.DavResource{}).
				Where("collection_id = ? AND uid = ? AND resource_name <> ?", coll.ID, in.UID, in.ResourceName).
				Count(&conflict).Error; err != nil {
				return err
			}
			if conflict > 0 {
				return ErrDavUIDConflict
			}
		}

		newRevision := coll.Revision + 1
		if err := tx.Model(&db.DavCollection{}).Where("id = ?", coll.ID).
			Update("revision", newRevision).Error; err != nil {
			return err
		}

		now := time.Now().UTC()
		if exists {
			existing.UID = in.UID
			existing.ETag = in.ETag
			existing.ContentType = in.ContentType
			existing.Data = in.Data
			existing.Size = int64(len(in.Data))
			existing.UpdatedAt = now
			if err := tx.Save(&existing).Error; err != nil {
				return err
			}
			result = &existing
		} else {
			res := &db.DavResource{
				CollectionID: coll.ID,
				ResourceName: in.ResourceName,
				UID:          in.UID,
				ETag:         in.ETag,
				ContentType:  in.ContentType,
				Data:         in.Data,
				Size:         int64(len(in.Data)),
				CreatedAt:    now,
				UpdatedAt:    now,
			}
			if err := tx.Create(res).Error; err != nil {
				return err
			}
			result = res
		}

		change := &db.DavChange{
			CollectionID: coll.ID,
			Revision:     newRevision,
			ResourceName: in.ResourceName,
			Deleted:      false,
		}
		return tx.Create(change).Error
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *davStoreGorm) DeleteResource(userID uint, kind, collectionName, resourceName string) error {
	return s.deleteResource(userID, kind, collectionName, resourceName, nil)
}

func (s *davStoreGorm) DeleteResourceIfUnchanged(userID uint, kind, collectionName string, resource *db.DavResource) error {
	return s.deleteResource(userID, kind, collectionName, resource.ResourceName, resource)
}

func (s *davStoreGorm) deleteResource(userID uint, kind, collectionName, resourceName string, expected *db.DavResource) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var coll db.DavCollection
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ? AND kind = ? AND name = ?", userID, kind, collectionName).First(&coll).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDavNotFound
			}
			return err
		}
		var res db.DavResource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("collection_id = ? AND resource_name = ?", coll.ID, resourceName).First(&res).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDavNotFound
			}
			return err
		}
		newRevision := coll.Revision + 1
		if expected != nil && (res.ID != expected.ID || res.ETag != expected.ETag) {
			return ErrDavPreconditionFailed
		}
		result := tx.Delete(&db.DavResource{}, res.ID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrDavPreconditionFailed
		}
		if err := tx.Model(&db.DavCollection{}).Where("id = ?", coll.ID).
			Update("revision", newRevision).Error; err != nil {
			return err
		}
		change := &db.DavChange{
			CollectionID: coll.ID,
			Revision:     newRevision,
			ResourceName: resourceName,
			Deleted:      true,
		}
		return tx.Create(change).Error
	})
}

func (s *davStoreGorm) DeleteResources(userID uint, kind, collectionName string, resourceNames []string) (int, error) {
	deleted := 0
	if len(resourceNames) == 0 {
		return 0, nil
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var coll db.DavCollection
		if err := tx.Where("user_id = ? AND kind = ? AND name = ?", userID, kind, collectionName).First(&coll).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDavNotFound
			}
			return err
		}
		revision := coll.Revision
		seen := make(map[string]bool, len(resourceNames))
		for _, name := range resourceNames {
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			var res db.DavResource
			if err := tx.Where("collection_id = ? AND resource_name = ?", coll.ID, name).First(&res).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				return err
			}
			revision++
			if err := tx.Delete(&db.DavResource{}, res.ID).Error; err != nil {
				return err
			}
			change := &db.DavChange{
				CollectionID: coll.ID,
				Revision:     revision,
				ResourceName: name,
				Deleted:      true,
			}
			if err := tx.Create(change).Error; err != nil {
				return err
			}
			deleted++
		}
		if deleted > 0 {
			if err := tx.Model(&db.DavCollection{}).Where("id = ?", coll.ID).
				Update("revision", revision).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

func (s *davStoreGorm) ListChangesSince(collectionID uint, since uint) ([]db.DavChange, error) {
	var changes []db.DavChange
	err := s.db.Where("collection_id = ? AND revision > ?", collectionID, since).
		Order("revision ASC, id ASC").Find(&changes).Error
	return changes, err
}

func (s *davStoreGorm) ListCorrespondenceHeaders(userID uint, afterID uint) ([]db.Message, error) {
	var messages []db.Message
	err := s.db.Select("id", "folder", "from_addr", "to_addr", "cc_addr", "date", "created_at").
		Where("user_id = ? AND folder IN ? AND id > ?", userID, []string{"Sent", "INBOX"}, afterID).
		Order("id ASC").Find(&messages).Error
	return messages, err
}

func (s *davStoreGorm) GetCollectedSyncState(userID uint) (uint, error) {
	var state db.DavCollectedState
	if err := s.db.Where("user_id = ?", userID).First(&state).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, nil
		}
		return 0, err
	}
	return state.LastMessageID, nil
}

func (s *davStoreGorm) SetCollectedSyncState(userID uint, lastMessageID uint) error {
	state := db.DavCollectedState{
		UserID:        userID,
		LastMessageID: lastMessageID,
		UpdatedAt:     time.Now().UTC(),
	}
	return s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"last_message_id", "updated_at"}),
	}).Create(&state).Error
}

func (s *davStoreGorm) GetCalendarInviteResponse(userID uint, uid string) (string, int, bool, error) {
	var row db.CalendarInviteResponse
	err := s.db.Where("user_id = ? AND uid = ?", userID, uid).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	return row.PartStat, row.Sequence, true, nil
}

func (s *davStoreGorm) SetCalendarInviteResponse(userID uint, uid, partStat string, messageID uint, sequence int) error {
	row := db.CalendarInviteResponse{
		UserID:        userID,
		UID:           uid,
		PartStat:      partStat,
		LastMessageID: messageID,
		Sequence:      sequence,
		UpdatedAt:     time.Now().UTC(),
	}
	return s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "uid"}},
		DoUpdates: clause.AssignmentColumns([]string{"partstat", "last_message_id", "sequence", "updated_at"}),
	}).Create(&row).Error
}
