package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mail_go/internal/db"
	"mail_go/internal/imip"
)

type calendarEventMutationDTO struct {
	ID           uint     `json:"id"`
	UID          string   `json:"uid"`
	ETag         string   `json:"etag"`
	Title        string   `json:"title"`
	Organizer    string   `json:"organizer"`
	Attendees    []string `json:"attendees"`
	Sequence     int      `json:"sequence"`
	InviteFailed []string `json:"invite_failed"`
}

func calendarEventJSON(title, start, end string, attendees []string) string {
	attendeePart := ""
	if attendees != nil {
		quoted := make([]string, 0, len(attendees))
		for _, email := range attendees {
			quoted = append(quoted, `"`+email+`"`)
		}
		attendeePart = `,"attendees":[` + strings.Join(quoted, ",") + `]`
	}
	return `{"title":"` + title + `","description":"desc","location":"Room",` +
		`"start":"` + start + `","end":"` + end + `"` + attendeePart + `}`
}

func latestMail(t *testing.T, ws *WebServer, userID uint, folder string) db.Message {
	t.Helper()
	messages, err := ws.stores.Mails.ListAllByUserAndFolder(userID, folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) == 0 {
		t.Fatalf("no %s messages for user %d", folder, userID)
	}
	return messages[len(messages)-1]
}

