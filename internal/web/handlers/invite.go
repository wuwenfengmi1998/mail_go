package handlers

import (
	"errors"
	"log"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"mail_go/internal/dav"
	"mail_go/internal/db"
	"mail_go/internal/imip"
	"mail_go/internal/outbound"

	"github.com/gin-gonic/gin"
)

type calendarInviteResponseRequest struct {
	Action string `json:"action"`
}

// attachCalendarInvite extracts an iMIP invitation from the raw mail, repairs
// the displayed body for calendar-only messages, and fills the response state.
func (h *MailHandler) attachCalendarInvite(c *gin.Context, userID uint, message *db.Message, detail *messageDTO) {
	if message == nil || detail == nil || strings.TrimSpace(message.RawData) == "" {
		return
	}
	parts, err := imip.ExtractParts([]byte(message.RawData))
	if err != nil {
		log.Printf("web: 解析邮件日历部分失败 user=%d msg=%d: %v", userID, message.ID, err)
		if parts == nil || !parts.HasCalendar {
			return
		}
	}
	if parts == nil || !parts.HasCalendar {
		return
	}
	// The raw MIME is the source of truth for calendar messages. This also
	// repairs older messages whose text_body contains the raw MIME fallback.
	detail.TextBody = parts.TextBody
	detail.HTMLBody = parts.HTMLBody

	inv, err := imip.BuildInvitation(parts, userEmailOf(c))
	if err != nil {
		log.Printf("web: 解析日历邀请失败 user=%d msg=%d: %v", userID, message.ID, err)
		return
	}
	if inv == nil || (inv.Method != "REQUEST" && inv.Method != "CANCEL") {
		return
	}
	if inv.Method == "CANCEL" {
		inv.CanRespond = false
		inv.Response = ""
		if inv.UID != "" {
			svc := dav.NewPIMService(h.stores)
			if err := svc.RemoveCalendarInvitation(userID, inv.UID); err != nil {
				log.Printf("web: 移除已取消的日历事件失败 user=%d uid=%s: %v", userID, inv.UID, err)
			}
		}
	} else if inv.UID != "" {
		partStat, sequence, found, err := h.stores.Dav.GetCalendarInviteResponse(userID, inv.UID)
		if err != nil {
			log.Printf("web: 读取日历邀请回复状态失败 user=%d uid=%s: %v", userID, inv.UID, err)
		} else if found && sequence >= inv.Sequence {
			inv.Response = partStat
		}
	}
	detail.CalendarInvite = inv
}

