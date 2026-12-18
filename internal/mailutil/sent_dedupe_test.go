package mailutil

import "testing"

func TestSentDedupeKeyNormalizesAddresses(t *testing.T) {
	k1 := SentDedupeKey(1, "<abc@example.com>", "Alice <alice@example.com>",
		"Bob <bob@example.com>, carol@example.com", "")
	k2 := SentDedupeKey(1, "abc@example.com", "alice@example.com",
		"CAROL@EXAMPLE.COM, BOB@example.com", "")
	if k1 == "" || k1 != k2 {
		t.Fatalf("normalized keys differ: %q vs %q", k1, k2)
	}

	// 不同用户、收件人或 Cc 都必须得到不同键。
	if k3 := SentDedupeKey(2, "<abc@example.com>", "Alice <alice@example.com>",
		"Bob <bob@example.com>, carol@example.com", ""); k3 == k1 {
		t.Fatalf("different user produced same key %q", k3)
	}
	if k4 := SentDedupeKey(1, "<abc@example.com>", "Alice <alice@example.com>",
		"other@example.com", ""); k4 == k1 {
		t.Fatalf("different recipient produced same key %q", k4)
	}
	if k5 := SentDedupeKey(1, "<abc@example.com>", "Alice <alice@example.com>",
		"Bob <bob@example.com>", ""); k5 == k1 {
		t.Fatalf("missing Cc recipient produced same key %q", k5)
	}
	if k6 := SentDedupeKey(1, "<abc@example.com>", "Alice <alice@example.com>",
		"carol@example.com", "Bob <bob@example.com>"); k6 != k1 {
		t.Fatalf("To/Cc split should not affect recipient set: %q vs %q", k6, k1)
	}

	// 显示名含逗号导致整串地址解析失败时，仍应只按邮箱地址比较。
	k7 := SentDedupeKey(1, "<abc@example.com>", "Alice <alice@example.com>",
		"Doe, John <john@example.com>", "")
	k8 := SentDedupeKey(1, "<abc@example.com>", "Alice <alice@example.com>",
		"John <john@example.com>", "")
	if k7 == "" || k7 != k8 {
		t.Fatalf("malformed display name changed key: %q vs %q", k7, k8)
	}

	if got := SentDedupeKey(1, "", "alice@example.com", "bob@example.com", ""); got != "" {
		t.Fatalf("empty Message-ID key = %q, want empty", got)
	}
}
