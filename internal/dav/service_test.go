package dav

import (
	"errors"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"golang.org/x/crypto/bcrypt"
)

func TestPIMContactsCRUDAndPreserveUnknownFields(t *testing.T) {
	_, stores, user := newDAVTestServer(t)
	svc := NewPIMService(stores)

	created, err := svc.CreateContact(user.ID, ContactInput{
		FN:           "Alice Example",
		FamilyName:   "Example",
		GivenName:    "Alice",
		Nickname:     "Ali",
		Emails:       []ContactField{{Type: "work", Value: "alice@example.com"}},
		Phones:       []ContactField{{Type: "mobile", Value: "13800000000"}},
		Organization: "Example Inc",
		Title:        "Engineer",
		Address:      ContactAddress{Street: "1 Main St", City: "Beijing", Country: "CN"},
		Birthday:     "1990-01-02",
		URL:          "https://example.com",
		Note:         "hello",
	})
	if err != nil {
		t.Fatalf("CreateContact: %v", err)
	}
	if created.ID == 0 || created.ETag == "" || created.UID == "" {
		t.Fatalf("unexpected created contact: %+v", created)
	}
	got, err := svc.GetContact(user.ID, created.ID)
	if err != nil {
		t.Fatalf("GetContact: %v", err)
	}
	if got.FN != "Alice Example" || len(got.Emails) != 1 || got.Emails[0].Value != "alice@example.com" || got.Address.City != "Beijing" {
		t.Fatalf("unexpected contact: %+v", got)
	}

	// 搜索
	items, err := svc.ListContacts(user.ID, "alice@")
	if err != nil || len(items) != 1 || items[0].ID != created.ID {
		t.Fatalf("search by email = %+v, err=%v", items, err)
	}
	items, _ = svc.ListContacts(user.ID, "example inc")
	if len(items) != 1 {
		t.Fatalf("search by organization = %+v", items)
	}
	items, _ = svc.ListContacts(user.ID, "nomatch")
	if len(items) != 0 {
		t.Fatalf("search no match = %+v", items)
	}

	// 更新：错误的 ETag 返回前置条件失败
	_, err = svc.UpdateContact(user.ID, created.ID, ContactInput{
		FN: "Alice Changed", ETag: "wrong-etag",
	})
	if !errors.Is(err, store.ErrDavPreconditionFailed) {
		t.Fatalf("wrong etag err = %v, want precondition failed", err)
	}
	updated, err := svc.UpdateContact(user.ID, created.ID, ContactInput{
		FN:     "Alice Changed",
		Emails: []ContactField{{Type: "home", Value: "alice2@example.com"}},
		ETag:   created.ETag,
	})
	if err != nil {
		t.Fatalf("UpdateContact: %v", err)
	}
	if updated.FN != "Alice Changed" || len(updated.Emails) != 1 || updated.Emails[0].Type != "home" || updated.ETag == created.ETag {
		t.Fatalf("unexpected updated contact: %+v", updated)
	}

	// 更新时保留 Thunderbird 写入的未知字段
	coll, _ := svc.defaultCollection(user.ID, db.DavKindAddressBook)
	rawCard := "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:keep-uid\r\nFN:Keep Me\r\nX-CUSTOM:should-stay\r\nEND:VCARD\r\n"
	res, err := stores.Dav.PutResource(store.DavPutInput{
		UserID: user.ID, Kind: db.DavKindAddressBook, Collection: coll.Name,
		ResourceName: "keep.vcf", UID: "keep-uid", ETag: contentETag([]byte(rawCard)),
		ContentType: "text/vcard", Data: rawCard,
	})
	if err != nil {
		t.Fatalf("put raw vcard: %v", err)
	}
	if _, err := svc.UpdateContact(user.ID, res.ID, ContactInput{FN: "Keep Me Updated"}); err != nil {
		t.Fatalf("update raw contact: %v", err)
	}
	stored, _ := stores.Dav.GetResource(coll.ID, "keep.vcf")
	if !strings.Contains(stored.Data, "X-CUSTOM:should-stay") {
		t.Fatalf("unknown vCard field lost: %s", stored.Data)
	}

	// 单删 + 批量删
	if err := svc.DeleteContact(user.ID, updated.ID); err != nil {
		t.Fatalf("DeleteContact: %v", err)
	}
	second, _ := svc.CreateContact(user.ID, ContactInput{FN: "Bob"})
	third, _ := svc.CreateContact(user.ID, ContactInput{FN: "Carol"})
	deleted, err := svc.BatchDeleteContacts(user.ID, []uint{second.ID, third.ID, res.ID})
	if err != nil || deleted != 3 {
		t.Fatalf("BatchDeleteContacts deleted=%d err=%v", deleted, err)
	}
	items, _ = svc.ListContacts(user.ID, "")
	if len(items) != 0 {
		t.Fatalf("contacts remain after batch delete: %+v", items)
	}

	// 其他用户不能访问
	domain, _ := stores.Domains.GetByName("lmve.net")
	hash, _ := bcrypt.GenerateFromPassword([]byte("x"), bcrypt.MinCost)
	other := &db.User{Username: "other", PasswordHash: string(hash), DomainID: domain.ID, IsActive: true}
	if err := stores.Users.Create(other); err != nil {
		t.Fatal(err)
	}
	again, _ := svc.CreateContact(user.ID, ContactInput{FN: "Private"})
	if _, err := svc.GetContact(other.ID, again.ID); !errors.Is(err, store.ErrDavNotFound) {
		t.Fatalf("cross-user GetContact err = %v, want not found", err)
	}
	if err := svc.DeleteContact(other.ID, again.ID); !errors.Is(err, store.ErrDavNotFound) {
		t.Fatalf("cross-user DeleteContact err = %v, want not found", err)
	}
}

