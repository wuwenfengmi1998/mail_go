package store

import (
	"errors"
	"testing"

	"mail_go/internal/db"
)

func TestDavStoreCollectionsResourcesAndUserDelete(t *testing.T) {
	s := newTestStores(t)
	if err := s.Domains.Create(&db.Domain{Name: "lmve.net"}); err != nil {
		t.Fatal(err)
	}
	user := &db.User{Username: "kevin", PasswordHash: "x", DomainID: 1, IsActive: true}
	if err := s.Users.Create(user); err != nil {
		t.Fatal(err)
	}

	// 默认集合幂等创建
	if err := s.Dav.EnsureDefaultCollections(user.ID); err != nil {
		t.Fatalf("EnsureDefaultCollections: %v", err)
	}
	if err := s.Dav.EnsureDefaultCollections(user.ID); err != nil {
		t.Fatalf("EnsureDefaultCollections 2nd: %v", err)
	}
	cals, err := s.Dav.ListCollections(user.ID, db.DavKindCalendar)
	if err != nil || len(cals) != 1 || cals[0].Name != "default" || cals[0].DisplayName != "Calendar" {
		t.Fatalf("calendars = %+v, err=%v", cals, err)
	}
	books, err := s.Dav.ListCollections(user.ID, db.DavKindAddressBook)
	if err != nil || len(books) != 1 || books[0].Name != "default" || books[0].DisplayName != "Contacts" {
		t.Fatalf("addressbooks = %+v, err=%v", books, err)
	}

	coll, err := s.Dav.GetCollection(user.ID, db.DavKindCalendar, "default")
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Dav.PutResource(DavPutInput{
		UserID: user.ID, Kind: db.DavKindCalendar, Collection: "default",
		ResourceName: "a.ics", UID: "uid-1", ETag: "etag-1", ContentType: "text/calendar", Data: "data-1",
	})
	if err != nil {
		t.Fatalf("PutResource: %v", err)
	}
	if res.ID == 0 {
		t.Fatal("resource not persisted")
	}
	coll, _ = s.Dav.GetCollection(user.ID, db.DavKindCalendar, "default")
	if coll.Revision != 1 {
		t.Fatalf("revision = %d, want 1", coll.Revision)
	}

	// UID 冲突
	_, err = s.Dav.PutResource(DavPutInput{
		UserID: user.ID, Kind: db.DavKindCalendar, Collection: "default",
		ResourceName: "b.ics", UID: "uid-1", ETag: "etag-b", ContentType: "text/calendar", Data: "data-b",
	})
	if !errors.Is(err, ErrDavUIDConflict) {
		t.Fatalf("duplicate UID err = %v, want ErrDavUIDConflict", err)
	}

	// If-Match / If-None-Match
	_, err = s.Dav.PutResource(DavPutInput{
		UserID: user.ID, Kind: db.DavKindCalendar, Collection: "default",
		ResourceName: "a.ics", UID: "uid-1", ETag: "etag-2", Data: "data-2", IfMatch: `"wrong"`,
	})
	if !errors.Is(err, ErrDavPreconditionFailed) {
		t.Fatalf("wrong If-Match err = %v, want ErrDavPreconditionFailed", err)
	}
	_, err = s.Dav.PutResource(DavPutInput{
		UserID: user.ID, Kind: db.DavKindCalendar, Collection: "default",
		ResourceName: "new.ics", UID: "uid-new", ETag: "etag-new", Data: "data-new", IfNoneMatch: "*",
	})
	if err != nil {
		t.Fatalf("If-None-Match:* on new resource: %v", err)
	}
	_, err = s.Dav.PutResource(DavPutInput{
		UserID: user.ID, Kind: db.DavKindCalendar, Collection: "default",
		ResourceName: "new.ics", UID: "uid-new", ETag: "etag-new2", Data: "data-new2", IfNoneMatch: "*",
	})
	if !errors.Is(err, ErrDavPreconditionFailed) {
		t.Fatalf("If-None-Match:* on existing err = %v, want ErrDavPreconditionFailed", err)
	}
	_, err = s.Dav.PutResource(DavPutInput{
		UserID: user.ID, Kind: db.DavKindCalendar, Collection: "default",
		ResourceName: "a.ics", UID: "uid-1", ETag: "etag-2", Data: "data-2", IfMatch: `"etag-1"`,
	})
	if err != nil {
		t.Fatalf("correct If-Match: %v", err)
	}

	// 变更历史
	changes, err := s.Dav.ListChangesSince(coll.ID, 0)
	if err != nil || len(changes) != 3 {
		t.Fatalf("changes = %+v, err=%v", changes, err)
	}
	if err := s.Dav.DeleteResource(user.ID, db.DavKindCalendar, "default", "new.ics"); err != nil {
		t.Fatalf("DeleteResource: %v", err)
	}
	changes, _ = s.Dav.ListChangesSince(coll.ID, 3)
	if len(changes) != 1 || !changes[0].Deleted || changes[0].ResourceName != "new.ics" {
		t.Fatalf("delete change = %+v", changes)
	}

	// 删除用户级联清理 DAV 数据
	if err := s.Users.Delete(user.ID); err != nil {
		t.Fatalf("Users.Delete: %v", err)
	}
	gdb := s.database
	var collCount, resCount, changeCount int64
	gdb.Model(&db.DavCollection{}).Where("user_id = ?", user.ID).Count(&collCount)
	gdb.Model(&db.DavResource{}).Count(&resCount)
	gdb.Model(&db.DavChange{}).Count(&changeCount)
	if collCount != 0 || resCount != 0 || changeCount != 0 {
		t.Fatalf("dav data not cleaned: collections=%d resources=%d changes=%d", collCount, resCount, changeCount)
	}
}
