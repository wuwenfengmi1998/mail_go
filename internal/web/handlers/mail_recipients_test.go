package handlers

// 收件人补全（GET /api/recipients）回归测试：历史收件人/发件人、站内
// 活跃用户、去重排序、用户隔离与数量上限。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"mail_go/internal/dav"
	"mail_go/internal/db"
	"mail_go/internal/store"
)

func recipientTestURL(query string) string {
	if query == "" {
		return "/api/recipients"
	}
	return "/api/recipients?q=" + url.QueryEscape(query)
}

func getRecipientTestItems(t *testing.T, r http.Handler, query string) []recipientDTO {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, recipientTestURL(query), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %q status = %d, body: %s", query, w.Code, w.Body.String())
	}
	var body struct {
		Items []recipientDTO `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v, body: %s", err, w.Body.String())
	}
	return body.Items
}

func seedSentMessage(t *testing.T, stores *store.Stores, userID uint, to, cc string, date time.Time) {
	t.Helper()
	msg := &db.Message{
		UserID:   userID,
		Folder:   "Sent",
		FromAddr: "alice@example.com",
		ToAddr:   to,
		CcAddr:   cc,
		Date:     date,
	}
	if err := stores.Mails.Create(msg); err != nil {
		t.Fatal(err)
	}
}

func seedInboxMessage(t *testing.T, stores *store.Stores, userID uint, from string, date time.Time) {
	t.Helper()
	msg := &db.Message{
		UserID:   userID,
		Folder:   "INBOX",
		FromAddr: from,
		ToAddr:   "alice@example.com",
		Date:     date,
	}
	if err := stores.Mails.Create(msg); err != nil {
		t.Fatal(err)
	}
}

func seedDirectoryUser(t *testing.T, stores *store.Stores, domainID uint, username string, active bool) {
	t.Helper()
	user := &db.User{Username: username, DomainID: domainID, IsActive: true}
	if err := stores.Users.Create(user); err != nil {
		t.Fatal(err)
	}
	if !active {
		stored, err := stores.Users.GetByID(user.ID)
		if err != nil {
			t.Fatal(err)
		}
		stored.IsActive = false
		if err := stores.Users.Update(stored); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecipientsSuggestsHistoryAndDirectory(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	dom, err := stores.Domains.GetByName("example.com")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-24 * time.Hour)

	seedSentMessage(t, stores, 1, "Carol <carol@example.com>", "", base.Add(1*time.Hour))
	seedSentMessage(t, stores, 1, "bob@example.com, Alice <alice@external.test>", "dave@example.net", base.Add(2*time.Hour))
	seedSentMessage(t, stores, 1, "bob@example.com", "", base.Add(3*time.Hour))
	seedInboxMessage(t, stores, 1, "Eve <eve@external.test>", base.Add(4*time.Hour))
	// 其他用户的已发送邮件不能出现在当前用户的建议里。
	seedSentMessage(t, stores, 2, "private@external.test", "", base.Add(5*time.Hour))
	seedDirectoryUser(t, stores, dom.ID, "zoe", true)
	seedDirectoryUser(t, stores, dom.ID, "olduser", false)

	items := getRecipientTestItems(t, r, "")
	if len(items) != 6 {
		t.Fatalf("empty query items = %v, want 6", items)
	}
	wantOrder := []string{
		"eve@external.test",
		"bob@example.com",
		"alice@external.test",
		"dave@example.net",
		"carol@example.com",
		"zoe@example.com",
	}
	for i, want := range wantOrder {
		if items[i].Email != want {
			t.Fatalf("items[%d] = %q, want %q (all: %v)", i, items[i].Email, want, items)
		}
	}

	// 同一地址在 Sent 中出现多次只保留一条，且按最近使用时间排序。
	items = getRecipientTestItems(t, r, "bob")
	if len(items) != 1 || items[0].Email != "bob@example.com" {
		t.Fatalf("query bob = %v, want only bob@example.com", items)
	}

	// 站内用户即使没有通信历史也能补全；禁用用户、当前用户与他人的
	// 历史邮件不得泄漏。
	items = getRecipientTestItems(t, r, "zoe")
	if len(items) != 1 || items[0].Email != "zoe@example.com" {
		t.Fatalf("query zoe = %v, want zoe@example.com", items)
	}
	for _, query := range []string{"olduser", "private", "alice@example.com"} {
		if items := getRecipientTestItems(t, r, query); len(items) != 0 {
			t.Fatalf("query %q = %v, want no suggestions", query, items)
		}
	}

	// 域名关键字同时匹配历史联系人与站内用户。
	items = getRecipientTestItems(t, r, "example.com")
	wantDomain := []string{"bob@example.com", "carol@example.com", "zoe@example.com"}
	if len(items) != len(wantDomain) {
		t.Fatalf("query example.com = %v, want %v", items, wantDomain)
	}
	for i, want := range wantDomain {
		if items[i].Email != want {
			t.Fatalf("domain items[%d] = %q, want %q", i, items[i].Email, want)
		}
	}
}

func TestRecipientsPrefersPrefixMatches(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	base := time.Now().Add(-2 * time.Hour)
	seedSentMessage(t, stores, 1, "liza@external.test", "", base.Add(2*time.Hour))
	seedSentMessage(t, stores, 1, "zoe@external.test", "", base.Add(1*time.Hour))

	items := getRecipientTestItems(t, r, "z")
	if len(items) != 2 {
		t.Fatalf("query z = %v, want 2 items", items)
	}
	if items[0].Email != "zoe@external.test" || items[1].Email != "liza@external.test" {
		t.Fatalf("prefix matches not first: %v", items)
	}
}

func TestRecipientsIncludesAddressBookContacts(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	if _, err := dav.NewPIMService(stores).CreateContact(1, dav.ContactInput{
		FN: "Address Book Alice",
		Emails: []dav.ContactField{
			{Type: "work", Value: "contact-alice@external.test"},
			{Type: "home", Value: "contact-alice-home@external.test"},
		},
	}); err != nil {
		t.Fatalf("create contact: %v", err)
	}

	// 按邮箱片段搜索通讯录：两个邮箱都出现且带联系人姓名
	items := getRecipientTestItems(t, r, "contact-alice")
	if len(items) != 2 {
		t.Fatalf("contact suggestions = %v, want 2 emails", items)
	}
	for _, item := range items {
		if item.Name != "Address Book Alice" {
			t.Fatalf("contact suggestion name = %q", item.Name)
		}
	}

	// 按联系人姓名搜索
	items = getRecipientTestItems(t, r, "address book")
	if len(items) != 2 {
		t.Fatalf("search by contact name = %v, want 2 emails", items)
	}

	// 集合通讯录中的历史往来地址也会进入补全（且自动去重）
	seedSentMessage(t, stores, 1, "History Person <history@external.test>", "", time.Now())
	seedInboxMessage(t, stores, 1, "Inbox Sender <sender@external.test>", time.Now())
	for _, want := range []struct{ email, name string }{
		{"history@external.test", "History Person"},
		{"sender@external.test", "Inbox Sender"},
	} {
		items = getRecipientTestItems(t, r, want.email)
		if len(items) != 1 || items[0].Email != want.email || items[0].Name != want.name {
			t.Fatalf("collected/history suggestion for %s = %v", want.email, items)
		}
	}
	// 同一邮箱同时存在于通讯录和历史记录时只返回一条
	if _, err := dav.NewPIMService(stores).CreateContact(1, dav.ContactInput{
		FN: "History Contact", Emails: []dav.ContactField{{Type: "work", Value: "history@external.test"}},
	}); err != nil {
		t.Fatal(err)
	}
	items = getRecipientTestItems(t, r, "history@external.test")
	if len(items) != 1 || items[0].Email != "history@external.test" {
		t.Fatalf("duplicate contact/history suggestion = %v", items)
	}
}

func TestRecipientsCapsSuggestionsAtEight(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	base := time.Now().Add(-24 * time.Hour)
	for i := 0; i < 10; i++ {
		seedSentMessage(t, stores, 1, "user"+string(rune('a'+i))+"@external.test", "", base.Add(time.Duration(i)*time.Minute))
	}

	items := getRecipientTestItems(t, r, "")
	if len(items) != recipientSuggestionLimit {
		t.Fatalf("items = %d, want %d", len(items), recipientSuggestionLimit)
	}
	if items[0].Email != "userj@external.test" {
		t.Fatalf("latest recipient = %q, want userj@external.test", items[0].Email)
	}
}
