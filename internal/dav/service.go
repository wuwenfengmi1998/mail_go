package dav

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/mail"
	"sort"
	"strconv"
	"strings"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/google/uuid"
)

// PIMValidationError 携带服务端 i18n 文案 key 与参数。
type PIMValidationError struct {
	Key  string
	Args []interface{}
}

func (e *PIMValidationError) Error() string { return e.Key }

func pimInvalid(key string, args ...interface{}) error {
	return &PIMValidationError{Key: key, Args: args}
}

const (
	pimDefaultCollection = "default"
	// AddressBookDefault 是用户手动维护的默认通讯录集合名。
	AddressBookDefault = "default"
	// AddressBookCollected 是自动收录邮件往来地址的集合通讯录集合名。
	AddressBookCollected = "collected"
)

func normalizeAddressBook(book string) string {
	switch strings.ToLower(strings.TrimSpace(book)) {
	case "", AddressBookDefault:
		return AddressBookDefault
	case AddressBookCollected:
		return AddressBookCollected
	default:
		return strings.ToLower(strings.TrimSpace(book))
	}
}

// PIMService 提供 WebUI 使用的联系人 / 日历事件 / 待办业务逻辑，
// 与 CalDAV / CardDAV 共用同一份 DAV 资源与变更记录。
type PIMService struct {
	stores *store.Stores
}

// NewPIMService 创建 PIMService。
func NewPIMService(stores *store.Stores) *PIMService {
	return &PIMService{stores: stores}
}

func (s *PIMService) defaultCollection(userID uint, kind string) (*db.DavCollection, error) {
	if err := s.stores.Dav.EnsureDefaultCollections(userID); err != nil {
		return nil, err
	}
	return s.stores.Dav.GetCollection(userID, kind, pimDefaultCollection)
}

// ============================================================================
// 联系人
// ============================================================================

// ContactField 表示带类型的邮箱 / 电话。
type ContactField struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// ContactAddress 表示结构化地址。
type ContactAddress struct {
	Street     string `json:"street"`
	City       string `json:"city"`
	Region     string `json:"region"`
	PostalCode string `json:"postal_code"`
	Country    string `json:"country"`
}

// ContactInput 是新建 / 更新联系人的请求体。
type ContactInput struct {
	FN           string         `json:"fn"`
	FamilyName   string         `json:"family_name"`
	GivenName    string         `json:"given_name"`
	Nickname     string         `json:"nickname"`
	Emails       []ContactField `json:"emails"`
	Phones       []ContactField `json:"phones"`
	Organization string         `json:"organization"`
	Title        string         `json:"title"`
	Address      ContactAddress `json:"address"`
	Birthday     string         `json:"birthday"`
	URL          string         `json:"url"`
	Note         string         `json:"note"`
	// Photo 为 nil 表示不修改现有头像；指向空字符串表示移除头像。
	Photo *string `json:"photo,omitempty"`
	ETag  string  `json:"etag,omitempty"`
}

