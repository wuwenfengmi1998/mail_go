package store

import "testing"

// TestIsLoopbackIP 验证回环地址判定：明文认证仅放行回环来源（#25），
// 非 IP 字符串（如 net.Pipe 的 "pipe"）一律视为非回环。
func TestIsLoopbackIP(t *testing.T) {
	loopback := []string{"127.0.0.1", "127.9.9.9", "::1"}
	for _, ip := range loopback {
		if !IsLoopbackIP(ip) {
			t.Fatalf("IsLoopbackIP(%q) = false, want true", ip)
		}
	}
	external := []string{"203.0.113.5", "", "pipe", "not-an-ip"}
	for _, ip := range external {
		if IsLoopbackIP(ip) {
			t.Fatalf("IsLoopbackIP(%q) = true, want false", ip)
		}
	}
}
