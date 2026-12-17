package handlers

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"mail_go/internal/dav"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
)

// PIMHandler 提供 WebUI 使用的联系人、日历事件、待办接口。
type PIMHandler struct {
	svc *dav.PIMService
}

// NewPIMHandler 创建 PIMHandler。
func NewPIMHandler(stores *store.Stores) *PIMHandler {
	return &PIMHandler{svc: dav.NewPIMService(stores)}
}

func (h *PIMHandler) fail(c *gin.Context, err error) {
	var verr *dav.PIMValidationError
	switch {
	case errors.As(err, &verr):
		failKey(c, http.StatusBadRequest, "invalid_pim_input", verr.Key, verr.Args...)
	case errors.Is(err, store.ErrDavNotFound):
		failKey(c, http.StatusNotFound, "not_found", "记录不存在")
	case errors.Is(err, store.ErrDavPreconditionFailed),
		errors.Is(err, store.ErrDavConflict),
		errors.Is(err, store.ErrDavUIDConflict):
		failKey(c, http.StatusConflict, "pim_conflict", "数据已被其他客户端修改，请刷新后重试")
	default:
		log.Printf("web: PIM 操作失败: %v", err)
		failKey(c, http.StatusInternalServerError, "pim_operation_failed", "操作失败: %v", err)
	}
}

func paginateSlice[T any](items []T, page, size int) []T {
	total := len(items)
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	out := items[start:end]
	if out == nil {
		out = []T{}
	}
	return out
}

// ---- 通讯录 ----

func parseBookQuery(c *gin.Context) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(c.Query("book"))) {
	case "", dav.AddressBookDefault:
		return dav.AddressBookDefault, true
	case dav.AddressBookCollected:
		return dav.AddressBookCollected, true
	default:
		failKey(c, http.StatusBadRequest, "invalid_request", "无效的通讯录")
		return "", false
	}
}

func (h *PIMHandler) ListContacts(c *gin.Context) {
	userID := c.GetUint("userID")
	book, valid := parseBookQuery(c)
	if !valid {
		return
	}
	page, size := parsePage(c, 20)
	items, err := h.svc.ListContactsInBook(userID, book, c.Query("q"))
	if err != nil {
		h.fail(c, err)
		return
	}
	total := int64(len(items))
	ok(c, paginated(paginateSlice(items, page, size), total, page, size))
}

func (h *PIMHandler) GetContact(c *gin.Context) {
	userID := c.GetUint("userID")
	book, valid := parseBookQuery(c)
	if !valid {
		return
	}
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	item, err := h.svc.GetContactInBook(userID, id, book)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, item)
}

func rejectCollectedWrite(c *gin.Context) bool {
	book := strings.ToLower(strings.TrimSpace(c.Query("book")))
	if book == dav.AddressBookCollected {
		failKey(c, http.StatusForbidden, "collected_readonly", "集合通讯录由系统自动收集，不能手动修改")
		return true
	}
	return false
}

func (h *PIMHandler) CreateContact(c *gin.Context) {
	if rejectCollectedWrite(c) {
		return
	}
	userID := c.GetUint("userID")
	var input dav.ContactInput
	if err := c.ShouldBindJSON(&input); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	item, err := h.svc.CreateContact(userID, input)
	if err != nil {
		h.fail(c, err)
		return
	}
	created(c, item)
}

func (h *PIMHandler) UpdateContact(c *gin.Context) {
	if rejectCollectedWrite(c) {
		return
	}
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	var input dav.ContactInput
	if err := c.ShouldBindJSON(&input); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	item, err := h.svc.UpdateContact(userID, id, input)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, item)
}

func (h *PIMHandler) DeleteContact(c *gin.Context) {
	if rejectCollectedWrite(c) {
		return
	}
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	if err := h.svc.DeleteContact(userID, id); err != nil {
		h.fail(c, err)
		return
	}
	noContent(c)
}

type batchDeleteRequest struct {
	IDs []uint `json:"ids"`
}

