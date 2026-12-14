package mailsearch

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"mail_go/internal/db"
)

// Field 是文本匹配的目标字段。
type Field int

const (
	// FieldAny 是 Web 关键词默认范围：主题、收发件人、抄送、可见正文、附件名。
	FieldAny Field = iota
	FieldSubject
	FieldFrom
	FieldTo
	FieldCc
	FieldBody
	FieldText
)

// Expr 是共享搜索匹配表达式，Web 与 IMAP 适配器都转换为 Expr 后由同一
// 匹配器求值，保证字段抽取与匹配语义只有一份实现。
type Expr interface {
	Match(c *Candidate) bool
}

type allExpr struct{}

func (allExpr) Match(*Candidate) bool { return true }

type andExpr struct{ subs []Expr }

func (e andExpr) Match(c *Candidate) bool {
	for _, sub := range e.subs {
		if !sub.Match(c) {
			return false
		}
	}
	return true
}

type orExpr struct{ left, right Expr }

func (e orExpr) Match(c *Candidate) bool {
	return e.left.Match(c) || e.right.Match(c)
}

type notExpr struct{ inner Expr }

func (e notExpr) Match(c *Candidate) bool { return !e.inner.Match(c) }

type fieldExpr struct {
	field Field
	value string
}

func (e fieldExpr) Match(c *Candidate) bool {
	if c == nil || c.Msg == nil {
		return false
	}
	msg := c.Msg
	switch e.field {
	case FieldSubject:
		return strings.Contains(strings.ToLower(msg.Subject), e.value)
	case FieldFrom:
		return strings.Contains(strings.ToLower(msg.FromAddr), e.value)
	case FieldTo:
		return strings.Contains(strings.ToLower(msg.ToAddr), e.value)
	case FieldCc:
		return strings.Contains(strings.ToLower(msg.CcAddr), e.value)
	case FieldBody:
		return strings.Contains(c.bodyText(), e.value)
	case FieldText:
		return strings.Contains(c.fullText(), e.value)
	default: // FieldAny
		if strings.Contains(strings.ToLower(msg.Subject), e.value) ||
			strings.Contains(strings.ToLower(msg.FromAddr), e.value) ||
			strings.Contains(strings.ToLower(msg.ToAddr), e.value) ||
			strings.Contains(strings.ToLower(msg.CcAddr), e.value) ||
			strings.Contains(c.bodyText(), e.value) {
			return true
		}
		for _, name := range c.attachmentNamesLower {
			if strings.Contains(name, e.value) {
				return true
			}
		}
		return false
	}
}

type headerExpr struct {
	name  string
	value string
}

func (e headerExpr) Match(c *Candidate) bool {
	if c == nil || c.Msg == nil {
		return false
	}
	values := c.HeaderValues(e.name)
	if len(values) == 0 {
		return false
	}
	if e.value == "" {
		return true
	}
	for _, header := range values {
		if strings.Contains(strings.ToLower(header), e.value) {
			return true
		}
	}
	return false
}

type flagExpr struct{ name string }

func (e flagExpr) Match(c *Candidate) bool {
	return c != nil && c.Msg != nil && MessageHasFlag(c.Msg, e.name)
}

type hasAttachmentExpr struct{}

func (hasAttachmentExpr) Match(c *Candidate) bool {
	return c != nil && len(c.attachmentNamesLower) > 0
}

type dateExpr struct {
	sent   bool
	since  time.Time
	before time.Time
}

func (e dateExpr) Match(c *Candidate) bool {
	if c == nil || c.Msg == nil {
		return false
	}
	t := c.Msg.Date
	if !e.sent {
		t = c.Msg.CreatedAt
		if t.IsZero() {
			t = c.Msg.Date
		}
	}
	if !e.since.IsZero() && dateOnly(t).Before(dateOnly(e.since)) {
		return false
	}
	if !e.before.IsZero() && !dateOnly(t).Before(dateOnly(e.before)) {
		return false
	}
	return true
}

type sizeExpr struct {
	larger  int64
	smaller int64
}

func (e sizeExpr) Match(c *Candidate) bool {
	if c == nil {
		return false
	}
	size := c.RawSize()
	if e.larger > 0 && size <= e.larger {
		return false
	}
	if e.smaller > 0 && size >= e.smaller {
		return false
	}
	return true
}

// NumRange 是序号/UID 范围；Stop 为 0 表示“*”（取邮箱当前最大值）。
type NumRange struct {
	Start uint32
	Stop  uint32
}

type numberSetExpr struct {
	uid    bool
	ranges []NumRange
}

func (e numberSetExpr) Match(c *Candidate) bool {
	if c == nil {
		return false
	}
	num, max := c.Seq, c.MaxSeq
	if e.uid {
		num, max = c.UID, c.MaxUID
	}
	for _, r := range e.ranges {
		stop := r.Stop
		if stop == 0 {
			stop = max
		}
		if num >= r.Start && num <= stop {
			return true
		}
	}
	return false
}