// ContactDTO 是返回给 WebUI 的联系人结构。
type ContactDTO struct {
	ID           uint           `json:"id"`
	UID          string         `json:"uid"`
	ETag         string         `json:"etag"`
	FN           string         `json:"fn"`
	FamilyName   string         `json:"family_name"`
	GivenName    string         `json:"given_name"`
	Nickname     string         `json:"nickname"`
	Emails       []ContactField `json:"emails"`
	Phones       []ContactField `json:"phones"`
	Organization string         `json:"organization"`
	Title        string         `json:"title"`
	Address      ContactAddress `json:"address"`
	Birthday     string         `json:"birthday"`
	URL          string         `json:"url"`
	Note         string         `json:"note"`
	Photo        string         `json:"photo"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

func normalizeContactFieldType(kind, raw string) string {
	t := strings.ToLower(strings.TrimSpace(raw))
	switch kind {
	case "email":
		if t == "" || t == "internet" || t == "pref" {
			return "work"
		}
		if t == "work" || t == "home" || t == "other" {
			return t
		}
		return "other"
	case "phone":
		if t == "" {
			return "mobile"
		}
		switch t {
		case "cell", "mobile":
			return "mobile"
		case "work", "home", "other":
			return t
		default:
			return "other"
		}
	}
	return t
}

func fieldTypeFromVCard(kind string, field *vcard.Field) string {
	types := field.Params.Types()
	for _, t := range types {
		if t == "" || t == "pref" || t == "internet" {
			continue
		}
		return normalizeContactFieldType(kind, t)
	}
	return normalizeContactFieldType(kind, "")
}

func normalizeVCardDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) == 8 {
		if t, err := time.Parse("20060102", raw); err == nil {
			return t.Format("2006-01-02")
		}
	}
	if len(raw) >= 10 && raw[4] == '-' && raw[7] == '-' {
		return raw[:10]
	}
	return raw
}

func formatICalDateOnly(t time.Time) string {
	return t.UTC().Format("2006-01-02")
}

func contactFromCard(card vcard.Card) ContactDTO {
	dto := ContactDTO{
		UID:          card.Value(vcard.FieldUID),
		FN:           card.Value(vcard.FieldFormattedName),
		Nickname:     card.Value(vcard.FieldNickname),
		Organization: card.Value(vcard.FieldOrganization),
		Title:        card.Value(vcard.FieldTitle),
		Birthday:     normalizeVCardDate(card.Value(vcard.FieldBirthday)),
		URL:          card.Value(vcard.FieldURL),
		Note:         card.Value(vcard.FieldNote),
		Photo:        photoFromCard(card),
		Emails:       []ContactField{},
		Phones:       []ContactField{},
	}
	if name := card.Name(); name != nil {
		dto.FamilyName = name.FamilyName
		dto.GivenName = name.GivenName
	}
	for _, field := range card[vcard.FieldEmail] {
		if field == nil || strings.TrimSpace(field.Value) == "" {
			continue
		}
		dto.Emails = append(dto.Emails, ContactField{
			Type:  fieldTypeFromVCard("email", field),
			Value: strings.TrimSpace(field.Value),
		})
	}
	for _, field := range card[vcard.FieldTelephone] {
		if field == nil || strings.TrimSpace(field.Value) == "" {
			continue
		}
		dto.Phones = append(dto.Phones, ContactField{
			Type:  fieldTypeFromVCard("phone", field),
			Value: strings.TrimSpace(field.Value),
		})
	}
	if addr := card.Address(); addr != nil {
		dto.Address = ContactAddress{
			Street:     addr.StreetAddress,
			City:       addr.Locality,
			Region:     addr.Region,
			PostalCode: addr.PostalCode,
			Country:    addr.Country,
		}
	}
	if dto.FN == "" {
		dto.FN = buildFallbackFN(dto)
	}
	return dto
}

func vcardPhotoMIME(params vcard.Params) string {
	for _, key := range []string{"MEDIATYPE", "TYPE"} {
		raw := strings.ToLower(strings.TrimSpace(params.Get(key)))
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "image/") {
			switch raw {
			case "image/jpeg", "image/jpg", "image/png", "image/gif", "image/webp":
				if raw == "image/jpg" {
					return "image/jpeg"
				}
				return raw
			}
			continue
		}
		switch raw {
		case "jpeg", "jpg":
			return "image/jpeg"
		case "png":
			return "image/png"
		case "gif":
			return "image/gif"
		case "webp":
			return "image/webp"
		}
	}
	return ""
}

// photoFromCard 把 vCard PHOTO 属性规范化为可直接用于 <img src> 的值：
// data:image/...;base64,... 或 https URL；无法识别时返回空串。
func photoFromCard(card vcard.Card) string {
	field := card.Get(vcard.FieldPhoto)
	if field == nil {
		return ""
	}
	value := strings.TrimSpace(field.Value)
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "data:image/") || strings.HasPrefix(value, "https://") {
		return value
	}
	// 兼容 vCard 3.0 的 PHOTO;ENCODING=b;TYPE=JPEG:<base64>
	encoding := strings.ToLower(strings.TrimSpace(field.Params.Get("ENCODING")))
	if encoding == "b" || encoding == "base64" {
		mimeType := vcardPhotoMIME(field.Params)
		if mimeType == "" {
			return ""
		}
		cleaned := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, value)
		if cleaned == "" {
			return ""
		}
		if _, err := base64.StdEncoding.DecodeString(cleaned); err != nil {
			return ""
		}
		return "data:" + mimeType + ";base64," + cleaned
	}
	return ""
}

func validateContactPhoto(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if strings.HasPrefix(p, "https://") {
		if len(p) > 2048 {
			return "", pimInvalid("头像地址过长")
		}
		return p, nil
	}
	if !strings.HasPrefix(p, "data:image/") {
		return "", pimInvalid("头像图片格式无效")
	}
	marker := ";base64,"
	idx := strings.Index(p, marker)
	if idx < 0 {
		return "", pimInvalid("头像图片格式无效")
	}
	mimeType := strings.ToLower(p[len("data:"):idx])
	switch mimeType {
	case "image/jpeg", "image/jpg", "image/png", "image/gif", "image/webp":
	default:
		return "", pimInvalid("头像图片格式无效")
	}
	encoded := p[idx+len(marker):]
	if encoded == "" {
		return "", pimInvalid("头像图片格式无效")
	}
	// 控制单张头像大小，避免超过 DAV 资源上限（2 MB）
	if len(p) > 800*1024 {
		return "", pimInvalid("头像图片过大（请压缩后重试）")
	}
	if _, err := base64.StdEncoding.DecodeString(encoded); err != nil {
		return "", pimInvalid("头像图片格式无效")
	}
	return p, nil
}

func buildFallbackFN(contact ContactDTO) string {
	parts := []string{strings.TrimSpace(contact.GivenName), strings.TrimSpace(contact.FamilyName)}
	name := strings.TrimSpace(strings.Join(parts, " "))
	if name != "" {
		return name
	}
	if contact.Nickname != "" {
		return contact.Nickname
	}
	if len(contact.Emails) > 0 {
		return contact.Emails[0].Value
	}
	return ""
}

func validateContactInput(in *ContactInput) error {
	in.FN = strings.TrimSpace(in.FN)
	in.FamilyName = strings.TrimSpace(in.FamilyName)
	in.GivenName = strings.TrimSpace(in.GivenName)
	in.Nickname = strings.TrimSpace(in.Nickname)
	in.Organization = strings.TrimSpace(in.Organization)
	in.Title = strings.TrimSpace(in.Title)
	in.Birthday = strings.TrimSpace(in.Birthday)
	in.URL = strings.TrimSpace(in.URL)
	in.Note = strings.TrimSpace(in.Note)

	cleanFields := func(kind string, fields []ContactField) ([]ContactField, error) {
		out := make([]ContactField, 0, len(fields))
		for _, field := range fields {
			value := strings.TrimSpace(field.Value)
			if value == "" {
				continue
			}
			if len([]rune(value)) > 512 {
				return nil, pimInvalid("字段内容过长")
			}
			out = append(out, ContactField{
				Type:  normalizeContactFieldType(kind, field.Type),
				Value: value,
			})
		}
		if len(out) > 50 {
			return nil, pimInvalid("联系人字段数量过多")
		}
		return out, nil
	}
	emails, err := cleanFields("email", in.Emails)
	if err != nil {
		return err
	}
	phones, err := cleanFields("phone", in.Phones)
	if err != nil {
		return err
	}
	in.Emails = emails
	in.Phones = phones
	if in.Photo != nil {
		photo, err := validateContactPhoto(*in.Photo)
		if err != nil {
			return err
		}
		*in.Photo = photo
	}
	if in.FN == "" && in.GivenName == "" && in.FamilyName == "" && in.Nickname == "" {
		return pimInvalid("请填写联系人姓名")
	}
	if in.FN == "" {
		in.FN = strings.TrimSpace(in.GivenName + " " + in.FamilyName)
		if in.FN == "" {
			in.FN = in.Nickname
		}
	}
	limit := func(v string, max int) error {
		if len([]rune(v)) > max {
			return pimInvalid("内容过长（最多 %d 个字符）", max)
		}
		return nil
	}
	for _, item := range []struct {
		value string
		max   int
	}{
		{in.FN, 255}, {in.FamilyName, 128}, {in.GivenName, 128}, {in.Nickname, 128},
		{in.Organization, 255}, {in.Title, 255}, {in.Note, 10000}, {in.URL, 1024}, {in.Birthday, 32},
		{in.Address.Street, 512}, {in.Address.City, 128}, {in.Address.Region, 128},
		{in.Address.PostalCode, 32}, {in.Address.Country, 128},
	} {
		if err := limit(item.value, item.max); err != nil {
			return err
		}
	}
	return nil
}

func applyContactInput(card vcard.Card, in ContactInput) {
	if _, ok := card[vcard.FieldVersion]; !ok {
		card.SetValue(vcard.FieldVersion, "4.0")
	}
	card.SetValue(vcard.FieldFormattedName, in.FN)
	if in.FamilyName != "" || in.GivenName != "" {
		card.SetName(&vcard.Name{FamilyName: in.FamilyName, GivenName: in.GivenName})
	} else {
		card[vcard.FieldName] = nil
		delete(card, vcard.FieldName)
	}
	setOrDelete := func(key, value string) {
		if value == "" {
			delete(card, key)
			return
		}
		card.SetValue(key, value)
	}
	setOrDelete(vcard.FieldNickname, in.Nickname)
	setOrDelete(vcard.FieldOrganization, in.Organization)
	setOrDelete(vcard.FieldTitle, in.Title)
	setOrDelete(vcard.FieldBirthday, in.Birthday)
	setOrDelete(vcard.FieldURL, in.URL)
	setOrDelete(vcard.FieldNote, in.Note)

	delete(card, vcard.FieldEmail)
	for _, item := range in.Emails {
		field := &vcard.Field{Value: item.Value, Params: vcard.Params{}}
		field.Params.Set(vcard.ParamType, normalizeContactFieldType("email", item.Type))
		card.Add(vcard.FieldEmail, field)
	}
	delete(card, vcard.FieldTelephone)
	for _, item := range in.Phones {
		field := &vcard.Field{Value: item.Value, Params: vcard.Params{}}
		field.Params.Set(vcard.ParamType, normalizeContactFieldType("phone", item.Type))
		card.Add(vcard.FieldTelephone, field)
	}
	addr := in.Address
	if addr.Street != "" || addr.City != "" || addr.Region != "" || addr.PostalCode != "" || addr.Country != "" {
		card.SetAddress(&vcard.Address{
			StreetAddress: addr.Street,
			Locality:      addr.City,
			Region:        addr.Region,
			PostalCode:    addr.PostalCode,
			Country:       addr.Country,
		})
	} else {
		delete(card, vcard.FieldAddress)
	}
	if in.Photo != nil {
		photo := strings.TrimSpace(*in.Photo)
		if photo == "" {
			delete(card, vcard.FieldPhoto)
		} else {
			card.Set(vcard.FieldPhoto, &vcard.Field{Value: photo, Params: vcard.Params{}})
		}
	}
}

// foldVCardLine 按 70 字节折叠物理行（续行以单个空格开头）。
func foldVCardLine(line string, width int) string {
	if len(line) <= width {
		return line
	}
	var sb strings.Builder
	for i := 0; i < len(line); i += width {
		if i > 0 {
			sb.WriteString("\r\n ")
		}
		end := i + width
		if end > len(line) {
			end = len(line)
		}
		sb.WriteString(line[i:end])
	}
	return sb.String()
}

// normalizeVCardPhotoLines 修正 go-vcard 对 data URI 逗号的错误转义，
// 并按 RFC 6350 折叠过长的 PHOTO 行，提升外部客户端兼容性。
func normalizeVCardPhotoLines(text string) string {
	lines := strings.Split(text, "\r\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "PHOTO:") && !strings.HasPrefix(line, "PHOTO;") {
			continue
		}
		line = strings.ReplaceAll(line, ";base64\\,", ";base64,")
		if strings.Contains(line, ";base64,") {
			lines[i] = foldVCardLine(line, 70)
		} else {
			lines[i] = line
		}
	}
	return strings.Join(lines, "\r\n")
}

func encodeVCardString(card vcard.Card) (string, error) {
	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(card); err != nil {
		return "", err
	}
	return normalizeVCardPhotoLines(buf.String()), nil
}

func decodeVCardResource(res *db.DavResource) (vcard.Card, error) {
	return vcard.NewDecoder(strings.NewReader(res.Data)).Decode()
}

func (s *PIMService) contactDTO(res *db.DavResource) (ContactDTO, error) {
	card, err := decodeVCardResource(res)
	if err != nil {
		return ContactDTO{}, err
	}
	dto := contactFromCard(card)
	dto.ID = res.ID
	dto.ETag = res.ETag
	dto.UpdatedAt = res.UpdatedAt
	if dto.UID == "" {
		dto.UID = res.UID
	}
	return dto, nil
}

func (s *PIMService) ensureCollectedCollection(userID uint) (*db.DavCollection, error) {
	if err := s.stores.Dav.EnsureDefaultCollections(userID); err != nil {
		return nil, err
	}
	coll, err := s.stores.Dav.GetCollection(userID, db.DavKindAddressBook, AddressBookCollected)
	if err == nil {
		return coll, nil
	}
	if !errors.Is(err, store.ErrDavNotFound) {
		return nil, err
	}
	newColl := &db.DavCollection{
		UserID:      userID,
		Kind:        db.DavKindAddressBook,
		Name:        AddressBookCollected,
		DisplayName: "Collected Addresses",
	}
	if err := s.stores.Dav.CreateCollection(newColl); err != nil {
		if errors.Is(err, store.ErrDavConflict) {
			return s.stores.Dav.GetCollection(userID, db.DavKindAddressBook, AddressBookCollected)
		}
		return nil, err
	}
	return newColl, nil
}

func (s *PIMService) listContactResources(userID uint, book string) (*db.DavCollection, []db.DavResource, error) {
	book = normalizeAddressBook(book)
	var (
		coll *db.DavCollection
		err  error
	)
	if book == AddressBookCollected {
		coll, err = s.ensureCollectedCollection(userID)
	} else if book == AddressBookDefault {
		coll, err = s.defaultCollection(userID, db.DavKindAddressBook)
	} else {
		err = store.ErrDavNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	resources, err := s.stores.Dav.ListResources(coll.ID)
	if err != nil {
		return nil, nil, err
	}
	return coll, resources, nil
}

// ListContacts 返回默认通讯录中过滤后的联系人列表（按显示名排序）。
func (s *PIMService) ListContacts(userID uint, query string) ([]ContactDTO, error) {
	return s.ListContactsInBook(userID, AddressBookDefault, query)
}

// ListContactsInBook 返回指定通讯录（default / collected）中的联系人列表。
// 读取集合通讯录前会自动增量同步邮件往来地址。
func (s *PIMService) ListContactsInBook(userID uint, book, query string) ([]ContactDTO, error) {
	book = normalizeAddressBook(book)
	if book == AddressBookCollected {
		if err := s.SyncCollectedContacts(userID); err != nil {
			return nil, err
		}
	}
	_, resources, err := s.listContactResources(userID, book)
	if err != nil {
		return nil, err
	}
	queryLower := strings.ToLower(strings.TrimSpace(query))
	out := make([]ContactDTO, 0, len(resources))
	for i := range resources {
		dto, err := s.contactDTO(&resources[i])
		if err != nil {
			log.Printf("pim: 解析联系人 %d 失败: %v", resources[i].ID, err)
			continue
		}
		if queryLower != "" && !contactMatchesQuery(dto, queryLower) {
			continue
		}
		out = append(out, dto)
	}
	sort.SliceStable(out, func(i, j int) bool {
		left := strings.ToLower(out[i].FN)
		right := strings.ToLower(out[j].FN)
		if left == right {
			return out[i].ID < out[j].ID
		}
		return left < right
	})
	return out, nil
}

func contactMatchesQuery(c ContactDTO, q string) bool {
	fields := []string{
		c.FN, c.FamilyName, c.GivenName, c.Nickname,
		c.Organization, c.Title, c.Note,
		c.Address.Street, c.Address.City, c.Address.Region, c.Address.PostalCode, c.Address.Country,
	}
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	for _, email := range c.Emails {
		if strings.Contains(strings.ToLower(email.Value), q) {
			return true
		}
	}
	for _, phone := range c.Phones {
		if strings.Contains(strings.ToLower(phone.Value), q) {
			return true
		}
	}
	return false
}

// GetContact 获取默认通讯录中的单个联系人。
func (s *PIMService) GetContact(userID, id uint) (*ContactDTO, error) {
	return s.GetContactInBook(userID, id, AddressBookDefault)
}

// GetContactInBook 获取指定通讯录中的单个联系人。
func (s *PIMService) GetContactInBook(userID, id uint, book string) (*ContactDTO, error) {
	book = normalizeAddressBook(book)
	res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindAddressBook, id)
	if err != nil {
		return nil, err
	}
	if coll.Name != book {
		return nil, store.ErrDavNotFound
	}
	dto, err := s.contactDTO(res)
	if err != nil {
		return nil, err
	}
	return &dto, nil
}

// CreateContact 新建联系人。
func (s *PIMService) CreateContact(userID uint, in ContactInput) (*ContactDTO, error) {
	if err := validateContactInput(&in); err != nil {
		return nil, err
	}
	if err := s.checkDuplicateContact(userID, in, 0); err != nil {
		return nil, err
	}
	if _, err := s.defaultCollection(userID, db.DavKindAddressBook); err != nil {
		return nil, err
	}
	uid := uuid.NewString()
	card := make(vcard.Card)
	card.SetValue(vcard.FieldVersion, "4.0")
	card.SetValue(vcard.FieldUID, uid)
	applyContactInput(card, in)
	data, err := encodeVCardString(card)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxDavResourceSize {
		return nil, pimInvalid("联系人数据过大")
	}
	resourceName := uid + "." + vcard.Extension
	res, err := s.stores.Dav.PutResource(store.DavPutInput{
		UserID:       userID,
		Kind:         db.DavKindAddressBook,
		Collection:   pimDefaultCollection,
		ResourceName: resourceName,
		UID:          uid,
		ETag:         contentETag([]byte(data)),
		ContentType:  vcard.MIMEType,
		Data:         data,
	})
	if err != nil {
		return nil, err
	}
	dto := contactFromCard(card)
	dto.ID = res.ID
	dto.UID = uid
	dto.ETag = res.ETag
	dto.UpdatedAt = res.UpdatedAt
	return &dto, nil
}

// UpdateContact 更新联系人（保留未知字段）。
func (s *PIMService) UpdateContact(userID, id uint, in ContactInput) (*ContactDTO, error) {
	if err := validateContactInput(&in); err != nil {
		return nil, err
	}
	if err := s.checkDuplicateContact(userID, in, id); err != nil {
		return nil, err
	}
	res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindAddressBook, id)
	if err != nil {
		return nil, err
	}
	if coll.Name != pimDefaultCollection {
		return nil, store.ErrDavNotFound
	}
	card, err := decodeVCardResource(res)
	if err != nil {
		return nil, err
	}
	uid := res.UID
	if uid == "" {
		uid = card.Value(vcard.FieldUID)
	}
	if uid == "" {
		uid = uuid.NewString()
	}
	card.SetValue(vcard.FieldUID, uid)
	if card.Value(vcard.FieldVersion) == "" {
		card.SetValue(vcard.FieldVersion, "4.0")
	}
	applyContactInput(card, in)
	data, err := encodeVCardString(card)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxDavResourceSize {
		return nil, pimInvalid("联系人数据过大")
	}
	put := store.DavPutInput{
		UserID:       userID,
		Kind:         db.DavKindAddressBook,
		Collection:   coll.Name,
		ResourceName: res.ResourceName,
		UID:          uid,
		ETag:         contentETag([]byte(data)),
		ContentType:  vcard.MIMEType,
		Data:         data,
	}
	if in.ETag != "" {
		put.IfMatch = in.ETag
	}
	updated, err := s.stores.Dav.PutResource(put)
	if err != nil {
		return nil, err
	}
	dto := contactFromCard(card)
	dto.ID = updated.ID
	dto.UID = uid
	dto.ETag = updated.ETag
	dto.UpdatedAt = updated.UpdatedAt
	return &dto, nil
}

// DeleteContact 删除单个联系人。
func (s *PIMService) DeleteContact(userID, id uint) error {
	res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindAddressBook, id)
	if err != nil {
		return err
	}
	if coll.Name != pimDefaultCollection {
		return store.ErrDavNotFound
	}
	return s.stores.Dav.DeleteResource(userID, db.DavKindAddressBook, coll.Name, res.ResourceName)
}

// BatchDeleteContacts 批量删除联系人；所有 ID 必须属于当前用户默认通讯录。
func (s *PIMService) BatchDeleteContacts(userID uint, ids []uint) (int, error) {
	if len(ids) == 0 {
		return 0, pimInvalid("请选择要删除的联系人")
	}
	if len(ids) > 500 {
		return 0, pimInvalid("一次最多删除 500 个联系人")
	}
	names := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindAddressBook, id)
		if err != nil {
			return 0, err
		}
		if coll.Name != pimDefaultCollection {
			return 0, store.ErrDavNotFound
		}
		if !seen[res.ResourceName] {
			seen[res.ResourceName] = true
			names = append(names, res.ResourceName)
		}
	}
	return s.stores.Dav.DeleteResources(userID, db.DavKindAddressBook, pimDefaultCollection, names)
}

const collectedContactMarkerField = "X-MAILGO-COLLECTED"

type correspondentAddress struct {
	Name  string
	Email string
}

func parseCorrespondentAddresses(raw string) []correspondentAddress {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out []correspondentAddress
	if list, err := mail.ParseAddressList(raw); err == nil {
		for _, addr := range list {
			if strings.TrimSpace(addr.Address) != "" {
				out = append(out, correspondentAddress{Name: strings.TrimSpace(addr.Name), Email: strings.TrimSpace(addr.Address)})
			}
		}
		return out
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	})
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if addr, err := mail.ParseAddress(part); err == nil {
			if strings.TrimSpace(addr.Address) != "" {
				out = append(out, correspondentAddress{Name: strings.TrimSpace(addr.Name), Email: strings.TrimSpace(addr.Address)})
			}
			continue
		}
		if lt := strings.LastIndexByte(part, '<'); lt >= 0 {
			if gt := strings.IndexByte(part[lt:], '>'); gt > 0 {
				email := strings.TrimSpace(part[lt+1 : lt+gt])
				if isLikelyEmailAddress(email) {
					name := strings.Trim(strings.TrimSpace(part[:lt]), `"' `)
					out = append(out, correspondentAddress{Name: name, Email: email})
				}
			}
			continue
		}
		if isLikelyEmailAddress(part) {
			out = append(out, correspondentAddress{Email: part})
		}
	}
	return out
}

