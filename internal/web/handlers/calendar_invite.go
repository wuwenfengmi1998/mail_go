package handlers

import (
	"log"
	"strings"
	"time"

	"mail_go/internal/dav"
	"mail_go/internal/db"
	"mail_go/internal/imip"
	"mail_go/internal/outbound"

	"github.com/gin-gonic/gin"
)

// eventMutationResponse 在事件 DTO 上附加日历通知邮件发送失败的地址列表，
// 保持原有事件字段平铺结构不变。
type eventMutationResponse struct {
	*dav.EventDTO
	InviteFailed []string `json:"invite_failed,omitempty"`
}

type calendarMail struct {
	recipient string
	messageID string
	subject   string
	text      string
	raw       string
}

func currentUserFromContext(c *gin.Context) *db.User {
	value, _ := c.Get("currentUser")
	user, _ := value.(*db.User)
	return user
}

func userMailbox(user *db.User) string {
	if user == nil || strings.TrimSpace(user.Username) == "" || strings.TrimSpace(user.Domain.Name) == "" {
		return ""
	}
	return user.Username + "@" + user.Domain.Name
}

func organizerInputFromEvent(event *dav.EventDTO, attendees []string, sequence int) imip.RequestInput {
	list := make([]imip.Address, 0, len(attendees))
	for _, email := range attendees {
		list = append(list, imip.Address{Email: email})
	}
	input := imip.RequestInput{
		Organizer:   imip.Address{Email: event.Organizer},
		Attendees:   list,
		UID:         event.UID,
		Sequence:    sequence,
		Summary:     event.Title,
		Description: event.Description,
		Location:    event.Location,
		Start:       event.Start,
		End:         event.End,
		AllDay:      event.AllDay,
		RRule:       event.RRule,
	}
	return input
}

// buildRequestMails 为每个收件人生成一封 METHOD:REQUEST，日历中携带完整受邀人列表。
func buildRequestMails(event *dav.EventDTO, recipients []string, sequence int) ([]calendarMail, []string) {
	mails := make([]calendarMail, 0, len(recipients))
	failed := make([]string, 0)
	for _, recipient := range recipients {
		input := organizerInputFromEvent(event, event.Attendees, sequence)
		messageID, raw, text, err := imip.BuildRequest(input, imip.Address{Email: recipient})
		if err != nil {
			log.Printf("web: 生成日历邀请失败 uid=%s to=%s: %v", event.UID, recipient, err)
			failed = append(failed, recipient)
			continue
		}
		mails = append(mails, calendarMail{
			recipient: recipient,
			messageID: messageID,
			subject:   "Invitation: " + strings.TrimSpace(event.Title),
			text:      text,
			raw:       raw,
		})
	}
	return mails, failed
}

// buildCancelMails 为每个收件人生成一封 METHOD:CANCEL。
func buildCancelMails(event *dav.EventDTO, recipients []string, sequence int) ([]calendarMail, []string) {
	mails := make([]calendarMail, 0, len(recipients))
	failed := make([]string, 0)
	for _, recipient := range recipients {
		input := organizerInputFromEvent(event, []string{recipient}, sequence)
		messageID, raw, text, err := imip.BuildCancel(input, imip.Address{Email: recipient})
		if err != nil {
			log.Printf("web: 生成日历取消通知失败 uid=%s to=%s: %v", event.UID, recipient, err)
			failed = append(failed, recipient)
			continue
		}
		mails = append(mails, calendarMail{
			recipient: recipient,
			messageID: messageID,
			subject:   "Cancelled: " + strings.TrimSpace(event.Title),
			text:      text,
			raw:       raw,
		})
	}
	return mails, failed
}

