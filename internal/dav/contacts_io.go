package dav

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/emersion/go-vcard"
	"github.com/google/uuid"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	maxContactImportBytes  = 10 * 1024 * 1024
	maxContactImportItems  = 5000
	maxContactImportErrors = 50
)

// ContactConflictError 表示联系人重复冲突（HTTP 409）。
type ContactConflictError struct {
	Key  string
	Args []interface{}
}

func (e *ContactConflictError) Error() string { return e.Key }

// ContactImportResult 是通讯录导入结果统计。
type ContactImportResult struct {
	Total    int      `json:"total"`
	Imported int      `json:"imported"`
	Merged   int      `json:"merged"`
	Skipped  int      `json:"skipped"`
	Failed   int      `json:"failed"`
	Errors   []string `json:"errors"`
}

// ContactDedupeResult 是通讯录自动去重结果。
type ContactDedupeResult struct {
	Groups    int `json:"groups"`
	Removed   int `json:"removed"`
	Remaining int `json:"remaining"`
}

type contactKeySet struct {
	emails map[string]struct{}
	phones map[string]struct{}
	name   string
}

func normalizeContactEmail(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func normalizeContactPhone(value string) string {
	var sb strings.Builder
	for _, r := range value {
		if r >= '0' && r <= '9' {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func normalizeContactName(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func keySetFromDTO(contact ContactDTO) contactKeySet {
	keys := contactKeySet{
		emails: make(map[string]struct{}),
		phones: make(map[string]struct{}),
	}
	for _, field := range contact.Emails {
		if key := normalizeContactEmail(field.Value); key != "" {
			keys.emails[key] = struct{}{}
		}
	}
	for _, field := range contact.Phones {
		if key := normalizeContactPhone(field.Value); key != "" {
			keys.phones[key] = struct{}{}
		}
	}
	fn := strings.TrimSpace(contact.FN)
	if fn == "" {
		fn = buildFallbackFN(contact)
	}
	keys.name = normalizeContactName(fn)
	return keys
}

func keySetFromInput(in ContactInput) contactKeySet {
	keys := contactKeySet{
		emails: make(map[string]struct{}),
		phones: make(map[string]struct{}),
	}
	for _, field := range in.Emails {
		if key := normalizeContactEmail(field.Value); key != "" {
			keys.emails[key] = struct{}{}
		}
	}
	for _, field := range in.Phones {
		if key := normalizeContactPhone(field.Value); key != "" {
			keys.phones[key] = struct{}{}
		}
	}
	fn := strings.TrimSpace(in.FN)
	if fn == "" {
		nm := strings.TrimSpace(in.GivenName + " " + in.FamilyName)
		if nm != "" {
			fn = nm
		} else {
			fn = in.Nickname
		}
	}
	keys.name = normalizeContactName(fn)
	return keys
}

func keySetFromCard(card vcard.Card) contactKeySet {
	return keySetFromDTO(contactFromCard(card))
}

func contactKeysOverlap(a, b contactKeySet) bool {
	for key := range a.emails {
		if _, ok := b.emails[key]; ok {
			return true
		}
	}
	for key := range a.phones {
		if _, ok := b.phones[key]; ok {
			return true
		}
	}
	if len(a.emails) == 0 && len(a.phones) == 0 && len(b.emails) == 0 && len(b.phones) == 0 {
		return a.name != "" && a.name == b.name
	}
	return false
}

// checkDuplicateContact 检查默认通讯录中是否已存在相同联系人。
func (s *PIMService) checkDuplicateContact(userID uint, in ContactInput, excludeID uint) error {
	keys := keySetFromInput(in)
	if len(keys.emails) == 0 && len(keys.phones) == 0 && keys.name == "" {
		return nil
	}
	_, resources, err := s.listContactResources(userID, AddressBookDefault)
	if err != nil {
		return err
	}
	for i := range resources {
		res := &resources[i]
		if excludeID != 0 && res.ID == excludeID {
			continue
		}
		card, err := decodeVCardResource(res)
		if err != nil {
			continue
		}
		existing := contactFromCard(card)
		if contactKeysOverlap(keys, keySetFromDTO(existing)) {
			name := existing.FN
			if name == "" {
				name = existing.UID
			}
			return &ContactConflictError{
				Key:  "已存在相同邮箱或电话的联系人：%s",
				Args: []interface{}{name},
			}
		}
	}
	return nil
}

func cloneVCardField(field *vcard.Field) *vcard.Field {
	if field == nil {
		return nil
	}
	params := make(vcard.Params, len(field.Params))
	for k, values := range field.Params {
		params[k] = append([]string(nil), values...)
	}
	return &vcard.Field{Value: field.Value, Params: params, Group: field.Group}
}

// mergeVCardInto 把 extra 中缺失或额外的信息合并进 base，返回是否有变化。
func mergeVCardInto(base, extra vcard.Card) bool {
	changed := false
	for _, key := range []string{
		vcard.FieldFormattedName, vcard.FieldNickname, vcard.FieldOrganization,
		vcard.FieldTitle, vcard.FieldBirthday, vcard.FieldURL, vcard.FieldNote,
	} {
		if base.Value(key) == "" && extra.Value(key) != "" {
			base.Set(key, cloneVCardField(extra.Get(key)))
			changed = true
		}
	}
	if base.Get(vcard.FieldName) == nil && extra.Get(vcard.FieldName) != nil {
		base.Set(vcard.FieldName, cloneVCardField(extra.Get(vcard.FieldName)))
		changed = true
	}
	if base.Get(vcard.FieldAddress) == nil && extra.Get(vcard.FieldAddress) != nil {
		base.Set(vcard.FieldAddress, cloneVCardField(extra.Get(vcard.FieldAddress)))
		changed = true
	}
	if base.Get(vcard.FieldPhoto) == nil && extra.Get(vcard.FieldPhoto) != nil {
		base.Set(vcard.FieldPhoto, cloneVCardField(extra.Get(vcard.FieldPhoto)))
		changed = true
	}
	baseEmails := make(map[string]struct{})
	for _, field := range base[vcard.FieldEmail] {
		if key := normalizeContactEmail(field.Value); key != "" {
			baseEmails[key] = struct{}{}
		}
	}
	for _, field := range extra[vcard.FieldEmail] {
		key := normalizeContactEmail(field.Value)
		if key == "" {
			continue
		}
		if _, exists := baseEmails[key]; exists {
			continue
		}
		base.Add(vcard.FieldEmail, cloneVCardField(field))
		baseEmails[key] = struct{}{}
		changed = true
	}
	basePhones := make(map[string]struct{})
	for _, field := range base[vcard.FieldTelephone] {
		if key := normalizeContactPhone(field.Value); key != "" {
			basePhones[key] = struct{}{}
		}
	}
	for _, field := range extra[vcard.FieldTelephone] {
		key := normalizeContactPhone(field.Value)
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(field.Value))
		}
		if key == "" {
			continue
		}
		if _, exists := basePhones[key]; exists {
			continue
		}
		base.Add(vcard.FieldTelephone, cloneVCardField(field))
		basePhones[key] = struct{}{}
		changed = true
	}
	return changed
}

func contactInputFromDTO(contact ContactDTO) ContactInput {
	in := ContactInput{
		FN:           contact.FN,
		FamilyName:   contact.FamilyName,
		GivenName:    contact.GivenName,
		Nickname:     contact.Nickname,
		Emails:       append([]ContactField(nil), contact.Emails...),
		Phones:       append([]ContactField(nil), contact.Phones...),
		Organization: contact.Organization,
		Title:        contact.Title,
		Address:      contact.Address,
		Birthday:     contact.Birthday,
		URL:          contact.URL,
		Note:         contact.Note,
	}
	if contact.Photo != "" {
		photo := contact.Photo
		in.Photo = &photo
	}
	return in
}

// ============================================================================
// 导出
// ============================================================================

// ExportContactsVCard 导出指定通讯录的 vCard 文本（多张卡片拼接）。
func (s *PIMService) ExportContactsVCard(userID uint, book string) ([]byte, error) {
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
	type exportCard struct {
		name string
		data string
	}
	cards := make([]exportCard, 0, len(resources))
	for i := range resources {
		card, err := decodeVCardResource(&resources[i])
		if err != nil {
			continue
		}
		data, err := encodeVCardString(card)
		if err != nil {
			return nil, err
		}
		cards = append(cards, exportCard{name: strings.ToLower(contactFromCard(card).FN), data: data})
	}
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].name == cards[j].name {
			return cards[i].data < cards[j].data
		}
		return cards[i].name < cards[j].name
	})
	var sb strings.Builder
	for _, item := range cards {
		sb.WriteString(item.data)
	}
	return []byte(sb.String()), nil
}

