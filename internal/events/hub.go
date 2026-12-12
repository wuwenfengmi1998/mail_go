// Package events 提供 Web 端的邮件实时事件推送中心（SSE）。
//
// Hub 的方法签名与 imap_server.Pusher 一致，可作为组合推送目标，与
// IMAP 会话推送共用同一批邮件状态变化事件。
package events

import (
	"strings"
	"sync"

	"mail_go/internal/db"
)

// 推送事件类型。
const (
	TypeNewMessage   = "new_message"
	TypeFlagsChanged = "flags_changed"
	TypeExpunged     = "expunged"
)

// Event 是推送给浏览器的一条邮件状态变化。前端只依赖 type 与 folder，
// 其余字段用于调试与后续扩展；事件丢失也无妨，因为任意事件都会触发
// 前端重新拉取当前状态。
type Event struct {
	Type      string `json:"type"`
	Folder    string `json:"folder"`
	MessageID uint   `json:"message_id,omitempty"`
	Count     int    `json:"count,omitempty"`
}

type subscriber struct {
	ch chan Event
}

// Hub 按用户邮箱维护 SSE 订阅者。发布事件永不阻塞邮件投递：订阅者
// 通道满时直接丢弃，已排队的事件仍会触发前端刷新。
type Hub struct {
	mu   sync.RWMutex
	subs map[string]map[*subscriber]struct{}
}

// NewHub 创建事件中心。
func NewHub() *Hub {
	return &Hub{subs: make(map[string]map[*subscriber]struct{})}
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// Subscribe 注册订阅并返回事件通道与取消函数。取消函数可重复调用。
func (h *Hub) Subscribe(userEmail string) (<-chan Event, func()) {
	key := normalizeEmail(userEmail)
	sub := &subscriber{ch: make(chan Event, 16)}
	if h != nil && key != "" {
		h.mu.Lock()
		set := h.subs[key]
		if set == nil {
			set = make(map[*subscriber]struct{})
			h.subs[key] = set
		}
		set[sub] = struct{}{}
		h.mu.Unlock()
	}

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			if h != nil && key != "" {
				h.mu.Lock()
				if set := h.subs[key]; set != nil {
					delete(set, sub)
					if len(set) == 0 {
						delete(h.subs, key)
					}
				}
				h.mu.Unlock()
			}
			close(sub.ch)
		})
	}
	return sub.ch, cancel
}

func (h *Hub) publish(userEmail string, event Event) {
	key := normalizeEmail(userEmail)
	if h == nil || key == "" {
		return
	}
	h.mu.RLock()
	for sub := range h.subs[key] {
		select {
		case sub.ch <- event:
		default:
			// 慢客户端：丢弃本条。通道中已有的事件会触发前端刷新。
		}
	}
	h.mu.RUnlock()
}

// PushNewMessage 推送新邮件到达事件。
func (h *Hub) PushNewMessage(userEmail string, msg *db.Message) {
	if msg == nil {
		return
	}
	h.publish(userEmail, Event{
		Type:      TypeNewMessage,
		Folder:    msg.Folder,
		MessageID: msg.ID,
	})
}

// PushFlagsChanged 推送已读/星标等标志变化事件。
func (h *Hub) PushFlagsChanged(userEmail, mailbox string, msg *db.Message) {
	if msg == nil {
		return
	}
	folder := mailbox
	if folder == "" {
		folder = msg.Folder
	}
	h.publish(userEmail, Event{
		Type:      TypeFlagsChanged,
		Folder:    folder,
		MessageID: msg.ID,
	})
}

// PushExpunged 推送邮件被删除事件。
func (h *Hub) PushExpunged(userEmail, mailbox string, seqNums []uint32) {
	if len(seqNums) == 0 {
		return
	}
	h.publish(userEmail, Event{
		Type:   TypeExpunged,
		Folder: mailbox,
		Count:  len(seqNums),
	})
}
