// Package avatar 负责外部头像 URL 模板校验、邮箱哈希与占位符替换，
// 以及由服务器代理拉取外部头像图片。
package avatar

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

const (
	// DefaultURLTemplate 是默认的 Gravatar 头像地址模板。
	// d=404 使未注册 Gravatar 的邮箱返回 404，前端据此回退到字母头像。
	DefaultURLTemplate = "https://www.gravatar.com/avatar/{hash}?s={size}&d=404"
	// MinSize 与 MaxSize 是请求头像尺寸的上下限（像素）。
	MinSize = 16
	MaxSize = 512
	// DefaultSize 是未指定或无效尺寸时使用的默认值。
	DefaultSize = 96
	// MaxTemplateLen 是 URL 模板允许的最大长度。
	MaxTemplateLen = 1024
)

// TemplateError 是 URL 模板校验错误，携带 i18n 键与格式化参数，
// 便于 HTTP 层按请求语言本地化返回。
type TemplateError struct {
	Key  string
	Args []interface{}
}

func (e *TemplateError) Error() string {
	if len(e.Args) == 0 {
		return e.Key
	}
	return fmt.Sprintf(e.Key, e.Args...)
}

// NormalizeEmail 规范化用于 Gravatar 哈希的邮箱：去除首尾空白并转小写。
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// HashEmail 返回规范化邮箱的 MD5 十六进制摘要。
func HashEmail(email string) string {
	sum := md5.Sum([]byte(NormalizeEmail(email)))
	return hex.EncodeToString(sum[:])
}

// ClampSize 将头像尺寸限制在 [MinSize, MaxSize] 范围内。
func ClampSize(size int) int {
	if size <= 0 {
		return DefaultSize
	}
	if size < MinSize {
		return MinSize
	}
	if size > MaxSize {
		return MaxSize
	}
	return size
}

// ValidateTemplate 校验管理员配置的 URL 模板。
func ValidateTemplate(tpl string) error {
	trimmed := strings.TrimSpace(tpl)
	if trimmed == "" {
		return &TemplateError{Key: "URL 模板不能为空"}
	}
	if len(trimmed) > MaxTemplateLen {
		return &TemplateError{Key: "URL 模板过长（最多 %d 个字符）", Args: []interface{}{MaxTemplateLen}}
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return &TemplateError{Key: "URL 模板不能包含控制字符"}
		}
	}
	if !strings.Contains(trimmed, "{hash}") && !strings.Contains(trimmed, "{email}") {
		return &TemplateError{Key: "URL 模板必须包含 {hash} 或 {email} 占位符"}
	}
	if _, err := renderAndValidate(trimmed, "user@example.com", DefaultSize); err != nil {
		return err
	}
	return nil
}

// RenderURL 将邮箱与尺寸代入模板并返回最终的上游 URL。
func RenderURL(tpl, email string, size int) (string, error) {
	trimmed := strings.TrimSpace(tpl)
	if trimmed == "" {
		return "", &TemplateError{Key: "URL 模板不能为空"}
	}
	return renderAndValidate(trimmed, email, size)
}

func renderAndValidate(tpl, email string, size int) (string, error) {
	normalized := NormalizeEmail(email)
	rendered := strings.NewReplacer(
		"{hash}", HashEmail(normalized),
		"{email}", url.QueryEscape(normalized),
		"{size}", strconv.Itoa(ClampSize(size)),
	).Replace(tpl)
	parsed, err := url.Parse(rendered)
	if err != nil {
		return "", &TemplateError{Key: "URL 模板无效: %v", Args: []interface{}{err}}
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", &TemplateError{Key: "URL 模板仅支持 http 或 https 协议"}
	}
	if parsed.Host == "" {
		return "", &TemplateError{Key: "URL 模板缺少主机名"}
	}
	return parsed.String(), nil
}