func formatContactAddressForCSV(addr ContactAddress) string {
	parts := []string{
		strings.TrimSpace(addr.Street),
		strings.TrimSpace(addr.City),
		strings.TrimSpace(addr.Region),
		strings.TrimSpace(addr.PostalCode),
		strings.TrimSpace(addr.Country),
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return strings.Join(out, ", ")
}

func joinContactFields(fields []ContactField) string {
	values := make([]string, 0, len(fields))
	for _, field := range fields {
		if v := strings.TrimSpace(field.Value); v != "" {
			values = append(values, v)
		}
	}
	return strings.Join(values, ";")
}

// ExportContactsCSV 导出指定通讯录的 CSV（带 UTF-8 BOM）。
func (s *PIMService) ExportContactsCSV(userID uint, book string) ([]byte, error) {
	contacts, err := s.ListContactsInBook(userID, book, "")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	writer := csv.NewWriter(&buf)
	header := []string{"姓名", "姓", "名", "昵称", "邮箱", "电话", "公司", "职位", "地址", "生日", "网址", "备注"}
	if err := writer.Write(header); err != nil {
		return nil, err
	}
	for _, contact := range contacts {
		row := []string{
			contact.FN,
			contact.FamilyName,
			contact.GivenName,
			contact.Nickname,
			joinContactFields(contact.Emails),
			joinContactFields(contact.Phones),
			contact.Organization,
			contact.Title,
			formatContactAddressForCSV(contact.Address),
			contact.Birthday,
			contact.URL,
			contact.Note,
		}
		if err := writer.Write(row); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ============================================================================
// 导入
// ============================================================================

type contactImportEntry struct {
	res  *db.DavResource
	card vcard.Card
	keys contactKeySet
}

type contactImportContext struct {
	svc           *PIMService
	userID        uint
	collection    string
	entries       []*contactImportEntry
	emailIndex    map[string]int
	phoneIndex    map[string]int
	nameIndex     map[string]int
	resourceNames map[string]bool
	result        *ContactImportResult
}

func (ctx *contactImportContext) addError(format string, args ...interface{}) {
	if len(ctx.result.Errors) >= maxContactImportErrors {
		return
	}
	ctx.result.Errors = append(ctx.result.Errors, fmt.Sprintf(format, args...))
}

func (ctx *contactImportContext) indexEntry(idx int) {
	entry := ctx.entries[idx]
	for key := range entry.keys.emails {
		if _, ok := ctx.emailIndex[key]; !ok {
			ctx.emailIndex[key] = idx
		}
	}
	for key := range entry.keys.phones {
		if _, ok := ctx.phoneIndex[key]; !ok {
			ctx.phoneIndex[key] = idx
		}
	}
	if len(entry.keys.emails) == 0 && len(entry.keys.phones) == 0 && entry.keys.name != "" {
		if _, ok := ctx.nameIndex[entry.keys.name]; !ok {
			ctx.nameIndex[entry.keys.name] = idx
		}
	}
}

func (ctx *contactImportContext) findDuplicate(keys contactKeySet) int {
	for key := range keys.emails {
		if idx, ok := ctx.emailIndex[key]; ok {
			return idx
		}
	}
	for key := range keys.phones {
		if idx, ok := ctx.phoneIndex[key]; ok {
			return idx
		}
	}
	if len(keys.emails) == 0 && len(keys.phones) == 0 && keys.name != "" {
		if idx, ok := ctx.nameIndex[keys.name]; ok {
			return idx
		}
	}
	return -1
}

func (ctx *contactImportContext) loadExisting() error {
	coll, resources, err := ctx.svc.listContactResources(ctx.userID, AddressBookDefault)
	if err != nil {
		return err
	}
	ctx.collection = coll.Name
	for i := range resources {
		res := &resources[i]
		card, err := decodeVCardResource(res)
		if err != nil {
			continue
		}
		entry := &contactImportEntry{res: res, card: card, keys: keySetFromCard(card)}
		ctx.entries = append(ctx.entries, entry)
		ctx.resourceNames[res.ResourceName] = true
		ctx.indexEntry(len(ctx.entries) - 1)
	}
	return nil
}

func (ctx *contactImportContext) persistCard(res *db.DavResource, resourceName, uid string, card vcard.Card) (*db.DavResource, error) {
	data, err := encodeVCardString(card)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxDavResourceSize {
		return nil, pimInvalid("联系人数据过大")
	}
	if res != nil && data == res.Data {
		return res, nil
	}
	return ctx.svc.stores.Dav.PutResource(store.DavPutInput{
		UserID:       ctx.userID,
		Kind:         db.DavKindAddressBook,
		Collection:   ctx.collection,
		ResourceName: resourceName,
		UID:          uid,
		ETag:         contentETag([]byte(data)),
		ContentType:  vcard.MIMEType,
		Data:         data,
	})
}

// importCard 校验、规范化单张 vCard 并按邮箱/电话/姓名自动去重合并或新增。
func (ctx *contactImportContext) importCard(card vcard.Card, label string) error {
	dto := contactFromCard(card)
	in := contactInputFromDTO(dto)
	if strings.TrimSpace(in.FN) == "" && len(in.Emails) > 0 {
		in.FN = strings.TrimSpace(in.Emails[0].Value)
	}
	if err := validateContactInput(&in); err != nil {
		return err
	}
	if card.Value(vcard.FieldVersion) == "" {
		card.SetValue(vcard.FieldVersion, "4.0")
	}
	applyContactInput(card, in)
	uid := strings.TrimSpace(card.Value(vcard.FieldUID))
	if uid == "" {
		uid = uuid.NewString()
		card.SetValue(vcard.FieldUID, uid)
	}
	keys := keySetFromCard(card)
	if dupIdx := ctx.findDuplicate(keys); dupIdx >= 0 {
		entry := ctx.entries[dupIdx]
		changed := mergeVCardInto(entry.card, card)
		if !changed {
			ctx.result.Skipped++
			return nil
		}
		if entry.card.Value(vcard.FieldVersion) == "" {
			entry.card.SetValue(vcard.FieldVersion, "4.0")
		}
		if entry.card.Value(vcard.FieldUID) == "" {
			entry.card.SetValue(vcard.FieldUID, entry.res.UID)
		}
		updated, err := ctx.persistCard(entry.res, entry.res.ResourceName, entry.res.UID, entry.card)
		if err != nil {
			return err
		}
		entry.res = updated
		entry.keys = keySetFromCard(entry.card)
		ctx.indexEntry(dupIdx)
		ctx.result.Merged++
		return nil
	}

	resourceName := uid + "." + vcard.Extension
	for ctx.resourceNames[resourceName] {
		uid = uuid.NewString()
		card.SetValue(vcard.FieldUID, uid)
		resourceName = uid + "." + vcard.Extension
	}
	created, err := ctx.persistCard(nil, resourceName, uid, card)
	if err != nil {
		return err
	}
	entry := &contactImportEntry{res: created, card: card, keys: keys}
	ctx.entries = append(ctx.entries, entry)
	ctx.resourceNames[resourceName] = true
	ctx.indexEntry(len(ctx.entries) - 1)
	ctx.result.Imported++
	return nil
}

// ImportContacts 导入 vCard 或 CSV 文件，自动按重复规则合并/跳过。
func (s *PIMService) ImportContacts(userID uint, data []byte, format string) (*ContactImportResult, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, pimInvalid("导入文件为空")
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		upper := strings.ToUpper(string(data[:minInt(len(data), 4096)]))
		if strings.Contains(upper, "BEGIN:VCARD") {
			format = "vcard"
		} else {
			format = "csv"
		}
	}

	result := &ContactImportResult{Errors: make([]string, 0)}
	ctx := &contactImportContext{
		svc:           s,
		userID:        userID,
		emailIndex:    make(map[string]int),
		phoneIndex:    make(map[string]int),
		nameIndex:     make(map[string]int),
		resourceNames: make(map[string]bool),
		result:        result,
	}
	if err := ctx.loadExisting(); err != nil {
		return nil, err
	}

	switch format {
	case "vcard", "vcf":
		if err := ctx.importVCards(data); err != nil {
			return nil, err
		}
	case "csv":
		if err := ctx.importCSV(data); err != nil {
			return nil, err
		}
	default:
		return nil, pimInvalid("不支持的导入文件格式")
	}
	return result, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (ctx *contactImportContext) importVCards(data []byte) error {
	dec := vcard.NewDecoder(bytes.NewReader(data))
	attempts := 0
	for {
		attempts++
		if attempts > maxContactImportItems*2+10 {
			break
		}
		card, err := dec.Decode()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			ctx.result.Total++
			ctx.result.Failed++
			ctx.addError("第 %d 个 vCard：解析失败（%v）", ctx.result.Total, err)
			continue
		}
		if ctx.result.Total >= maxContactImportItems {
			ctx.addError("超过单次导入数量上限（%d 条），超出部分已忽略", maxContactImportItems)
			break
		}
		ctx.result.Total++
		label := fmt.Sprintf("第 %d 个 vCard", ctx.result.Total)
		if err := ctx.importCard(card, label); err != nil {
			ctx.result.Failed++
			ctx.addError("%s：%s", label, err.Error())
		}
	}
	return nil
}

func decodeCSVText(data []byte) ([]byte, error) {
	if utf8.Valid(data) {
		return data, nil
	}
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(decoded) {
		return nil, errors.New("不支持的文本编码")
	}
	return decoded, nil
}

func normalizeCSVHeader(value string) string {
	value = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(value, "\ufeff")))
	replacer := strings.NewReplacer(" ", "", "_", "", "-", "", "\t", "")
	return replacer.Replace(value)
}

