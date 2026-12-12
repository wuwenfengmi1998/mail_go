package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mail_go/internal/db"
)

// TestDoSendTriggersRecipientAutoReply 验证网页写信投递给本站用户后，
// 收件人的自动回复规则会向发件人（本站用户）投递回复。
func TestDoSendTriggersRecipientAutoReply(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	if _, err := stores.AutoReplies.ReplaceForUser(2, []db.AutoReplyRule{
		{MatchSubject: "", TextContent: "I am away."},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newComposeRequest(t, "bob@example.com", nil))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", w.Code, w.Body.String())
	}

	msgs, total, err := stores.Mails.ListByUserAndFolder(1, "INBOX", 1, 10)
	if err != nil || total != 1 || len(msgs) != 1 {
		t.Fatalf("alice inbox = %d (err=%v), want 1 auto-reply", total, err)
	}
	msg := msgs[0]
	if msg.FromAddr != "bob@example.com" || msg.ToAddr != "alice@example.com" {
		t.Fatalf("unexpected auto-reply envelope: from=%s to=%s", msg.FromAddr, msg.ToAddr)
	}
	if !strings.HasPrefix(msg.Subject, "Auto-Reply") {
		t.Fatalf("subject = %q, want Auto-Reply prefix", msg.Subject)
	}
	if !strings.Contains(msg.RawData, "X-MailGo-Auto-Reply: 1") ||
		!strings.Contains(msg.RawData, "Auto-Submitted: auto-replied") {
		t.Fatalf("auto-reply missing markers:\n%s", msg.RawData)
	}
}