// deliverCalendarMails 投递日历通知：本地用户直投收件箱并推送，外部地址走外发队列，
// 同时为组织者保存 Sent 副本。返回发送失败的收件人地址列表。
func (h *PIMHandler) deliverCalendarMails(currentUser *db.User, mailbox string, mails []calendarMail) []string {
	failed := make([]string, 0)
	if currentUser == nil {
		for _, mail := range mails {
			failed = append(failed, mail.recipient)
		}
		return failed
	}
	var senderDomain *db.Domain
	if dom, err := h.stores.Domains.GetByName(strings.ToLower(currentUser.Domain.Name)); err == nil {
		senderDomain = dom
	}
	now := time.Now()
	for _, mail := range mails {
		raw := mail.raw
		if localUser, err := h.stores.Users.GetByEmail(mail.recipient); err == nil && localUser != nil {
			rawBytes := []byte(raw)
			if senderDomain != nil {
				if stamped, signErr := outbound.SignAndStampLocalSubmission(rawBytes, mailbox, senderDomain, h.authServID); signErr == nil {
					rawBytes = stamped
				} else {
					log.Printf("web: 日历邀请本地投递签名失败 from=%s to=%s: %v", mailbox, mail.recipient, signErr)
				}
			}
			raw = string(rawBytes)
			inbox := &db.Message{
				UserID:       localUser.ID,
				MessageID:    mail.messageID,
				Folder:       "INBOX",
				FromAddr:     mailbox,
				VerifiedFrom: mailbox,
				ToAddr:       mail.recipient,
				Subject:      mail.subject,
				TextBody:     mail.text,
				RawData:      raw,
				Date:         now,
				IsRead:       false,
			}
			if err := h.stores.Mails.CreateWithQuota(inbox); err != nil {
				log.Printf("web: 写入日历邀请收件箱失败 to=%s: %v", mail.recipient, err)
				failed = append(failed, mail.recipient)
				continue
			}
			if h.pusher != nil {
				h.pusher.PushNewMessage(mail.recipient, inbox)
			}
		} else {
			if h.outbound == nil || !h.outbound.Enabled() {
				log.Printf("web: 外部日历通知未发送（外发未启用） to=%s", mail.recipient)
				failed = append(failed, mail.recipient)
				continue
			}
			if _, err := h.outbound.Enqueue(currentUser, mailbox, mail.recipient, []byte(raw)); err != nil {
				log.Printf("web: 外部日历通知入队失败 to=%s: %v", mail.recipient, err)
				failed = append(failed, mail.recipient)
				continue
			}
		}
		sent := &db.Message{
			UserID:    currentUser.ID,
			MessageID: mail.messageID,
			Folder:    "Sent",
			FromAddr:  mailbox,
			ToAddr:    mail.recipient,
			Subject:   mail.subject,
			TextBody:  mail.text,
			RawData:   raw,
			Date:      now,
			IsRead:    true,
		}
		if err := h.stores.Mails.CreateWithQuota(sent); err != nil {
			log.Printf("web: 保存日历通知 Sent 副本失败 to=%s: %v", mail.recipient, err)
		}
	}
	return failed
}

func (h *PIMHandler) sendEventRequest(currentUser *db.User, mailbox string, event *dav.EventDTO, recipients []string, sequence int) []string {
	if len(recipients) == 0 {
		return nil
	}
	mails, failed := buildRequestMails(event, recipients, sequence)
	failed = append(failed, h.deliverCalendarMails(currentUser, mailbox, mails)...)
	return failed
}

func (h *PIMHandler) sendEventCancel(currentUser *db.User, mailbox string, event *dav.EventDTO, recipients []string, sequence int) []string {
	if len(recipients) == 0 {
		return nil
	}
	mails, failed := buildCancelMails(event, recipients, sequence)
	failed = append(failed, h.deliverCalendarMails(currentUser, mailbox, mails)...)
	return failed
}

func eventDetailsChanged(before, after *dav.EventDTO) bool {
	if before == nil || after == nil {
		return false
	}
	return before.Title != after.Title ||
		before.Description != after.Description ||
		before.Location != after.Location ||
		before.Start != after.Start ||
		before.End != after.End ||
		before.AllDay != after.AllDay ||
		before.RRule != after.RRule
}

func attendeeDiff(before, after []string) (added, removed []string) {
	oldSet := make(map[string]string, len(before))
	for _, email := range before {
		oldSet[strings.ToLower(email)] = email
	}
	newSet := make(map[string]string, len(after))
	for _, email := range after {
		newSet[strings.ToLower(email)] = email
	}
	for _, email := range after {
		if _, exists := oldSet[strings.ToLower(email)]; !exists {
			added = append(added, email)
		}
	}
	for _, email := range before {
		if _, exists := newSet[strings.ToLower(email)]; !exists {
			removed = append(removed, email)
		}
	}
	return added, removed
}

func isEventOrganizer(event *dav.EventDTO, mailbox string) bool {
	if event == nil || strings.TrimSpace(mailbox) == "" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(event.Organizer), strings.TrimSpace(mailbox))
}
