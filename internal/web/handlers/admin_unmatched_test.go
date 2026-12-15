package handlers

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/storage"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newUnmatchedAdminTestHandler(t *testing.T) (*AdminHandler, *store.Stores, *storage.AttachmentStorage) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.AutoMigrate(
		&db.UnmatchedMessage{}, &db.UnmatchedAttachment{}, &db.UnmatchedMailboxState{},
		&db.User{}, &db.Domain{},
	); err != nil {
		t.Fatal(err)
	}
	stores := store.NewStores(gdb)
	attStorage := storage.NewAttachmentStorage(t.TempDir())
	h := NewAdminHandler(stores, attStorage, filepath.Join(t.TempDir(), "tls"), "", nil, 30, nil, nil)
	return h, stores, attStorage
}

func newUnmatchedAdminTestRouter(h *AdminHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("userID", uint(1))
		c.Set("currentUser", &db.User{ID: 1, Username: "admin", IsAdmin: true})
		c.Set("lang", "zh")
		c.Next()
	})
	r.GET("/api/admin/unmatched-mails", h.ListUnmatchedMails)
	r.GET("/api/admin/unmatched-mails/:id", h.GetUnmatchedMail)
	r.DELETE("/api/admin/unmatched-mails/:id", h.DeleteUnmatchedMail)
	r.POST("/api/admin/unmatched-mails/batch-delete", h.BatchDeleteUnmatchedMails)
	r.POST("/api/admin/unmatched-mails/clear", h.ClearUnmatchedMails)
	r.PUT("/api/admin/unmatched-mails/settings", h.UpdateUnmatchedSettings)
	r.GET("/api/admin/unmatched-mail-attachments/:id", h.AdminDownloadUnmatchedAttachment)
	r.GET("/api/admin/unmatched-mail-attachments/:id/preview", h.AdminPreviewUnmatchedAttachment)
	return r
}

func seedUnmatchedMessage(t *testing.T, h *AdminHandler, stores *store.Stores, attStorage *storage.AttachmentStorage, kind, envTo, subject string, createdAt time.Time, withAttachment bool, fileName string, data []byte, contentType string) (*db.UnmatchedMessage, *db.UnmatchedAttachment) {
	t.Helper()
	msg := &db.UnmatchedMessage{
		EnvelopeFrom: "sender@external.test",
		EnvelopeTo:   envTo,
		Kind:         kind,
		ClientIP:     "203.0.113.30",
		Helo:         "mx.remote.test",
		MessageID:    "<" + envTo + "@external.test>",
		FromAddr:     "Sender <sender@external.test>",
		ToAddr:       envTo,
		Subject:      subject,
		TextBody:     "body of " + subject,
		HtmlBody:     "<p>body of " + subject + "</p>",
		RawData:      "From: sender@external.test\r\nSubject: " + subject + "\r\n\r\nbody of " + subject,
		AuthSPF:      "pass",
		AuthDKIM:     "none",
		AuthDMARC:    "none",
		AuthDetail:   "spf=pass",
		DedupeKey:    "dedupe-" + envTo + "-" + strconv.FormatInt(createdAt.UnixNano(), 10),
		CreatedAt:    createdAt,
	}
	attSize := int64(0)
	if err := stores.Unmatched.CreateMessage(msg); err != nil {
		t.Fatalf("create message: %v", err)
	}
	var att *db.UnmatchedAttachment
	if withAttachment {
		relPath, err := attStorage.Save(fileName, data)
		if err != nil {
			t.Fatalf("save attachment: %v", err)
		}
		att = &db.UnmatchedAttachment{
			UnmatchedMessageID: msg.ID,
			FileName:           fileName,
			FilePath:           relPath,
			ContentType:        contentType,
			FileSize:           int64(len(data)),
		}
		if err := stores.Unmatched.AddAttachment(att); err != nil {
			t.Fatalf("add attachment: %v", err)
		}
		attSize = att.FileSize
	}
	msg.SizeBytes = int64(len(msg.RawData)+len(msg.TextBody)+len(msg.HtmlBody)) + attSize
	if err := stores.Unmatched.UpdateMessageSize(msg.ID, msg.SizeBytes); err != nil {
		t.Fatalf("update size: %v", err)
	}
	if ok, err := stores.Unmatched.TryReserveQuota(msg.SizeBytes); err != nil || !ok {
		t.Fatalf("reserve quota: ok=%v err=%v", ok, err)
	}
	return msg, att
}

