package dav

import (
	"errors"
	"reflect"
	"testing"
)

func TestEventAttendeesPersistence(t *testing.T) {
	_, stores, user := newDAVTestServer(t)
	svc := NewPIMService(stores)

	created, err := svc.CreateEvent(user.ID, EventInput{
		Title:          "评审",
		Start:          "2026-12-18T09:00:00Z",
		End:            "2026-12-18T10:00:00Z",
		Attendees:      []string{"bob@example.com", "BOB@example.com", "kevin@lmve.net", "carol@example.com"},
		OrganizerEmail: "kevin@lmve.net",
	})
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	if created.Organizer != "kevin@lmve.net" {
		t.Fatalf("organizer = %q", created.Organizer)
	}
	if !reflect.DeepEqual(created.Attendees, []string{"bob@example.com", "carol@example.com"}) {
		t.Fatalf("attendees = %v", created.Attendees)
	}
	if created.Sequence != 0 {
		t.Fatalf("sequence = %d, want 0", created.Sequence)
	}

	// 未携带 attendees（如拖拽调整时间）时保留原受邀人。
	preserved, err := svc.UpdateEvent(user.ID, created.ID, EventInput{
		Title:          "评审改",
		Start:          "2026-12-18T09:00:00Z",
		End:            "2026-12-18T10:00:00Z",
		ETag:           created.ETag,
		OrganizerEmail: "kevin@lmve.net",
	})
	if err != nil {
		t.Fatalf("UpdateEvent preserve: %v", err)
	}
	if !reflect.DeepEqual(preserved.Attendees, []string{"bob@example.com", "carol@example.com"}) {
		t.Fatalf("preserved attendees = %v", preserved.Attendees)
	}
	if preserved.Sequence != 1 {
		t.Fatalf("sequence = %d, want 1", preserved.Sequence)
	}

	// 组织者显式修改受邀人（包括清空）。
	changed, err := svc.UpdateEvent(user.ID, created.ID, EventInput{
		Title:          "评审改",
		Start:          "2026-12-18T09:00:00Z",
		End:            "2026-12-18T10:00:00Z",
		Attendees:      []string{"carol@example.com"},
		ETag:           preserved.ETag,
		OrganizerEmail: "kevin@lmve.net",
	})
	if err != nil {
		t.Fatalf("UpdateEvent change attendees: %v", err)
	}
	if !reflect.DeepEqual(changed.Attendees, []string{"carol@example.com"}) {
		t.Fatalf("changed attendees = %v", changed.Attendees)
	}

	// 非组织者更新不应改写受邀人。
	notOrganizer, err := svc.UpdateEvent(user.ID, created.ID, EventInput{
		Title:          "评审改 2",
		Start:          "2026-12-18T09:00:00Z",
		End:            "2026-12-18T10:00:00Z",
		Attendees:      []string{},
		ETag:           changed.ETag,
		OrganizerEmail: "bob@example.com",
	})
	if err != nil {
		t.Fatalf("UpdateEvent non-organizer: %v", err)
	}
	if !reflect.DeepEqual(notOrganizer.Attendees, []string{"carol@example.com"}) ||
		notOrganizer.Organizer != "kevin@lmve.net" {
		t.Fatalf("non-organizer changed attendees/organizer: %+v", notOrganizer)
	}

	// 非法邀请地址拒绝保存。
	var verr *PIMValidationError
	if _, err := svc.CreateEvent(user.ID, EventInput{
		Title:          "bad",
		Start:          "2026-12-18T09:00:00Z",
		End:            "2026-12-18T10:00:00Z",
		Attendees:      []string{"not-an-email"},
		OrganizerEmail: "kevin@lmve.net",
	}); !errors.As(err, &verr) {
		t.Fatalf("invalid attendee err = %v, want PIMValidationError", err)
	}
}
