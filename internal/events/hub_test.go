package events

import (
	"testing"

	"mail_go/internal/db"
)

func TestPublishNewMessage(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe("Alice@Example.com")
	defer cancel()

	msg := &db.Message{ID: 7, UserID: 1, Folder: "INBOX"}
	h.PushNewMessage("alice@example.com", msg)

	select {
	case ev := <-ch:
		if ev.Type != TypeNewMessage || ev.Folder != "INBOX" || ev.MessageID != 7 {
			t.Fatalf("event = %+v, want new_message INBOX 7", ev)
		}
	default:
		t.Fatal("expected one event")
	}
}

func TestPublishIsUserScopedAndFanout(t *testing.T) {
	h := NewHub()
	alice1, cancelAlice1 := h.Subscribe("alice@example.com")
	defer cancelAlice1()
	alice2, cancelAlice2 := h.Subscribe("alice@example.com")
	defer cancelAlice2()
	bob, cancelBob := h.Subscribe("bob@example.com")
	defer cancelBob()

	h.PushFlagsChanged("alice@example.com", "INBOX", &db.Message{ID: 3, Folder: "INBOX"})

	for i, ch := range []<-chan Event{alice1, alice2} {
		ev, ok := <-ch
		if !ok || ev.Type != TypeFlagsChanged || ev.Folder != "INBOX" {
			t.Fatalf("alice%d event = %+v ok=%v", i+1, ev, ok)
		}
	}
	select {
	case ev := <-bob:
		t.Fatalf("bob should not receive alice event: %+v", ev)
	default:
	}
}

func TestPushExpungedCount(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe("alice@example.com")
	defer cancel()

	h.PushExpunged("alice@example.com", "Trash", []uint32{3, 2, 1})

	ev := <-ch
	if ev.Type != TypeExpunged || ev.Folder != "Trash" || ev.Count != 3 {
		t.Fatalf("event = %+v, want expunged Trash count=3", ev)
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	h := NewHub()
	_, cancel := h.Subscribe("alice@example.com")
	defer cancel()

	// 订阅者不读取，发布量超过通道容量时也不能阻塞。
	for i := 0; i < 64; i++ {
		h.PushNewMessage("alice@example.com", &db.Message{ID: uint(i + 1), Folder: "INBOX"})
	}
}

func TestCancelRemovesSubscriberAndClosesChannel(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe("alice@example.com")

	h.mu.RLock()
	subscriberCount := len(h.subs["alice@example.com"])
	h.mu.RUnlock()
	if subscriberCount != 1 {
		t.Fatalf("subscribers = %d, want 1", subscriberCount)
	}

	cancel()
	cancel() // 幂等，不应 panic

	if _, ok := <-ch; ok {
		t.Fatal("channel should be closed after cancel")
	}
	h.mu.RLock()
	remaining := len(h.subs)
	h.mu.RUnlock()
	if remaining != 0 {
		t.Fatalf("hub should be empty after cancel, got %d keys", remaining)
	}
}

func TestNilSafe(t *testing.T) {
	var hub *Hub
	hub.PushNewMessage("a@b.com", &db.Message{Folder: "INBOX"})
	hub.PushFlagsChanged("a@b.com", "INBOX", nil)
	hub.PushExpunged("a@b.com", "INBOX", []uint32{1})

	h := NewHub()
	h.PushNewMessage("", &db.Message{Folder: "INBOX"})
	h.PushNewMessage("a@b.com", nil)
	h.PushExpunged("a@b.com", "INBOX", nil)
}