func csvHeaderField(value string) string {
	switch normalizeCSVHeader(value) {
	case "姓名", "名称", "显示名称", "显示名", "fn", "name", "displayname", "fullname":
		return "fn"
	case "姓", "家族", "familyname", "lastname", "family", "last":
		return "family_name"
	case "名", "givenname", "firstname", "first", "given":
		return "given_name"
	case "昵称", "nickname", "nick":
		return "nickname"
	case "邮箱", "邮箱地址", "电子邮箱", "email", "emails", "mail":
		return "emails"
	case "电话", "手机", "电话号码", "手机号", "phone", "phones", "tel", "mobile":
		return "phones"
	case "公司", "单位", "组织", "company", "organization", "org":
		return "organization"
	case "职位", "职务", "title", "jobtitle", "position":
		return "title"
	case "地址", "address":
		return "address"
	case "街道", "street", "streetaddress":
		return "street"
	case "城市", "city", "locality":
		return "city"
	case "省", "州", "省/州", "region", "state", "province":
		return "region"
	case "邮编", "邮政编码", "postalcode", "postcode", "zip":
		return "postal_code"
	case "国家", "国家/地区", "country":
		return "country"
	case "生日", "birthday", "bday":
		return "birthday"
	case "网址", "网站", "url", "website", "web":
		return "url"
	case "备注", "注释", "note", "notes", "remark":
		return "note"
	default:
		return ""
	}
}

