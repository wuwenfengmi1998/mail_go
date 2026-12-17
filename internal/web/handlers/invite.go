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
	"mail_go/internal/mailauth"
	"mail_go/internal/mailutil"
	"mail_go/internal/outbound"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
)

type calendarInviteResponseRequest struct {
	Action    string `json:"action"`
	EventETag string `json:"event_etag"`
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
		if verifiedCalendarOrganizer(message, inv) {
			svc := dav.NewPIMService(h.stores)
			if target, title, err := svc.CalendarInvitationTarget(userID, userEmailOf(c), inv); err == nil {
				inv.CanRemove, inv.EventETag, inv.EventTitle = true, target.ETag, title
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

func verifiedCalendarOrganizer(message *db.Message, inv *imip.Invitation) bool {
	if inv.Organizer == nil {
		return false
	}
	if message.VerifiedFrom != "" {
		return mailutil.SameMailbox(message.VerifiedFrom, inv.Organizer.Email)
	}
	// Older SMTP deliveries may have a stored DMARC result from the verifier.
	if message.AuthDMARC != mailauth.ResultPass {
		return false
	}
	from, err := mailauth.FromHeaderAddresses([]byte(message.RawData))
	return err == nil && len(from) == 1 && mailutil.SameMailbox(from[0].Address, inv.Organizer.Email)
}

// RespondInvitation applies a user-confirmed action to an invitation email.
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
	action := strings.ToLower(strings.TrimSpace(req.Action))
	partStat := ""
	switch action {
	case "accept":
		partStat = "ACCEPTED"
	case "tentative":
		partStat = "TENTATIVE"
	case "decline":
		partStat = "DECLINED"
	case "remove":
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
	svc := dav.NewPIMService(h.stores)
	verified := verifiedCalendarOrganizer(message, inv)
	if action == "remove" {
		if inv.Method != "CANCEL" || !verified {
			failKey(c, http.StatusForbidden, "calendar_cancel_forbidden", "无法验证日历取消通知的组织者")
			return
		}
		if strings.TrimSpace(req.EventETag) == "" {
			failKey(c, http.StatusBadRequest, "invalid_invite_action", "无效的日历邀请回复")
			return
		}
		target, _, err := svc.CalendarInvitationTarget(userID, mailbox, inv)
		if err == nil && req.EventETag != target.ETag {
			err = store.ErrDavPreconditionFailed
		}
		if err == nil {
			err = svc.DeleteCalendarInvitation(userID, target)
		}
		if err != nil {
			failCalendarInviteChange(c, err)
			return
		}
		ok(c, gin.H{"response": "REMOVED", "uid": inv.UID})
		return
	}
	if inv.Method != "REQUEST" {
		failKey(c, http.StatusBadRequest, "not_calendar_invite", "该邮件不是可回复的日历邀请")
		return
	}
	if !inv.CanRespond || inv.Organizer == nil || inv.Attendee == nil || inv.UID == "" || !inv.ValidSequence || inv.SingleOccurrence {
		failKey(c, http.StatusForbidden, "calendar_invite_forbidden", "当前账号不是该邀请的参会人")
		return
	}

	storedPartStat, storedSequence, found, err := h.stores.Dav.GetCalendarInviteResponse(userID, inv.UID)
	if err != nil {
		log.Printf("web: 读取日历邀请回复状态失败 user=%d uid=%s: %v", userID, inv.UID, err)
		failKey(c, http.StatusInternalServerError, "invitation_response_failed", "读取邀请状态失败，请稍后重试")
		return
	}
	if found && storedSequence > inv.Sequence {
		failCalendarInviteChange(c, store.ErrDavPreconditionFailed)
		return
	}
	if found && storedPartStat == partStat && storedSequence == inv.Sequence {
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

	if partStat == "DECLINED" {
		target, _, err := svc.CalendarInvitationTarget(userID, mailbox, inv)
		if err == nil {
			if !verified {
				err = dav.ErrCalendarInvitationMismatch
			} else {
				err = svc.DeleteCalendarInvitation(userID, target)
			}
		}
		if err != nil && !errors.Is(err, store.ErrDavNotFound) {
			failCalendarInviteChange(c, err)
			return
		}
	} else {
		if err := svc.ImportCalendarInvitation(userID, mailbox, partStat, inv, verified); err != nil {
			failCalendarInviteChange(c, err)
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

func failCalendarInviteChange(c *gin.Context, err error) {
	switch {
	case errors.Is(err, dav.ErrCalendarInvitationMismatch), errors.Is(err, store.ErrDavPreconditionFailed),
		errors.Is(err, store.ErrDavNotFound), errors.Is(err, store.ErrDavUIDConflict):
		failKey(c, http.StatusConflict, "invitation_event_changed", "日历事件与此通知不匹配或已更新，请刷新后重试")
	default:
		log.Printf("web: 更新日历邀请失败: %v", err)
		failKey(c, http.StatusInternalServerError, "invitation_calendar_failed", "更新日历失败，请稍后重试")
	}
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
			UserID:       localUser.ID,
			MessageID:    messageID,
			Folder:       "INBOX",
			FromAddr:     mailbox,
			VerifiedFrom: mailbox,
			ToAddr:       toAddr,
			Subject:      subject,
			TextBody:     text,
			RawData:      string(rawBytes),
			Date:         now,
			IsRead:       false,
		}
		if err := h.stores.Mails.CreateWithQuota(inbox); err != nil {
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
	if err := h.stores.Mails.CreateWithQuota(sent); err != nil {
		// Delivery already succeeded. A full Sent folder must not cause a retry.
		if !errors.Is(err, store.ErrMailOverQuota) {
			log.Printf("web: 保存日历邀请回复 Sent 副本失败: %v", err)
		}
	}
	return nil
}
