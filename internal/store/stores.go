package store

import (
	"mail_go/internal/db"

	"gorm.io/gorm"
)

// Stores aggregates all store interfaces for convenient access.
type Stores struct {
	// database 供需要跨表事务的组合操作使用（如改密同时撤销会话）。
	database *gorm.DB

	Users        UserStore
	Mails        MailStore
	Domains      DomainStore
	Attachments  AttachmentStore
	Bans         BanStore
	Outbound     OutboundStore
	ProtocolLogs ProtocolLogStore
	MailboxState MailboxStateStore
	Mailboxes    MailboxStore
	Forwarding   ForwardingStore
	AutoReplies  AutoReplyStore
	AutoClassify AutoClassifyStore
	WebSessions  WebSessionStore
	Unmatched    UnmatchedMailStore
	Avatar       AvatarStore
	Dav          DavStore
}

// NewStores creates a new Stores instance with all GORM-backed implementations.
func NewStores(database *gorm.DB) *Stores {
	return &Stores{
		database:     database,
		Users:        newUserStore(database),
		Mails:        newMailStore(database),
		Domains:      newDomainStore(database),
		Attachments:  newAttachmentStore(database),
		Bans:         newBanStore(database),
		Outbound:     newOutboundStore(database),
		ProtocolLogs: newProtocolLogStore(database),
		MailboxState: newMailboxStateStore(database),
		Mailboxes:    newMailboxStore(database),
		Forwarding:   newForwardingStore(database),
		AutoReplies:  newAutoReplyStore(database),
		AutoClassify: newAutoClassifyStore(database),
		WebSessions:  newWebSessionStore(database),
		Unmatched:    newUnmatchedMailStore(database),
		Avatar:       newAvatarStore(database),
		Dav:          newDavStore(database),
	}
}

// Ensure models are referenced (prevents unused import errors).
var _ = db.User{}
var _ = db.Domain{}
var _ = db.Message{}
var _ = db.Attachment{}
var _ = db.BanEntry{}
var _ = db.ProtocolLog{}
var _ = db.MailboxState{}
var _ = db.Mailbox{}
var _ = db.ForwardingRule{}
var _ = db.AutoReplyRule{}
var _ = db.AutoClassifyRule{}
var _ = db.WebSession{}
var _ = db.UnmatchedMessage{}
var _ = db.UnmatchedAttachment{}
var _ = db.UnmatchedMailboxState{}
var _ = db.AvatarSetting{}
var _ = db.DavCollection{}
var _ = db.DavResource{}
var _ = db.DavChange{}
var _ = db.DavCollectedState{}
var _ = db.CalendarInviteResponse{}
