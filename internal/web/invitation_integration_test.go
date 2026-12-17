package web

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/imip"
	"mail_go/internal/store"

	"golang.org/x/crypto/bcrypt"
)

func invitationTestICS(method, uid, summary, organizer string, sequence int) string {
	status := "CONFIRMED"
	if method == "CANCEL" {
		status = "CANCELLED"
	}
	return strings.Join([]string{
		"BEGIN:VCALENDAR",
		"METHOD:" + method,
		"PRODID:Microsoft Exchange Server 2010",
		"VERSION:2.0",
		"BEGIN:VTIMEZONE",
		"TZID:China Standard Time",
		"BEGIN:STANDARD",
		"DTSTART:16010101T000000",
		"TZOFFSETFROM:+0800",
		"TZOFFSETTO:+0800",
		"END:STANDARD",
		"END:VTIMEZONE",
		"BEGIN:VEVENT",
		"ORGANIZER:mailto:" + organizer,
		"ATTENDEE;CN=Alice;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:alice@example.com",
		"UID:" + uid,
		"SUMMARY:" + summary,
		"DTSTART;TZID=China Standard Time:20261218T053000",
		"DTEND;TZID=China Standard Time:20261218T073000",
		"DTSTAMP:20261217T000000Z",
		fmt.Sprintf("SEQUENCE:%d", sequence),
		"STATUS:" + status,
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n") + "\r\n"
}

func invitationRawMail(t *testing.T, method, uid, summary, textBody, htmlBody string) []byte {
	t.Helper()
	return invitationRawMailWithOrganizer(t, method, uid, summary, textBody, htmlBody, "bob@example.com", 1)
}

func invitationRawMailWithOrganizer(t *testing.T, method, uid, summary, textBody, htmlBody, organizer string, sequence int) []byte {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	writePart := func(contentType, value string) {
		t.Helper()
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", contentType)
		h.Set("Content-Transfer-Encoding", "base64")
		part, err := mw.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(base64.StdEncoding.EncodeToString([]byte(value)))); err != nil {
			t.Fatal(err)
		}
	}
	writePart("text/plain; charset=utf-8", textBody)
	if htmlBody != "" {
		writePart("text/html; charset=utf-8", htmlBody)
	}
	writePart("text/calendar; charset=utf-8; method="+method, invitationTestICS(method, uid, summary, organizer, sequence))
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.WriteString("From: Bob <bob@example.com>\r\n")
	out.WriteString("To: Alice <alice@example.com>\r\n")
	out.WriteString("Subject: Meeting\r\n")
	out.WriteString("Message-ID: <invite-1@example.com>\r\n")
	out.WriteString("MIME-Version: 1.0\r\n")
	out.WriteString("Content-Type: multipart/alternative; boundary=\"" + mw.Boundary() + "\"\r\n\r\n")
	out.Write(body.Bytes())
	return out.Bytes()
}

func createInvitationMessage(t *testing.T, stores *store.Stores, userID uint, raw []byte, verifiedFrom string) *db.Message {
	t.Helper()
	message := &db.Message{
		UserID:       userID,
		Folder:       "INBOX",
		FromAddr:     "Bob <bob@example.com>",
		VerifiedFrom: verifiedFrom,
		ToAddr:       "alice@example.com",
		Subject:      "Meeting",
		MessageID:    "<invite-1@example.com>",
		TextBody:     "ARC-Seal: leaked raw MIME",
		HtmlBody:     "stale html",
		RawData:      string(raw),
		Date:         time.Now(),
	}
	if err := stores.Mails.Create(message); err != nil {
		t.Fatal(err)
	}
	return message
}

type inviteDetailResponse struct {
	TextBody       string `json:"text_body"`
	HTMLBody       string `json:"html_body"`
	CalendarInvite *struct {
		Method     string `json:"method"`
		Summary    string `json:"summary"`
		CanRespond bool   `json:"can_respond"`
		CanRemove  bool   `json:"can_remove"`
		EventETag  string `json:"event_etag"`
		EventTitle string `json:"event_title"`
		Cancelled  bool   `json:"cancelled"`
		Response   string `json:"response"`
	} `json:"calendar_invite"`
}

func fetchInviteDetail(t *testing.T, client *http.Client, baseURL string, id uint) inviteDetailResponse {
	t.Helper()
	resp := apiRequest(t, client, http.MethodGet, fmt.Sprintf("%s/api/messages/%d", baseURL, id), nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail status=%d", resp.StatusCode)
	}
	detail := decodeJSONBody[inviteDetailResponse](t, resp.Body)
	resp.Body.Close()
	return detail
}

func TestCalendarInvitationRespondFlow(t *testing.T) {
	ws, stores := newTestWebServer(t, "0123456789abcdef0123456789abcdef")
	domain, err := stores.Domains.GetByName("example.com")
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password-123"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	bob := &db.User{Username: "bob", PasswordHash: string(hash), DomainID: domain.ID, IsActive: true}
	if err := stores.Users.Create(bob); err != nil {
		t.Fatal(err)
	}
	bob, err = stores.Users.GetByEmail("bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	alice, err := stores.Users.GetByEmail("alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	raw := invitationRawMail(t, "REQUEST", "web-uid-1", "Meeting", "Teams", "<p>Teams</p>")
	message := createInvitationMessage(t, stores, alice.ID, raw, "bob@example.com")

	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()
	client := loginClient(t, srv, "alice@example.com", "test-password-123")

	detail := fetchInviteDetail(t, client, srv.URL, message.ID)
	if detail.TextBody != "Teams" || detail.HTMLBody != "<p>Teams</p>" {
		t.Fatalf("body repair failed: text=%q html=%q", detail.TextBody, detail.HTMLBody)
	}
	if detail.CalendarInvite == nil || detail.CalendarInvite.Method != "REQUEST" ||
		!detail.CalendarInvite.CanRespond || detail.CalendarInvite.Response != "" {
		t.Fatalf("unexpected invite detail: %+v", detail.CalendarInvite)
	}

	respond := func(action string) int {
		t.Helper()
		resp := apiRequest(t, client, http.MethodPost,
			fmt.Sprintf("%s/api/messages/%d/calendar-invite/respond", srv.URL, message.ID),
			strings.NewReader(`{"action":"`+action+`"}`), "application/json")
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if status := respond("accept"); status != http.StatusOK {
		t.Fatalf("accept status=%d", status)
	}

	coll, err := stores.Dav.GetCollection(alice.ID, db.DavKindCalendar, "default")
	if err != nil {
		t.Fatal(err)
	}
	resources, err := stores.Dav.ListResources(coll.ID)
	if err != nil || len(resources) != 1 {
		t.Fatalf("calendar resources=%d err=%v", len(resources), err)
	}
	if !strings.Contains(resources[0].Data, "PARTSTAT=ACCEPTED") {
		t.Fatalf("imported event missing ACCEPTED:\n%s", resources[0].Data)
	}

	bobInbox, bobTotal, err := stores.Mails.ListByUserAndFolder(bob.ID, "INBOX", 1, 10)
	if err != nil || bobTotal != 1 || len(bobInbox) != 1 {
		t.Fatalf("bob inbox total=%d len=%d err=%v", bobTotal, len(bobInbox), err)
	}
	replyParts, err := imip.ExtractParts([]byte(bobInbox[0].RawData))
	if err != nil || !replyParts.HasCalendar || replyParts.CalendarMethod != "REPLY" {
		t.Fatalf("reply calendar: %+v err=%v", replyParts, err)
	}
	if !strings.Contains(replyParts.CalendarText, "PARTSTAT=ACCEPTED") ||
		!strings.Contains(replyParts.CalendarText, "METHOD:REPLY") {
		t.Fatalf("reply calendar content:\n%s", replyParts.CalendarText)
	}
	_, sentTotal, err := stores.Mails.ListByUserAndFolder(alice.ID, "Sent", 1, 10)
	if err != nil || sentTotal != 1 {
		t.Fatalf("alice sent total=%d err=%v", sentTotal, err)
	}
	answered, err := stores.Mails.GetByID(message.ID)
	if err != nil || !answered.IsAnswered {
		t.Fatalf("original answered=%v err=%v", answered, err)
	}

	if status := respond("accept"); status != http.StatusOK {
		t.Fatalf("idempotent accept status=%d", status)
	}
	_, bobTotal, _ = stores.Mails.ListByUserAndFolder(bob.ID, "INBOX", 1, 10)
	_, sentTotal, _ = stores.Mails.ListByUserAndFolder(alice.ID, "Sent", 1, 10)
	if bobTotal != 1 || sentTotal != 1 {
		t.Fatalf("idempotent accept sent duplicates: bob=%d sent=%d", bobTotal, sentTotal)
	}
	detail = fetchInviteDetail(t, client, srv.URL, message.ID)
	if detail.CalendarInvite == nil || detail.CalendarInvite.Response != "ACCEPTED" {
		t.Fatalf("response after accept: %+v", detail.CalendarInvite)
	}

	if status := respond("decline"); status != http.StatusOK {
		t.Fatalf("decline status=%d", status)
	}
	resources, _ = stores.Dav.ListResources(coll.ID)
	if len(resources) != 0 {
		t.Fatalf("decline left %d calendar resources", len(resources))
	}
	_, bobTotal, _ = stores.Mails.ListByUserAndFolder(bob.ID, "INBOX", 1, 10)
	_, sentTotal, _ = stores.Mails.ListByUserAndFolder(alice.ID, "Sent", 1, 10)
	if bobTotal != 2 || sentTotal != 2 {
		t.Fatalf("decline replies: bob=%d sent=%d", bobTotal, sentTotal)
	}
	detail = fetchInviteDetail(t, client, srv.URL, message.ID)
	if detail.CalendarInvite == nil || detail.CalendarInvite.Response != "DECLINED" {
		t.Fatalf("response after decline: %+v", detail.CalendarInvite)
	}

	// Re-accept and then send a cancellation. Only a confirmed POST removes the event.
	if status := respond("accept"); status != http.StatusOK {
		t.Fatalf("re-accept status=%d", status)
	}
	cancelRaw := invitationRawMail(t, "CANCEL", "web-uid-1", "Mail subject", "", "")
	cancelMessage := createInvitationMessage(t, stores, alice.ID, cancelRaw, "bob@example.com")
	cancelDetail := fetchInviteDetail(t, client, srv.URL, cancelMessage.ID)
	if cancelDetail.TextBody != "" || cancelDetail.HTMLBody != "" {
		t.Fatalf("cancellation body leak: text=%q html=%q", cancelDetail.TextBody, cancelDetail.HTMLBody)
	}
	if cancelDetail.CalendarInvite == nil || !cancelDetail.CalendarInvite.Cancelled ||
		cancelDetail.CalendarInvite.Method != "CANCEL" || cancelDetail.CalendarInvite.CanRespond ||
		!cancelDetail.CalendarInvite.CanRemove || cancelDetail.CalendarInvite.EventETag == "" || cancelDetail.CalendarInvite.EventTitle != "Meeting" {
		t.Fatalf("cancellation invite detail: %+v", cancelDetail.CalendarInvite)
	}
	resources, _ = stores.Dav.ListResources(coll.ID)
	if len(resources) != 1 {
		t.Fatalf("viewing a cancellation changed the calendar: %d resources", len(resources))
	}

	remove := func(id uint, etag string) int {
		t.Helper()
		resp := apiRequest(t, client, http.MethodPost,
			fmt.Sprintf("%s/api/messages/%d/calendar-invite/respond", srv.URL, id),
			strings.NewReader(fmt.Sprintf(`{"action":"remove","event_etag":%q}`, etag)), "application/json")
		defer resp.Body.Close()
		return resp.StatusCode
	}
	etag := cancelDetail.CalendarInvite.EventETag
	for _, tc := range []struct {
		name, organizer, verifiedFrom string
		sequence, status              int
	}{
		{"unverified sender", "bob@example.com", "", 1, http.StatusForbidden},
		{"different sender", "bob@example.com", "other@example.com", 1, http.StatusForbidden},
		{"different organizer", "other@example.com", "other@example.com", 1, http.StatusConflict},
		{"stale sequence", "bob@example.com", "bob@example.com", 0, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := invitationRawMailWithOrganizer(t, "CANCEL", "web-uid-1", "Meeting", "", "", tc.organizer, tc.sequence)
			msg := createInvitationMessage(t, stores, alice.ID, raw, tc.verifiedFrom)
			if detail := fetchInviteDetail(t, client, srv.URL, msg.ID); detail.CalendarInvite == nil || detail.CalendarInvite.CanRemove {
				t.Fatalf("unexpected remove permission: %+v", detail.CalendarInvite)
			}
			if status := remove(msg.ID, etag); status != tc.status {
				t.Fatalf("remove status = %d, want %d", status, tc.status)
			}
		})
	}
	if status := remove(cancelMessage.ID, "stale-etag"); status != http.StatusConflict {
		t.Fatalf("stale confirmation status = %d", status)
	}
	if status := remove(cancelMessage.ID, etag); status != http.StatusOK {
		t.Fatalf("confirmed removal status = %d", status)
	}
	resources, _ = stores.Dav.ListResources(coll.ID)
	if len(resources) != 0 {
		t.Fatalf("cancellation left %d calendar resources", len(resources))
	}
	if detail := fetchInviteDetail(t, client, srv.URL, cancelMessage.ID); detail.CalendarInvite == nil || detail.CalendarInvite.CanRemove {
		t.Fatalf("remove button remained after deletion: %+v", detail.CalendarInvite)
	}
}