func isLikelyEmailAddress(value string) bool {
	at := strings.IndexByte(value, '@')
	if at <= 0 || at == len(value)-1 {
		return false
	}
	return !strings.ContainsAny(value, " \t\r\n,;<>")
}

func collectedContactUID(emailKey string) string {
	sum := sha256.Sum256([]byte(emailKey))
	return "collected-" + hex.EncodeToString(sum[:16])
}

// SyncCollectedContacts 增量同步集合通讯录：把用户 Sent(To/Cc) 与
// INBOX(From) 中曾经往来的邮箱写入 collected 通讯录集合。
//
// 每个邮箱对应一张 vCard（UID/文件名由邮箱哈希确定性生成），重复同步
// 幂等；自动生成的卡片通过 X-MAILGO-COLLECTED 标记识别，手动修改过的
// 姓名不会被覆盖。
func (s *PIMService) SyncCollectedContacts(userID uint) error {
	coll, err := s.ensureCollectedCollection(userID)
	if err != nil {
		return err
	}
	afterID, err := s.stores.Dav.GetCollectedSyncState(userID)
	if err != nil {
		return err
	}
	messages, err := s.stores.Dav.ListCorrespondenceHeaders(userID, afterID)
	if err != nil {
		return err
	}
	if len(messages) == 0 {
		return nil
	}

	selfEmail := ""
	if user, err := s.stores.Users.GetByID(userID); err == nil && user.Domain.Name != "" {
		selfEmail = strings.ToLower(user.Username + "@" + user.Domain.Name)
	}

	type collectedInfo struct {
		email string
		name  string
		last  time.Time
	}
	found := make(map[string]*collectedInfo)
	maxID := afterID
	for i := range messages {
		msg := &messages[i]
		if msg.ID > maxID {
			maxID = msg.ID
		}
		when := msg.Date
		if when.IsZero() {
			when = msg.CreatedAt
		}
		var headers []string
		switch {
		case strings.EqualFold(msg.Folder, "Sent"):
			headers = []string{msg.ToAddr, msg.CcAddr}
		case strings.EqualFold(msg.Folder, "INBOX"):
			headers = []string{msg.FromAddr}
		default:
			continue
		}
		for _, raw := range headers {
			for _, addr := range parseCorrespondentAddresses(raw) {
				email := strings.TrimSpace(addr.Email)
				key := strings.ToLower(email)
				if key == "" || key == selfEmail || !isLikelyEmailAddress(email) {
					continue
				}
				item := found[key]
				if item == nil {
					item = &collectedInfo{email: email}
					found[key] = item
				}
				if name := strings.TrimSpace(addr.Name); name != "" && (item.name == "" || when.After(item.last)) {
					item.name = name
				}
				if when.After(item.last) {
					item.last = when
				}
			}
		}
	}

	if len(found) > 0 {
		resources, err := s.stores.Dav.ListResources(coll.ID)
		if err != nil {
			return err
		}
		type existingCollected struct {
			res   *db.DavResource
			card  vcard.Card
			email string
		}
		existing := make(map[string]*existingCollected)
		for i := range resources {
			res := &resources[i]
			card, err := decodeVCardResource(res)
			if err != nil {
				continue
			}
			for _, field := range card[vcard.FieldEmail] {
				email := strings.TrimSpace(field.Value)
				key := strings.ToLower(email)
				if key == "" {
					continue
				}
				if _, ok := existing[key]; ok {
					continue
				}
				existing[key] = &existingCollected{res: res, card: card, email: email}
			}
		}

		keys := make([]string, 0, len(found))
		for key := range found {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			info := found[key]
			if ex, ok := existing[key]; ok {
				if ex.card.Get(collectedContactMarkerField) == nil {
					// 用户/客户端在集合通讯录中手动维护的联系人，不覆盖
					continue
				}
				if info.name == "" {
					continue
				}
				currentFN := strings.TrimSpace(ex.card.Value(vcard.FieldFormattedName))
				if currentFN == info.name {
					continue
				}
				// 只替换空姓名或仍为邮箱的自动姓名；保留用户改过的姓名
				if currentFN != "" && !strings.EqualFold(currentFN, ex.email) && !strings.EqualFold(currentFN, key) {
					continue
				}
				ex.card.SetValue(vcard.FieldFormattedName, info.name)
				data, err := encodeVCardString(ex.card)
				if err != nil {
					return err
				}
				if data == ex.res.Data {
					continue
				}
				uid := ex.res.UID
				if uid == "" {
					uid = ex.card.Value(vcard.FieldUID)
				}
				if uid == "" {
					uid = collectedContactUID(key)
				}
				if _, err := s.stores.Dav.PutResource(store.DavPutInput{
					UserID:       userID,
					Kind:         db.DavKindAddressBook,
					Collection:   coll.Name,
					ResourceName: ex.res.ResourceName,
					UID:          uid,
					ETag:         contentETag([]byte(data)),
					ContentType:  vcard.MIMEType,
					Data:         data,
				}); err != nil {
					return err
				}
				continue
			}

			uid := collectedContactUID(key)
			card := make(vcard.Card)
			card.SetValue(vcard.FieldVersion, "4.0")
			card.SetValue(vcard.FieldUID, uid)
			fn := info.name
			if fn == "" {
				fn = info.email
			}
			card.SetValue(vcard.FieldFormattedName, fn)
			card.SetValue(collectedContactMarkerField, "1")
			field := &vcard.Field{Value: info.email, Params: vcard.Params{}}
			field.Params.Set(vcard.ParamType, "work")
			card.Add(vcard.FieldEmail, field)
			data, err := encodeVCardString(card)
			if err != nil {
				return err
			}
			if int64(len(data)) > maxDavResourceSize {
				continue
			}
			if _, err := s.stores.Dav.PutResource(store.DavPutInput{
				UserID:       userID,
				Kind:         db.DavKindAddressBook,
				Collection:   coll.Name,
				ResourceName: uid + "." + vcard.Extension,
				UID:          uid,
				ETag:         contentETag([]byte(data)),
				ContentType:  vcard.MIMEType,
				Data:         data,
			}); err != nil {
				return err
			}
		}
	}
	return s.stores.Dav.SetCollectedSyncState(userID, maxID)
}

