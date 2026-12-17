package handlers

// DoSend 配额记账回归测试（#21）：外发入队失败等提前 return 的路径必须
// 全额回退预扣量（修复前配额凭空泄漏）；成功投递时预扣量与实际落库量
// 一致，统一补偿不误退。

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mail_go/config"
	"mail_go/internal/db"
	dkimgen "mail_go/internal/dkim"
	"mail_go/internal/imap_server"
	"mail_go/internal/storage"
	"mail_go/internal/store"

	"github.com/emersion/go-msgauth/dkim"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newSendTestHandler(t *testing.T) (*MailHandler, *store.Stores, string) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}, &db.Mailbox{}, &db.MailboxState{}, &db.ForwardingRule{}, &db.AutoReplyRule{}, &db.AutoClassifyRule{}, &db.WebSession{}, &db.DavCollection{}, &db.DavResource{}, &db.DavChange{}, &db.DavCollectedState{}, &db.CalendarInviteResponse{}); err != nil {
		t.Fatal(err)
	}
	stores := store.NewStores(gdb)
	// 用户 1 发件（配额 1MB），用户 2 本地收件
	if err := stores.Users.Create(&db.User{ID: 1, Username: "alice", Domain: db.Domain{Name: "example.com"}, DomainID: 1, QuotaBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if err := stores.Users.Create(&db.User{ID: 2, Username: "bob", DomainID: 1}); err != nil {
		t.Fatal(err)
	}
	// 给域配一对 DKIM 密钥：本地投递会现签并写 Authentication-Results。
	privPEM, pubPEM, err := dkimgen.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	dom, err := stores.Domains.GetByName("example.com")
	if err != nil {
		t.Fatal(err)
	}
	dom.DkimSelector = "default"
	dom.DkimPrivateKey = privPEM
	dom.DkimPublicKey = pubPEM
	if err := stores.Domains.Update(dom); err != nil {
		t.Fatal(err)
	}
	attDir := t.TempDir()
	return NewMailHandler(stores, storage.NewAttachmentStorage(attDir), nil, imap_server.NewMailboxService(stores), nil, "example.com"), stores, attDir
}

func newSendTestRouter(h *MailHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	authHandler := NewAuthHandler(h.stores, config.AuthConfig{}, config.BanConfig{}, "Asia/Shanghai")
	r.Use(func(c *gin.Context) {
		user, _ := h.stores.Users.GetByID(1)
		c.Set("userID", uint(1))
		c.Set("currentUser", user)
		c.Set("lang", "zh")
		c.Next()
	})
	r.POST("/api/messages", h.DoSend)
	r.GET("/api/recipients", h.Recipients)
	r.PUT("/api/me/password", authHandler.UpdatePassword)
	return r
}

func newComposeRequest(t *testing.T, to string, attachments map[string]string) *http.Request {
	t.Helper()
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	if to != "" {
		if err := mw.WriteField("to", to); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range attachments {
		fw, err := mw.CreateFormFile("attachments", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/messages", body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

// TestDoSendRefundsQuotaWhenOutboundDisabled 验证外发未启用（入队失败路径）
// 提前退出时，预扣的附件配额全额回退（修复前凭空泄漏）。
func TestDoSendRefundsQuotaWhenOutboundDisabled(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newComposeRequest(t, "stranger@gmail.com", map[string]string{"a.txt": "hello world"}))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	u, err := stores.Users.GetByID(1)
	if err != nil {
		t.Fatal(err)
	}
	if u.UsedBytes != 0 {
		t.Fatalf("used_bytes = %d, want 0 after refund", u.UsedBytes)
	}
	if n, _ := stores.Mails.CountAll(); n != 0 {
		t.Fatalf("messages = %d, want 0", n)
	}
}

// TestDoSendKeepsQuotaOnSuccess 验证成功投递时预扣量与实际落库量一致，
// 统一补偿不误退（附件挂 Sent 副本）。
func TestDoSendKeepsQuotaOnSuccess(t *testing.T) {
	h, stores, attDir := newSendTestHandler(t)
	r := newSendTestRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newComposeRequest(t, "bob@example.com", map[string]string{"a.txt": "hello world"}))

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", w.Code)
	}
	u, err := stores.Users.GetByID(1)
	if err != nil {
		t.Fatal(err)
	}
	sent, total, err := stores.Mails.ListByUserAndFolder(1, "Sent", 1, 50)
	if err != nil || total != 1 || len(sent) != 1 {
		t.Fatalf("sent copies = %d (err=%v), want 1", len(sent), err)
	}
	wantSentBytes := int64(len(sent[0].RawData) + len(sent[0].TextBody) + len(sent[0].HtmlBody))
	if sent[0].SizeBytes != wantSentBytes || u.UsedBytes != wantSentBytes+11 {
		t.Fatalf("sent size_bytes = %d, used_bytes = %d, want %d and %d", sent[0].SizeBytes, u.UsedBytes, wantSentBytes, wantSentBytes+11)
	}
	sentAtts, err := stores.Attachments.ListByMessage(sent[0].ID)
	if err != nil || len(sentAtts) != 1 {
		t.Fatalf("sent attachments = %d (err=%v), want 1", len(sentAtts), err)
	}
	content, err := os.ReadFile(filepath.Join(attDir, sentAtts[0].FilePath))
	if err != nil || string(content) != "hello world" {
		t.Fatalf("sent attachment file missing or wrong content (err=%v)", err)
	}

	// 收件人 INBOX 副本必须拥有自己的附件记录与文件，并独立计费。
	bob, err := stores.Users.GetByID(2)
	if err != nil {
		t.Fatal(err)
	}
	inbox, inboxTotal, err := stores.Mails.ListByUserAndFolder(2, "INBOX", 1, 50)
	if err != nil || inboxTotal != 1 || len(inbox) != 1 {
		t.Fatalf("inbox copies = %d (err=%v), want 1", len(inbox), err)
	}
	wantInboxBytes := int64(len(inbox[0].RawData) + len(inbox[0].TextBody) + len(inbox[0].HtmlBody))
	if inbox[0].SizeBytes != wantInboxBytes || bob.UsedBytes != wantInboxBytes+11 {
		t.Fatalf("inbox size_bytes = %d, used_bytes = %d, want %d and %d", inbox[0].SizeBytes, bob.UsedBytes, wantInboxBytes, wantInboxBytes+11)
	}
	inboxAtts, err := stores.Attachments.ListByMessage(inbox[0].ID)
	if err != nil || len(inboxAtts) != 1 {
		t.Fatalf("inbox attachments = %d (err=%v), want 1", len(inboxAtts), err)
	}
	if inboxAtts[0].FilePath == sentAtts[0].FilePath {
		t.Fatal("inbox and sent copies must not share the same attachment file")
	}
	inboxContent, err := os.ReadFile(filepath.Join(attDir, inboxAtts[0].FilePath))
	if err != nil || string(inboxContent) != "hello world" {
		t.Fatalf("inbox attachment file missing or wrong content (err=%v)", err)
	}

	// 删除收件人附件不能影响 Sent 副本，配额也只回退收件人。
	if err := stores.PurgeMessages(h.storage, bob.ID, []db.Message{inbox[0]}); err != nil {
		t.Fatal(err)
	}
	bob, _ = stores.Users.GetByID(2)
	if bob.UsedBytes != 0 {
		t.Fatalf("recipient used_bytes after purge = %d, want 0", bob.UsedBytes)
	}
	// A stale retry must not refund a newly stored message's quota.
	newMessage := &db.Message{UserID: bob.ID, Folder: "INBOX", TextBody: "new delivery"}
	if err := stores.Mails.CreateWithQuota(newMessage); err != nil {
		t.Fatal(err)
	}
	if err := stores.PurgeMessages(h.storage, bob.ID, inbox); err != nil {
		t.Fatal(err)
	}
	if updated, err := stores.Users.GetByID(bob.ID); err != nil || updated.UsedBytes != int64(len(newMessage.TextBody)) {
		t.Fatalf("user after stale purge = %+v, err = %v", updated, err)
	}
	if _, err := os.ReadFile(filepath.Join(attDir, sentAtts[0].FilePath)); err != nil {
		t.Fatalf("sent attachment should survive inbox purge: %v", err)
	}
}

func TestDoSendRejectsWhenRecipientQuotaInsufficient(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	bob, err := stores.Users.GetByID(2)
	if err != nil {
		t.Fatal(err)
	}
	bob.QuotaBytes = 5 // 即使没有附件，邮件原文也超过配额。
	if err := stores.Users.Update(bob); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newComposeRequest(t, "bob@example.com", nil))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"code":"recipient_quota_exceeded"`) {
		t.Fatalf("expected recipient quota error, body: %s", w.Body.String())
	}
	alice, _ := stores.Users.GetByID(1)
	if alice.UsedBytes != 0 {
		t.Fatalf("sender used_bytes = %d, want 0 after refund", alice.UsedBytes)
	}
	bob, _ = stores.Users.GetByID(2)
	if bob.UsedBytes != 0 {
		t.Fatalf("recipient used_bytes = %d, want 0", bob.UsedBytes)
	}
	if n, _ := stores.Mails.CountAll(); n != 0 {
		t.Fatalf("messages = %d, want 0", n)
	}
}

// TestUpdateSettingsRejectsShortPassword 验证修改密码的最小长度校验（#24）：
// 过短密码被拒且旧密码保持有效。
func TestUpdateSettingsRejectsShortPassword(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	hashed, err := bcrypt.GenerateFromPassword([]byte("secret123"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.Users.UpdatePassword(1, string(hashed)); err != nil {
		t.Fatal(err)
	}

	form := strings.NewReader(`{"old_password":"secret123","new_password":"short","confirm_password":"short"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/me/password", form)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	// 旧密码必须仍然有效（密码未被修改）
	u, err := stores.Users.GetByID(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte("secret123")); err != nil {
		t.Fatal("old password should still work after rejected change")
	}
}

// TestDoSendStampsLocalSubmissionAuthentication 验证网页写信本地投递时，
// 落库消息带 DKIM 签名和 dkim=pass 的 Authentication-Results，且签名可用
// 域公钥独立验签（不是只写了个头）。
func TestDoSendStampsLocalSubmissionAuthentication(t *testing.T) {
	h, stores, _ := newSendTestHandler(t)
	r := newSendTestRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newComposeRequest(t, "bob@example.com", nil))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", w.Code)
	}

	msgs, total, err := stores.Mails.ListByUserAndFolder(2, "INBOX", 1, 10)
	if err != nil || total != 1 || len(msgs) != 1 {
		t.Fatalf("inbox = %d (err=%v), want 1", len(msgs), err)
	}
	raw := msgs[0].RawData
	if !strings.HasPrefix(raw, "Authentication-Results: example.com; dkim=pass header.d=example.com ") {
		t.Fatalf("missing Authentication-Results header:\n%s", raw)
	}

	dom, err := stores.Domains.GetByName("example.com")
	if err != nil {
		t.Fatal(err)
	}
	record := dkimgen.GetDKIMDNSRecord(dom.DkimPublicKey)
	verifs, err := dkim.VerifyWithOptions(strings.NewReader(raw), &dkim.VerifyOptions{
		LookupTXT: func(string) ([]string, error) { return []string{record}, nil },
	})
	if err != nil {
		t.Fatalf("dkim.Verify: %v", err)
	}
	if len(verifs) == 0 || verifs[0].Err != nil || verifs[0].Domain != "example.com" {
		t.Fatalf("signature not valid: %+v", verifs)
	}
}
