package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
)

func decodeJSONBody[T any](t *testing.T, body io.Reader) T {
	t.Helper()
	var value T
	if err := json.NewDecoder(body).Decode(&value); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	return value
}

func TestPIMAPIContactsEventsTodos(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()
	client := loginClient(t, srv, "alice@example.com", "test-password-123")

	// 未登录访问返回 401
	unauth, _ := http.Get(srv.URL + "/api/contacts")
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated contacts status=%d", unauth.StatusCode)
	}

	// ---- 联系人 CRUD / 搜索 / 分页 / 批量删除 ----
	resp := apiRequest(t, client, http.MethodPost, srv.URL+"/api/contacts", strings.NewReader(`{
		"fn":"Alice Example","given_name":"Alice","family_name":"Example",
		"emails":[{"type":"work","value":"alice@example.com"}],
		"phones":[{"type":"mobile","value":"13800000000"}],
		"organization":"Example Inc","note":"first"
	}`), "application/json")
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("create contact status=%d body=%s", resp.StatusCode, body)
	}
	contact := decodeJSONBody[struct {
		ID   uint   `json:"id"`
		ETag string `json:"etag"`
		FN   string `json:"fn"`
	}](t, resp.Body)
	resp.Body.Close()
	if contact.ID == 0 || contact.ETag == "" || contact.FN != "Alice Example" {
		t.Fatalf("unexpected contact response: %+v", contact)
	}

	// 再建 2 个用于分页与批量删除
	for _, name := range []string{"Bob Example", "Carol Example"} {
		resp = apiRequest(t, client, http.MethodPost, srv.URL+"/api/contacts",
			strings.NewReader(`{"fn":"`+name+`"}`), "application/json")
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s status=%d", name, resp.StatusCode)
		}
	}

	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/contacts?page=1&page_size=2", nil, "")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("list contacts status=%d body=%s", resp.StatusCode, body)
	}
	page := decodeJSONBody[struct {
		Items []struct {
			ID uint   `json:"id"`
			FN string `json:"fn"`
		} `json:"items"`
		Total    int `json:"total"`
		Page     int `json:"page"`
		PageSize int `json:"page_size"`
	}](t, resp.Body)
	resp.Body.Close()
	if page.Total != 3 || len(page.Items) != 2 || page.Page != 1 || page.PageSize != 2 {
		t.Fatalf("unexpected contacts page: %+v", page)
	}
	// 按 FN 排序，第一页应为 Alice, Bob
	if page.Items[0].FN != "Alice Example" || page.Items[1].FN != "Bob Example" {
		t.Fatalf("contacts order: %+v", page.Items)
	}

	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/contacts?q=alice", nil, "")
	search := decodeJSONBody[struct {
		Items []struct {
			ID uint `json:"id"`
		} `json:"items"`
		Total int `json:"total"`
	}](t, resp.Body)
	resp.Body.Close()
	if search.Total != 1 || len(search.Items) != 1 || search.Items[0].ID != contact.ID {
		t.Fatalf("unexpected contact search: %+v", search)
	}

	// 详情
	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/contacts/"+itoa(contact.ID), nil, "")
	detail := decodeJSONBody[struct {
		ID     uint   `json:"id"`
		FN     string `json:"fn"`
		Note   string `json:"note"`
		Emails []struct {
			Value string `json:"value"`
		} `json:"emails"`
	}](t, resp.Body)
	resp.Body.Close()
	if detail.ID != contact.ID || detail.Note != "first" || len(detail.Emails) != 1 {
		t.Fatalf("unexpected contact detail: %+v", detail)
	}

	// 更新
	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/contacts/"+itoa(contact.ID), strings.NewReader(`{
		"fn":"Alice Updated","emails":[{"type":"home","value":"alice2@example.com"}],"etag":"`+contact.ETag+`"
	}`), "application/json")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("update contact status=%d body=%s", resp.StatusCode, body)
	}
	updated := decodeJSONBody[struct {
		FN   string `json:"fn"`
		ETag string `json:"etag"`
	}](t, resp.Body)
	resp.Body.Close()
	if updated.FN != "Alice Updated" || updated.ETag == contact.ETag {
		t.Fatalf("unexpected update: %+v", updated)
	}
	// 旧 ETag 再更新返回 409
	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/contacts/"+itoa(contact.ID),
		strings.NewReader(`{"fn":"Conflict","etag":"`+contact.ETag+`"}`), "application/json")
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale etag update status=%d, want 409", resp.StatusCode)
	}

	// 批量删除 Bob + Carol
	// 先拿到剩余联系人 ID
	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/contacts?page_size=50", nil, "")
	allContacts := decodeJSONBody[struct {
		Items []struct {
			ID uint   `json:"id"`
			FN string `json:"fn"`
		} `json:"items"`
	}](t, resp.Body)
	resp.Body.Close()
	var batchIDs []uint
	for _, item := range allContacts.Items {
		if item.ID != contact.ID {
			batchIDs = append(batchIDs, item.ID)
		}
	}
	batchBody, _ := json.Marshal(map[string]any{"ids": batchIDs})
	resp = apiRequest(t, client, http.MethodPost, srv.URL+"/api/contacts/batch-delete",
		strings.NewReader(string(batchBody)), "application/json")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("batch delete status=%d body=%s", resp.StatusCode, body)
	}
	batchResult := decodeJSONBody[struct {
		Deleted int `json:"deleted"`
	}](t, resp.Body)
	resp.Body.Close()
	if batchResult.Deleted != 2 {
		t.Fatalf("batch deleted = %d, want 2", batchResult.Deleted)
	}
	resp = apiRequest(t, client, http.MethodDelete, srv.URL+"/api/contacts/"+itoa(contact.ID), nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete contact status=%d", resp.StatusCode)
	}

	// ---- 日历事件 ----
	resp = apiRequest(t, client, http.MethodPost, srv.URL+"/api/calendar/events", strings.NewReader(`{
		"title":"API Event","description":"desc","location":"Room","start":"2026-06-10T09:00:00Z","end":"2026-06-10T10:00:00Z"
	}`), "application/json")
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("create event status=%d body=%s", resp.StatusCode, body)
	}
	event := decodeJSONBody[struct {
		ID   uint   `json:"id"`
		ETag string `json:"etag"`
	}](t, resp.Body)
	resp.Body.Close()
	if event.ID == 0 || event.ETag == "" {
		t.Fatalf("unexpected event response: %+v", event)
	}

	resp = apiRequest(t, client, http.MethodGet,
		srv.URL+"/api/calendar/events?start=2026-06-01T00:00:00Z&end=2026-07-01T00:00:00Z", nil, "")
	events := decodeJSONBody[struct {
		Items []struct {
			ID         string `json:"id"`
			ResourceID uint   `json:"resource_id"`
			Title      string `json:"title"`
		} `json:"items"`
	}](t, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(events.Items) != 1 || events.Items[0].ResourceID != event.ID {
		t.Fatalf("list events: status=%d items=%+v", resp.StatusCode, events.Items)
	}

	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/calendar/events/"+itoa(event.ID), strings.NewReader(`{
		"title":"API Event Updated","start":"2026-06-10T09:00:00Z","end":"2026-06-10T11:00:00Z","etag":"`+event.ETag+`"
	}`), "application/json")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("update event status=%d body=%s", resp.StatusCode, body)
	}
	resp.Body.Close()

	resp = apiRequest(t, client, http.MethodDelete, srv.URL+"/api/calendar/events/"+itoa(event.ID), nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete event status=%d", resp.StatusCode)
	}

	// ---- 待办事项 ----
	resp = apiRequest(t, client, http.MethodPost, srv.URL+"/api/calendar/todos", strings.NewReader(`{
		"title":"API Todo","due":"2026-06-20T09:00:00Z","priority":1
	}`), "application/json")
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("create todo status=%d body=%s", resp.StatusCode, body)
	}
	todo := decodeJSONBody[struct {
		ID   uint   `json:"id"`
		ETag string `json:"etag"`
	}](t, resp.Body)
	resp.Body.Close()

	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/calendar/todos", nil, "")
	todos := decodeJSONBody[struct {
		Items []struct {
			ID        uint   `json:"id"`
			Title     string `json:"title"`
			Completed bool   `json:"completed"`
		} `json:"items"`
	}](t, resp.Body)
	resp.Body.Close()
	if len(todos.Items) != 1 || todos.Items[0].ID != todo.ID || todos.Items[0].Completed {
		t.Fatalf("list todos unexpected: %+v", todos.Items)
	}

	// 完成待办
	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/calendar/todos/"+itoa(todo.ID), strings.NewReader(`{
		"title":"API Todo","due":"2026-06-20T09:00:00Z","priority":1,"completed":true,"etag":"`+todo.ETag+`"
	}`), "application/json")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("complete todo status=%d body=%s", resp.StatusCode, body)
	}
	completed := decodeJSONBody[struct {
		Completed       bool   `json:"completed"`
		Status          string `json:"status"`
		PercentComplete int    `json:"percent_complete"`
	}](t, resp.Body)
	resp.Body.Close()
	if !completed.Completed || completed.Status != "COMPLETED" || completed.PercentComplete != 100 {
		t.Fatalf("unexpected completed todo: %+v", completed)
	}

	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/calendar/todos", nil, "")
	activeTodos := decodeJSONBody[struct {
		Items []struct {
			ID uint `json:"id"`
		} `json:"items"`
	}](t, resp.Body)
	resp.Body.Close()
	if len(activeTodos.Items) != 0 {
		t.Fatalf("completed todo should be hidden: %+v", activeTodos.Items)
	}
	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/calendar/todos?include_completed=1", nil, "")
	allTodos := decodeJSONBody[struct {
		Items []struct {
			ID uint `json:"id"`
		} `json:"items"`
	}](t, resp.Body)
	resp.Body.Close()
	if len(allTodos.Items) != 1 {
		t.Fatalf("include_completed should include todo: %+v", allTodos.Items)
	}
}

func TestPIMCollectedContactsAPI(t *testing.T) {
	ws, stores := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()
	client := loginClient(t, srv, "alice@example.com", "test-password-123")
	user, err := stores.Users.GetByEmail("alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.Mails.Create(&db.Message{
		UserID: user.ID, Folder: "Sent", FromAddr: "alice@example.com",
		ToAddr: "Collected Person <collected@example.net>", Date: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := stores.Mails.Create(&db.Message{
		UserID: user.ID, Folder: "INBOX", FromAddr: "Sender <sender@example.net>",
		ToAddr: "alice@example.com", Date: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	resp := apiRequest(t, client, http.MethodGet, srv.URL+"/api/contacts?book=collected", nil, "")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("collected list status=%d body=%s", resp.StatusCode, body)
	}
	list := decodeJSONBody[struct {
		Items []struct {
			ID     uint   `json:"id"`
			FN     string `json:"fn"`
			Emails []struct {
				Value string `json:"value"`
			} `json:"emails"`
		} `json:"items"`
		Total int `json:"total"`
	}](t, resp.Body)
	resp.Body.Close()
	if list.Total != 2 || len(list.Items) != 2 {
		t.Fatalf("collected list = %+v, want 2", list)
	}
	var collectedID uint
	foundEmail := false
	for _, item := range list.Items {
		if len(item.Emails) == 1 && item.Emails[0].Value == "collected@example.net" {
			collectedID = item.ID
			foundEmail = item.FN == "Collected Person"
		}
	}
	if !foundEmail {
		t.Fatalf("collected contact missing/wrong: %+v", list.Items)
	}

	// 集合通讯录详情可读
	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/contacts/"+itoa(collectedID)+"?book=collected", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("collected detail status=%d", resp.StatusCode)
	}
	// 手动写操作被拒绝
	resp = apiRequest(t, client, http.MethodDelete, srv.URL+"/api/contacts/"+itoa(collectedID)+"?book=collected", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("collected delete status=%d, want 403", resp.StatusCode)
	}
	resp = apiRequest(t, client, http.MethodPost, srv.URL+"/api/contacts?book=collected",
		strings.NewReader(`{"fn":"Manual"}`), "application/json")
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("collected create status=%d, want 403", resp.StatusCode)
	}
	resp = apiRequest(t, client, http.MethodGet, srv.URL+"/api/contacts?book=invalid", nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid book status=%d, want 400", resp.StatusCode)
	}
}

func itoa(v uint) string {
	return strconv.FormatUint(uint64(v), 10)
}
