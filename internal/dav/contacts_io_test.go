package dav

import (
	"bytes"
	"encoding/csv"
	"errors"
	"strings"
	"testing"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func createTestUser(t *testing.T, stores *store.Stores, username string) *db.User {
	t.Helper()
	domain, err := stores.Domains.GetByName("lmve.net")
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	user := &db.User{Username: username, PasswordHash: string(hash), DomainID: domain.ID, IsActive: true}
	if err := stores.Users.Create(user); err != nil {
		t.Fatal(err)
	}
	loaded, err := stores.Users.GetByEmail(username + "@lmve.net")
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestPIMContactDuplicateChecksAndDedupe(t *testing.T) {
	_, stores, user := newDAVTestServer(t)
	svc := NewPIMService(stores)

	alice, err := svc.CreateContact(user.ID, ContactInput{
		FN:     "Alice",
		Emails: []ContactField{{Type: "work", Value: "alice@example.com"}},
		Phones: []ContactField{{Type: "mobile", Value: "+86 138-0000-0000"}},
		Note:   "original note",
	})
	if err != nil {
		t.Fatalf("CreateContact: %v", err)
	}

	// 创建重复邮箱（大小写不同）应冲突
	_, err = svc.CreateContact(user.ID, ContactInput{
		FN: "Alice 2", Emails: []ContactField{{Type: "work", Value: "ALICE@example.com"}},
	})
	var conflict *ContactConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("duplicate email err = %v, want ContactConflictError", err)
	}
	// 重复电话（格式不同）应冲突
	_, err = svc.CreateContact(user.ID, ContactInput{
		FN: "Alice 3", Phones: []ContactField{{Type: "mobile", Value: "8613800000000"}},
	})
	if !errors.As(err, &conflict) {
		t.Fatalf("duplicate phone err = %v, want ContactConflictError", err)
	}
	// 更新自己保持相同邮箱允许
	updated, err := svc.UpdateContact(user.ID, alice.ID, ContactInput{
		FN:     "Alice Updated",
		Emails: []ContactField{{Type: "work", Value: "alice@example.com"}},
		Phones: []ContactField{{Type: "mobile", Value: "+86 138-0000-0000"}},
		Note:   "original note",
		ETag:   alice.ETag,
	})
	if err != nil {
		t.Fatalf("self update should be allowed: %v", err)
	}
	// 更新成别人的邮箱应冲突
	bob, _ := svc.CreateContact(user.ID, ContactInput{FN: "Bob", Emails: []ContactField{{Type: "work", Value: "bob@example.com"}}})
	if _, err := svc.UpdateContact(user.ID, bob.ID, ContactInput{
		FN: "Bob", Emails: []ContactField{{Type: "work", Value: "alice@example.com"}}, ETag: bob.ETag,
	}); !errors.As(err, &conflict) {
		t.Fatalf("update to duplicate email err = %v, want conflict", err)
	}

	// 直接写入重复的旧数据，再执行一键去重
	coll, _ := svc.defaultCollection(user.ID, db.DavKindAddressBook)
	dupCard := "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:dup-alice\r\nFN:Dup Alice\r\nEMAIL;TYPE=home:ALICE@example.com\r\nTEL;TYPE=work:13900000000\r\nNOTE:extra from duplicate\r\nEND:VCARD\r\n"
	dupRes, err := stores.Dav.PutResource(store.DavPutInput{
		UserID: user.ID, Kind: db.DavKindAddressBook, Collection: coll.Name,
		ResourceName: "dup-alice.vcf", UID: "dup-alice", ETag: contentETag([]byte(dupCard)),
		ContentType: "text/vcard", Data: dupCard,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := svc.DeduplicateContacts(user.ID)
	if err != nil {
		t.Fatalf("DeduplicateContacts: %v", err)
	}
	if result.Groups != 1 || result.Removed != 1 || result.Remaining != 2 {
		t.Fatalf("dedupe result = %+v, want groups=1 removed=1 remaining=2", result)
	}
	aliceAfter, err := svc.GetContact(user.ID, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if aliceAfter.Phones == nil || len(aliceAfter.Phones) != 2 {
		t.Fatalf("merged phones = %+v, want 2", aliceAfter.Phones)
	}
	if aliceAfter.Note != "original note" {
		t.Fatalf("existing non-empty note should win: %q", aliceAfter.Note)
	}
	if _, err := svc.GetContact(user.ID, dupRes.ID); !errors.Is(err, store.ErrDavNotFound) {
		t.Fatalf("duplicate should be deleted, err=%v", err)
	}
	// 再次去重无变化
	result, _ = svc.DeduplicateContacts(user.ID)
	if result.Groups != 0 || result.Removed != 0 || result.Remaining != 2 {
		t.Fatalf("second dedupe = %+v", result)
	}
	_ = updated
}

func TestPIMContactImportExport(t *testing.T) {
	_, stores, user := newDAVTestServer(t)
	svc := NewPIMService(stores)

	photo := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	photoCopy := photo
	if _, err := svc.CreateContact(user.ID, ContactInput{
		FN: "Alice Example", FamilyName: "Example", GivenName: "Alice",
		Emails:       []ContactField{{Type: "work", Value: "alice@example.com"}, {Type: "home", Value: "alice2@example.com"}},
		Phones:       []ContactField{{Type: "mobile", Value: "13800000000"}},
		Organization: "Example Inc", Title: "Engineer", Birthday: "1990-01-02",
		URL: "https://example.com", Note: "hello", Photo: &photoCopy,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateContact(user.ID, ContactInput{
		FN: "Bob Example", Emails: []ContactField{{Type: "work", Value: "bob@example.com"}},
	}); err != nil {
		t.Fatal(err)
	}

	vcardData, err := svc.ExportContactsVCard(user.ID, AddressBookDefault)
	if err != nil {
		t.Fatalf("ExportContactsVCard: %v", err)
	}
	if strings.Count(string(vcardData), "BEGIN:VCARD") != 2 {
		t.Fatalf("export vcard count unexpected: %s", vcardData)
	}
	csvData, err := svc.ExportContactsCSV(user.ID, AddressBookDefault)
	if err != nil {
		t.Fatalf("ExportContactsCSV: %v", err)
	}
	if !bytes.HasPrefix(csvData, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("CSV export should have UTF-8 BOM")
	}
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(csvData, []byte{0xEF, 0xBB, 0xBF})))
	records, err := reader.ReadAll()
	if err != nil || len(records) != 3 {
		t.Fatalf("csv export rows = %d err=%v", len(records), err)
	}
	if records[0][0] != "姓名" || !strings.Contains(records[1][4], "alice@example.com") {
		t.Fatalf("unexpected csv export: %+v", records)
	}

	// 导入到空用户：卡片/头像/多邮箱完整恢复
	user2 := createTestUser(t, stores, "importer")
	result, err := svc.ImportContacts(user2.ID, vcardData, "vcard")
	if err != nil {
		t.Fatalf("ImportContacts vcard: %v", err)
	}
	if result.Total != 2 || result.Imported != 2 || result.Failed != 0 {
		t.Fatalf("import vcard result = %+v", result)
	}
	imported, _ := svc.ListContacts(user2.ID, "alice@example.com")
	if len(imported) != 1 || imported[0].FN != "Alice Example" || len(imported[0].Emails) != 2 || imported[0].Photo != photo {
		t.Fatalf("imported alice = %+v", imported)
	}

	// 再次导入相同文件：全部跳过（不产生重复）
	result, err = svc.ImportContacts(user2.ID, vcardData, "vcard")
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 2 || result.Imported != 0 || result.Skipped != 2 {
		t.Fatalf("repeat import result = %+v", result)
	}
	all, _ := svc.ListContacts(user2.ID, "")
	if len(all) != 2 {
		t.Fatalf("repeat import created duplicates: %d", len(all))
	}

	// 导入含额外字段的重复联系人：自动合并进已有联系人
	mergeCard := "BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Alice Merged\r\nEMAIL:alice@example.com\r\nTEL:13911112222\r\nNOTE:from import\r\nEND:VCARD\r\n"
	result, err = svc.ImportContacts(user2.ID, []byte(mergeCard), "vcard")
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 || result.Merged != 1 || result.Imported != 0 {
		t.Fatalf("merge import result = %+v", result)
	}
	merged, _ := svc.GetContact(user2.ID, imported[0].ID)
	hasMergedPhone := false
	for _, phone := range merged.Phones {
		if phone.Value == "13911112222" {
			hasMergedPhone = true
		}
	}
	if len(merged.Phones) != 2 || !hasMergedPhone || merged.Note != "hello" {
		t.Fatalf("merged contact = %+v", merged)
	}

	// CSV 导入：表头别名、多邮箱/电话、无效行
	csvText := "\ufeffName,Email,Phone,Company,职位,Note\n" +
		"Carol,carol@example.com;carol2@example.com,13700000000,Carol Co,Manager,note\n" +
		",,13800000000,,,\n" +
		"Dave,dave@example.com,,,,\n"
	result, err = svc.ImportContacts(user2.ID, []byte(csvText), "csv")
	if err != nil {
		t.Fatalf("import csv: %v", err)
	}
	if result.Total != 3 || result.Imported != 2 || result.Failed != 1 || len(result.Errors) == 0 {
		t.Fatalf("csv import result = %+v", result)
	}
	carol, _ := svc.ListContacts(user2.ID, "carol@example.com")
	if len(carol) != 1 || len(carol[0].Emails) != 2 || carol[0].Organization != "Carol Co" || carol[0].Title != "Manager" {
		t.Fatalf("carol = %+v", carol)
	}

	// GB18030 编码 CSV 导入
	gbkCSV, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("姓名,邮箱,电话\n张三,zhangsan@example.com,13600000000\n"))
	if err != nil {
		t.Fatal(err)
	}
	result, err = svc.ImportContacts(user2.ID, gbkCSV, "csv")
	if err != nil || result.Imported != 1 {
		t.Fatalf("gbk csv import result=%+v err=%v", result, err)
	}
	zhang, _ := svc.ListContacts(user2.ID, "zhangsan")
	if len(zhang) != 1 || zhang[0].FN != "张三" {
		t.Fatalf("gbk imported contact = %+v", zhang)
	}

	// 用户隔离：未导入联系人的用户导出为空
	user3 := createTestUser(t, stores, "cleanuser")
	export3, err := svc.ExportContactsVCard(user3.ID, AddressBookDefault)
	if err != nil || len(bytes.TrimSpace(export3)) != 0 {
		t.Fatalf("clean user export should be empty, got %q err=%v", export3, err)
	}
}
