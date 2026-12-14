package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"mail_go/internal/db"

	"github.com/gin-gonic/gin"
)

func newAdminFilesTestRouter(h *AdminHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("userID", uint(1))
		c.Set("currentUser", &db.User{ID: 1, Username: "admin", IsAdmin: true})
		c.Set("lang", "zh")
		c.Next()
	})
	r.GET("/api/admin/attachments", h.ListAdminAttachments)
	r.DELETE("/api/admin/attachments/:id", h.DeleteAdminAttachment)
	r.POST("/api/admin/users/recalculate-usage", h.RecalculateUserUsage)
	return r
}

func seedAttachmentTestData(t *testing.T, h *AdminHandler, usedBytes int64, content string) (*db.User, *db.Message, *db.Attachment) {
	t.Helper()
	domain := &db.Domain{Name: "bob.test"}
	if err := h.stores.Domains.Create(domain); err != nil {
		t.Fatal(err)
	}
	bob := &db.User{Username: "bob", PasswordHash: "x", DomainID: domain.ID, IsActive: true, UsedBytes: usedBytes}
	if err := h.stores.Users.Create(bob); err != nil {
		t.Fatal(err)
	}
	msg := &db.Message{
		UserID:    bob.ID,
		Folder:    "INBOX",
		FromAddr:  "alice@example.com",
		ToAddr:    "bob@bob.test",
		Subject:   "Quarterly report",
		SizeBytes: 100,
		Date:      time.Now(),
	}
	if err := h.stores.Mails.Create(msg); err != nil {
		t.Fatal(err)
	}
	relPath, err := h.storage.Save("report.txt", []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	att := &db.Attachment{
		MessageID:   msg.ID,
		FileName:    "report.txt",
		FilePath:    relPath,
		ContentType: "text/plain",
		FileSize:    int64(len(content)),
	}
	if err := h.stores.Attachments.Create(att); err != nil {
		t.Fatal(err)
	}
	return bob, msg, att
}

func TestListAdminAttachmentsFiltersAndJoins(t *testing.T) {
	h, _ := newAdminTestHandler(t)
	_, msg, att := seedAttachmentTestData(t, h, 105, "hello")
	r := newAdminFilesTestRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/admin/attachments?page=1&page_size=20", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Items []adminAttachmentDTO `json:"items"`
		Total int64                `json:"total"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Total != 1 || len(resp.Items) != 1 {
		t.Fatalf("total=%d items=%d, want 1", resp.Total, len(resp.Items))
	}
	item := resp.Items[0]
	if item.ID != att.ID || item.FileName != "report.txt" || item.FileSize != 5 {
		t.Fatalf("unexpected item: %+v", item)
	}
	if !item.MessageExists || item.MessageSubject != msg.Subject || item.MessageID != msg.ID {
		t.Fatalf("message join mismatch: %+v", item)
	}
	if item.OwnerEmail != "bob@bob.test" || item.OwnerUsername != "bob" {
		t.Fatalf("owner join mismatch: %+v", item)
	}

	// 关键字命中与未命中
	for query, wantTotal := range map[string]int64{
		"report":    1,
		"bob.test":  1,
		"Quarterly": 1,
		"nomatch":   0,
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/admin/attachments?q="+query, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("query %q status = %d", query, w.Code)
		}
		var out struct {
			Total int64 `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Total != wantTotal {
			t.Fatalf("query %q total = %d, want %d", query, out.Total, wantTotal)
		}
	}
}

