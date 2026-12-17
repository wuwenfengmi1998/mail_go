package store

import (
	"strings"

	"mail_go/internal/db"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// UserStore defines the interface for user data operations.
type UserStore interface {
	Create(user *db.User) error
	GetByID(id uint) (*db.User, error)
	GetByUsername(username string, domainID uint) (*db.User, error)
	GetByEmail(email string) (*db.User, error)
	Authenticate(email, password string) (*db.User, error)
	// AuthenticateLogin 协议层登录（IMAP/SMTP/POP3）：与 Authenticate 相同，
	// 但支持裸用户名（如 "kevin"），自动解析到其唯一所属域名；多域名下
	// 用户名存在歧义时要求完整邮箱。兼容手机/客户端只填用户名的配置。
	AuthenticateLogin(login, password string) (*db.User, error)
	// LoginExists 判断登录名（完整邮箱或裸用户名）是否对应系统中的用户，
	// 供封禁逻辑区分“真实用户输错密码”（保留宽限）与“枚举型爆破”
	// （跳过宽限，见 RecordAuthFailure 的 knownUser 参数）。
	LoginExists(login string) bool
	Update(user *db.User) error
	Delete(id uint) error
	List(domainID uint, page, size int) ([]db.User, int64, error)
	ListAll(page, size int) ([]db.User, int64, error)
	// SearchActiveUsers 按用户名/域名关键字搜索可用用户（写信收件人补全用）。
	// query 为空时返回一批活跃用户，供「从未通信过也能补全站内用户」。
	SearchActiveUsers(query string, limit int) ([]db.User, error)
	UpdateUsedBytes(id uint, delta int64) error
	UpdatePassword(userID uint, hashedPassword string) error
	// UpdateLanguage 更新用户界面语言偏好（auto | en | zh | ja）。
	UpdateLanguage(userID uint, lang string) error
	// UpdateSignature 更新用户邮件签名（富文本 HTML，空串表示清除）。
	UpdateSignature(userID uint, signature string) error
	// TryReserveQuota 原子预扣 delta 字节：仅在不超过配额时生效并返回 true，
	// 否则不做任何修改返回 false。防止并发提交绕过配额检查（TOCTOU）。
	TryReserveQuota(userID uint, delta int64) (bool, error)
	// RecalculateUsedBytes 按邮件正文大小与附件大小重新计算全部用户的
	// used_bytes（覆盖旧值），返回用户数量。
	RecalculateUsedBytes() (int64, error)
}

// userStoreGorm implements UserStore using GORM.
type userStoreGorm struct {
	db *gorm.DB
}

// newUserStore creates a new GORM-backed UserStore.
func newUserStore(database *gorm.DB) UserStore {
	return &userStoreGorm{db: database}
}

// Create inserts a new user record.
func (s *userStoreGorm) Create(user *db.User) error {
	return s.db.Create(user).Error
}

// GetByID retrieves a user by primary key.
func (s *userStoreGorm) GetByID(id uint) (*db.User, error) {
	var user db.User
	if err := s.db.Preload("Domain").First(&user, id).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// GetByUsername retrieves a user by username and domain ID.
func (s *userStoreGorm) GetByUsername(username string, domainID uint) (*db.User, error) {
	var user db.User
	if err := s.db.Where("username = ? AND domain_id = ?", username, domainID).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// GetByEmail retrieves a user by email address (user@domain format).
func (s *userStoreGorm) GetByEmail(email string) (*db.User, error) {
	parts := strings.SplitN(email, "@", 2)
	if len(parts) != 2 {
		return nil, ErrInvalidEmail
	}
	username := parts[0]
	domainName := parts[1]

	var user db.User
	if err := s.db.Joins("JOIN domains ON domains.id = users.domain_id").
		Where("users.username = ? AND domains.name = ?", username, domainName).
		Preload("Domain").
		First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// Authenticate verifies an email/password combination and returns the user on success.
func (s *userStoreGorm) Authenticate(email, password string) (*db.User, error) {
	user, err := s.GetByEmail(email)
	if err != nil {
		return nil, ErrInvalidCredentials
	}
	if !user.IsActive {
		return nil, ErrUserInactive
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, ErrInvalidCredentials
	}
	return user, nil
}

// AuthenticateLogin 协议层登录：优先按完整邮箱认证；裸用户名（无 @）时
// 按用户名全局查找，仅在唯一归属时接受（多域名同名视为歧义，返回失败，
// 客户端应改用完整邮箱）。密码校验与 IsActive 逻辑与 Authenticate 一致。
func (s *userStoreGorm) AuthenticateLogin(login, password string) (*db.User, error) {
	if strings.Contains(login, "@") {
		return s.Authenticate(login, password)
	}

	var users []db.User
	if err := s.db.Joins("JOIN domains ON domains.id = users.domain_id").
		Where("users.username = ?", login).
		Preload("Domain").
		Find(&users).Error; err != nil {
		return nil, ErrInvalidCredentials
	}
	if len(users) != 1 {
		// 0 个：用户不存在；多个：跨域名同名歧义，要求完整邮箱
		return nil, ErrInvalidCredentials
	}
	user := users[0]
	if !user.IsActive {
		return nil, ErrUserInactive
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, ErrInvalidCredentials
	}
	return &user, nil
}

// LoginExists 判断登录名是否对应系统中的用户：完整邮箱按邮箱查，
// 裸用户名按用户名全局查（存在即算，歧义不影响存在性判定）。
// 仅用于封禁分级（knownUser），不做认证。
func (s *userStoreGorm) LoginExists(login string) bool {
	login = strings.TrimSpace(login)
	if login == "" {
		return false
	}
	if strings.Contains(login, "@") {
		_, err := s.GetByEmail(login)
		return err == nil
	}
	var count int64
	if err := s.db.Model(&db.User{}).Where("username = ?", login).Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}

// Update saves changes to an existing user record.
func (s *userStoreGorm) Update(user *db.User) error {
	return s.db.Save(user).Error
}

// Delete removes a user by ID and cleans up their forwarding, auto-reply
// and auto-classification rules.
func (s *userStoreGorm) Delete(id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", id).Delete(&db.ForwardingRule{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", id).Delete(&db.AutoReplyRule{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", id).Delete(&db.AutoClassifyRule{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", id).Delete(&db.DavCollectedState{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", id).Delete(&db.CalendarInviteResponse{}).Error; err != nil {
			return err
		}
		var davCollectionIDs []uint
		if err := tx.Model(&db.DavCollection{}).Where("user_id = ?", id).Pluck("id", &davCollectionIDs).Error; err != nil {
			return err
		}
		if len(davCollectionIDs) > 0 {
			if err := tx.Where("collection_id IN ?", davCollectionIDs).Delete(&db.DavChange{}).Error; err != nil {
				return err
			}
			if err := tx.Where("collection_id IN ?", davCollectionIDs).Delete(&db.DavResource{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id IN ?", davCollectionIDs).Delete(&db.DavCollection{}).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&db.User{}, id).Error
	})
}

// List retrieves a paginated list of users for a given domain.
func (s *userStoreGorm) List(domainID uint, page, size int) ([]db.User, int64, error) {
	var users []db.User
	var total int64

	query := s.db.Where("domain_id = ?", domainID)
	if err := query.Model(&db.User{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * size
	if err := s.db.Preload("Domain").Where("domain_id = ?", domainID).Offset(offset).Limit(size).Find(&users).Error; err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// UpdateUsedBytes atomically adjusts the UsedBytes field by delta.
func (s *userStoreGorm) UpdateUsedBytes(id uint, delta int64) error {
	return s.db.Model(&db.User{}).Where("id = ?", id).
		Update("used_bytes", gorm.Expr("used_bytes + ?", delta)).Error
}

// TryReserveQuota atomically reserves delta bytes for a user within quota.
// The reservation is applied (used_bytes incremented) only when it does not
// exceed quota_bytes; otherwise no change is made and false is returned.
func (s *userStoreGorm) TryReserveQuota(userID uint, delta int64) (bool, error) {
	if delta <= 0 {
		return false, nil
	}
	res := s.db.Model(&db.User{}).
		Where("id = ? AND used_bytes + ? <= quota_bytes", userID, delta).
		Update("used_bytes", gorm.Expr("used_bytes + ?", delta))
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// RecalculateUsedBytes 按当前数据库记录重算全部用户的 used_bytes：
// 邮件本身的 SizeBytes 之和 + 其所有邮件下附件的 FileSize 之和。
// 找不到所属邮件的孤立附件不计入任何用户；无内容的用户重置为 0。
// 单条 UPDATE 在事务内执行，SQLite 与 MySQL 均适用。
func (s *userStoreGorm) RecalculateUsedBytes() (int64, error) {
	var count int64
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&db.User{}).Count(&count).Error; err != nil {
			return err
		}
		return tx.Exec(`
UPDATE users SET used_bytes =
  COALESCE((SELECT SUM(messages.size_bytes) FROM messages WHERE messages.user_id = users.id), 0) +
  COALESCE((SELECT SUM(attachments.file_size) FROM attachments
            JOIN messages ON messages.id = attachments.message_id
            WHERE messages.user_id = users.id), 0)`).Error
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// UpdatePassword updates the password hash for a user and clears the
// must-change-password flag (the user has now set their own password).
func (s *userStoreGorm) UpdatePassword(userID uint, hashedPassword string) error {
	return s.db.Model(&db.User{}).Where("id = ?", userID).
		Updates(map[string]interface{}{
			"password_hash":        hashedPassword,
			"must_change_password": false,
		}).Error
}

// UpdateLanguage 更新用户界面语言偏好。非法值（非 auto/en/zh/ja）回退 auto。
func (s *userStoreGorm) UpdateLanguage(userID uint, lang string) error {
	switch lang {
	case "auto", "en", "zh", "ja":
	default:
		lang = "auto"
	}
	return s.db.Model(&db.User{}).Where("id = ?", userID).
		Update("language", lang).Error
}

// UpdateSignature 更新用户邮件签名（富文本 HTML，空串表示清除）。
func (s *userStoreGorm) UpdateSignature(userID uint, signature string) error {
	return s.db.Model(&db.User{}).Where("id = ?", userID).
		Update("signature", signature).Error
}

// ListAll retrieves a paginated list of all users across all domains.
func (s *userStoreGorm) ListAll(page, size int) ([]db.User, int64, error) {
	var users []db.User
	var total int64

	if err := s.db.Model(&db.User{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * size
	if err := s.db.Preload("Domain").Offset(offset).Limit(size).Find(&users).Error; err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// SearchActiveUsers 按用户名/域名关键字搜索活跃用户。
// 查询串含 @ 时分别匹配用户名与域名，否则同时模糊匹配两者。
func (s *userStoreGorm) SearchActiveUsers(query string, limit int) ([]db.User, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := s.db.Model(&db.User{}).Select("users.*").Where("users.is_active = ?", true)
	if query != "" {
		q = q.Joins("JOIN domains ON domains.id = users.domain_id")
		if at := strings.LastIndexByte(query, '@'); at >= 0 {
			local, domain := query[:at], query[at+1:]
			if local != "" {
				q = q.Where("users.username LIKE ?", "%"+local+"%")
			}
			if domain != "" {
				q = q.Where("domains.name LIKE ?", "%"+domain+"%")
			}
		} else {
			like := "%" + query + "%"
			q = q.Where("users.username LIKE ? OR domains.name LIKE ?", like, like)
		}
	}
	var users []db.User
	if err := q.Preload("Domain").Order("users.username ASC").Limit(limit).Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}