// ============================================================================
// iCalendar 通用辅助
// ============================================================================

const pimProdID = "-//MailGo//PIM//EN"

func encodeCalendarString(cal *ical.Calendar) (string, error) {
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func decodeCalendarResource(res *db.DavResource) (*ical.Calendar, error) {
	return ical.NewDecoder(strings.NewReader(res.Data)).Decode()
}

func isDateOnlyProp(prop *ical.Prop) bool {
	if prop == nil {
		return false
	}
	return prop.ValueType() == ical.ValueDate || len(prop.Value) == len("20060102")
}

func formatPropTime(prop *ical.Prop, loc *time.Location) (value string, allDay bool, t time.Time, err error) {
	if prop == nil {
		return "", false, time.Time{}, nil
	}
	allDay = isDateOnlyProp(prop)
	if allDay {
		if parsed, e := time.ParseInLocation("20060102", prop.Value, loc); e == nil {
			return formatICalDateOnly(parsed), true, parsed.UTC(), nil
		}
	}
	t, err = prop.DateTime(loc)
	if err != nil {
		return "", allDay, time.Time{}, err
	}
	if allDay {
		return formatICalDateOnly(t), true, t.UTC(), nil
	}
	return t.UTC().Format(time.RFC3339), false, t.UTC(), nil
}

func parseAPIDate(raw string) (t time.Time, allDay bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false, errors.New("empty date")
	}
	if len(raw) == 10 {
		parsed, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return time.Time{}, false, err
		}
		return parsed.UTC(), true, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		// 兼容无时区的 datetime-local 字符串，按 UTC 处理。
		for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04"} {
			if p, e := time.Parse(layout, raw); e == nil {
				return p.UTC(), false, nil
			}
		}
		return time.Time{}, false, err
	}
	return parsed.UTC(), false, nil
}

func setICalDateOrDateTime(comp *ical.Component, name string, raw string, allDay bool) error {
	prop := ical.NewProp(name)
	if allDay {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return err
		}
		prop.SetDate(t)
	} else {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return err
		}
		prop.SetDateTime(t.UTC())
	}
	comp.Props.Set(prop)
	return nil
}