func TestDeleteAdminAttachmentRemovesFileAndRefundsQuota(t *testing.T) {
	h, stores := newAdminTestHandler(t)
	bob, msg, att := seedAttachmentTestData(t, h, 105, "hello")
	r := newAdminFilesTestRouter(h)

	attPath := "/api/admin/attachments/" + strconv.FormatUint(uint64(att.ID), 10)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, attPath, nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}

	if _, err := h.storage.Read(att.FilePath); err == nil {
		t.Fatal("attachment file should be removed from disk")
	}
	if _, err := stores.Attachments.GetByID(att.ID); err == nil {
		t.Fatal("attachment record should be deleted")
	}
	if _, err := stores.Mails.GetByID(msg.ID); err != nil {
		t.Fatalf("message should remain after deleting attachment: %v", err)
	}
	updated, err := stores.Users.GetByID(bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.UsedBytes != 100 {
		t.Fatalf("used_bytes = %d, want 100 (refund attachment size only)", updated.UsedBytes)
	}

	// 重复删除返回 404
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, attPath, nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("second delete status = %d, want 404", w.Code)
	}
	updated, _ = stores.Users.GetByID(bob.ID)
	if updated.UsedBytes != 100 {
		t.Fatalf("used_bytes changed on repeated delete: %d", updated.UsedBytes)
	}
}

func TestDeleteAdminAttachmentDoesNotGoNegative(t *testing.T) {
	h, stores := newAdminTestHandler(t)
	bob, msg, _ := seedAttachmentTestData(t, h, 3, "hello")
	relPath, err := h.storage.Save("extra.txt", []byte("0123456789"))
	if err != nil {
		t.Fatal(err)
	}
	att := &db.Attachment{MessageID: msg.ID, FileName: "extra.txt", FilePath: relPath, ContentType: "text/plain", FileSize: 10}
	if err := stores.Attachments.Create(att); err != nil {
		t.Fatal(err)
	}
	r := newAdminFilesTestRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/admin/attachments/"+strconv.FormatUint(uint64(att.ID), 10), nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	updated, _ := stores.Users.GetByID(bob.ID)
	if updated.UsedBytes != 0 {
		t.Fatalf("used_bytes = %d, want 0 (clamped)", updated.UsedBytes)
	}
}

func TestRecalculateUserUsage(t *testing.T) {
	h, stores := newAdminTestHandler(t)
	bob, _, _ := seedAttachmentTestData(t, h, 9999, "hello")
	// bob 额外一封邮件，以及一个没有所属邮件的孤立附件
	extra := &db.Message{UserID: bob.ID, Folder: "INBOX", FromAddr: "a@b", ToAddr: "bob@bob.test", Subject: "extra", SizeBytes: 40, Date: time.Now()}
	if err := stores.Mails.Create(extra); err != nil {
		t.Fatal(err)
	}
	orphanPath, err := h.storage.Save("orphan.bin", []byte("orphan-content"))
	if err != nil {
		t.Fatal(err)
	}
	orphan := &db.Attachment{MessageID: 99999, FileName: "orphan.bin", FilePath: orphanPath, ContentType: "application/octet-stream", FileSize: 50}
	if err := stores.Attachments.Create(orphan); err != nil {
		t.Fatal(err)
	}
	adminBefore, _ := stores.Users.GetByID(1)
	if adminBefore == nil {
		t.Fatal("admin user missing")
	}
	if err := stores.Users.UpdateUsedBytes(1, 77); err != nil {
		t.Fatal(err)
	}

	r := newAdminFilesTestRouter(h)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/admin/users/recalculate-usage", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		UpdatedUsers int64 `json:"updated_users"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.UpdatedUsers != 2 {
		t.Fatalf("updated_users = %d, want 2", resp.UpdatedUsers)
	}

	updatedBob, _ := stores.Users.GetByID(bob.ID)
	wantBob := int64(100) + 40 + 5 // 两封邮件 + 附件
	if updatedBob.UsedBytes != wantBob {
		t.Fatalf("bob used_bytes = %d, want %d", updatedBob.UsedBytes, wantBob)
	}
	updatedAdmin, _ := stores.Users.GetByID(1)
	if updatedAdmin.UsedBytes != 0 {
		t.Fatalf("admin used_bytes = %d, want 0", updatedAdmin.UsedBytes)
	}
}