func TestCalendarEventInviteLifecycle(t *testing.T) {
	ws, stores := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	dom, err := stores.Domains.GetByName("example.com")
	if err != nil {
		t.Fatal(err)
	}
	bob := &db.User{Username: "bob", PasswordHash: "x", DomainID: dom.ID, IsActive: true}
	if err := stores.Users.Create(bob); err != nil {
		t.Fatal(err)
	}
	carol := &db.User{Username: "carol", PasswordHash: "x", DomainID: dom.ID, IsActive: true}
	if err := stores.Users.Create(carol); err != nil {
		t.Fatal(err)
	}
	client := loginClient(t, srv, "alice@example.com", "test-password-123")

	// 新建带本地 + 外部受邀人的事件：本地投递成功，外部无外发通道返回失败列表。
	resp := apiRequest(t, client, http.MethodPost, srv.URL+"/api/calendar/events",
		strings.NewReader(calendarEventJSON("评审", "2026-12-18T09:00:00Z", "2026-12-18T10:00:00Z",
			[]string{"bob@example.com", "outside@external.test"})), "application/json")
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("create status=%d body=%s", resp.StatusCode, body)
	}
	created := decodeJSONBody[calendarEventMutationDTO](t, resp.Body)
	resp.Body.Close()
	if created.ID == 0 || created.Organizer != "alice@example.com" || len(created.Attendees) != 2 ||
		created.Sequence != 0 || len(created.InviteFailed) != 1 || created.InviteFailed[0] != "outside@external.test" {
		t.Fatalf("unexpected create response: %+v", created)
	}

	inbox := latestMail(t, ws, bob.ID, "INBOX")
	if inbox.VerifiedFrom != "alice@example.com" {
		t.Fatalf("invitation verified sender = %q", inbox.VerifiedFrom)
	}
	storedBob, err := stores.Users.GetByID(bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantBytes := int64(len(inbox.RawData) + len(inbox.TextBody) + len(inbox.HtmlBody))
	if inbox.SizeBytes != wantBytes || storedBob.UsedBytes != wantBytes {
		t.Fatalf("invitation size_bytes = %d, used_bytes = %d, want both %d", inbox.SizeBytes, storedBob.UsedBytes, wantBytes)
	}
	parts, err := imip.ExtractParts([]byte(inbox.RawData))
	if err != nil || !parts.HasCalendar || parts.CalendarMethod != "REQUEST" {
		t.Fatalf("bob invitation mail: parts=%+v err=%v", parts, err)
	}
	inv, err := imip.BuildInvitation(parts, "bob@example.com")
	if err != nil || inv == nil || inv.UID != created.UID || inv.Sequence != 0 ||
		inv.Organizer == nil || inv.Organizer.Email != "alice@example.com" || !inv.CanRespond {
		t.Fatalf("bob invitation parse: inv=%+v err=%v", inv, err)
	}
	if sent := latestMail(t, ws, 1, "Sent"); !strings.Contains(sent.Subject, "Invitation") {
		t.Fatalf("organizer sent copy subject=%q", sent.Subject)
	}

	// 编辑事件内容：发送递增 SEQUENCE 的更新通知。
	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/calendar/events/"+itoa(created.ID),
		strings.NewReader(`{"title":"评审更新","description":"desc","location":"Room",`+
			`"start":"2026-12-18T09:00:00Z","end":"2026-12-18T10:00:00Z",`+
			`"attendees":["bob@example.com","outside@external.test"],"etag":"`+created.ETag+`"}`), "application/json")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("update status=%d body=%s", resp.StatusCode, body)
	}
	updated := decodeJSONBody[calendarEventMutationDTO](t, resp.Body)
	resp.Body.Close()
	if updated.Sequence != 1 || len(updated.InviteFailed) != 1 {
		t.Fatalf("unexpected update response: %+v", updated)
	}
	if msgs, _ := stores.Mails.ListAllByUserAndFolder(bob.ID, "INBOX"); len(msgs) != 2 {
		t.Fatalf("bob inbox after update = %d, want 2", len(msgs))
	}
	updateMail := latestMail(t, ws, bob.ID, "INBOX")
	parts, _ = imip.ExtractParts([]byte(updateMail.RawData))
	inv, _ = imip.BuildInvitation(parts, "bob@example.com")
	if inv == nil || inv.Summary != "评审更新" || inv.Sequence != 1 {
		t.Fatalf("update invitation = %+v", inv)
	}

	// 仅移除受邀人：向被移除的 bob 发送 CANCEL，不向其他人发信。
	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/calendar/events/"+itoa(created.ID),
		strings.NewReader(`{"title":"评审更新","description":"desc","location":"Room",`+
			`"start":"2026-12-18T09:00:00Z","end":"2026-12-18T10:00:00Z",`+
			`"attendees":[],"etag":"`+updated.ETag+`"}`), "application/json")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("remove attendee status=%d body=%s", resp.StatusCode, body)
	}
	removed := decodeJSONBody[calendarEventMutationDTO](t, resp.Body)
	resp.Body.Close()
	if removed.Sequence != 2 || len(removed.Attendees) != 0 ||
		len(removed.InviteFailed) != 1 || removed.InviteFailed[0] != "outside@external.test" {
		t.Fatalf("unexpected remove response: %+v", removed)
	}
	cancelMail := latestMail(t, ws, bob.ID, "INBOX")
	parts, _ = imip.ExtractParts([]byte(cancelMail.RawData))
	if !parts.HasCalendar || parts.CalendarMethod != "CANCEL" {
		t.Fatalf("removed attendee cancel mail method=%q", parts.CalendarMethod)
	}
	if inv, _ = imip.BuildInvitation(parts, "bob@example.com"); inv == nil || inv.Method != "CANCEL" || inv.UID != created.UID {
		t.Fatalf("cancel invitation = %+v", inv)
	}

	// 仅新增受邀人：只向新增的 carol 发送 REQUEST。
	resp = apiRequest(t, client, http.MethodPut, srv.URL+"/api/calendar/events/"+itoa(created.ID),
		strings.NewReader(`{"title":"评审更新","description":"desc","location":"Room",`+
			`"start":"2026-12-18T09:00:00Z","end":"2026-12-18T10:00:00Z",`+
			`"attendees":["carol@example.com"],"etag":"`+removed.ETag+`"}`), "application/json")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("add attendee status=%d body=%s", resp.StatusCode, body)
	}
	added := decodeJSONBody[calendarEventMutationDTO](t, resp.Body)
	resp.Body.Close()
	if added.Sequence != 3 || len(added.Attendees) != 1 || added.Attendees[0] != "carol@example.com" {
		t.Fatalf("unexpected add response: %+v", added)
	}
	if msgs, _ := stores.Mails.ListAllByUserAndFolder(bob.ID, "INBOX"); len(msgs) != 3 {
		t.Fatalf("bob inbox after add = %d, want 3", len(msgs))
	}
	carolMail := latestMail(t, ws, carol.ID, "INBOX")
	parts, _ = imip.ExtractParts([]byte(carolMail.RawData))
	if inv, _ = imip.BuildInvitation(parts, "carol@example.com"); inv == nil || inv.Method != "REQUEST" || inv.UID != created.UID {
		t.Fatalf("carol invitation = %+v", inv)
	}

	// 删除事件：向剩余受邀人 carol 发送 CANCEL。
	resp = apiRequest(t, client, http.MethodDelete, srv.URL+"/api/calendar/events/"+itoa(created.ID), nil, "")
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("delete status=%d body=%s", resp.StatusCode, body)
	}
	deleted := decodeJSONBody[struct {
		InviteFailed []string `json:"invite_failed"`
	}](t, resp.Body)
	resp.Body.Close()
	if len(deleted.InviteFailed) != 0 {
		t.Fatalf("delete invite_failed = %v", deleted.InviteFailed)
	}
	deleteCancel := latestMail(t, ws, carol.ID, "INBOX")
	parts, _ = imip.ExtractParts([]byte(deleteCancel.RawData))
	if !parts.HasCalendar || parts.CalendarMethod != "CANCEL" {
		t.Fatalf("delete cancel mail method=%q", parts.CalendarMethod)
	}
	if inv, _ = imip.BuildInvitation(parts, "carol@example.com"); inv == nil || inv.Method != "CANCEL" ||
		inv.UID != created.UID || inv.Sequence < added.Sequence {
		t.Fatalf("delete cancel invitation = %+v", inv)
	}
}

func TestCalendarEventRejectsInvalidAttendee(t *testing.T) {
	ws, _ := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()
	client := loginClient(t, srv, "alice@example.com", "test-password-123")

	resp := apiRequest(t, client, http.MethodPost, srv.URL+"/api/calendar/events",
		strings.NewReader(calendarEventJSON("bad", "2026-12-18T09:00:00Z", "2026-12-18T10:00:00Z",
			[]string{"not-an-email"})), "application/json")
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid attendee status=%d, want 400", resp.StatusCode)
	}
}