func TestAdminUnmatchedListFilterSenderAuthFailed(t *testing.T) {
	h, stores, attStorage := newUnmatchedAdminTestHandler(t)
	seeded, _ := seedUnmatchedMessage(t, h, stores, attStorage, db.UnmatchedKindSenderAuthFailed, "alice@example.com", "Spoofed", time.Now(), false, "", nil, "")
	r := newUnmatchedAdminTestRouter(h)

	w := sendJSON(r, http.MethodGet, "/api/admin/unmatched-mails?kind=sender_auth_failed", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Items []unmatchedMessageDTO `json:"items"`
		Total int64                 `json:"total"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Total != 1 || len(resp.Items) != 1 || resp.Items[0].ID != seeded.ID || resp.Items[0].Kind != db.UnmatchedKindSenderAuthFailed {
		t.Fatalf("sender_auth_failed filter mismatch: %+v", resp)
	}
}

func TestAdminUnmatchedListFilterAndSettings(t *testing.T) {
	h, stores, attStorage := newUnmatchedAdminTestHandler(t)
	now := time.Now()
	m1, _ := seedUnmatchedMessage(t, h, stores, attStorage, db.UnmatchedKindUnknownUser, "ghost@example.com", "First", now.Add(-time.Hour), false, "", nil, "")
	m2, _ := seedUnmatchedMessage(t, h, stores, attStorage, db.UnmatchedKindUnknownDomain, "x@other.test", "Second", now, false, "", nil, "")
	r := newUnmatchedAdminTestRouter(h)

	w := sendJSON(r, http.MethodGet, "/api/admin/unmatched-mails?page=1&page_size=10", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", w.Code, w.Body.String())
	}
	var listResp struct {
		Items      []unmatchedMessageDTO `json:"items"`
		Total      int64                 `json:"total"`
		Enabled    bool                  `json:"enabled"`
		QuotaBytes int64                 `json:"quota_bytes"`
		UsedBytes  int64                 `json:"used_bytes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 2 || len(listResp.Items) != 2 || !listResp.Enabled || listResp.QuotaBytes != store.DefaultUnmatchedQuotaBytes {
		t.Fatalf("unexpected list response: %+v", listResp)
	}
	if listResp.Items[0].ID != m2.ID || listResp.Items[0].Kind != db.UnmatchedKindUnknownDomain {
		t.Fatalf("newest item mismatch: %+v", listResp.Items[0])
	}
	wantUsed := m1.SizeBytes + m2.SizeBytes
	if listResp.UsedBytes != wantUsed {
		t.Fatalf("used = %d, want %d", listResp.UsedBytes, wantUsed)
	}

	// 类型筛选与关键字检索
	w = sendJSON(r, http.MethodGet, "/api/admin/unmatched-mails?kind=unknown_domain", "")
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 1 || len(listResp.Items) != 1 || listResp.Items[0].ID != m2.ID {
		t.Fatalf("kind filter mismatch: %+v", listResp)
	}
	w = sendJSON(r, http.MethodGet, "/api/admin/unmatched-mails?q=ghost", "")
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 1 || len(listResp.Items) != 1 || listResp.Items[0].ID != m1.ID {
		t.Fatalf("query filter mismatch: %+v", listResp)
	}

	// 更新开关与配额
	w = sendJSON(r, http.MethodPut, "/api/admin/unmatched-mails/settings", `{"enabled":false,"quota_gb":1}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update settings status = %d body=%s", w.Code, w.Body.String())
	}
	var settingsResp struct {
		Enabled    bool  `json:"enabled"`
		QuotaBytes int64 `json:"quota_bytes"`
		UsedBytes  int64 `json:"used_bytes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &settingsResp); err != nil {
		t.Fatal(err)
	}
	if settingsResp.Enabled || settingsResp.QuotaBytes != 1<<30 || settingsResp.UsedBytes != wantUsed {
		t.Fatalf("unexpected settings response: %+v", settingsResp)
	}
	settings, _ := stores.Unmatched.GetSettings()
	if settings.Enabled || settings.QuotaBytes != 1<<30 {
		t.Fatalf("settings not persisted: %+v", settings)
	}

	// 非法配额与空请求
	if w := sendJSON(r, http.MethodPut, "/api/admin/unmatched-mails/settings", `{"quota_gb":0}`); w.Code != http.StatusBadRequest {
		t.Fatalf("quota 0 status = %d, want 400", w.Code)
	}
	if w := sendJSON(r, http.MethodPut, "/api/admin/unmatched-mails/settings", `{}`); w.Code != http.StatusBadRequest {
		t.Fatalf("empty settings status = %d, want 400", w.Code)
	}
}

