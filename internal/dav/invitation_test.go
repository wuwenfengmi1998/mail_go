package dav

import (
	"errors"
	"strings"
	"testing"

	"mail_go/internal/db"
	"mail_go/internal/imip"
	"mail_go/internal/store"
)

func invitationICS(uid string) []byte {
	return []byte(strings.Join([]string{
		"BEGIN:VCALENDAR",
		"METHOD:REQUEST",
		"PRODID:Microsoft Exchange Server 2010",
		"VERSION:2.0",
		"BEGIN:VTIMEZONE",
		"TZID:China Standard Time",
		"BEGIN:STANDARD",
		"DTSTART:16010101T000000",
		"TZOFFSETFROM:+0800",
		"TZOFFSETTO:+0800",
		"END:STANDARD",
		"BEGIN:DAYLIGHT",
		"DTSTART:16010101T000000",
		"TZOFFSETFROM:+0800",
		"TZOFFSETTO:+0800",
		"END:DAYLIGHT",
		"END:VTIMEZONE",
		"BEGIN:VEVENT",
		"ORGANIZER;CN=吴 文峰:mailto:organizer@outlook.com",
		"ATTENDEE;CN=kevin;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:kevin@lmve.net",
		"UID:" + uid,
		"SUMMARY:222",
		"DTSTART;TZID=China Standard Time:20261218T053000",
		"DTEND;TZID=China Standard Time:20261218T073000",
		"SEQUENCE:1",
		"STATUS:CONFIRMED",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n") + "\r\n")
}

func TestImportCalendarInvitationUsesUIDAndNormalizesTimezone(t *testing.T) {
	_, stores, user := newDAVTestServer(t)
	svc := NewPIMService(stores)
	const uid = "import-uid-1"
	inv := parsedTestInvitation(t, uid, testEmail)
	if err := svc.ImportCalendarInvitation(user.ID, testEmail, "ACCEPTED", inv, false); err != nil {
		t.Fatalf("ImportCalendarInvitation: %v", err)
	}
	coll, err := stores.Dav.GetCollection(user.ID, db.DavKindCalendar, "default")
	if err != nil {
		t.Fatal(err)
	}
	resources, err := stores.Dav.ListResources(coll.ID)
	if err != nil || len(resources) != 1 {
		t.Fatalf("resources=%d err=%v", len(resources), err)
	}
	res := resources[0]
	if res.UID != uid {
		t.Fatalf("UID = %q, want %q", res.UID, uid)
	}
	for _, want := range []string{"TZID=Asia/Shanghai", "PARTSTAT=ACCEPTED", "UID:" + uid} {
		if !strings.Contains(res.Data, want) {
			t.Fatalf("stored calendar missing %q:\n%s", want, res.Data)
		}
	}
	if strings.Contains(res.Data, "METHOD:") {
		t.Fatalf("stored calendar retained METHOD:\n%s", res.Data)
	}
	event, err := svc.GetEvent(user.ID, res.ID)
	if err != nil {
		t.Fatalf("GetEvent: %v", err)
	}
	if event.Title != "222" || event.Start != "2026-12-17T21:30:00Z" || event.End != "2026-12-17T23:30:00Z" {
		t.Fatalf("unexpected event: %+v", event)
	}

	// Accepting an update overwrites the same resource instead of duplicating it.
	if err := svc.ImportCalendarInvitation(user.ID, testEmail, "TENTATIVE", inv, false); !errors.Is(err, ErrCalendarInvitationMismatch) {
		t.Fatalf("unverified update = %v", err)
	}
	if err := svc.ImportCalendarInvitation(user.ID, testEmail, "TENTATIVE", inv, true); err != nil {
		t.Fatalf("second ImportCalendarInvitation: %v", err)
	}
	resources, _ = stores.Dav.ListResources(coll.ID)
	if len(resources) != 1 {
		t.Fatalf("resources after update = %d, want 1", len(resources))
	}
	if !strings.Contains(resources[0].Data, "PARTSTAT=TENTATIVE") {
		t.Fatalf("attendance update missing TENTATIVE:\n%s", resources[0].Data)
	}
	if err := svc.DeleteCalendarInvitation(user.ID, &res); !errors.Is(err, store.ErrDavPreconditionFailed) {
		t.Fatalf("deleting old event snapshot = %v", err)
	}

	target, _, err := svc.CalendarInvitationTarget(user.ID, testEmail, inv)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteCalendarInvitation(user.ID, target); err != nil {
		t.Fatalf("DeleteCalendarInvitation: %v", err)
	}
	resources, _ = stores.Dav.ListResources(coll.ID)
	if len(resources) != 0 {
		t.Fatalf("resources after cancel = %d, want 0", len(resources))
	}
}

func TestImportCalendarInvitationRequiresMatchingAttendee(t *testing.T) {
	_, stores, user := newDAVTestServer(t)
	svc := NewPIMService(stores)
	const otherMailbox = "someone-else@lmve.net"
	if err := svc.ImportCalendarInvitation(user.ID, otherMailbox, "ACCEPTED", parsedTestInvitation(t, "uid-no-match", otherMailbox), true); err == nil {
		t.Fatal("expected no matching attendee error")
	}
}

func parsedTestInvitation(t *testing.T, uid, mailbox string) *imip.Invitation {
	t.Helper()
	inv, err := imip.BuildInvitation(&imip.Parts{HasCalendar: true, CalendarText: string(invitationICS(uid))}, mailbox)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}