// And 组合多个条件（AND 语义）；空条件等价于 ALL。
func And(exprs ...Expr) Expr {
	subs := make([]Expr, 0, len(exprs))
	for _, expr := range exprs {
		if expr != nil {
			subs = append(subs, expr)
		}
	}
	switch len(subs) {
	case 0:
		return allExpr{}
	case 1:
		return subs[0]
	default:
		return andExpr{subs: subs}
	}
}

// Or 组合两个条件（OR 语义）。
func Or(left, right Expr) Expr {
	if left == nil {
		left = allExpr{}
	}
	if right == nil {
		right = allExpr{}
	}
	return orExpr{left: left, right: right}
}

// Not 取反。
func Not(inner Expr) Expr {
	if inner == nil {
		inner = allExpr{}
	}
	return notExpr{inner: inner}
}

// Term 构造文本包含匹配（大小写不敏感）。
func Term(field Field, value string) Expr {
	return fieldExpr{field: field, value: strings.ToLower(value)}
}

// Header 构造邮件头匹配；value 为空表示只判断该头是否存在。
func Header(name, value string) Expr {
	return headerExpr{
		name:  strings.ToLower(strings.TrimSpace(name)),
		value: strings.ToLower(value),
	}
}

// Flag 构造系统标志匹配（未支持的 flag/关键字返回 false）。
func Flag(name string) Expr {
	return flagExpr{name: name}
}

// HasAttachment 构造“包含附件”条件。
func HasAttachment() Expr {
	return hasAttachmentExpr{}
}

// Date 构造日期范围条件；sent=false 使用 INTERNALDATE（到达时间），
// sent=true 使用邮件 Date 头。
func Date(sent bool, since, before time.Time) Expr {
	return dateExpr{sent: sent, since: since, before: before}
}

// Size 构造大小条件（LARGER / SMALLER）。
func Size(larger, smaller int64) Expr {
	return sizeExpr{larger: larger, smaller: smaller}
}

// UIDSet 构造 UID 范围匹配（ranges 内 OR）；set 之间由 And 组合。
func UIDSet(ranges []NumRange) Expr {
	return numberSetExpr{uid: true, ranges: ranges}
}

// SeqSet 构造序号范围匹配（ranges 内 OR）。
func SeqSet(ranges []NumRange) Expr {
	return numberSetExpr{uid: false, ranges: ranges}
}

// MessageHasFlag 判断消息的持久化系统标志；\Recent 与未实现的自定义
// KEYWORD 始终视为未设置。
func MessageHasFlag(msg *db.Message, flag string) bool {
	if msg == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(flag)) {
	case `\seen`:
		return msg.IsRead
	case `\flagged`:
		return msg.IsFlagged
	case `\deleted`:
		return msg.IsDeleted
	case `\answered`:
		return msg.IsAnswered
	case `\draft`:
		return msg.IsDraft
	default:
		return false
	}
}

// dateOnly 取时间所在时区的日历日期并归一到 UTC 零点，与 SEARCH 日期
// 条件的“仅比较日期”语义一致。
func dateOnly(t time.Time) time.Time {
	year, month, day := t.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

const maxSearchTerms = 8

// ParseSearchTerms 把 Web 搜索词拆分为关键词列表：
//   - 空白分隔，双引号（含中文弯引号）内保留空格作为短语
//   - 去除空词，按大小写不敏感去重
//   - 最多保留 8 个关键词
func ParseSearchTerms(query string) []string {
	var (
		terms   []string
		buf     strings.Builder
		seen    = make(map[string]bool)
		inQuote bool
		flush   = func() {
			term := strings.TrimSpace(buf.String())
			buf.Reset()
			if term == "" || len(terms) >= maxSearchTerms {
				return
			}
			key := strings.ToLower(term)
			if seen[key] {
				return
			}
			seen[key] = true
			terms = append(terms, term)
		}
	)
	for _, r := range query {
		switch {
		case r == '"' || r == '“' || r == '”':
			if inQuote {
				flush()
				inQuote = false
			} else {
				inQuote = true
			}
		case unicode.IsSpace(r) && !inQuote:
			flush()
		default:
			buf.WriteRune(r)
		}
	}
	flush()
	return terms
}

// QueryError 是 Web 搜索语法错误，Key 为可本地化的中文模板，Args 为
// fmt.Sprintf 参数（由 Web handler 通过 i18n.TF 翻译）。
type QueryError struct {
	Key  string
	Args []interface{}
}

func (e *QueryError) Error() string {
	return fmt.Sprintf(e.Key, e.Args...)
}

// WebQuery 是 Web 搜索解析结果：Expr 用于匹配，Terms 用于摘要/前端高亮
// （只包含文本匹配值，不包含 has:/is: 等布尔条件）。
type WebQuery struct {
	Expr  Expr
	Terms []string
}

func tokenizeSearchQuery(query string) []string {
	runes := []rune(query)
	tokens := make([]string, 0)
	var buf strings.Builder
	inQuote := false
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\\' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
			buf.WriteRune(runes[i+1])
			i++
			continue
		}
		if r == '"' || r == '“' || r == '”' {
			inQuote = !inQuote
			continue
		}
		if unicode.IsSpace(r) && !inQuote {
			if term := strings.TrimSpace(buf.String()); term != "" {
				tokens = append(tokens, term)
			}
			buf.Reset()
			continue
		}
		buf.WriteRune(r)
	}
	if term := strings.TrimSpace(buf.String()); term != "" {
		tokens = append(tokens, term)
	}
	return tokens
}