func validateRRule(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	prop := ical.NewProp(ical.PropRecurrenceRule)
	prop.Value = raw
	props := ical.Props{ical.PropRecurrenceRule: []ical.Prop{*prop}}
	if _, err := props.RecurrenceRule(); err != nil {
		return "", err
	}
	return raw, nil
}

func setOrDeleteTextProp(comp *ical.Component, name, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		comp.Props.Del(name)
		return
	}
	comp.Props.SetText(name, value)
}

func findMasterComponent(cal *ical.Calendar, compName string) *ical.Component {
	if cal == nil || cal.Component == nil {
		return nil
	}
	var first *ical.Component
	for _, child := range cal.Children {
		if !strings.EqualFold(child.Name, compName) {
			continue
		}
		if first == nil {
			first = child
		}
		if child.Props.Get("RECURRENCE-ID") == nil {
			return child
		}
	}
	return first
}

func findComponentByUID(cal *ical.Calendar, compName, uid string) *ical.Component {
	if cal == nil || cal.Component == nil {
		return nil
	}
	for _, child := range cal.Children {
		if !strings.EqualFold(child.Name, compName) {
			continue
		}
		if compUID, _ := child.Props.Text(ical.PropUID); compUID == uid && child.Props.Get("RECURRENCE-ID") == nil {
			return child
		}
	}
	return findMasterComponent(cal, compName)
}

// ============================================================================
// 日历事件
// ============================================================================

// EventInput 是新建 / 更新事件的请求体。
type EventInput struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Location    string   `json:"location"`
	Start       string   `json:"start"`
	End         string   `json:"end"`
	AllDay      bool     `json:"all_day"`
	RRule       string   `json:"rrule"`
	ETag        string   `json:"etag,omitempty"`
	Attendees   []string `json:"attendees"`
	// OrganizerEmail / OrganizerName 由服务端根据当前登录用户填入，不接受客户端伪造。
	OrganizerEmail string `json:"-"`
	OrganizerName  string `json:"-"`
}

// EventDTO 是事件详情。
type EventDTO struct {
	ID          uint      `json:"id"`
	UID         string    `json:"uid"`
	ETag        string    `json:"etag"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Location    string    `json:"location"`
	Start       string    `json:"start"`
	End         string    `json:"end"`
	AllDay      bool      `json:"all_day"`
	RRule       string    `json:"rrule"`
	Recurring   bool      `json:"recurring"`
	Organizer   string    `json:"organizer,omitempty"`
	Attendees   []string  `json:"attendees"`
	Sequence    int       `json:"sequence"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// EventOccurrence 是 FullCalendar 展示用的实例。
type EventOccurrence struct {
	ID              string `json:"id"`
	ResourceID      uint   `json:"resource_id"`
	Title           string `json:"title"`
	Description     string `json:"description"`
	Location        string `json:"location"`
	Start           string `json:"start"`
	End             string `json:"end"`
	AllDay          bool   `json:"all_day"`
	RRule           string `json:"rrule,omitempty"`
	Recurring       bool   `json:"recurring"`
	OccurrenceStart string `json:"occurrence_start,omitempty"`
}

func eventToDTO(res *db.DavResource, cal *ical.Calendar, comp *ical.Component) EventDTO {
	loc := time.UTC
	title, _ := comp.Props.Text(ical.PropSummary)
	desc, _ := comp.Props.Text(ical.PropDescription)
	location, _ := comp.Props.Text(ical.PropLocation)
	startStr, allDay, startT, _ := formatPropTime(comp.Props.Get(ical.PropDateTimeStart), loc)
	endStr := ""
	if endProp := comp.Props.Get(ical.PropDateTimeEnd); endProp != nil {
		endStr, _, _, _ = formatPropTime(endProp, loc)
	} else if startStr != "" {
		if durProp := comp.Props.Get(ical.PropDuration); durProp != nil {
			if dur, err := durProp.Duration(); err == nil && !startT.IsZero() {
				endStr, _ = formatOccurrenceRange(startT, startT.Add(dur), allDay)
				startStr, _ = formatOccurrenceRange(startT, startT.Add(dur), allDay)
			}
		}
		if endStr == "" {
			if allDay {
				endStr = startT.Add(24 * time.Hour).Format("2006-01-02")
			} else {
				endStr = startStr
			}
		}
	}
	rrule := ""
	if rp := comp.Props.Get(ical.PropRecurrenceRule); rp != nil {
		rrule = rp.Value
	}
	uid := res.UID
	if uid == "" {
		uid, _ = comp.Props.Text(ical.PropUID)
	}
	_ = cal
	return EventDTO{
		ID:          res.ID,
		UID:         uid,
		ETag:        res.ETag,
		Title:       title,
		Description: desc,
		Location:    location,
		Start:       startStr,
		End:         endStr,
		AllDay:      allDay,
		RRule:       rrule,
		Recurring:   rrule != "",
		Organizer:   eventOrganizerEmail(comp),
		Attendees:   eventAttendeeEmails(comp),
		Sequence:    eventSequence(comp),
		UpdatedAt:   res.UpdatedAt,
	}
}

const maxEventAttendees = 100

func icalAddressEmail(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 7 && strings.EqualFold(value[:7], "mailto:") {
		value = value[7:]
	}
	if q := strings.IndexByte(value, '?'); q >= 0 {
		value = value[:q]
	}
	addr, err := mail.ParseAddress(value)
	if err != nil {
		return ""
	}
	email := strings.TrimSpace(addr.Address)
	if email == "" || !strings.Contains(email, "@") {
		return ""
	}
	return email
}

func normalizeEventEmail(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if len(value) >= 7 && strings.EqualFold(value[:7], "mailto:") {
		value = value[7:]
	}
	addr, err := mail.ParseAddress(value)
	if err != nil {
		return "", err
	}
	email := strings.TrimSpace(addr.Address)
	if email == "" || !strings.Contains(email, "@") {
		return "", errors.New("invalid email")
	}
	return email, nil
}

func normalizeEventAttendees(raw []string, organizer string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw)+1)
	if organizer != "" {
		seen[strings.ToLower(organizer)] = true
	}
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		email, err := normalizeEventEmail(item)
		if err != nil {
			return nil, pimInvalid("邀请邮箱格式无效: %s", item)
		}
		key := strings.ToLower(email)
		if seen[key] {
			continue
		}
		if len(out) >= maxEventAttendees {
			return nil, pimInvalid("邀请人数过多（最多 %d 人）", maxEventAttendees)
		}
		seen[key] = true
		out = append(out, email)
	}
	return out, nil
}

func eventOrganizerEmail(comp *ical.Component) string {
	if comp == nil {
		return ""
	}
	for _, prop := range comp.Props.Values(ical.PropOrganizer) {
		if email := icalAddressEmail(prop.Value); email != "" {
			return email
		}
	}
	return ""
}

func eventAttendeeEmails(comp *ical.Component) []string {
	out := make([]string, 0)
	if comp == nil {
		return out
	}
	seen := make(map[string]bool)
	for _, prop := range comp.Props.Values(ical.PropAttendee) {
		email := icalAddressEmail(prop.Value)
		if email == "" {
			continue
		}
		key := strings.ToLower(email)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, email)
	}
	return out
}

func eventSequence(comp *ical.Component) int {
	if comp == nil {
		return 0
	}
	if prop := comp.Props.Get(ical.PropSequence); prop != nil {
		if parsed, err := strconv.Atoi(strings.TrimSpace(prop.Value)); err == nil && parsed >= 0 {
			return parsed
		}
	}
	return 0
}

func setEventOrganizer(comp *ical.Component, email, name string) {
	if comp == nil || strings.TrimSpace(email) == "" {
		return
	}
	prop := ical.NewProp(ical.PropOrganizer)
	name = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(name, "\r", ""), "\n", ""))
	if name != "" {
		prop.Params.Set(ical.ParamCommonName, name)
	}
	prop.Value = "mailto:" + strings.TrimSpace(email)
	comp.Props.Set(prop)
}

func applyEventAttendees(comp *ical.Component, attendees []string) {
	if comp == nil {
		return
	}
	comp.Props.Del(ical.PropAttendee)
	for _, email := range attendees {
		prop := ical.NewProp(ical.PropAttendee)
		prop.Params.Set(ical.ParamParticipationStatus, "NEEDS-ACTION")
		prop.Params.Set(ical.ParamRole, "REQ-PARTICIPANT")
		prop.Params.Set("RSVP", "TRUE")
		prop.Value = "mailto:" + email
		comp.Props.Add(prop)
	}
}