func TestPIMEventsCRUDRecurrenceAndValidation(t *testing.T) {
	_, stores, user := newDAVTestServer(t)
	svc := NewPIMService(stores)

	event, err := svc.CreateEvent(user.ID, EventInput{
		Title:       "Team Meeting",
		Description: "Discuss plan",
		Location:    "Room A",
		Start:       "2026-06-10T09:00:00Z",
		End:         "2026-06-10T10:00:00Z",
	})
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	if event.ID == 0 || event.Start != "2026-06-10T09:00:00Z" || event.End != "2026-06-10T10:00:00Z" || event.AllDay {
		t.Fatalf("unexpected event: %+v", event)
	}

	// 时间范围查询命中 / 未命中
	start, _ := time.Parse(time.RFC3339, "2026-06-01T00:00:00Z")
	end, _ := time.Parse(time.RFC3339, "2026-07-01T00:00:00Z")
	occs, err := svc.ListEventOccurrences(user.ID, start, end)
	if err != nil || len(occs) != 1 || occs[0].ResourceID != event.ID || occs[0].Title != "Team Meeting" {
		t.Fatalf("occurrences = %+v, err=%v", occs, err)
	}
	start2, _ := time.Parse(time.RFC3339, "2026-07-01T00:00:00Z")
	end2, _ := time.Parse(time.RFC3339, "2026-08-01T00:00:00Z")
	occs, _ = svc.ListEventOccurrences(user.ID, start2, end2)
	if len(occs) != 0 {
		t.Fatalf("out-of-range occurrences = %+v", occs)
	}

	// 更新 + ETag 冲突
	if _, err := svc.UpdateEvent(user.ID, event.ID, EventInput{
		Title: "Changed", Start: "2026-06-10T09:00:00Z", End: "2026-06-10T10:30:00Z", ETag: "wrong",
	}); !errors.Is(err, store.ErrDavPreconditionFailed) {
		t.Fatalf("wrong etag err = %v", err)
	}
	updated, err := svc.UpdateEvent(user.ID, event.ID, EventInput{
		Title: "Team Meeting Updated", Location: "Room B",
		Start: "2026-06-10T09:00:00Z", End: "2026-06-10T10:30:00Z", ETag: event.ETag,
	})
	if err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}
	if updated.Title != "Team Meeting Updated" || updated.End != "2026-06-10T10:30:00Z" || updated.ETag == event.ETag {
		t.Fatalf("unexpected updated event: %+v", updated)
	}

	// 全天事件
	allDay, err := svc.CreateEvent(user.ID, EventInput{
		Title: "Holiday", Start: "2026-06-15", End: "2026-06-17", AllDay: true,
	})
	if err != nil {
		t.Fatalf("Create all-day: %v", err)
	}
	if !allDay.AllDay || allDay.Start != "2026-06-15" || allDay.End != "2026-06-17" {
		t.Fatalf("unexpected all-day event: %+v", allDay)
	}

	// 重复事件展开
	rec, err := svc.CreateEvent(user.ID, EventInput{
		Title: "Daily Standup", Start: "2026-07-01T10:00:00Z", End: "2026-07-01T11:00:00Z",
		RRule: "FREQ=DAILY;COUNT=3",
	})
	if err != nil {
		t.Fatalf("Create recurring: %v", err)
	}
	if !rec.Recurring || rec.RRule != "FREQ=DAILY;COUNT=3" {
		t.Fatalf("unexpected recurring DTO: %+v", rec)
	}
	rStart, _ := time.Parse(time.RFC3339, "2026-06-30T00:00:00Z")
	rEnd, _ := time.Parse(time.RFC3339, "2026-07-05T00:00:00Z")
	occs, err = svc.ListEventOccurrences(user.ID, rStart, rEnd)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, occ := range occs {
		if occ.ResourceID == rec.ID {
			count++
			if !occ.Recurring || occ.OccurrenceStart == "" || occ.ID == "" {
				t.Fatalf("bad recurring occurrence: %+v", occ)
			}
		}
	}
	if count != 3 {
		t.Fatalf("recurring occurrence count = %d, want 3 (%+v)", count, occs)
	}

	// 校验错误
	if _, err := svc.CreateEvent(user.ID, EventInput{Title: "", Start: "2026-06-10T09:00:00Z"}); err == nil {
		t.Fatal("empty title should fail")
	}
	var verr *PIMValidationError
	if _, err := svc.CreateEvent(user.ID, EventInput{
		Title: "Bad", Start: "2026-06-10T10:00:00Z", End: "2026-06-10T09:00:00Z",
	}); !errors.As(err, &verr) {
		t.Fatalf("end before start err = %v, want validation error", err)
	}
	if _, err := svc.CreateEvent(user.ID, EventInput{
		Title: "Bad RRule", Start: "2026-06-10T09:00:00Z", End: "2026-06-10T10:00:00Z", RRule: "FREQ=NOPE",
	}); !errors.As(err, &verr) {
		t.Fatalf("bad rrule err = %v, want validation error", err)
	}

	// 删除
	if err := svc.DeleteEvent(user.ID, event.ID); err != nil {
		t.Fatalf("DeleteEvent: %v", err)
	}
	if _, err := svc.GetEvent(user.ID, event.ID); !errors.Is(err, store.ErrDavNotFound) {
		t.Fatalf("Get deleted event err = %v", err)
	}
	if _, err := svc.GetTodo(user.ID, allDay.ID); !errors.Is(err, store.ErrDavNotFound) {
		t.Fatalf("event ID as todo err = %v", err)
	}
}