func (h *PIMHandler) BatchDeleteContacts(c *gin.Context) {
	if rejectCollectedWrite(c) {
		return
	}
	userID := c.GetUint("userID")
	var req batchDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.IDs) == 0 {
		failKey(c, http.StatusBadRequest, "invalid_request", "请选择要删除的联系人")
		return
	}
	deleted, err := h.svc.BatchDeleteContacts(userID, req.IDs)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, gin.H{"deleted": deleted})
}

// ---- 日历事件 ----

func parseRangeQuery(c *gin.Context) (time.Time, time.Time, error) {
	now := time.Now().UTC()
	startRaw := strings.TrimSpace(c.Query("start"))
	endRaw := strings.TrimSpace(c.Query("end"))
	var start, end time.Time
	var err error
	if startRaw == "" {
		start = now.AddDate(0, -1, 0)
	} else {
		start, err = time.Parse(time.RFC3339, startRaw)
		if err != nil {
			return time.Time{}, time.Time{}, errors.New("invalid start")
		}
	}
	if endRaw == "" {
		end = now.AddDate(0, 3, 0)
	} else {
		end, err = time.Parse(time.RFC3339, endRaw)
		if err != nil {
			return time.Time{}, time.Time{}, errors.New("invalid end")
		}
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, errors.New("invalid range")
	}
	return start.UTC(), end.UTC(), nil
}

func (h *PIMHandler) ListEvents(c *gin.Context) {
	userID := c.GetUint("userID")
	start, end, err := parseRangeQuery(c)
	if err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "时间范围参数无效")
		return
	}
	items, err := h.svc.ListEventOccurrences(userID, start, end)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, gin.H{"items": items})
}

func (h *PIMHandler) GetEvent(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	item, err := h.svc.GetEvent(userID, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, item)
}

func (h *PIMHandler) CreateEvent(c *gin.Context) {
	userID := c.GetUint("userID")
	var input dav.EventInput
	if err := c.ShouldBindJSON(&input); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	item, err := h.svc.CreateEvent(userID, input)
	if err != nil {
		h.fail(c, err)
		return
	}
	created(c, item)
}

func (h *PIMHandler) UpdateEvent(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	var input dav.EventInput
	if err := c.ShouldBindJSON(&input); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	item, err := h.svc.UpdateEvent(userID, id, input)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, item)
}

func (h *PIMHandler) DeleteEvent(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	if err := h.svc.DeleteEvent(userID, id); err != nil {
		h.fail(c, err)
		return
	}
	noContent(c)
}

// ---- 待办事项 ----

func (h *PIMHandler) ListTodos(c *gin.Context) {
	userID := c.GetUint("userID")
	includeCompleted := false
	switch strings.ToLower(strings.TrimSpace(c.Query("include_completed"))) {
	case "1", "true", "yes":
		includeCompleted = true
	}
	items, err := h.svc.ListTodos(userID, includeCompleted)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, gin.H{"items": items})
}

func (h *PIMHandler) GetTodo(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	item, err := h.svc.GetTodo(userID, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, item)
}

func (h *PIMHandler) CreateTodo(c *gin.Context) {
	userID := c.GetUint("userID")
	var input dav.TodoInput
	if err := c.ShouldBindJSON(&input); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	item, err := h.svc.CreateTodo(userID, input)
	if err != nil {
		h.fail(c, err)
		return
	}
	created(c, item)
}

func (h *PIMHandler) UpdateTodo(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	var input dav.TodoInput
	if err := c.ShouldBindJSON(&input); err != nil {
		failKey(c, http.StatusBadRequest, "invalid_request", "请求参数无效")
		return
	}
	item, err := h.svc.UpdateTodo(userID, id, input)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, item)
}

func (h *PIMHandler) DeleteTodo(c *gin.Context) {
	userID := c.GetUint("userID")
	id, valid := parseIDParam(c)
	if !valid {
		return
	}
	if err := h.svc.DeleteTodo(userID, id); err != nil {
		h.fail(c, err)
		return
	}
	noContent(c)
}
