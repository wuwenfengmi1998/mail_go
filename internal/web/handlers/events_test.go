package handlers

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/events"

	"github.com/gin-gonic/gin"
)

func newEventTestRouter(hub *events.Hub, withUser bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if withUser {
			c.Set("userID", uint(1))
			c.Set("currentUser", &db.User{
				ID:       1,
				Username: "alice",
				Domain:   db.Domain{Name: "example.com"},
			})
		}
		c.Next()
	})
	r.GET("/api/events", NewEventHandler(hub).Stream)
	return r
}

func TestEventStreamRequiresUser(t *testing.T) {
	r := newEventTestRouter(events.NewHub(), false)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/events", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

func TestEventStreamDeliversReadyAndMailEvents(t *testing.T) {
	hub := events.NewHub()
	srv := httptest.NewServer(newEventTestRouter(hub, true))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open event stream: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}
	if got := resp.Header.Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", got)
	}

	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read ready event: %v", err)
	}
	if strings.TrimSpace(line) != "event: ready" {
		t.Fatalf("first line = %q, want event: ready", line)
	}

	// 读取 ready 事件剩余部分（data + 空行），此时订阅已注册。
	for {
		line, err = reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read ready payload: %v", err)
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}

	hub.PushNewMessage("alice@example.com", &db.Message{ID: 9, Folder: "INBOX"})

	var eventName, data string
	for {
		line, err = reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read mail event: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if strings.HasPrefix(line, "event: ") {
			eventName = strings.TrimPrefix(line, "event: ")
		}
		if strings.HasPrefix(line, "data: ") {
			data = strings.TrimPrefix(line, "data: ")
		}
	}

	if eventName != "mail" {
		t.Fatalf("event name = %q, want mail", eventName)
	}
	var ev events.Event
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		t.Fatalf("unmarshal event: %v", err)
	}
	if ev.Type != events.TypeNewMessage || ev.Folder != "INBOX" || ev.MessageID != 9 {
		t.Fatalf("event = %+v, want new_message INBOX 9", ev)
	}
}