func splitCSVValues(value string) []string {
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == ';' || r == ',' || r == '\n' || r == '\r'
	})
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool)
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key := strings.ToLower(part)
		if strings.HasPrefix(key, "mailto:") {
			part = strings.TrimSpace(part[len("mailto:"):])
			key = strings.ToLower(part)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, part)
	}
	return out
}

func (ctx *contactImportContext) importCSV(data []byte) error {
	text, err := decodeCSVText(data)
	if err != nil {
		return pimInvalid("CSV 文件编码无法识别（请使用 UTF-8 或 GBK）")
	}
	reader := csv.NewReader(bytes.NewReader(text))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil {
		return pimInvalid("CSV 解析失败：%v", err)
	}
	if len(records) == 0 {
		return pimInvalid("CSV 文件为空")
	}
	headerMap := make(map[int]string)
	recognized := false
	for idx, header := range records[0] {
		field := csvHeaderField(header)
		if field != "" {
			headerMap[idx] = field
			recognized = true
		}
	}
	if !recognized {
		return pimInvalid("无法识别 CSV 表头，请使用姓名、邮箱、电话等列名")
	}

	for rowIndex, row := range records[1:] {
		nonEmpty := false
		for _, cell := range row {
			if strings.TrimSpace(cell) != "" {
				nonEmpty = true
				break
			}
		}
		if !nonEmpty {
			continue
		}
		if ctx.result.Total >= maxContactImportItems {
			ctx.addError("超过单次导入数量上限（%d 条），超出部分已忽略", maxContactImportItems)
			break
		}
		ctx.result.Total++
		rowNum := rowIndex + 2
		label := fmt.Sprintf("第 %d 行", rowNum)
		values := make(map[string]string)
		for col, field := range headerMap {
			if col < len(row) {
				values[field] = strings.TrimSpace(row[col])
			}
		}
		in := ContactInput{
			FN:           values["fn"],
			FamilyName:   values["family_name"],
			GivenName:    values["given_name"],
			Nickname:     values["nickname"],
			Organization: values["organization"],
			Title:        values["title"],
			Birthday:     values["birthday"],
			URL:          values["url"],
			Note:         values["note"],
			Address: ContactAddress{
				Street:     values["street"],
				City:       values["city"],
				Region:     values["region"],
				PostalCode: values["postal_code"],
				Country:    values["country"],
			},
		}
		if in.Address.Street == "" && values["address"] != "" {
			in.Address.Street = values["address"]
		}
		for _, email := range splitCSVValues(values["emails"]) {
			in.Emails = append(in.Emails, ContactField{Type: "work", Value: email})
		}
		for _, phone := range splitCSVValues(values["phones"]) {
			in.Phones = append(in.Phones, ContactField{Type: "mobile", Value: phone})
		}
		if strings.TrimSpace(in.FN) == "" && len(in.Emails) > 0 {
			in.FN = in.Emails[0].Value
		}
		if strings.TrimSpace(in.FN) == "" && strings.TrimSpace(in.GivenName+in.FamilyName+in.Nickname) == "" {
			ctx.result.Failed++
			ctx.addError("%s：缺少姓名和邮箱", label)
			continue
		}
		if err := validateContactInput(&in); err != nil {
			ctx.result.Failed++
			ctx.addError("%s：%s", label, err.Error())
			continue
		}
		card := make(vcard.Card)
		card.SetValue(vcard.FieldVersion, "4.0")
		card.SetValue(vcard.FieldUID, uuid.NewString())
		applyContactInput(card, in)
		if err := ctx.importCard(card, label); err != nil {
			ctx.result.Failed++
			ctx.addError("%s：%s", label, err.Error())
		}
	}
	return nil
}

