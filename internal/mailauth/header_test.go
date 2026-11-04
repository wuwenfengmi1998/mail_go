package mailauth

import (
	"bytes"
	"strings"
	"testing"
)

func TestPrependAuthenticationResultsStripsSpoofedHeaders(t *testing.T) {
	raw := []byte("From: alice@example.com\r\n" +
		"Authentication-Results: evil.example; spf=pass smtp.mailfrom=alice@example.com\r\n" +
		"Received-SPF: pass (evil.example)\r\n" +
		"\tclient-ip=203.0.113.7\r\n" +
		"Subject: hello\r\n" +
		"\r\n" +
		"body line\r\n")

	out := PrependAuthenticationResults(raw, "mail.example.com; spf=fail; dmarc=fail")

	if got := bytes.Count(out, []byte("Authentication-Results:")); got != 1 {
		t.Fatalf("Authentication-Results count = %d, want 1\n%s", got, out)
	}
	if bytes.Contains(out, []byte("evil.example")) {
		t.Fatalf("spoofed Authentication-Results was not stripped:\n%s", out)
	}
	if bytes.Contains(out, []byte("Received-SPF")) {
		t.Fatalf("spoofed Received-SPF was not stripped:\n%s", out)
	}
	if !bytes.Contains(out, []byte("Subject: hello\r\n")) {
		t.Fatalf("legitimate header was removed:\n%s", out)
	}
	if !bytes.HasSuffix(out, []byte("\r\n\r\nbody line\r\n")) {
		t.Fatalf("body was not preserved:\n%s", out)
	}
	if !strings.HasPrefix(string(out), "Authentication-Results: mail.example.com; spf=fail; dmarc=fail\r\n") {
		t.Fatalf("generated header is not first:\n%s", out)
	}
}

func TestPrependAuthenticationResultsLFOnly(t *testing.T) {
	raw := []byte("From: alice@example.com\nSubject: x\n\nbody\n")
	out := PrependAuthenticationResults(raw, "mailgo; spf=pass")

	if !bytes.HasPrefix(out, []byte("Authentication-Results: mailgo; spf=pass\nFrom: alice@example.com\n")) {
		t.Fatalf("unexpected output:\n%s", out)
	}
	if !bytes.HasSuffix(out, []byte("\n\nbody\n")) {
		t.Fatalf("body was not preserved:\n%s", out)
	}
}

func TestPrependAuthenticationResultsEmptyValueKeepsRaw(t *testing.T) {
	raw := []byte("From: a@example.com\r\n\r\nbody")
	out := PrependAuthenticationResults(raw, "  ")
	if !bytes.Equal(out, raw) {
		t.Fatalf("empty header value should leave message unchanged")
	}
}
