package mailsearch

import (
	"bufio"
	"strings"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/mailutil"

	"github.com/emersion/go-message/textproto"
)

// Candidate 是单封邮件的搜索视图：统一提供主题/收发件人/附件名/可见正文/
// 全部邮件头/大小/日期/标志等字段，并缓存派生数据避免重复解析。
// Web 与 IMAP 搜索都通过它交给共享匹配器求值。
type Candidate struct {
	Msg *db.Message

	// 邮箱内位置/范围上界，仅 IMAP UID/序号条件使用。
	Seq    uint32
	UID    uint32
	MaxSeq uint32
	MaxUID uint32

	attachmentNamesLower []string

	rawSize    int64
	rawSizeSet bool

	headers     map[string][]string
	headersDone bool

	bodyLower string
	bodyDone  bool

	textLower string
	textDone  bool
}

// CandidateOptions 为适配器提供的候选邮件附加信息。
type CandidateOptions struct {
	// Attachments 是附件文件名列表（Web 搜索附件名匹配使用）。
	Attachments []string
	// RawSize 允许调用方传入 RFC822 大小（IMAP 在 RawData 为空时可按字段
	// 重建原始邮件计算大小，而不必在共享包内依赖 IMAP 的构造逻辑）。
	RawSize int64
	// RawSizeKnown 为 true 时使用 RawSize，即使其值为 0。
	RawSizeKnown bool
}

// NewCandidate 基于数据库邮件构造搜索候选。
func NewCandidate(msg *db.Message, opts CandidateOptions) *Candidate {
	c := &Candidate{
		Msg:        msg,
		rawSize:    opts.RawSize,
		rawSizeSet: opts.RawSizeKnown,
	}
	if len(opts.Attachments) > 0 {
		c.attachmentNamesLower = make([]string, 0, len(opts.Attachments))
		for _, name := range opts.Attachments {
			c.attachmentNamesLower = append(c.attachmentNamesLower, strings.ToLower(name))
		}
	}
	return c
}

// RawSize 返回 RFC822 邮件大小（与 FETCH RFC822.SIZE 共用口径）。
func (c *Candidate) RawSize() int64 {
	if c.rawSizeSet {
		return c.rawSize
	}
	c.rawSizeSet = true
	if c.Msg != nil {
		c.rawSize = int64(len(c.Msg.RawData))
	}
	return c.rawSize
}

// loadHeaders 懒加载邮件头（小写 key -> 解码后的头值列表）。优先解析
// RawData（支持 Bcc 与任意头并解码 RFC 2047），同时合并数据库中的标准
// 字段作为旧数据/无 RawData 邮件的兜底。
func (c *Candidate) loadHeaders() map[string][]string {
	if c.headersDone {
		return c.headers
	}
	c.headersDone = true
	c.headers = make(map[string][]string)
	if c.Msg == nil {
		return c.headers
	}
	appendHeader := func(key, value string, skipEmpty bool) {
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" {
			return
		}
		if skipEmpty && strings.TrimSpace(value) == "" {
			return
		}
		c.headers[key] = append(c.headers[key], value)
	}

	if c.Msg.RawData != "" {
		hdr, err := textproto.ReadHeader(bufio.NewReader(strings.NewReader(c.Msg.RawData)))
		if err == nil {
			fields := hdr.Fields()
			for fields.Next() {
				appendHeader(fields.Key(), mailutil.DecodeRFC2047(fields.Value()), false)
			}
		}
	}

	appendHeader("subject", c.Msg.Subject, true)
	appendHeader("from", c.Msg.FromAddr, true)
	appendHeader("to", c.Msg.ToAddr, true)
	appendHeader("cc", c.Msg.CcAddr, true)
	if c.Msg.MessageID != "" {
		appendHeader("message-id", c.Msg.MessageID, true)
	}
	if !c.Msg.Date.IsZero() {
		appendHeader("date", c.Msg.Date.Format(time.RFC1123Z), true)
	}
	return c.headers
}

// HeaderValues 返回指定邮件头（大小写不敏感）的解码后值列表。
func (c *Candidate) HeaderValues(name string) []string {
	return c.loadHeaders()[strings.ToLower(strings.TrimSpace(name))]
}

// bodyText 返回小写化的可见正文：TextBody + HTML 转文本后的 HtmlBody。
func (c *Candidate) bodyText() string {
	if c.bodyDone {
		return c.bodyLower
	}
	c.bodyDone = true
	if c.Msg == nil {
		return ""
	}
	parts := make([]string, 0, 2)
	if c.Msg.TextBody != "" {
		parts = append(parts, c.Msg.TextBody)
	}
	if c.Msg.HtmlBody != "" {
		parts = append(parts, HTMLToText(c.Msg.HtmlBody))
	}
	c.bodyLower = strings.ToLower(strings.Join(parts, "\n"))
	return c.bodyLower
}

// BodyText 返回可见正文（小写），供匹配与测试使用。
func (c *Candidate) BodyText() string {
	return c.bodyText()
}

// fullText 返回小写化的完整文本（全部邮件头 + 标准字段 + 可见正文），
// 对应 IMAP TEXT 搜索语义。
func (c *Candidate) fullText() string {
	if c.textDone {
		return c.textLower
	}
	c.textDone = true
	if c.Msg == nil {
		return ""
	}
	headers := c.loadHeaders()
	parts := make([]string, 0, len(headers)+5)
	for _, values := range headers {
		parts = append(parts, values...)
	}
	parts = append(parts,
		c.Msg.Subject,
		c.Msg.FromAddr,
		c.Msg.ToAddr,
		c.Msg.CcAddr,
		c.bodyText(),
	)
	c.textLower = strings.ToLower(strings.Join(parts, "\n"))
	return c.textLower
}
