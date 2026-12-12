package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"mail_go/internal/events"

	"github.com/gin-gonic/gin"
)

const (
	// sseHeartbeat 是 SSE 心跳间隔：定期写注释行，避免代理/负载均衡
	// 因长时间无数据而断开连接。
	sseHeartbeat = 20 * time.Second
	// sseMaxLifetime 限制单条连接存活时间，到期主动断开。EventSource
	// 会自动重连，借此重新执行登录鉴权与会话过期检查。
	sseMaxLifetime = 30 * time.Minute
)

// EventHandler 通过 Server-Sent Events 向浏览器推送当前用户的邮件变化。
type EventHandler struct {
	hub *events.Hub
}

// NewEventHandler 创建 SSE 处理函数；hub 可为空（此时只发送心跳）。
func NewEventHandler(hub *events.Hub) *EventHandler {
	return &EventHandler{hub: hub}
}

// Stream 保持一个 SSE 长连接，把事件实时推送给当前登录用户。
func (h *EventHandler) Stream(c *gin.Context) {
	email := userEmailOf(c)
	if email == "" {
		failKey(c, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}

	var eventCh <-chan events.Event
	if h != nil && h.hub != nil {
		var cancel func()
		eventCh, cancel = h.hub.Subscribe(email)
		defer cancel()
	}

	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	// Nginx 默认会缓冲代理响应；该头要求其关闭缓冲，保证事件即时下发。
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return
	}

	writeEvent := func(name string, payload []byte) error {
		if name != "" {
			if _, err := fmt.Fprintf(c.Writer, "event: %s\n", name); err != nil {
				return err
			}
		}
		if payload != nil {
			if _, err := fmt.Fprintf(c.Writer, "data: %s\n", payload); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprint(c.Writer, "\n"); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	// ready 让前端在首次连接和每次重连后补拉一次状态，避免断线期间
	// 遗漏的事件造成界面过期。
	if err := writeEvent("ready", []byte(`{}`)); err != nil {
		return
	}

	heartbeat := time.NewTicker(sseHeartbeat)
	defer heartbeat.Stop()
	lifetime := time.NewTimer(sseMaxLifetime)
	defer lifetime.Stop()

	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-lifetime.C:
			// 主动结束，让浏览器重连并重新校验会话。
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(c.Writer, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case event, ok := <-eventCh:
			if !ok {
				return
			}
			payload, err := json.Marshal(event)
			if err != nil {
				continue
			}
			if err := writeEvent("mail", payload); err != nil {
				return
			}
		}
	}
}
