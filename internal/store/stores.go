package store

import (
	"mail_go/internal/db"

	"gorm.io/gorm"
)

// Stores aggregates all store interfaces for convenient access.
type Stores struct {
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
}

// NewStores creates a new Stores instance with all GORM-backed implementations.
func NewStores(database *gorm.DB) *Stores {
	return &Stores{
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