func TestPIMTodosCRUDAndCompletion(t *testing.T) {
	_, stores, user := newDAVTestServer(t)
	svc := NewPIMService(stores)

	todo, err := svc.CreateTodo(user.ID, TodoInput{
		Title: "Write report", Description: "Q2 report", Due: "2026-06-20T09:00:00Z", Priority: 1,
	})
	if err != nil {
		t.Fatalf("CreateTodo: %v", err)
	}
	if todo.ID == 0 || todo.Completed || todo.Due != "2026-06-20T09:00:00Z" || todo.Priority != 1 {
		t.Fatalf("unexpected todo: %+v", todo)
	}

	// 无日期待办
	undated, err := svc.CreateTodo(user.ID, TodoInput{Title: "Someday"})
	if err != nil {
		t.Fatalf("Create undated todo: %v", err)
	}
	if undated.Due != "" || undated.Start != "" {
		t.Fatalf("unexpected undated todo: %+v", undated)
	}

	list, err := svc.ListTodos(user.ID, false)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListTodos = %+v, err=%v", list, err)
	}

	// 标记完成
	done, err := svc.UpdateTodo(user.ID, todo.ID, TodoInput{
		Title: "Write report", Due: "2026-06-20T09:00:00Z", Priority: 1, Completed: true, ETag: todo.ETag,
	})
	if err != nil {
		t.Fatalf("UpdateTodo complete: %v", err)
	}
	if !done.Completed || done.Status != "COMPLETED" || done.PercentComplete != 100 || done.CompletedAt == "" {
		t.Fatalf("unexpected completed todo: %+v", done)
	}
	list, _ = svc.ListTodos(user.ID, false)
	if len(list) != 1 || list[0].ID != undated.ID {
		t.Fatalf("completed todo should be hidden by default: %+v", list)
	}
	list, _ = svc.ListTodos(user.ID, true)
	if len(list) != 2 {
		t.Fatalf("includeCompleted should return 2: %+v", list)
	}
	// 到期时间排序：有日期在前，无日期在后
	if list[0].ID != todo.ID || list[1].ID != undated.ID {
		t.Fatalf("todo sort order unexpected: %+v", list)
	}

	// 取消完成
	reopened, err := svc.UpdateTodo(user.ID, todo.ID, TodoInput{
		Title: "Write report", Due: "2026-06-20T09:00:00Z", Completed: false, ETag: done.ETag,
	})
	if err != nil {
		t.Fatalf("reopen todo: %v", err)
	}
	if reopened.Completed || reopened.Status != "NEEDS-ACTION" || reopened.CompletedAt != "" {
		t.Fatalf("unexpected reopened todo: %+v", reopened)
	}

	if err := svc.DeleteTodo(user.ID, todo.ID); err != nil {
		t.Fatalf("DeleteTodo: %v", err)
	}
	if _, err := svc.GetTodo(user.ID, todo.ID); !errors.Is(err, store.ErrDavNotFound) {
		t.Fatalf("deleted todo GetTodo err = %v", err)
	}

	if _, err := svc.CreateTodo(user.ID, TodoInput{Title: "x", Priority: 10}); err == nil {
		t.Fatal("priority > 9 should fail")
	}
}