func isKnownQueryOperator(op string) bool {
	switch op {
	case "from", "to", "cc", "subject", "body", "has", "is":
		return true
	default:
		return false
	}
}

func isFlagCondition(value string) (Expr, bool) {
	switch value {
	case "unread":
		return Not(Flag(`\Seen`)), true
	case "read":
		return Flag(`\Seen`), true
	case "flagged", "starred":
		return Flag(`\Flagged`), true
	case "unflagged", "unstarred":
		return Not(Flag(`\Flagged`)), true
	case "answered":
		return Flag(`\Answered`), true
	case "unanswered":
		return Not(Flag(`\Answered`)), true
	case "draft":
		return Flag(`\Draft`), true
	case "deleted":
		return Flag(`\Deleted`), true
	case "undeleted":
		return Not(Flag(`\Deleted`)), true
	default:
		return nil, false
	}
}

func appendHighlightTerm(terms []string, seen map[string]bool, term string) []string {
	term = strings.TrimSpace(term)
	if term == "" || len(terms) >= maxSearchTerms {
		return terms
	}
	key := strings.ToLower(term)
	if seen[key] {
		return terms
	}
	seen[key] = true
	return append(terms, term)
}

// ParseWebQuery 解析 Web 高级搜索语法：
//   - 纯关键词：匹配主题/收发件人/抄送/可见正文/附件名
//   - from:/to:/cc:/subject:/body:：按字段匹配，值支持引号短语
//   - has:attachment：包含附件
//   - is:unread/read/flagged/unflagged/answered/unanswered/draft/deleted/undeleted
//
// 多个条件之间为 AND；仅包含布尔条件（如 has:attachment）也有效。
func ParseWebQuery(query string) (WebQuery, error) {
	tokens := tokenizeSearchQuery(query)
	conds := make([]Expr, 0, len(tokens))
	terms := make([]string, 0, len(tokens))
	seen := make(map[string]bool)

	for _, token := range tokens {
		if colon := strings.IndexByte(token, ':'); colon > 0 {
			op := strings.ToLower(token[:colon])
			value := strings.TrimSpace(token[colon+1:])
			if isKnownQueryOperator(op) {
				if value == "" {
					return WebQuery{}, &QueryError{
						Key:  "搜索条件 %s 缺少内容",
						Args: []interface{}{strings.ToLower(token[:colon+1])},
					}
				}
				switch op {
				case "from":
					conds = append(conds, Term(FieldFrom, value))
					terms = appendHighlightTerm(terms, seen, value)
				case "to":
					conds = append(conds, Term(FieldTo, value))
					terms = appendHighlightTerm(terms, seen, value)
				case "cc":
					conds = append(conds, Term(FieldCc, value))
					terms = appendHighlightTerm(terms, seen, value)
				case "subject":
					conds = append(conds, Term(FieldSubject, value))
					terms = appendHighlightTerm(terms, seen, value)
				case "body":
					conds = append(conds, Term(FieldBody, value))
					terms = appendHighlightTerm(terms, seen, value)
				case "has":
					if strings.ToLower(value) != "attachment" {
						return WebQuery{}, &QueryError{
							Key:  "不支持的搜索条件: %s",
							Args: []interface{}{token},
						}
					}
					conds = append(conds, HasAttachment())
				case "is":
					cond, ok := isFlagCondition(strings.ToLower(value))
					if !ok {
						return WebQuery{}, &QueryError{
							Key:  "不支持的搜索条件: %s",
							Args: []interface{}{token},
						}
					}
					conds = append(conds, cond)
				}
				continue
			}
		}
		conds = append(conds, Term(FieldAny, token))
		terms = appendHighlightTerm(terms, seen, token)
	}
	if len(conds) == 0 {
		return WebQuery{}, &QueryError{Key: "请输入搜索关键词"}
	}
	return WebQuery{Expr: And(conds...), Terms: terms}, nil
}