// RespondInvitation handles accept / tentative / decline for a REQUEST email.
func (h *MailHandler) RespondInvitation(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	currentUserVal, _ := c.Get("currentUser")
	currentUser, _ := currentUserVal.(*db.User)
	if currentUser == nil {
		failKey(c, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	message, err := h.stores.Mails.GetByID(id)
	if err != nil {
		failKey(c, http.StatusNotFound, "message_not_found", "邮件不存在")
		return
	}
	if message.UserID != userID {
		failKey(c, http.StatusForbidden, "forbidden", "禁止访问")
		return
	}

	var req calendarInviteResponseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求无效")
		return
	}
	partStat := ""
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "accept":
		partStat = "ACCEPTED"
	case "tentative":
		partStat = "TENTATIVE"
	case "decline":
		partStat = "DECLINED"
	default:
		failKey(c, http.StatusBadRequest, "invalid_invite_action", "无效的日历邀请回复")
		return
	}

	parts, err := imip.ExtractParts([]byte(message.RawData))
	if err != nil {
		failKey(c, http.StatusBadRequest, "invalid_calendar_invite", "无法解析该日历邀请")
		return
	}
	if parts == nil || !parts.HasCalendar {
		failKey(c, http.StatusBadRequest, "not_calendar_invite", "该邮件不是日历邀请")
		return
	}
	mailbox := userEmailOf(c)
	if mailbox == "" {
		mailbox = currentUser.Username + "@" + currentUser.Domain.Name
	}
	inv, err := imip.BuildInvitation(parts, mailbox)
	if err != nil || inv == nil {
		failKey(c, http.StatusBadRequest, "invalid_calendar_invite", "无法解析该日历邀请")
		return
	}
	if inv.Method != "REQUEST" {
		failKey(c, http.StatusBadRequest, "not_calendar_invite", "该邮件不是可回复的日历邀请")
		return
	}
	if !inv.CanRespond || inv.Organizer == nil || inv.Attendee == nil || inv.UID == "" {
		failKey(c, http.StatusForbidden, "calendar_invite_forbidden", "当前账号不是该邀请的参会人")
		return
	}

	storedPartStat, storedSequence, found, err := h.stores.Dav.GetCalendarInviteResponse(userID, inv.UID)
	if err != nil {
		log.Printf("web: 读取日历邀请回复状态失败 user=%d uid=%s: %v", userID, inv.UID, err)
		failKey(c, http.StatusInternalServerError, "invitation_response_failed", "读取邀请状态失败，请稍后重试")
		return
	}
	if found && storedPartStat == partStat && storedSequence >= inv.Sequence {
		ok(c, gin.H{"response": partStat, "uid": inv.UID})
		return
	}

	replyHeaders := replyHeadersFor(message)
	messageID, rawReply, replyText, err := imip.BuildReply(inv, imip.ReplyInput{
		From:       imip.Address{Email: mailbox},
		Subject:    message.Subject,
		InReplyTo:  replyHeaders.InReplyTo,
		References: replyHeaders.References,
		PartStat:   partStat,
	})
	if err != nil {
		log.Printf("web: 生成日历邀请回复失败 user=%d msg=%d: %v", userID, message.ID, err)
		failKey(c, http.StatusBadRequest, "invitation_reply_failed", "生成日历邀请回复失败")
		return
	}

	svc := dav.NewPIMService(h.stores)
	if partStat == "DECLINED" {
		if err := svc.RemoveCalendarInvitation(userID, inv.UID); err != nil {
			log.Printf("web: 移除拒绝的日历事件失败 user=%d uid=%s: %v", userID, inv.UID, err)
			failKey(c, http.StatusInternalServerError, "invitation_calendar_failed", "更新日历失败，请稍后重试")
			return
		}
	} else {
		if err := svc.ImportCalendarInvitation(userID, mailbox, partStat, []byte(inv.CalendarText)); err != nil {
			log.Printf("web: 写入日历邀请失败 user=%d uid=%s: %v", userID, inv.UID, err)
			failKey(c, http.StatusInternalServerError, "invitation_calendar_failed", "更新日历失败，请稍后重试")
			return
		}
	}

	replySubject := imip.ReplySubject(message.Subject, inv.Summary)
	if err := h.sendInvitationReply(currentUser, mailbox, inv, rawReply, replyText, messageID, replySubject); err != nil {
		log.Printf("web: 发送日历邀请回复失败 user=%d msg=%d: %v", userID, message.ID, err)
		failKey(c, http.StatusBadGateway, "invitation_send_failed", "发送日历邀请回复失败: %v", err)
		return
	}
	if err := h.stores.Dav.SetCalendarInviteResponse(userID, inv.UID, partStat, message.ID, inv.Sequence); err != nil {
		log.Printf("web: 保存日历邀请回复状态失败 user=%d uid=%s: %v", userID, inv.UID, err)
		failKey(c, http.StatusInternalServerError, "invitation_response_failed", "保存邀请状态失败，请稍后重试")
		return
	}
	if err := h.stores.Mails.SetAnsweredStates([]uint{message.ID}, true); err != nil {
		log.Printf("web: 标记日历邀请邮件已回复失败 user=%d msg=%d: %v", userID, message.ID, err)
	}
	ok(c, gin.H{"response": partStat, "uid": inv.UID})
}

// sendInvitationReply delivers an iMIP reply to a local organizer directly and
// queues external replies through the outbound manager. It also stores a Sent
// copy for the responding user.
func (h *MailHandler) sendInvitationReply(currentUser *db.User, mailbox string, inv *imip.Invitation, raw, text, messageID, subject string) error {
	now := time.Now()
	toAddr := (&mail.Address{Name: inv.Organizer.Name, Address: inv.Organizer.Email}).String()
	recipient := inv.Organizer.Email

	if localUser, err := h.stores.Users.GetByEmail(recipient); err == nil && localUser != nil {
		rawBytes := []byte(raw)
		if dom, err := h.stores.Domains.GetByName(strings.ToLower(currentUser.Domain.Name)); err == nil {
			if stamped, err := outbound.SignAndStampLocalSubmission(rawBytes, mailbox, dom, h.authServID); err == nil {
				rawBytes = stamped
			} else {
				log.Printf("web: 日历邀请本地回复签名失败 from=%s: %v", mailbox, err)
			}
		}
		inbox := &db.Message{
			UserID:    localUser.ID,
			MessageID: messageID,
			Folder:    "INBOX",
			FromAddr:  mailbox,
			ToAddr:    toAddr,
			Subject:   subject,
			TextBody:  text,
			RawData:   string(rawBytes),
			Date:      now,
			IsRead:    false,
		}
		if err := h.stores.Mails.Create(inbox); err != nil {
			return err
		}
		if h.pusher != nil {
			h.pusher.PushNewMessage(recipient, inbox)
		}
		raw = string(rawBytes)
	} else {
		if h.outbound == nil || !h.outbound.Enabled() {
			return errors.New("外部投递未启用")
		}
		if _, err := h.outbound.Enqueue(currentUser, mailbox, recipient, []byte(raw)); err != nil {
			return err
		}
	}

	sent := &db.Message{
		UserID:    currentUser.ID,
		MessageID: messageID,
		Folder:    "Sent",
		FromAddr:  mailbox,
		ToAddr:    toAddr,
		Subject:   subject,
		TextBody:  text,
		RawData:   raw,
		Date:      now,
		IsRead:    true,
	}
	return h.stores.Mails.Create(sent)
}
