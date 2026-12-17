package imip

import (
	"bytes"
	"encoding/base64"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
)

func testICS(method, status, summary, uid string) string {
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
		"SUMMARY:" + summary,
		"DTSTART;TZID=China Standard Time:20261218T053000",
		"DTEND;TZID=China Standard Time:20261218T073000",
		"SEQUENCE:1",
		"STATUS:" + status,
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n") + "\r\n"
}

func rawMail(t *testing.T, method, ics, textBody, htmlBody string) []byte {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	writePart := func(contentType, bodyText string) {
		t.Helper()
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", contentType)
		header.Set("Content-Transfer-Encoding", "base64")
		part, err := mw.CreatePart(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(base64.StdEncoding.EncodeToString([]byte(bodyText)))); err != nil {
			t.Fatal(err)
		}
	}
	writePart("text/plain; charset=utf-8", textBody)
	if htmlBody != "" {
		writePart("text/html; charset=utf-8", htmlBody)
	}
	writePart("text/calendar; charset=utf-8; method="+method, ics)
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.WriteString("From: organizer@outlook.com\r\n")
	out.WriteString("To: kevin@lmve.net\r\n")
	out.WriteString("Subject: test invite\r\n")
	out.WriteString("MIME-Version: 1.0\r\n")
	out.WriteString("Content-Type: multipart/alternative; boundary=\"" + mw.Boundary() + "\"\r\n")
	out.WriteString("\r\n")
	out.Write(body.Bytes())
	return out.Bytes()
}

func TestExtractPartsAndRequestInvitation(t *testing.T) {
	const uid = "invite-uid-1"
	raw := rawMail(t, "REQUEST", testICS("REQUEST", "CONFIRMED", "222", uid), "", "<p>Teams</p>")
	parts, err := ExtractParts(raw)
	if err != nil {
		t.Fatalf("ExtractParts: %v", err)
	}
	if !parts.HasCalendar || parts.CalendarMethod != "REQUEST" {
		t.Fatalf("calendar not extracted: %+v", parts)
	}
	if strings.TrimSpace(parts.TextBody) != "" {
		t.Fatalf("empty text part became non-empty: %q", parts.TextBody)
	}
	if parts.HTMLBody != "<p>Teams</p>" {
		t.Fatalf("HTMLBody = %q", parts.HTMLBody)
	}
	inv, err := BuildInvitation(parts, "kevin@lmve.net")
	if err != nil {
		t.Fatalf("BuildInvitation: %v", err)
	}
	if inv == nil {
		t.Fatal("nil invitation")
	}
	if inv.Method != "REQUEST" || inv.UID != uid || inv.Sequence != 1 || inv.Summary != "222" {
		t.Fatalf("unexpected invitation: %+v", inv)
	}
	if inv.Start != "2026-12-17T21:30:00Z" || inv.End != "2026-12-17T23:30:00Z" || inv.AllDay {
		t.Fatalf("unexpected times: start=%q end=%q allDay=%v", inv.Start, inv.End, inv.AllDay)
	}
	if inv.Organizer == nil || inv.Organizer.Email != "organizer@outlook.com" {
		t.Fatalf("organizer = %+v", inv.Organizer)
	}
	if inv.Attendee == nil || inv.Attendee.Email != "kevin@lmve.net" || inv.Attendee.PartStat != "NEEDS-ACTION" {
		t.Fatalf("attendee = %+v", inv.Attendee)
	}
	if !inv.CanRespond || inv.Cancelled {
		t.Fatalf("canRespond=%v cancelled=%v", inv.CanRespond, inv.Cancelled)
	}
	if inv, err := BuildInvitation(parts, "organizer@outlook.com"); err != nil || inv == nil || inv.CanRespond {
		t.Fatalf("organizer should not be able to respond: inv=%+v err=%v", inv, err)
	}
	if inv, err := BuildInvitation(parts, "other@example.com"); err != nil || inv == nil || inv.CanRespond {
		t.Fatalf("non-attendee should not be able to respond: inv=%+v err=%v", inv, err)
	}
}

