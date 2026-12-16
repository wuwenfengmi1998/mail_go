package avatar

import (
	"strings"
	"testing"
)

func TestHashEmailNormalizes(t *testing.T) {
	// MD5("test@example.com") = 55502f40dc8b7c769880b10874abc9d0
	const want = "55502f40dc8b7c769880b10874abc9d0"
	if got := HashEmail("  Test@Example.COM "); got != want {
		t.Fatalf("HashEmail = %q, want %q", got, want)
	}
}

func TestRenderURLDefaultGravatar(t *testing.T) {
	got, err := RenderURL(DefaultURLTemplate, " Test@Example.com ", 40)
	if err != nil {
		t.Fatalf("RenderURL: %v", err)
	}
	want := "https://www.gravatar.com/avatar/55502f40dc8b7c769880b10874abc9d0?s=40&d=404"
	if got != want {
		t.Fatalf("RenderURL = %q, want %q", got, want)
	}
}

func TestRenderURLEmailAndSizePlaceholders(t *testing.T) {
	got, err := RenderURL("https://cdn.example.com/a?u={email}&s={size}", "a+b@example.com", 9999)
	if err != nil {
		t.Fatalf("RenderURL: %v", err)
	}
	if !strings.Contains(got, "u=a%2Bb%40example.com") {
		t.Fatalf("email placeholder not encoded: %q", got)
	}
	if !strings.Contains(got, "s=512") {
		t.Fatalf("size not clamped: %q", got)
	}
}

func TestClampSize(t *testing.T) {
	cases := map[int]int{0: DefaultSize, -1: DefaultSize, 1: MinSize, 16: 16, 96: 96, 512: 512, 1000: MaxSize}
	for in, want := range cases {
		if got := ClampSize(in); got != want {
			t.Fatalf("ClampSize(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestValidateTemplate(t *testing.T) {
	if err := ValidateTemplate(DefaultURLTemplate); err != nil {
		t.Fatalf("default template should be valid: %v", err)
	}
	invalid := []string{
		"",
		"   ",
		"ftp://example.com/{hash}",
		"https://example.com/static.png",
		"https:///path/{hash}",
		"not a url {hash}",
		"https://example.com/{hash}\nX-Injected: 1",
	}
	for _, tpl := range invalid {
		if err := ValidateTemplate(tpl); err == nil {
			t.Fatalf("ValidateTemplate(%q) should fail", tpl)
		}
	}
}
