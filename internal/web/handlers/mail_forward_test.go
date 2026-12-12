package handlers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mail_go/internal/db"
	"mail_go/internal/forwarding"
)

type webTestEnqueuer struct {
	enabled bool
	calls   []struct {
		from string
		to   string
		raw  []byte
	}
}

func (e *webTestEnqueuer) Enabled() bool { return e.enabled }

func (e *webTestEnqueuer) Enqueue(_ *db.User, from, to string, raw []byte) (*db.OutboundMessage, error) {
	e.calls = append(e.calls, struct {
		from string
		to   string
		raw  []byte
	}{from: from, to: to, raw: raw})
	return &db.OutboundMessage{}, nil
}

// TestDoSendTriggersRecipientForwardingRule 验证网页写信本地投递成功后，
// 收件人的转发规则被触发（外部地址进入外发队列）。
func TestDoSendTriggersRecipientForwardingRule(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	if _, err := stores.Forwarding.ReplaceForUser(2, []db.ForwardingRule{
		{MatchSubject: "", Recipients: []string{"dest@remote.test"}},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	enqueuer := &webTestEnqueuer{enabled: true}
	h.forwarder = forwarding.NewForwarder(stores, h.storage, enqueuer, nil)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newComposeRequest(t, "bob@example.com", nil))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", w.Code, w.Body.String())
	}
	if len(enqueuer.calls) != 1 {
		t.Fatalf("enqueue calls = %d, want 1", len(enqueuer.calls))
	}
	call := enqueuer.calls[0]
	if call.from != "bob@example.com" || call.to != "dest@remote.test" {
		t.Fatalf("envelope = %s -> %s", call.from, call.to)
	}
	if !bytes.Contains(call.raw, []byte("Resent-From: bob@example.com")) ||
		!strings.Contains(string(call.raw), "X-MailGo-Forwarded: 1") {
		t.Fatalf("forwarded raw missing Resent/loop headers:\n%s", call.raw)
	}
}
