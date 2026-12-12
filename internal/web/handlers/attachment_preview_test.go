package handlers

// 附件图片预览回归测试：仅允许安全栅格图片 inline，其他类型必须拒绝；
// 用户只能预览自己邮件的附件，管理员可预览任意附件。

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mail_go/internal/db"
	"mail_go/internal/storage"
	"mail_go/internal/store"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type attachmentTestSetup struct {
	mailHandler  *MailHandler
	adminHandler *AdminHandler
	user         *db.User
	ownMessage   *db.Message
	otherMessage *db.Message
	pngAtt       *db.Attachment
	htmlAtt      *db.Attachment
	otherAtt     *db.Attachment
}

func newAttachmentTestSetup(t *testing.T) *attachmentTestSetup {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}, &db.Mailbox{}, &db.MailboxState{}); err != nil {
		t.Fatal(err)
	}
	stores := store.NewStores(gdb)

	domain := &db.Domain{Name: "example.com"}
	if err := gdb.Create(domain).Error; err != nil {
		t.Fatal(err)
	}
	user := &db.User{Username: "alice", DomainID: domain.ID, IsActive: true}
	other := &db.User{Username: "bob", DomainID: domain.ID, IsActive: true}
	if err := stores.Users.Create(user); err != nil {
		t.Fatal(err)
	}
	if err := stores.Users.Create(other); err != nil {
		t.Fatal(err)
	}

	ownMessage := &db.Message{UserID: user.ID, Folder: "INBOX", FromAddr: "a@example.com", ToAddr: "alice@example.com", Subject: "own"}
	otherMessage := &db.Message{UserID: other.ID, Folder: "INBOX", FromAddr: "b@example.com", ToAddr: "bob@example.com", Subject: "other"}
	if err := stores.Mails.Create(ownMessage); err != nil {
		t.Fatal(err)
	}
	if err := stores.Mails.Create(otherMessage); err != nil {
		t.Fatal(err)
	}

	attStorage := storage.NewAttachmentStorage(t.TempDir())
	saveAttachment := func(messageID uint, name, contentType, content string) *db.Attachment {
		relPath, err := attStorage.Save(name, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		att := &db.Attachment{
			MessageID:   messageID,
			FileName:    name,
			FilePath:    relPath,
			ContentType: contentType,
			FileSize:    int64(len(content)),
		}
		if err := stores.Attachments.Create(att); err != nil {
			t.Fatal(err)
		}
		return att
	}

	setup := &attachmentTestSetup{
		mailHandler:  NewMailHandler(stores, attStorage, nil, nil, nil, "example.com"),
		adminHandler: NewAdminHandler(stores, attStorage, filepath.Join(t.TempDir(), "tls"), "", nil, 30, nil, nil),
		user:         user,
		ownMessage:   ownMessage,
		otherMessage: otherMessage,
		pngAtt:       saveAttachment(ownMessage.ID, "photo.png", "image/png", "fake-png-bytes"),
		htmlAtt:      saveAttachment(ownMessage.ID, "page.html", "text/html", "<script>alert(1)</script>"),
		otherAtt:     saveAttachment(otherMessage.ID, "secret.png", "image/png", "secret-bytes"),
	}
	return setup
}

func newAttachmentTestRouter(setup *attachmentTestSetup) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("userID", setup.user.ID)
		c.Set("currentUser", setup.user)
		c.Set("lang", "zh")
		c.Next()
	})
	r.GET("/api/attachments/:id", setup.mailHandler.DownloadAttachment)
	r.GET("/api/attachments/:id/preview", setup.mailHandler.PreviewAttachment)
	r.GET("/api/admin/attachments/:id/preview", setup.adminHandler.AdminPreviewAttachment)
	return r
}

func itoa(n uint) string {
	return strconv.FormatUint(uint64(n), 10)
}

func TestIsPreviewableImageWhitelist(t *testing.T) {
	allowed := []string{
		"image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp",
		"image/bmp", "image/avif", "image/x-icon", "image/vnd.microsoft.icon",
		"IMAGE/PNG; charset=binary",
	}
	for _, contentType := range allowed {
		if !isPreviewableImage(contentType) {
			t.Errorf("isPreviewableImage(%q) = false, want true", contentType)
		}
	}
	rejected := []string{"", "text/html", "application/pdf", "image/svg+xml", "image/tiff"}
	for _, contentType := range rejected {
		if isPreviewableImage(contentType) {
			t.Errorf("isPreviewableImage(%q) = true, want false", contentType)
		}
	}
}

func TestAttachmentPreviewServesOwnImageInline(t *testing.T) {
	setup := newAttachmentTestSetup(t)
	r := newAttachmentTestRouter(setup)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/attachments/"+itoa(setup.pngAtt.ID)+"/preview", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("preview status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "inline;") {
		t.Fatalf("preview Content-Disposition = %q, want inline", got)
	}
	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "image/png") {
		t.Fatalf("preview Content-Type = %q, want image/png", got)
	}
	body, _ := io.ReadAll(w.Result().Body)
	if !bytes.Equal(body, []byte("fake-png-bytes")) {
		t.Fatalf("preview body = %q", body)
	}
}

func TestAttachmentDownloadStaysAttachment(t *testing.T) {
	setup := newAttachmentTestSetup(t)
	r := newAttachmentTestRouter(setup)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/attachments/"+itoa(setup.pngAtt.ID), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("download status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") {
		t.Fatalf("download Content-Disposition = %q, want attachment", got)
	}
}

func TestAttachmentPreviewRejectsNonImage(t *testing.T) {
	setup := newAttachmentTestSetup(t)
	r := newAttachmentTestRouter(setup)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/attachments/"+itoa(setup.htmlAtt.ID)+"/preview", nil))
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-image preview status = %d, want 415", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"code":"attachment_not_previewable"`) {
		t.Fatalf("non-image preview body = %s", w.Body.String())
	}
}

func TestAttachmentPreviewRejectsOtherUsersMail(t *testing.T) {
	setup := newAttachmentTestSetup(t)
	r := newAttachmentTestRouter(setup)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/attachments/"+itoa(setup.otherAtt.ID)+"/preview", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("other user's preview status = %d, want 403", w.Code)
	}
}

func TestAdminAttachmentPreviewAnyMail(t *testing.T) {
	setup := newAttachmentTestSetup(t)
	r := newAttachmentTestRouter(setup)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/admin/attachments/"+itoa(setup.otherAtt.ID)+"/preview", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("admin preview status = %d, want 200", w.Code)
	}
	body, _ := io.ReadAll(w.Result().Body)
	if !bytes.Equal(body, []byte("secret-bytes")) {
		t.Fatalf("admin preview body = %q", body)
	}
}
