package handlers

// Web 文件夹线程列表：按回复链合并邮件，供文件夹列表做会话聚合。
// 搜索接口保持平铺结果不受影响。

import (
	"log"
	"net/http"

	"mail_go/internal/mailthread"

	"github.com/gin-gonic/gin"
)

type threadDTO struct {
	ID            string       `json:"thread_id"`
	Subject       string       `json:"subject"`
	MessageCount  int          `json:"message_count"`
	UnreadCount   int          `json:"unread_count"`
	LatestMessage messageDTO   `json:"latest_message"`
	Messages      []messageDTO `json:"messages"`
}

// Threads 返回某文件夹按回复链合并后的分页线程列表。
func (h *MailHandler) Threads(c *gin.Context) {
	userID := c.GetUint("userID")
	name, valid := h.svc.Canonical(userID, c.Param("name"))
	if !valid {
		failKey(c, http.StatusNotFound, "folder_not_found", "邮箱不存在")
		return
	}

	page, size := parsePage(c, 20)
	messages, err := h.stores.Mails.ListAllByUserAndFolder(userID, name)
	if err != nil {
		log.Printf("web: 加载线程列表失败 user=%d folder=%s: %v", userID, name, err)
		failKey(c, http.StatusInternalServerError, "load_threads_failed", "加载邮件列表失败: %v", err)
		return
	}
	threads := mailthread.Build(messages)
	total := int64(len(threads))

	start := (page - 1) * size
	if start > len(threads) {
		start = len(threads)
	}
	end := start + size
	if end > len(threads) {
		end = len(threads)
	}

	items := make([]threadDTO, 0, end-start)
	for i := start; i < end; i++ {
		thread := threads[i]
		dto := threadDTO{
			ID:            thread.ID,
			Subject:       thread.Subject,
			MessageCount:  len(thread.Messages),
			UnreadCount:   thread.UnreadCount,
			LatestMessage: toMessageSummary(&thread.Latest),
		}
		dto.Messages = make([]messageDTO, 0, len(thread.Messages))
		for j := range thread.Messages {
			dto.Messages = append(dto.Messages, toMessageSummary(&thread.Messages[j]))
		}
		items = append(items, dto)
	}
	ok(c, paginated(items, total, page, size))
}
