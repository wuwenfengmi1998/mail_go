package outbound

import (
	"strings"
	"testing"

	"mail_go/internal/db"
	dkimgen "mail_go/internal/dkim"

	msgauthdkim "github.com/emersion/go-msgauth/dkim"
)

func TestSignDKIMAndVerify(t *testing.T) {
	privPEM, pubPEM, err := dkimgen.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	_ = pubPEM

	raw := []byte("From: kevin@lmve.net\r\nTo: someone@example.com\r\nSubject: hello\r\n\r\nbody\r\n")

	signed, err := SignDKIM(raw, "lmve.net", "default", privPEM)
	if err != nil {
		t.Fatalf("SignDKIM: %v", err)
	}
	if !strings.Contains(string(signed), "DKIM-Signature") {
		t.Fatalf("signed message missing DKIM-Signature header")
	}

	verifications, err := msgauthdkim.Verify(strings.NewReader(string(signed)))
	if err != nil {
		t.Fatalf("dkim.Verify: %v", err)
	}
	if len(verifications) != 1 {
		t.Fatalf("expected 1 signature, got %d", len(verifications))
	}
	if verifications[0].Domain != "lmve.net" {
		t.Fatalf("unexpected signature: %+v", verifications[0])
	}
}

func TestSignDKIMEmptyKeyReturnsUnsigned(t *testing.T) {
	raw := []byte("From: kevin@lmve.net\r\nTo: someone@example.com\r\nSubject: hello\r\n\r\nbody\r\n")
	out, err := SignDKIM(raw, "lmve.net", "default", "")
	if err != nil {
		t.Fatalf("SignDKIM with empty key should not fail: %v", err)
	}
	if string(out) != string(raw) {
		t.Fatalf("message changed despite empty key")
	}
}

// TestSignAndStampLocalSubmission 验证本地认证提交的签名与
// Authentication-Results 标记，并确认签名可用域公钥独立验签。
func TestSignAndStampLocalSubmission(t *testing.T) {
	privPEM, pubPEM, err := dkimgen.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	dom := &db.Domain{Name: "lmve.net", DkimSelector: "default", DkimPrivateKey: privPEM, DkimPublicKey: pubPEM}

	raw := []byte("From: kevin@lmve.net\r\nTo: hermes@lmve.net\r\nSubject: hello\r\nMessage-ID: <x@lmve.net>\r\n\r\nbody\r\n")
	stamped, err := SignAndStampLocalSubmission(raw, "kevin@lmve.net", dom, "lmve.net")
	if err != nil {
		t.Fatalf("SignAndStampLocalSubmission: %v", err)
	}
	prefix := "Authentication-Results: lmve.net; dkim=pass header.d=lmve.net header.i=@lmve.net header.s=default\r\n"
	if !strings.HasPrefix(string(stamped), prefix) {
		t.Fatalf("unexpected header:\n%s", stamped)
	}
	if !strings.Contains(string(stamped), "DKIM-Signature:") {
		t.Fatalf("missing DKIM-Signature:\n%s", stamped)
	}

	record := dkimgen.GetDKIMDNSRecord(pubPEM)
	verifications, err := msgauthdkim.VerifyWithOptions(strings.NewReader(string(stamped)), &msgauthdkim.VerifyOptions{
		LookupTXT: func(string) ([]string, error) { return []string{record}, nil },
	})
	if err != nil {
		t.Fatalf("dkim.Verify: %v", err)
	}
	if len(verifications) != 1 || verifications[0].Err != nil || verifications[0].Domain != "lmve.net" {
		t.Fatalf("signature not valid: %+v", verifications)
	}
}

// TestSignAndStampLocalSubmissionRejectsKeyMismatch 验证公私钥不匹配时
// 不写 dkim=pass，且原消息保持不变。
func TestSignAndStampLocalSubmissionRejectsKeyMismatch(t *testing.T) {
	privPEM, _, err := dkimgen.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	_, otherPubPEM, err := dkimgen.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	dom := &db.Domain{Name: "lmve.net", DkimSelector: "default", DkimPrivateKey: privPEM, DkimPublicKey: otherPubPEM}

	raw := []byte("From: kevin@lmve.net\r\nTo: hermes@lmve.net\r\nSubject: hello\r\n\r\nbody\r\n")
	out, err := SignAndStampLocalSubmission(raw, "kevin@lmve.net", dom, "lmve.net")
	if err == nil {
		t.Fatal("expected self-verification error for mismatched key pair")
	}
	if string(out) != string(raw) {
		t.Fatalf("message must stay unchanged on failure:\n%s", out)
	}
}
