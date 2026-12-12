package imap_server

import "mail_go/internal/db"

// MultiPusher 把同一批邮件事件分发给多个推送目标，例如 IMAP 会话
// 推送（*IMAPServer）与 Web SSE 推送（*events.Hub）。
type MultiPusher []Pusher

// PushNewMessage 向所有目标推送新邮件事件。
func (m MultiPusher) PushNewMessage(userEmail string, msg *db.Message) {
	for _, p := range m {
		if p != nil {
			p.PushNewMessage(userEmail, msg)
		}
	}
}

// PushFlagsChanged 向所有目标推送标志变化事件。
func (m MultiPusher) PushFlagsChanged(userEmail, mailbox string, msg *db.Message) {
	for _, p := range m {
		if p != nil {
			p.PushFlagsChanged(userEmail, mailbox, msg)
		}
	}
}

// PushExpunged 向所有目标推送删除事件。
func (m MultiPusher) PushExpunged(userEmail, mailbox string, seqNums []uint32) {
	for _, p := range m {
		if p != nil {
			p.PushExpunged(userEmail, mailbox, seqNums)
		}
	}
}