func validateEventInput(in *EventInput) (string, string, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	in.Location = strings.TrimSpace(in.Location)
	if in.Title == "" {
		return "", "", pimInvalid("请填写事件标题")
	}
	if len([]rune(in.Title)) > 255 {
		return "", "", pimInvalid("事件标题过长（最多 255 个字符）")
	}
	if len([]rune(in.Description)) > 20000 {
		return "", "", pimInvalid("描述过长（最多 20000 个字符）")
	}
	if len([]rune(in.Location)) > 255 {
		return "", "", pimInvalid("地点过长（最多 255 个字符）")
	}
	startRaw, startAllDay, err := parseAPIDate(in.Start)
	if err != nil {
		return "", "", pimInvalid("开始时间格式无效")
	}
	if in.AllDay && !startAllDay {
		return "", "", pimInvalid("全天事件的开始时间必须是日期")
	}
	if !in.AllDay && startAllDay {
		return "", "", pimInvalid("请为定时事件选择具体的开始时间")
	}
	if in.End == "" {
		if in.AllDay {
			in.End = startRaw.Add(24 * time.Hour).Format("2006-01-02")
		} else {
			in.End = startRaw.Add(time.Hour).Format(time.RFC3339)
		}
	}
	endRaw, endAllDay, err := parseAPIDate(in.End)
	if err != nil {
		return "", "", pimInvalid("结束时间格式无效")
	}
	if in.AllDay && !endAllDay {
		return "", "", pimInvalid("全天事件的结束时间必须是日期")
	}
	if !in.AllDay && endAllDay {
		return "", "", pimInvalid("请为定时事件选择具体的结束时间")
	}
	if !endRaw.After(startRaw) {
		return "", "", pimInvalid("结束时间必须晚于开始时间")
	}
	if in.AllDay {
		in.Start = startRaw.Format("2006-01-02")
		in.End = endRaw.Format("2006-01-02")
	} else {
		in.Start = startRaw.Format(time.RFC3339)
		in.End = endRaw.Format(time.RFC3339)
	}
	rrule, err := validateRRule(in.RRule)
	if err != nil {
		return "", "", pimInvalid("重复规则无效: %v", err)
	}
	in.RRule = rrule
	return in.Start, in.End, nil
}

func applyEventInput(comp *ical.Component, in EventInput) error {
	comp.Props.Del(ical.PropDuration)
	if err := setICalDateOrDateTime(comp, ical.PropDateTimeStart, in.Start, in.AllDay); err != nil {
		return err
	}
	if err := setICalDateOrDateTime(comp, ical.PropDateTimeEnd, in.End, in.AllDay); err != nil {
		return err
	}
	setOrDeleteTextProp(comp, ical.PropSummary, in.Title)
	setOrDeleteTextProp(comp, ical.PropDescription, in.Description)
	setOrDeleteTextProp(comp, ical.PropLocation, in.Location)
	if in.RRule == "" {
		comp.Props.Del(ical.PropRecurrenceRule)
	} else {
		prop := ical.NewProp(ical.PropRecurrenceRule)
		prop.Value = in.RRule
		comp.Props.Set(prop)
	}
	return nil
}

func buildCalendarWithComponent(comp *ical.Component) *ical.Calendar {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, pimProdID)
	cal.Children = []*ical.Component{comp}
	return cal
}

// ListEventOccurrences 返回时间范围内的事件实例（含重复事件展开）。
func (s *PIMService) ListEventOccurrences(userID uint, rangeStart, rangeEnd time.Time) ([]EventOccurrence, error) {
	coll, err := s.defaultCollection(userID, db.DavKindCalendar)
	if err != nil {
		return nil, err
	}
	resources, err := s.stores.Dav.ListResources(coll.ID)
	if err != nil {
		return nil, err
	}
	loc := time.UTC
	out := make([]EventOccurrence, 0)
	const maxOccurrences = 2000
	for i := range resources {
		res := &resources[i]
		cal, err := decodeCalendarResource(res)
		if err != nil {
			log.Printf("pim: 解析日历资源 %d 失败: %v", res.ID, err)
			continue
		}
		master := findMasterComponent(cal, ical.CompEvent)
		if master == nil {
			continue
		}
		overrides := make(map[int64]*ical.Component)
		for _, child := range cal.Children {
			if !strings.EqualFold(child.Name, ical.CompEvent) {
				continue
			}
			rid := child.Props.Get("RECURRENCE-ID")
			if rid == nil {
				continue
			}
			if _, _, t, err := formatPropTime(rid, loc); err == nil && !t.IsZero() {
				overrides[t.Unix()] = child
			}
		}
		title, _ := master.Props.Text(ical.PropSummary)
		desc, _ := master.Props.Text(ical.PropDescription)
		location, _ := master.Props.Text(ical.PropLocation)
		startStr, allDay, startT, err := formatPropTime(master.Props.Get(ical.PropDateTimeStart), loc)
		if err != nil || startStr == "" {
			continue
		}
		endProp := master.Props.Get(ical.PropDateTimeEnd)
		var endT time.Time
		if endProp != nil {
			if _, _, t, e := formatPropTime(endProp, loc); e == nil {
				endT = t
			}
		}
		if endT.IsZero() {
			if durProp := master.Props.Get(ical.PropDuration); durProp != nil {
				if dur, e := durProp.Duration(); e == nil {
					endT = startT.Add(dur)
				}
			}
		}
		if endT.IsZero() {
			if allDay {
				endT = startT.Add(24 * time.Hour)
			} else {
				endT = startT
			}
		}
		duration := endT.Sub(startT)
		if duration < 0 {
			duration = 0
		}
		rrule := ""
		if rp := master.Props.Get(ical.PropRecurrenceRule); rp != nil {
			rrule = rp.Value
		}
		appendOccurrence := func(occStart, occEnd time.Time, comp *ical.Component, recurring bool) {
			if len(out) >= maxOccurrences {
				return
			}
			tStr, dStr, lStr := title, desc, location
			if comp != nil && comp != master {
				if v, _ := comp.Props.Text(ical.PropSummary); v != "" {
					tStr = v
				}
				if v, _ := comp.Props.Text(ical.PropDescription); v != "" {
					dStr = v
				}
				if v, _ := comp.Props.Text(ical.PropLocation); v != "" {
					lStr = v
				}
			}
			startOut, endOut := formatOccurrenceRange(occStart, occEnd, allDay)
			id := strconv.FormatUint(uint64(res.ID), 10)
			occKey := ""
			if recurring {
				occKey = occStart.UTC().Format(time.RFC3339)
				id = fmt.Sprintf("%d_%d", res.ID, occStart.Unix())
			}
			out = append(out, EventOccurrence{
				ID:              id,
				ResourceID:      res.ID,
				Title:           tStr,
				Description:     dStr,
				Location:        lStr,
				Start:           startOut,
				End:             endOut,
				AllDay:          allDay,
				RRule:           rrule,
				Recurring:       recurring,
				OccurrenceStart: occKey,
			})
		}

		if rrule == "" {
			if eventOverlaps(startT, endT, rangeStart, rangeEnd) {
				appendOccurrence(startT, endT, master, false)
			}
			continue
		}
		rset, err := master.RecurrenceSet(loc)
		if err != nil || rset == nil {
			if eventOverlaps(startT, endT, rangeStart, rangeEnd) {
				appendOccurrence(startT, endT, master, false)
			}
			continue
		}
		// 查询范围向开始前扩展一个事件时长，覆盖跨范围边界的实例。
		queryStart := rangeStart.Add(-duration)
		starts := rset.Between(queryStart, rangeEnd, true)
		for _, occStart := range starts {
			occStart = occStart.UTC()
			occEnd := occStart.Add(duration)
			if !eventOverlaps(occStart, occEnd, rangeStart, rangeEnd) {
				continue
			}
			if override, ok := overrides[occStart.Unix()]; ok {
				// 用 override 的时间/标题替换该实例
				startStr2, _, ovStart, err := formatPropTime(override.Props.Get(ical.PropDateTimeStart), loc)
				if err == nil && startStr2 != "" {
					ovEnd := ovStart.Add(duration)
					if ev := override.Props.Get(ical.PropDateTimeEnd); ev != nil {
						if _, _, t, e := formatPropTime(ev, loc); e == nil {
							ovEnd = t
						}
					}
					occStart, occEnd = ovStart, ovEnd
				}
				appendOccurrence(occStart, occEnd, override, true)
				continue
			}
			appendOccurrence(occStart, occEnd, master, true)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Start < out[j].Start
	})
	return out, nil
}

func formatOccurrenceRange(start, end time.Time, allDay bool) (string, string) {
	if allDay {
		s := formatICalDateOnly(start)
		e := formatICalDateOnly(end)
		if e == s || e < s {
			e = start.Add(24 * time.Hour).Format("2006-01-02")
		}
		return s, e
	}
	return start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339)
}

func eventOverlaps(start, end, rangeStart, rangeEnd time.Time) bool {
	if end.Before(start) {
		end = start
	}
	if rangeEnd.IsZero() {
		return !end.Before(rangeStart)
	}
	if end.Equal(start) {
		return !start.Before(rangeStart) && start.Before(rangeEnd)
	}
	return start.Before(rangeEnd) && end.After(rangeStart)
}

