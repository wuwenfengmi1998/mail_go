package auth

// OAuth2 邮箱解析回归测试（#22）：仅接受已验证邮箱——未验证邮箱可能
// 不属于该账号所有者，放行会允许冒充既有用户登录（账号接管）。

import (
	"strings"
	"testing"
)

func TestParseGitHubEmailPrefersVerifiedPrimary(t *testing.T) {
	body := []byte(`[{"email":"p@example.com","primary":true,"verified":true}]`)
	email, err := parseGitHubEmail(body)
	if err != nil {
		t.Fatalf("parseGitHubEmail: %v", err)
	}
	if email != "p@example.com" {
		t.Fatalf("email = %q, want p@example.com", email)
	}
}

func TestParseGitHubEmailSkipsUnverifiedPrimary(t *testing.T) {
	// 主邮箱未验证：不能用它登录，回退到任一已验证邮箱
	body := []byte(`[
		{"email":"unverified@example.com","primary":true,"verified":false},
		{"email":"verified@example.com","primary":false,"verified":true}
	]`)
	email, err := parseGitHubEmail(body)
	if err != nil {
		t.Fatalf("parseGitHubEmail: %v", err)
	}
	if email != "verified@example.com" {
		t.Fatalf("email = %q, want verified@example.com", email)
	}
}

func TestParseGitHubEmailRejectsAllUnverified(t *testing.T) {
	body := []byte(`[
		{"email":"a@example.com","primary":true,"verified":false},
		{"email":"b@example.com","primary":false,"verified":false}
	]`)
	_, err := parseGitHubEmail(body)
	if err == nil || !strings.Contains(err.Error(), "已验证") {
		t.Fatalf("expected unverified-email rejection, got %v", err)
	}
}

func TestParseGitHubEmailMalformedBody(t *testing.T) {
	if _, err := parseGitHubEmail([]byte("not json")); err == nil {
		t.Fatal("expected error for malformed body")
	}
}

func TestParseGoogleEmailAcceptsVerified(t *testing.T) {
	email, err := parseGoogleEmail([]byte(`{"email":"a@example.com","verified_email":true}`))
	if err != nil {
		t.Fatalf("parseGoogleEmail: %v", err)
	}
	if email != "a@example.com" {
		t.Fatalf("email = %q, want a@example.com", email)
	}
}

func TestParseGoogleEmailRejectsUnverified(t *testing.T) {
	if _, err := parseGoogleEmail([]byte(`{"email":"a@example.com","verified_email":false}`)); err == nil {
		t.Fatal("expected rejection for verified_email=false")
	}
	// verified_email 缺失按未验证处理（fail closed）
	if _, err := parseGoogleEmail([]byte(`{"email":"a@example.com"}`)); err == nil {
		t.Fatal("expected rejection when verified_email is missing")
	}
}