// ============================================================================
// 自动去重（合并已有重复联系人）
// ============================================================================

func (s *PIMService) DeduplicateContacts(userID uint) (*ContactDedupeResult, error) {
	coll, resources, err := s.listContactResources(userID, AddressBookDefault)
	if err != nil {
		return nil, err
	}
	entries := make([]*contactImportEntry, 0, len(resources))
	for i := range resources {
		res := &resources[i]
		card, err := decodeVCardResource(res)
		if err != nil {
			continue
		}
		entries = append(entries, &contactImportEntry{res: res, card: card, keys: keySetFromCard(card)})
	}
	n := len(entries)
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}
	emailFirst := make(map[string]int)
	phoneFirst := make(map[string]int)
	nameFirst := make(map[string]int)
	for i, entry := range entries {
		for key := range entry.keys.emails {
			if j, ok := emailFirst[key]; ok {
				union(i, j)
			} else {
				emailFirst[key] = i
			}
		}
		for key := range entry.keys.phones {
			if j, ok := phoneFirst[key]; ok {
				union(i, j)
			} else {
				phoneFirst[key] = i
			}
		}
		if len(entry.keys.emails) == 0 && len(entry.keys.phones) == 0 && entry.keys.name != "" {
			if j, ok := nameFirst[entry.keys.name]; ok {
				union(i, j)
			} else {
				nameFirst[entry.keys.name] = i
			}
		}
	}
	groups := make(map[int][]int)
	for i := 0; i < n; i++ {
		root := find(i)
		groups[root] = append(groups[root], i)
	}

	result := &ContactDedupeResult{}
	for _, indices := range groups {
		if len(indices) < 2 {
			continue
		}
		sort.SliceStable(indices, func(i, j int) bool {
			return entries[indices[i]].res.ID < entries[indices[j]].res.ID
		})
		base := entries[indices[0]]
		changed := false
		removeNames := make([]string, 0, len(indices)-1)
		for _, idx := range indices[1:] {
			other := entries[idx]
			if mergeVCardInto(base.card, other.card) {
				changed = true
			}
			removeNames = append(removeNames, other.res.ResourceName)
		}
		if changed {
			if base.card.Value(vcard.FieldVersion) == "" {
				base.card.SetValue(vcard.FieldVersion, "4.0")
			}
			uid := base.res.UID
			if uid == "" {
				uid = base.card.Value(vcard.FieldUID)
			}
			if uid == "" {
				uid = uuid.NewString()
				base.card.SetValue(vcard.FieldUID, uid)
			}
			data, err := encodeVCardString(base.card)
			if err != nil {
				return nil, err
			}
			if data != base.res.Data {
				if _, err := s.stores.Dav.PutResource(store.DavPutInput{
					UserID:       userID,
					Kind:         db.DavKindAddressBook,
					Collection:   coll.Name,
					ResourceName: base.res.ResourceName,
					UID:          uid,
					ETag:         contentETag([]byte(data)),
					ContentType:  vcard.MIMEType,
					Data:         data,
				}); err != nil {
					return nil, err
				}
			}
		}
		if _, err := s.stores.Dav.DeleteResources(userID, db.DavKindAddressBook, coll.Name, removeNames); err != nil {
			return nil, err
		}
		result.Groups++
		result.Removed += len(removeNames)
	}
	result.Remaining = n - result.Removed
	return result, nil
}