// GetEvent 获取事件详情（按资源 ID）。
func (s *PIMService) GetEvent(userID, id uint) (*EventDTO, error) {
	res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindCalendar, id)
	if err != nil {
		return nil, err
	}
	if coll.Name != pimDefaultCollection {
		return nil, store.ErrDavNotFound
	}
	cal, err := decodeCalendarResource(res)
	if err != nil {
		return nil, err
	}
	comp := findMasterComponent(cal, ical.CompEvent)
	if comp == nil {
		return nil, store.ErrDavNotFound
	}
	dto := eventToDTO(res, cal, comp)
	return &dto, nil
}

// CreateEvent 新建事件。
func (s *PIMService) CreateEvent(userID uint, in EventInput) (*EventDTO, error) {
	if _, _, err := validateEventInput(&in); err != nil {
		return nil, err
	}
	organizer := ""
	if strings.TrimSpace(in.OrganizerEmail) != "" {
		normalized, err := normalizeEventEmail(in.OrganizerEmail)
		if err != nil {
			return nil, pimInvalid("组织者邮箱格式无效")
		}
		organizer = normalized
	}
	attendees, err := normalizeEventAttendees(in.Attendees, organizer)
	if err != nil {
		return nil, err
	}
	if _, err := s.defaultCollection(userID, db.DavKindCalendar); err != nil {
		return nil, err
	}
	uid := uuid.NewString()
	event := ical.NewEvent()
	event.Props.SetText(ical.PropUID, uid)
	event.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	seqProp := ical.NewProp(ical.PropSequence)
	seqProp.Value = "0"
	event.Props.Set(seqProp)
	if organizer != "" {
		setEventOrganizer(event.Component, organizer, in.OrganizerName)
	}
	applyEventAttendees(event.Component, attendees)
	if err := applyEventInput(event.Component, in); err != nil {
		return nil, pimInvalid("事件数据无效")
	}
	cal := buildCalendarWithComponent(event.Component)
	data, err := encodeCalendarString(cal)
	if err != nil {
		return nil, pimInvalid("生成日历数据失败: %v", err)
	}
	if int64(len(data)) > maxDavResourceSize {
		return nil, pimInvalid("事件数据过大")
	}
	resourceName := uid + "." + ical.Extension
	res, err := s.stores.Dav.PutResource(store.DavPutInput{
		UserID:       userID,
		Kind:         db.DavKindCalendar,
		Collection:   pimDefaultCollection,
		ResourceName: resourceName,
		UID:          uid,
		ETag:         contentETag([]byte(data)),
		ContentType:  ical.MIMEType,
		Data:         data,
	})
	if err != nil {
		return nil, err
	}
	dto := eventToDTO(res, cal, event.Component)
	dto.UID = uid
	return &dto, nil
}

// UpdateEvent 更新事件（保留未知属性和 VALARM 等子组件）。
func (s *PIMService) UpdateEvent(userID, id uint, in EventInput) (*EventDTO, error) {
	if _, _, err := validateEventInput(&in); err != nil {
		return nil, err
	}
	res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindCalendar, id)
	if err != nil {
		return nil, err
	}
	if coll.Name != pimDefaultCollection {
		return nil, store.ErrDavNotFound
	}
	cal, err := decodeCalendarResource(res)
	if err != nil {
		return nil, err
	}
	comp := findMasterComponent(cal, ical.CompEvent)
	if comp == nil {
		return nil, store.ErrDavNotFound
	}
	uid := res.UID
	if uid == "" {
		uid, _ = comp.Props.Text(ical.PropUID)
	}
	if uid == "" {
		uid = uuid.NewString()
	}
	comp.Props.SetText(ical.PropUID, uid)

	currentMailbox := ""
	if strings.TrimSpace(in.OrganizerEmail) != "" {
		if normalized, err := normalizeEventEmail(in.OrganizerEmail); err == nil {
			currentMailbox = normalized
		}
	}
	existingOrganizer := eventOrganizerEmail(comp)
	if existingOrganizer == "" && currentMailbox != "" {
		setEventOrganizer(comp, currentMailbox, in.OrganizerName)
		existingOrganizer = currentMailbox
	}
	isOrganizer := existingOrganizer == "" || (currentMailbox != "" && strings.EqualFold(existingOrganizer, currentMailbox))
	organizerForAttendees := existingOrganizer
	if organizerForAttendees == "" {
		organizerForAttendees = currentMailbox
	}
	// Attendees == nil 表示调用方未携带受邀人字段（如拖拽调整时间），保留原值。
	if isOrganizer && in.Attendees != nil {
		attendees, err := normalizeEventAttendees(in.Attendees, organizerForAttendees)
		if err != nil {
			return nil, err
		}
		applyEventAttendees(comp, attendees)
	}
	if err := applyEventInput(comp, in); err != nil {
		return nil, pimInvalid("事件数据无效")
	}
	comp.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	seqProp := ical.NewProp(ical.PropSequence)
	seqProp.Value = strconv.Itoa(eventSequence(comp) + 1)
	comp.Props.Set(seqProp)
	data, err := encodeCalendarString(cal)
	if err != nil {
		return nil, pimInvalid("生成日历数据失败: %v", err)
	}
	if int64(len(data)) > maxDavResourceSize {
		return nil, pimInvalid("事件数据过大")
	}
	put := store.DavPutInput{
		UserID:       userID,
		Kind:         db.DavKindCalendar,
		Collection:   coll.Name,
		ResourceName: res.ResourceName,
		UID:          uid,
		ETag:         contentETag([]byte(data)),
		ContentType:  ical.MIMEType,
		Data:         data,
	}
	if in.ETag != "" {
		put.IfMatch = in.ETag
	}
	updated, err := s.stores.Dav.PutResource(put)
	if err != nil {
		return nil, err
	}
	dto := eventToDTO(updated, cal, comp)
	dto.UID = uid
	return &dto, nil
}

// DeleteEvent 删除事件。
func (s *PIMService) DeleteEvent(userID, id uint) error {
	res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindCalendar, id)
	if err != nil {
		return err
	}
	if coll.Name != pimDefaultCollection {
		return store.ErrDavNotFound
	}
	return s.stores.Dav.DeleteResource(userID, db.DavKindCalendar, coll.Name, res.ResourceName)
}

// ============================================================================
// 待办事项
// ============================================================================

// TodoInput 是新建 / 更新待办的请求体。
type TodoInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Start       string `json:"start"`
	Due         string `json:"due"`
	Priority    int    `json:"priority"`
	Completed   bool   `json:"completed"`
	ETag        string `json:"etag,omitempty"`
}

