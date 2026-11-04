package handlers

// DoSend 配额记账回归测试（#21）：外发入队失败等提前 return 的路径必须
// 全额回退预扣量（修复前配额凭空泄漏）；成功投递时预扣量与实际落库量
// 一致，统一补偿不误退。

import (
	"bytes"
	"html/template"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}, &db.Mailbox{}, &db.MailboxState{}); err != nil {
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
	tmpl := template.Must(template.New("").Funcs(testTemplateFuncs()).ParseGlob(filepath.Join("..", "templates", "*.html")))
	r.SetHTMLTemplate(tmpl)
	r.Use(func(c *gin.Context) {
		c.Set("userID", uint(1))
		c.Set("currentUser", &db.User{ID: 1, Username: "alice", Domain: db.Domain{Name: "example.com"}})
		c.Next()
	})
	r.POST("/compose", h.DoSend)
	r.POST("/settings", h.UpdateSettings)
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
	req := httptest.NewRequest(http.MethodPost, "/compose", body)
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

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	u, err := stores.Users.GetByID(1)
	if err != nil {
		t.Fatal(err)
	}
	if u.UsedBytes != 11 {
		t.Fatalf("used_bytes = %d, want 11", u.UsedBytes)
	}

	sent, total, err := stores.Mails.ListByUserAndFolder(1, "Sent", 1, 50)
	if err != nil || total != 1 || len(sent) != 1 {
		t.Fatalf("sent copies = %d (err=%v), want 1", len(sent), err)
	}
	atts, err := stores.Attachments.ListByMessage(sent[0].ID)
	if err != nil || len(atts) != 1 {
		t.Fatalf("attachments = %d (err=%v), want 1", len(atts), err)
	}
	content, err := os.ReadFile(filepath.Join(attDir, atts[0].FilePath))
	if err != nil || string(content) != "hello world" {
		t.Fatalf("attachment file missing or wrong content (err=%v)", err)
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

	form := strings.NewReader("old_password=secret123&new_password=short&confirm_password=short")
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/settings", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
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
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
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