func TestAdminUnmatchedDeleteBatchAndClear(t *testing.T) {
	h, stores, attStorage := newUnmatchedAdminTestHandler(t)
	now := time.Now()
	m1, att1 := seedUnmatchedMessage(t, h, stores, attStorage, db.UnmatchedKindUnknownUser, "a@example.com", "One", now.Add(-3*time.Minute), true, "a.txt", []byte("aaa"), "text/plain")
	m2, att2 := seedUnmatchedMessage(t, h, stores, attStorage, db.UnmatchedKindUnknownUser, "b@example.com", "Two", now.Add(-2*time.Minute), true, "b.txt", []byte("bbb"), "text/plain")
	m3, att3 := seedUnmatchedMessage(t, h, stores, attStorage, db.UnmatchedKindUnknownDomain, "c@other.test", "Three", now.Add(-time.Minute), true, "c.txt", []byte("ccc"), "text/plain")
	r := newUnmatchedAdminTestRouter(h)

	// 单删
	w := sendJSON(r, http.MethodDelete, "/api/admin/unmatched-mails/"+strconv.FormatUint(uint64(m1.ID), 10), "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d body=%s", w.Code, w.Body.String())
	}
	if _, err := attStorage.Read(att1.FilePath); err == nil {
		t.Fatal("deleted message attachment file still exists")
	}
	if _, err := stores.Unmatched.GetByID(m1.ID); err == nil {
		t.Fatal("deleted message still exists")
	}
	settings, _ := stores.Unmatched.GetSettings()
	if settings.UsedBytes != m2.SizeBytes+m3.SizeBytes {
		t.Fatalf("used after single delete = %d", settings.UsedBytes)
	}

	// 批量删除
	body := `{"ids":[` + strconv.FormatUint(uint64(m2.ID), 10) + `,` + strconv.FormatUint(uint64(m3.ID), 10) + `,` + strconv.FormatUint(uint64(m2.ID), 10) + `]}`
	w = sendJSON(r, http.MethodPost, "/api/admin/unmatched-mails/batch-delete", body)
	if w.Code != http.StatusOK {
		t.Fatalf("batch delete status = %d body=%s", w.Code, w.Body.String())
	}
	var delResp struct {
		Deleted    int64 `json:"deleted"`
		FreedBytes int64 `json:"freed_bytes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &delResp); err != nil {
		t.Fatal(err)
	}
	if delResp.Deleted != 2 || delResp.FreedBytes != m2.SizeBytes+m3.SizeBytes {
		t.Fatalf("unexpected batch delete response: %+v", delResp)
	}
	for _, att := range []*db.UnmatchedAttachment{att2, att3} {
		if _, err := attStorage.Read(att.FilePath); err == nil {
			t.Fatalf("attachment %s still exists after batch delete", att.FilePath)
		}
	}
	if _, total, _ := stores.Unmatched.List(1, 10, store.UnmatchedMessageFilter{}); total != 0 {
		t.Fatalf("expected empty store after batch delete, total=%d", total)
	}

	// 空列表 / 超限校验
	if w := sendJSON(r, http.MethodPost, "/api/admin/unmatched-mails/batch-delete", `{"ids":[]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("empty batch status = %d, want 400", w.Code)
	}

	// 一键清空
	_, _ = seedUnmatchedMessage(t, h, stores, attStorage, db.UnmatchedKindUnknownUser, "d@example.com", "Four", now, true, "d.txt", []byte("ddd"), "text/plain")
	w = sendJSON(r, http.MethodPost, "/api/admin/unmatched-mails/clear", "")
	if w.Code != http.StatusOK {
		t.Fatalf("clear status = %d body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &delResp); err != nil {
		t.Fatal(err)
	}
	if delResp.Deleted != 1 {
		t.Fatalf("clear deleted = %d, want 1", delResp.Deleted)
	}
	settings, _ = stores.Unmatched.GetSettings()
	if settings.UsedBytes != 0 {
		t.Fatalf("used after clear = %d, want 0", settings.UsedBytes)
	}
}

func TestAdminUnmatchedDetailAndAttachments(t *testing.T) {
	h, stores, attStorage := newUnmatchedAdminTestHandler(t)
	msg, att := seedUnmatchedMessage(t, h, stores, attStorage, db.UnmatchedKindUnknownUser,
		"ghost@example.com", "Detail", time.Now(), true, "pic.png", []byte("fakepng"), "image/png")
	msg2, _ := seedUnmatchedMessage(t, h, stores, attStorage, db.UnmatchedKindUnknownUser,
		"other@example.com", "Image", time.Now(), true, "doc.txt", []byte("hello"), "text/plain")
	r := newUnmatchedAdminTestRouter(h)

	w := sendJSON(r, http.MethodGet, "/api/admin/unmatched-mails/"+strconv.FormatUint(uint64(msg.ID), 10), "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail status = %d body=%s", w.Code, w.Body.String())
	}
	var detail unmatchedMessageDTO
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.ID != msg.ID || detail.Subject != "Detail" || detail.TextBody == "" || detail.RawData == "" {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	if len(detail.Attachments) != 1 || detail.Attachments[0].ID != att.ID || detail.Attachments[0].FileName != "pic.png" {
		t.Fatalf("unexpected detail attachments: %+v", detail.Attachments)
	}

	// 下载附件
	w = sendJSON(r, http.MethodGet, "/api/admin/unmatched-mail-attachments/"+strconv.FormatUint(uint64(att.ID), 10), "")
	if w.Code != http.StatusOK || w.Body.String() != "fakepng" {
		t.Fatalf("download status=%d body=%q", w.Code, w.Body.String())
	}
	// 图片预览（inline）
	w = sendJSON(r, http.MethodGet, "/api/admin/unmatched-mail-attachments/"+strconv.FormatUint(uint64(att.ID), 10)+"/preview", "")
	if w.Code != http.StatusOK {
		t.Fatalf("preview status = %d", w.Code)
	}
	// 非图片不可预览
	atts2, _ := stores.Unmatched.ListAttachments(msg2.ID)
	if len(atts2) != 1 {
		t.Fatalf("seed attachment missing")
	}
	w = sendJSON(r, http.MethodGet, "/api/admin/unmatched-mail-attachments/"+strconv.FormatUint(uint64(atts2[0].ID), 10)+"/preview", "")
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-image preview status = %d, want 415", w.Code)
	}

	// 不存在资源
	for _, target := range []struct{ method, path string }{
		{http.MethodGet, "/api/admin/unmatched-mails/9999"},
		{http.MethodDelete, "/api/admin/unmatched-mails/9999"},
		{http.MethodGet, "/api/admin/unmatched-mail-attachments/9999"},
	} {
		w := sendJSON(r, target.method, target.path, "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s %s status = %d, want 404", target.method, target.path, w.Code)
		}
	}
}
