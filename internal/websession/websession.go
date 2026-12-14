// Package websession 定义 Web 登录会话的共享常量与会话 ID 生成逻辑。
// 会话状态持久化在数据库中，cookie 仅保存随机 sessionID；这样退出、
// 改密、管理员禁用等操作可以在服务端精确撤销会话。
package websession

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

const (
	// CookieKey 是会话 cookie 中保存 sessionID 的键名。
	CookieKey = "sessionID"
	// AbsoluteMaxAge 是会话绝对有效期：从首次登录起超过后强制重新登录。
	AbsoluteMaxAge = 7 * 24 * time.Hour
	// SlidingRefresh 是滑动续期阈值：距上次续期超过该时长才写回
	// renewedAt，避免每个请求都写数据库/cookie。
	SlidingRefresh = 12 * time.Hour

	sessionIDBytes = 32
)

// NewID 生成随机会话 ID（32 字节，hex 编码后 64 字符）。
func NewID() (string, error) {
	buf := make([]byte, sessionIDBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成会话 ID 失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
