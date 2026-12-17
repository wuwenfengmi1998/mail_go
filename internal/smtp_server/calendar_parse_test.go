package smtp_server

import (
	"strings"
	"testing"
)

// A calendar-only multipart/alternative has an empty text/plain part and no
// text/html. It must not fall back to storing the raw MIME headers as text.
func TestParseSMTPMessageCalendarOnlyDoesNotLeakRawMIME(t *testing.T) {
	raw := "From: Bob <bob@example.com>\r\n" +
		"To: kevin <kevin@lmve.net>\r\n" +
		"Subject: Meeting\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=\"cal\"\r\n" +
		"\r\n" +
		"--cal\r\n" +
		"Content-Type: text/plain; charset=\"gb2312\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		"--cal\r\n" +
		"Content-Type: text/calendar; charset=\"utf-8\"; method=CANCEL\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		"QkVHSU46VkNBTEVOREFSDQpNRVRIT0Q6Q0FOQ0VMDQpWRVJTSU9OOjIuMA0KRU5EOlZDQUxFTkRBUg0K\r\n" +
		"--cal--\r\n"
	parsed, err := parseSMTPMessage([]byte(raw))
	if err != nil {
		t.Fatalf("parseSMTPMessage: %v", err)
	}
	if !parsed.hasCalendar {
		t.Fatal("calendar part was not detected")
	}
	if parsed.textBody != "" || parsed.htmlBody != "" {
		t.Fatalf("calendar-only message has a body: text=%q html=%q", parsed.textBody, parsed.htmlBody)
	}
	if strings.Contains(parsed.textBody, "Content-Type:") || strings.Contains(parsed.textBody, "--cal") {
		t.Fatalf("raw MIME leaked into textBody: %q", parsed.textBody)
	}
}
