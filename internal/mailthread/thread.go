// Package mailthread 根据 RFC 5322 的 Message-ID / In-Reply-To / References
// 头把同一回复链的邮件合并为一个线程。Web 文件夹列表使用该包做会话聚合。
package mailthread

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/mail"
	"regexp"
	"sort"
	"strings"

	"mail_go/internal/db"
	"mail_go/internal/mailutil"
)

// Thread 是一个回复链线程。
type Thread struct {
	ID          string
	Subject     string
	Messages    []db.Message // 按日期倒序（最新在前）
	Latest      db.Message
	UnreadCount int
}

type headerInfo struct {
	messageID  string
	references []string
	inReplyTo  string
}

type threadItem struct {
	index int
	node  string
	info  headerInfo
}

var replyPrefixRe = regexp.MustCompile(`(?i)^\s*((re|fw|fwd|回复|答复|转发)\s*[:：]\s*)+`)

func parseHeaderInfo(msg *db.Message) headerInfo {
	info := headerInfo{messageID: mailutil.NormalizeMessageID(msg.MessageID)}
	if msg.RawData == "" {
		return info
	}
	parsed, err := mail.ReadMessage(strings.NewReader(msg.RawData))
	if err != nil {
		return info
	}
	if info.messageID == "" {
		info.messageID = mailutil.NormalizeMessageID(parsed.Header.Get("Message-ID"))
	}
	info.inReplyTo = mailutil.NormalizeMessageID(parsed.Header.Get("In-Reply-To"))
	info.references = mailutil.ExtractMessageIDs(parsed.Header.Get("References"))
	if len(info.references) == 0 && info.inReplyTo != "" {
		info.references = []string{info.inReplyTo}
	}
	return info
}

func stripReplyPrefix(subject string) string {
	subject = strings.TrimSpace(subject)
	stripped := strings.TrimSpace(replyPrefixRe.ReplaceAllString(subject, ""))
	if stripped == "" {
		return subject
	}
	return stripped
}

// Build 把同一文件夹内的邮件按回复链合并。没有任何 Message-ID 关联的
// 邮件保持独立；单个邮件也返回线程（MessageCount 由调用方按 len 计算）。
func Build(messages []db.Message) []Thread {
	if len(messages) == 0 {
		return []Thread{}
	}

	uf := newUnionFind()
	items := make([]threadItem, 0, len(messages))
	for i := range messages {
		info := parseHeaderInfo(&messages[i])
		node := info.messageID
		if node == "" {
			node = fmt.Sprintf("db:%d", messages[i].ID)
		}
		uf.ensure(node)
		for _, ref := range info.references {
			if ref == "" {
				continue
			}
			uf.ensure(ref)
			uf.union(node, ref)
		}
		if info.inReplyTo != "" {
			uf.ensure(info.inReplyTo)
			uf.union(node, info.inReplyTo)
		}
		items = append(items, threadItem{index: i, node: node, info: info})
	}

	groups := make(map[string][]threadItem)
	for _, item := range items {
		root := uf.find(item.node)
		groups[root] = append(groups[root], item)
	}

	threads := make([]Thread, 0, len(groups))
	for _, group := range groups {
		thread := buildThread(messages, group)
		threads = append(threads, thread)
	}
	sort.SliceStable(threads, func(i, j int) bool {
		if !threads[i].Latest.Date.Equal(threads[j].Latest.Date) {
			return threads[i].Latest.Date.After(threads[j].Latest.Date)
		}
		return threads[i].Latest.ID > threads[j].Latest.ID
	})
	return threads
}

func buildThread(messages []db.Message, group []threadItem) Thread {
	msgs := make([]db.Message, 0, len(group))
	for _, item := range group {
		msgs = append(msgs, messages[item.index])
	}
	sort.SliceStable(msgs, func(i, j int) bool {
		if !msgs[i].Date.Equal(msgs[j].Date) {
			return msgs[i].Date.After(msgs[j].Date)
		}
		return msgs[i].ID > msgs[j].ID
	})

	unread := 0
	for i := range msgs {
		if !msgs[i].IsRead {
			unread++
		}
	}

	earliest := group[0]
	for _, item := range group[1:] {
		if earlierMessage(messages[item.index], messages[earliest.index]) {
			earliest = item
		}
	}
	subject := stripReplyPrefix(messages[earliest.index].Subject)
	if strings.TrimSpace(subject) == "" {
		subject = stripReplyPrefix(msgs[0].Subject)
	}

	return Thread{
		ID:          threadID(group, messages, earliest),
		Subject:     subject,
		Messages:    msgs,
		Latest:      msgs[0],
		UnreadCount: unread,
	}
}

func earlierMessage(a, b db.Message) bool {
	if !a.Date.Equal(b.Date) {
		return a.Date.Before(b.Date)
	}
	return a.ID < b.ID
}

// threadID 生成稳定的线程键：优先使用真实根邮件的 Message-ID；根邮件
// 不在当前文件夹时使用最早邮件的首条 References。哈希后用作前端 key。
func threadID(group []threadItem, messages []db.Message, fallback threadItem) string {
	root := fallback
	found := false
	for _, item := range group {
		if len(item.info.references) == 0 && item.info.inReplyTo == "" {
			if !found || earlierMessage(messages[item.index], messages[root.index]) {
				root = item
				found = true
			}
		}
	}
	rootKey := ""
	if len(root.info.references) > 0 {
		rootKey = root.info.references[0]
	}
	if rootKey == "" {
		rootKey = root.info.messageID
	}
	if rootKey == "" {
		rootKey = root.node
	}
	sum := sha256.Sum256([]byte(rootKey))
	return hex.EncodeToString(sum[:12])
}

type unionFind struct {
	parent map[string]string
	size   map[string]int
}

func newUnionFind() *unionFind {
	return &unionFind{
		parent: make(map[string]string),
		size:   make(map[string]int),
	}
}

func (u *unionFind) ensure(value string) {
	if _, ok := u.parent[value]; !ok {
		u.parent[value] = value
		u.size[value] = 1
	}
}

func (u *unionFind) find(value string) string {
	root := value
	for u.parent[root] != root {
		root = u.parent[root]
	}
	for u.parent[value] != value {
		next := u.parent[value]
		u.parent[value] = root
		value = next
	}
	return root
}

func (u *unionFind) union(a, b string) {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return
	}
	if u.size[ra] < u.size[rb] {
		ra, rb = rb, ra
	}
	u.parent[rb] = ra
	u.size[ra] += u.size[rb]
}