func TestBuildInvitationCancellation(t *testing.T) {
	raw := rawMail(t, "CANCEL", testICS("CANCEL", "CANCELLED", "已取消: 111", "cancel-uid"), "", "")
	parts, err := ExtractParts(raw)
	if err != nil {
		t.Fatalf("ExtractParts: %v", err)
	}
	if strings.TrimSpace(parts.TextBody) != "" {
		t.Fatalf("empty text part was not empty: %q", parts.TextBody)
	}
	inv, err := BuildInvitation(parts, "kevin@lmve.net")
	if err != nil {
		t.Fatalf("BuildInvitation: %v", err)
	}
	if inv == nil || inv.Method != "CANCEL" || !inv.Cancelled || inv.CanRespond {
		t.Fatalf("unexpected cancellation: %+v", inv)
	}
	if inv.UID != "cancel-uid" || inv.Summary != "已取消: 111" {
		t.Fatalf("unexpected cancellation fields: %+v", inv)
	}
}

func TestBuildReply(t *testing.T) {
	raw := rawMail(t, "REQUEST", testICS("REQUEST", "CONFIRMED", "222", "invite-uid-2"), "", "<p>Teams</p>")
	parts, err := ExtractParts(raw)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := BuildInvitation(parts, "kevin@lmve.net")
	if err != nil {
		t.Fatal(err)
	}
	messageID, replyRaw, replyText, err := BuildReply(inv, ReplyInput{
		From:       Address{Email: "kevin@lmve.net"},
		Subject:    "222",
		InReplyTo:  "<orig@example.com>",
		References: "<orig@example.com>",
		PartStat:   "ACCEPTED",
	})
	if err != nil {
		t.Fatalf("BuildReply: %v", err)
	}
	if messageID == "" || replyText != "Accepted: 222" {
		t.Fatalf("messageID=%q text=%q", messageID, replyText)
	}
	replyMessage, err := mail.ReadMessage(strings.NewReader(replyRaw))
	if err != nil {
		t.Fatalf("read reply headers: %v", err)
	}
	if got := replyMessage.Header.Get("In-Reply-To"); got != "<orig@example.com>" {
		t.Fatalf("In-Reply-To = %q", got)
	}
	if got := replyMessage.Header.Get("References"); got != "<orig@example.com>" {
		t.Fatalf("References = %q", got)
	}
	if got := replyMessage.Header.Get("From"); !strings.Contains(got, "kevin@lmve.net") {
		t.Fatalf("From = %q", got)
	}
	replyParts, err := ExtractParts([]byte(replyRaw))
	if err != nil {
		t.Fatalf("parse reply: %v", err)
	}
	if !replyParts.HasCalendar || replyParts.CalendarMethod != "REPLY" {
		t.Fatalf("reply calendar missing: %+v", replyParts)
	}
	for _, want := range []string{"METHOD:REPLY", "PARTSTAT=ACCEPTED", "UID:invite-uid-2", "ORGANIZER"} {
		if !strings.Contains(replyParts.CalendarText, want) {
			t.Fatalf("reply calendar missing %q:\n%s", want, replyParts.CalendarText)
		}
	}
	if got := strings.TrimSpace(replyParts.TextBody); got != "Accepted: 222" {
		t.Fatalf("reply text = %q", got)
	}
}

func TestBuildReplyRejectsInvalidInput(t *testing.T) {
	raw := rawMail(t, "REQUEST", testICS("REQUEST", "CONFIRMED", "222", "invite-uid-3"), "", "")
	parts, _ := ExtractParts(raw)
	inv, _ := BuildInvitation(parts, "kevin@lmve.net")
	if _, _, _, err := BuildReply(inv, ReplyInput{From: Address{Email: "kevin@lmve.net"}, PartStat: "MAYBE"}); err == nil {
		t.Fatal("expected invalid partstat error")
	}
	if _, _, _, err := BuildReply(inv, ReplyInput{From: Address{Email: "kevin@lmve.net"}, PartStat: "ACCEPTED"}); err != nil {
		t.Fatalf("valid reply: %v", err)
	}
}

func TestReplySubject(t *testing.T) {
	if got := ReplySubject("222", "fallback"); got != "Re: 222" {
		t.Fatalf("ReplySubject = %q", got)
	}
	if got := ReplySubject("Re: 222", "fallback"); got != "Re: 222" {
		t.Fatalf("ReplySubject already prefixed = %q", got)
	}
	if got := ReplySubject("", "standing"); got != "Re: standing" {
		t.Fatalf("ReplySubject fallback = %q", got)
	}
}