// TodoDTO 是返回给 WebUI 的待办结构。
type TodoDTO struct {
	ID              uint      `json:"id"`
	UID             string    `json:"uid"`
	ETag            string    `json:"etag"`
	Title           string    `json:"title"`
	Description     string    `json:"description"`
	Start           string    `json:"start"`
	Due             string    `json:"due"`
	Status          string    `json:"status"`
	PercentComplete int       `json:"percent_complete"`
	Priority        int       `json:"priority"`
	Completed       bool      `json:"completed"`
	CompletedAt     string    `json:"completed_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func todoToDTO(res *db.DavResource, comp *ical.Component) TodoDTO {
	loc := time.UTC
	title, _ := comp.Props.Text(ical.PropSummary)
	desc, _ := comp.Props.Text(ical.PropDescription)
	startStr, _, _, _ := formatPropTime(comp.Props.Get(ical.PropDateTimeStart), loc)
	dueStr, _, _, _ := formatPropTime(comp.Props.Get(ical.PropDue), loc)
	status := "NEEDS-ACTION"
	if prop := comp.Props.Get(ical.PropStatus); prop != nil {
		if text, err := prop.Text(); err == nil && strings.TrimSpace(text) != "" {
			status = strings.ToUpper(strings.TrimSpace(text))
		}
	}
	percent := 0
	if prop := comp.Props.Get(ical.PropPercentComplete); prop != nil {
		if v, err := prop.Int(); err == nil {
			percent = v
		}
	}
	priority := 0
	if prop := comp.Props.Get(ical.PropPriority); prop != nil {
		if v, err := prop.Int(); err == nil {
			priority = v
		}
	}
	completedAt := ""
	if prop := comp.Props.Get(ical.PropCompleted); prop != nil {
		if v, _, _, err := formatPropTime(prop, loc); err == nil {
			completedAt = v
		}
	}
	completed := status == "COMPLETED" || completedAt != "" || percent >= 100
	if completed && status == "NEEDS-ACTION" {
		status = "COMPLETED"
	}
	uid := res.UID
	if uid == "" {
		uid, _ = comp.Props.Text(ical.PropUID)
	}
	return TodoDTO{
		ID:              res.ID,
		UID:             uid,
		ETag:            res.ETag,
		Title:           title,
		Description:     desc,
		Start:           startStr,
		Due:             dueStr,
		Status:          status,
		PercentComplete: percent,
		Priority:        priority,
		Completed:       completed,
		CompletedAt:     completedAt,
		UpdatedAt:       res.UpdatedAt,
	}
}

func validateTodoInput(in *TodoInput) error {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	in.Start = strings.TrimSpace(in.Start)
	in.Due = strings.TrimSpace(in.Due)
	if in.Title == "" {
		return pimInvalid("请填写待办标题")
	}
	if len([]rune(in.Title)) > 255 {
		return pimInvalid("待办标题过长（最多 255 个字符）")
	}
	if len([]rune(in.Description)) > 20000 {
		return pimInvalid("描述过长（最多 20000 个字符）")
	}
	if in.Priority < 0 || in.Priority > 9 {
		return pimInvalid("优先级必须在 0 到 9 之间")
	}
	if in.Start != "" {
		t, allDay, err := parseAPIDate(in.Start)
		if err != nil {
			return pimInvalid("开始时间格式无效")
		}
		if allDay {
			in.Start = t.Format("2006-01-02")
		} else {
			in.Start = t.UTC().Format(time.RFC3339)
		}
	}
	if in.Due != "" {
		t, allDay, err := parseAPIDate(in.Due)
		if err != nil {
			return pimInvalid("截止时间格式无效")
		}
		if allDay {
			in.Due = t.Format("2006-01-02")
		} else {
			in.Due = t.UTC().Format(time.RFC3339)
		}
	}
	return nil
}

func setTodoDateProp(comp *ical.Component, name, raw string) error {
	if raw == "" {
		comp.Props.Del(name)
		return nil
	}
	t, allDay, err := parseAPIDate(raw)
	if err != nil {
		return err
	}
	prop := ical.NewProp(name)
	if allDay {
		prop.SetDate(t)
	} else {
		prop.SetDateTime(t.UTC())
	}
	comp.Props.Set(prop)
	return nil
}

func applyTodoInput(comp *ical.Component, in TodoInput) error {
	setOrDeleteTextProp(comp, ical.PropSummary, in.Title)
	setOrDeleteTextProp(comp, ical.PropDescription, in.Description)
	if err := setTodoDateProp(comp, ical.PropDateTimeStart, in.Start); err != nil {
		return err
	}
	if err := setTodoDateProp(comp, ical.PropDue, in.Due); err != nil {
		return err
	}
	if in.Priority > 0 {
		prop := ical.NewProp(ical.PropPriority)
		prop.Value = strconv.Itoa(in.Priority)
		comp.Props.Set(prop)
	} else {
		comp.Props.Del(ical.PropPriority)
	}
	if in.Completed {
		comp.Props.SetText(ical.PropStatus, "COMPLETED")
		comp.Props.SetDateTime(ical.PropCompleted, time.Now().UTC())
		percent := ical.NewProp(ical.PropPercentComplete)
		percent.Value = "100"
		comp.Props.Set(percent)
	} else {
		comp.Props.SetText(ical.PropStatus, "NEEDS-ACTION")
		comp.Props.Del(ical.PropCompleted)
		comp.Props.Del(ical.PropPercentComplete)
	}
	return nil
}

// ListTodos 返回待办列表（按到期时间排序，空到期排在最后）。
func (s *PIMService) ListTodos(userID uint, includeCompleted bool) ([]TodoDTO, error) {
	coll, err := s.defaultCollection(userID, db.DavKindCalendar)
	if err != nil {
		return nil, err
	}
	resources, err := s.stores.Dav.ListResources(coll.ID)
	if err != nil {
		return nil, err
	}
	out := make([]TodoDTO, 0)
	for i := range resources {
		res := &resources[i]
		cal, err := decodeCalendarResource(res)
		if err != nil {
			log.Printf("pim: 解析日历资源 %d 失败: %v", res.ID, err)
			continue
		}
		comp := findMasterComponent(cal, ical.CompToDo)
		if comp == nil {
			continue
		}
		dto := todoToDTO(res, comp)
		if !includeCompleted && dto.Completed {
			continue
		}
		out = append(out, dto)
	}
	sort.SliceStable(out, func(i, j int) bool {
		di, dj := out[i].Due, out[j].Due
		if di == dj {
			if out[i].Start == out[j].Start {
				return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
			}
			if out[i].Start == "" {
				return false
			}
			if out[j].Start == "" {
				return true
			}
			return out[i].Start < out[j].Start
		}
		if di == "" {
			return false
		}
		if dj == "" {
			return true
		}
		return di < dj
	})
	return out, nil
}

// GetTodo 获取待办详情。
func (s *PIMService) GetTodo(userID, id uint) (*TodoDTO, error) {
	res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindCalendar, id)
	if err != nil {
		return nil, err
	}
	if coll.Name != pimDefaultCollection {
		return nil, store.ErrDavNotFound
	}
	cal, err := decodeCalendarResource(res)
	if err != nil {
		return nil, err
	}
	comp := findMasterComponent(cal, ical.CompToDo)
	if comp == nil {
		return nil, store.ErrDavNotFound
	}
	dto := todoToDTO(res, comp)
	return &dto, nil
}

// CreateTodo 新建待办。
func (s *PIMService) CreateTodo(userID uint, in TodoInput) (*TodoDTO, error) {
	if err := validateTodoInput(&in); err != nil {
		return nil, err
	}
	if _, err := s.defaultCollection(userID, db.DavKindCalendar); err != nil {
		return nil, err
	}
	uid := uuid.NewString()
	todo := ical.NewComponent(ical.CompToDo)
	todo.Props.SetText(ical.PropUID, uid)
	todo.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	if err := applyTodoInput(todo, in); err != nil {
		return nil, pimInvalid("待办数据无效")
	}
	cal := buildCalendarWithComponent(todo)
	data, err := encodeCalendarString(cal)
	if err != nil {
		return nil, pimInvalid("生成待办数据失败: %v", err)
	}
	if int64(len(data)) > maxDavResourceSize {
		return nil, pimInvalid("待办数据过大")
	}
	resourceName := uid + "." + ical.Extension
	res, err := s.stores.Dav.PutResource(store.DavPutInput{
		UserID:       userID,
		Kind:         db.DavKindCalendar,
		Collection:   pimDefaultCollection,
		ResourceName: resourceName,
		UID:          uid,
		ETag:         contentETag([]byte(data)),
		ContentType:  ical.MIMEType,
		Data:         data,
	})
	if err != nil {
		return nil, err
	}
	dto := todoToDTO(res, todo)
	dto.UID = uid
	return &dto, nil
}

// UpdateTodo 更新待办。
func (s *PIMService) UpdateTodo(userID, id uint, in TodoInput) (*TodoDTO, error) {
	if err := validateTodoInput(&in); err != nil {
		return nil, err
	}
	res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindCalendar, id)
	if err != nil {
		return nil, err
	}
	if coll.Name != pimDefaultCollection {
		return nil, store.ErrDavNotFound
	}
	cal, err := decodeCalendarResource(res)
	if err != nil {
		return nil, err
	}
	comp := findMasterComponent(cal, ical.CompToDo)
	if comp == nil {
		return nil, store.ErrDavNotFound
	}
	uid := res.UID
	if uid == "" {
		uid, _ = comp.Props.Text(ical.PropUID)
	}
	if uid == "" {
		uid = uuid.NewString()
	}
	comp.Props.SetText(ical.PropUID, uid)
	if err := applyTodoInput(comp, in); err != nil {
		return nil, pimInvalid("待办数据无效")
	}
	if comp.Props.Get(ical.PropDateTimeStamp) == nil {
		comp.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	}
	data, err := encodeCalendarString(cal)
	if err != nil {
		return nil, pimInvalid("生成待办数据失败: %v", err)
	}
	if int64(len(data)) > maxDavResourceSize {
		return nil, pimInvalid("待办数据过大")
	}
	put := store.DavPutInput{
		UserID:       userID,
		Kind:         db.DavKindCalendar,
		Collection:   coll.Name,
		ResourceName: res.ResourceName,
		UID:          uid,
		ETag:         contentETag([]byte(data)),
		ContentType:  ical.MIMEType,
		Data:         data,
	}
	if in.ETag != "" {
		put.IfMatch = in.ETag
	}
	updated, err := s.stores.Dav.PutResource(put)
	if err != nil {
		return nil, err
	}
	dto := todoToDTO(updated, comp)
	dto.UID = uid
	return &dto, nil
}

// DeleteTodo 删除待办。
func (s *PIMService) DeleteTodo(userID, id uint) error {
	res, coll, err := s.stores.Dav.GetResourceByID(userID, db.DavKindCalendar, id)
	if err != nil {
		return err
	}
	if coll.Name != pimDefaultCollection {
		return store.ErrDavNotFound
	}
	return s.stores.Dav.DeleteResource(userID, db.DavKindCalendar, coll.Name, res.ResourceName)
}
