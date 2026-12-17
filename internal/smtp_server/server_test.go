package smtp_server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"mail_go/config"
	"mail_go/internal/autoclassify"
	"mail_go/internal/autoreply"
	"mail_go/internal/db"
	dkimgen "mail_go/internal/dkim"
	"mail_go/internal/forwarding"
	"mail_go/internal/mailauth"
	"mail_go/internal/storage"
	"mail_go/internal/store"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// staticResolver 提供固定的 DNS 记录，供入站认证集成测试使用。
type staticResolver struct {
	txt map[string][]string
}

func (r staticResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := r.txt[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (r staticResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (r staticResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func (r staticResolver) LookupAddr(_ context.Context, addr string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
}

// testMultipartMessage builds an RFC 5322 message with one text part and one
// base64 attachment.
func testMultipartMessage() []byte {
	const boundary = "X"
	return []byte(fmt.Sprintf(
		"From: sender@example.com\r\n"+
			"To: rcpt@lmve.net\r\n"+
			"Subject: with attachment\r\n"+
			"MIME-Version: 1.0\r\n"+
			"Content-Type: multipart/mixed; boundary=\"%s\"\r\n"+
			"\r\n"+
			"--%s\r\n"+
			"Content-Type: text/plain; charset=utf-8\r\n"+
			"\r\n"+
			"hello body\r\n"+
			"--%s\r\n"+
			"Content-Type: text/plain; name=\"test.txt\"\r\n"+
			"Content-Transfer-Encoding: base64\r\n"+
			"Content-Disposition: attachment; filename=\"test.txt\"\r\n"+
			"\r\n"+
			"aGVsbG8gd29ybGQ=\r\n"+
			"--%s--\r\n",
		boundary, boundary, boundary, boundary))
}

func TestParseSMTPMessageExtractsAttachmentData(t *testing.T) {
	parsed, err := parseSMTPMessage(testMultipartMessage())
	if err != nil {
		t.Fatalf("parseSMTPMessage: %v", err)
	}
	if parsed.textBody != "hello body" {
		t.Fatalf("unexpected text body: %q", parsed.textBody)
	}
	if len(parsed.attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(parsed.attachments))
	}
	att := parsed.attachments[0]
	if att.fileName != "test.txt" {
		t.Fatalf("unexpected filename: %q", att.fileName)
	}
	if string(att.data) != "hello world" {
		t.Fatalf("unexpected attachment data: %q", att.data)
	}
}

func TestSaveMessagePersistsAttachments(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}, &db.BanEntry{}, &db.OutboundMessage{}, &db.ProtocolLog{}, &db.ForwardingRule{}, &db.AutoReplyRule{}, &db.Mailbox{}, &db.AutoClassifyRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)

	attStorage := storage.NewAttachmentStorage(t.TempDir())
	srv := &SMTPServer{stores: stores, storage: attStorage}
	sess := &smtpSession{backend: &smtpBackend{server: srv}}

	data := testMultipartMessage()
	parsed, err := parseSMTPMessage(data)
	if err != nil {
		t.Fatalf("parseSMTPMessage: %v", err)
	}

	user := &db.User{Username: "rcpt", PasswordHash: "x", DomainID: 0, IsActive: true}
	if err := stores.Users.Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}

	if _, _, err := sess.saveMessage(user.ID, "INBOX", parsed, data, false); err != nil {
		t.Fatalf("saveMessage: %v", err)
	}

	msgs, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("expected 1 inbox message, got %d (err=%v)", len(msgs), err)
	}

	atts, err := stores.Attachments.ListByMessage(msgs[0].ID)
	if err != nil {
		t.Fatalf("ListByMessage: %v", err)
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment record, got %d", len(atts))
	}
	att := atts[0]
	if att.FileName != "test.txt" || att.FileSize != int64(len("hello world")) {
		t.Fatalf("unexpected attachment record: %+v", att)
	}

	// The file must exist on disk with the original content.
	content, err := attStorage.Read(att.FilePath)
	if err != nil {
		t.Fatalf("read attachment from disk: %v", err)
	}
	if !bytes.Equal(content, []byte("hello world")) {
		t.Fatalf("attachment content mismatch: %q", content)
	}
}

// TestSessionLoggingRecordsAuthFailure 验证认证失败的会话在 Logout 时写入协议日志。
func TestSessionLoggingRecordsAuthFailure(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}, &db.BanEntry{}, &db.OutboundMessage{}, &db.ProtocolLog{}, &db.ForwardingRule{}, &db.AutoReplyRule{}, &db.Mailbox{}, &db.AutoClassifyRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)

	srv := &SMTPServer{stores: stores, banCfg: config.BanConfig{MaxFailAttempts: 5, BanDurationMin: 30}}
	sess := &smtpSession{
		backend:   &smtpBackend{server: srv, mode: smtpModeSubmission},
		mode:      smtpModeSubmission,
		clientIP:  "203.0.113.7",
		startedAt: time.Now(),
		port:      587,
	}

	// 触发一次认证（用户名不存在 → 失败）
	mech, err := sess.Auth(sasl.Plain)
	if err != nil {
		t.Fatalf("Auth: %v", err)
	}
	// SASL PLAIN 凭据格式: authzid\0authcid\0passwd
	if _, _, err := mech.Next([]byte("\x00no-such-user\x00wrong-pass")); err == nil {
		t.Fatal("expected auth failure for unknown user")
	}

	// 直接调用 Logout 模拟连接结束
	if err := sess.Logout(); err != nil {
		t.Fatalf("Logout: %v", err)
	}

	logs, total, err := stores.ProtocolLogs.List(1, 10, store.ProtocolLogFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 1 {
		t.Fatalf("expected 1 log, got %d", total)
	}
	log := logs[0]
	if log.Protocol != db.ProtocolSMTP || log.Port != 587 || log.ClientIP != "203.0.113.7" {
		t.Fatalf("unexpected log: %+v", log)
	}
	if log.Success {
		t.Fatalf("expected failure, got %+v", log)
	}
	if log.FailReason == "" {
		t.Fatal("expected fail reason")
	}
	if log.Username != "no-such-user" {
		t.Fatalf("username = %q", log.Username)
	}
}

// TestSessionLoggingRecordsDelivery 验证投递成功的会话写入成功日志。
func TestSessionLoggingRecordsDelivery(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}, &db.BanEntry{}, &db.OutboundMessage{}, &db.ProtocolLog{}, &db.ForwardingRule{}, &db.AutoReplyRule{}, &db.Mailbox{}, &db.AutoClassifyRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)

	attStorage := storage.NewAttachmentStorage(t.TempDir())
	srv := &SMTPServer{stores: stores, storage: attStorage}
	sess := &smtpSession{
		backend:   &smtpBackend{server: srv, mode: smtpModeInbound},
		clientIP:  "203.0.113.8",
		startedAt: time.Now(),
		port:      25,
		rcpts:     make([]string, 0),
	}

	if err := sess.Mail("sender@example.com", nil); err != nil {
		t.Fatalf("Mail: %v", err)
	}
	if err := sess.Logout(); err != nil {
		t.Fatalf("Logout: %v", err)
	}

	logs, total, err := stores.ProtocolLogs.List(1, 10, store.ProtocolLogFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 1 {
		t.Fatalf("expected 1 log, got %d", total)
	}
	if !logs[0].Success {
		t.Fatalf("expected success, got %+v", logs[0])
	}
}

// newQuotaTestSession 构造带真实存储的入站会话（配额逻辑不触碰连接，
// 直接构造会话即可单测）。
func newQuotaTestSession(t *testing.T, quotaBytes, usedBytes int64) (*smtpSession, *store.Stores, *storage.AttachmentStorage, *db.User) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.Attachment{}, &db.BanEntry{}, &db.OutboundMessage{}, &db.ProtocolLog{}, &db.ForwardingRule{}, &db.AutoReplyRule{}, &db.Mailbox{}, &db.AutoClassifyRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)
	attStorage := storage.NewAttachmentStorage(t.TempDir())
	srv := &SMTPServer{stores: stores, storage: attStorage, classifier: autoclassify.NewClassifier(stores)}
	sess := &smtpSession{
		backend:   &smtpBackend{server: srv, mode: smtpModeInbound},
		clientIP:  "203.0.113.10",
		startedAt: time.Now(),
		port:      25,
		rcpts:     make([]string, 0),
	}

	domain := &db.Domain{Name: "example.com"}
	if err := stores.Domains.Create(domain); err != nil {
		t.Fatalf("create domain: %v", err)
	}
	user := &db.User{Username: "alice", PasswordHash: "x", DomainID: domain.ID, IsActive: true, QuotaBytes: quotaBytes, UsedBytes: usedBytes}
	if err := stores.Users.Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatalf("Rcpt: %v", err)
	}
	return sess, stores, attStorage, user
}

// testPlainMessage 构造一封无附件纯文本邮件。
func testPlainMessage() []byte {
	return []byte("From: sender@example.com\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: no attachment\r\n" +
		"\r\n" +
		"hello body\r\n")
}

// TestInboundAuthDisabledOnInboundPort 验证入站端口不提供 AUTH，且
// AllowInsecureAuth 恒为 false；提交端口保留 PLAIN。
func TestInboundAuthDisabledOnInboundPort(t *testing.T) {
	srv := &SMTPServer{}

	inbound := srv.newServer("127.0.0.1:0", smtpModeInbound, nil)
	if inbound.AllowInsecureAuth {
		t.Fatal("AllowInsecureAuth must stay false without TLS")
	}
	inSess := &smtpSession{
		backend: &smtpBackend{server: srv, mode: smtpModeInbound},
		mode:    smtpModeInbound,
	}
	if mechs := inSess.AuthMechanisms(); len(mechs) != 0 {
		t.Fatalf("inbound auth mechanisms = %v, want none", mechs)
	}
	if _, err := inSess.Auth(sasl.Plain); !errors.Is(err, smtp.ErrAuthUnknownMechanism) {
		t.Fatalf("inbound AUTH error = %v, want ErrAuthUnknownMechanism", err)
	}

	submission := srv.newServer("127.0.0.1:0", smtpModeSubmission, nil)
	if submission.AllowInsecureAuth {
		t.Fatal("AllowInsecureAuth must stay false on submission without TLS")
	}
	subSess := &smtpSession{
		backend: &smtpBackend{server: srv, mode: smtpModeSubmission},
		mode:    smtpModeSubmission,
	}
	mechs := subSess.AuthMechanisms()
	if len(mechs) != 1 || mechs[0] != sasl.Plain {
		t.Fatalf("submission auth mechanisms = %v, want [PLAIN]", mechs)
	}
}

// TestInboundQuotaRejectsAttachmentlessMessage 验证无附件邮件同样按正文
// 占用预扣配额，配额不足时以 452 拒收。
func TestInboundQuotaRejectsAttachmentlessMessage(t *testing.T) {
	sess, stores, _, _ := newQuotaTestSession(t, 10, 0)

	err := sess.Data(bytes.NewReader(testPlainMessage()))
	var smtpErr *smtp.SMTPError
	if !errors.As(err, &smtpErr) || smtpErr.Code != 452 {
		t.Fatalf("expected 452 for attachmentless over-quota message, got %v", err)
	}
	if count, _ := stores.Mails.CountAll(); count != 0 {
		t.Fatalf("expected 0 messages after rejection, got %d", count)
	}
}

// TestInboundQuotaChargesBodyAndPurgeRefunds 验证无附件邮件按实际持久化
// 的 RawData+正文计费，永久删除后全额退回。
func TestInboundQuotaChargesBodyAndPurgeRefunds(t *testing.T) {
	sess, stores, attStorage, user := newQuotaTestSession(t, 1<<20, 0)
	sess.from = "sender@example.com"

	if err := sess.Data(bytes.NewReader(testPlainMessage())); err != nil {
		t.Fatalf("Data: %v", err)
	}

	msgs, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("inbox = %d (err=%v), want 1", len(msgs), err)
	}
	msg := msgs[0]
	if msg.SizeBytes != int64(len(msg.RawData)+len(msg.TextBody)+len(msg.HtmlBody)) {
		t.Fatalf("size_bytes = %d, inconsistent with persisted columns", msg.SizeBytes)
	}
	if msg.SizeBytes <= 0 {
		t.Fatal("size_bytes should be positive for attachmentless message")
	}
	u, err := stores.Users.GetByID(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.UsedBytes != msg.SizeBytes {
		t.Fatalf("used_bytes = %d, want %d", u.UsedBytes, msg.SizeBytes)
	}

	if err := stores.PurgeMessages(attStorage, user.ID, msgs); err != nil {
		t.Fatalf("PurgeMessages: %v", err)
	}
	u, err = stores.Users.GetByID(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.UsedBytes != 0 {
		t.Fatalf("used_bytes = %d, want 0 after purge", u.UsedBytes)
	}
}

// TestInboundDuplicateRcptChargesEachCopy 验证重复 RCPT TO 实际投递多份
// 时按份数预扣，不能按唯一地址少计。
func TestInboundDuplicateRcptChargesEachCopy(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)
	sess.from = "sender@example.com"
	if err := sess.Rcpt("alice@example.com", nil); err != nil {
		t.Fatalf("duplicate Rcpt: %v", err)
	}

	if err := sess.Data(bytes.NewReader(testPlainMessage())); err != nil {
		t.Fatalf("Data: %v", err)
	}
	msgs, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil || len(msgs) != 2 {
		t.Fatalf("inbox = %d (err=%v), want 2", len(msgs), err)
	}
	var want int64
	for i := range msgs {
		want += msgs[i].SizeBytes
	}
	u, err := stores.Users.GetByID(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.UsedBytes != want {
		t.Fatalf("used_bytes = %d, want %d for two copies", u.UsedBytes, want)
	}
}

// TestInboundQuotaRejectsOverQuotaRecipient 验证收件人配额不足时整封以
// 452 临时失败拒收，不落库、不改配额（已预扣份额全部回退）。
func TestInboundQuotaRejectsOverQuotaRecipient(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 5, 5)

	data := testMultipartMessage()
	parsed, err := parseSMTPMessage(data)
	if err != nil {
		t.Fatalf("parseSMTPMessage: %v", err)
	}
	_, _, qerr := sess.reserveLocalQuota(messageStorageSize(parsed, data) + attachmentSize(parsed))
	if qerr == nil {
		t.Fatal("expected 452 for over-quota recipient")
	}
	var smtpErr *smtp.SMTPError
	if !errors.As(qerr, &smtpErr) || smtpErr.Code != 452 {
		t.Fatalf("expected 452 SMTPError, got %v", qerr)
	}
	if count, _ := stores.Mails.CountAll(); count != 0 {
		t.Fatalf("expected 0 messages after rejection, got %d", count)
	}
	u, err := stores.Users.GetByID(user.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if u.UsedBytes != 5 {
		t.Fatalf("used_bytes = %d, want 5 (unchanged)", u.UsedBytes)
	}
}

// TestInboundQuotaDeliversWithinQuota 验证配额充足时正常投递：预扣量与
// 实际落库量一致，对账不产生退还，附件文件与记录就位。
func TestInboundQuotaDeliversWithinQuota(t *testing.T) {
	sess, stores, attStorage, user := newQuotaTestSession(t, 1<<20, 0)

	data := testMultipartMessage()
	parsed, err := parseSMTPMessage(data)
	if err != nil {
		t.Fatalf("parseSMTPMessage: %v", err)
	}
	attTotal := attachmentSize(parsed) // "hello world" = 11 字节
	msgBytes := messageStorageSize(parsed, data)
	total := msgBytes + attTotal
	rcptUser, charged, qerr := sess.reserveLocalQuota(total)
	if qerr != nil {
		t.Fatalf("reserveLocalQuota: %v", qerr)
	}
	if rcptUser["alice@example.com"] != user.ID || charged[user.ID] != total {
		t.Fatalf("unexpected reservation: rcptUser=%v charged=%v", rcptUser, charged)
	}

	msg, stored, err := sess.saveMessage(user.ID, "INBOX", parsed, data, false)
	if err != nil {
		t.Fatalf("saveMessage: %v", err)
	}
	if stored != total || msg.SizeBytes != msgBytes {
		t.Fatalf("stored = %d, size_bytes = %d, want %d/%d", stored, msg.SizeBytes, total, msgBytes)
	}
	sess.reconcileQuota(charged, map[uint]int64{user.ID: stored})

	atts, err := stores.Attachments.ListByMessage(msg.ID)
	if err != nil || len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %d (err=%v)", len(atts), err)
	}
	if content, err := attStorage.Read(atts[0].FilePath); err != nil || !bytes.Equal(content, []byte("hello world")) {
		t.Fatalf("attachment file missing or wrong content (err=%v)", err)
	}
	u, err := stores.Users.GetByID(user.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if u.UsedBytes != total {
		t.Fatalf("used_bytes = %d, want %d", u.UsedBytes, total)
	}
}

// TestInboundQuotaReconcilesRefund 验证附件未落库（投递失败等）时，对账
// 把预扣量完全回退，配额不泄漏。
func TestInboundQuotaReconcilesRefund(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)

	data := testMultipartMessage()
	parsed, err := parseSMTPMessage(data)
	if err != nil {
		t.Fatalf("parseSMTPMessage: %v", err)
	}
	_, charged, qerr := sess.reserveLocalQuota(messageStorageSize(parsed, data) + attachmentSize(parsed))
	if qerr != nil {
		t.Fatalf("reserveLocalQuota: %v", qerr)
	}
	// 模拟投递失败：stored 为空 → 对账全额回退
	sess.reconcileQuota(charged, map[uint]int64{})
	u, err := stores.Users.GetByID(user.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if u.UsedBytes != 0 {
		t.Fatalf("used_bytes = %d, want 0 after refund", u.UsedBytes)
	}
}

// TestInboundDataAddsAuthenticationResults 验证匿名入站邮件落库时带上
// Authentication-Results 头与 SPF/DKIM/DMARC 结果字段。
func TestInboundDataAddsAuthenticationResults(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)
	sess.from = "sender@example.com"
	sess.backend.server.authVerifier = mailauth.New("example.com", time.Second, 5)
	sess.backend.server.authVerifier.Resolver = staticResolver{txt: map[string][]string{
		"example.com": {"v=spf1 ip4:203.0.113.10 -all"},
	}}

	raw := []byte("From: sender@example.com\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: auth test\r\n" +
		"\r\n" +
		"hello auth\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}

	msgs, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil {
		t.Fatalf("ListAllByUserAndFolder: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 delivered message, got %d", len(msgs))
	}
	msg := msgs[0]
	if msg.AuthSPF != mailauth.ResultPass {
		t.Fatalf("AuthSPF = %q, want pass (detail=%q)", msg.AuthSPF, msg.AuthDetail)
	}
	if msg.AuthDKIM != mailauth.ResultNone {
		t.Fatalf("AuthDKIM = %q, want none", msg.AuthDKIM)
	}
	if msg.AuthDMARC != mailauth.ResultNone {
		t.Fatalf("AuthDMARC = %q, want none", msg.AuthDMARC)
	}
	if !bytes.Contains([]byte(msg.RawData), []byte("Authentication-Results: example.com; spf=pass")) {
		t.Fatalf("stored message missing Authentication-Results:\n%s", msg.RawData)
	}
	if !bytes.Contains([]byte(msg.RawData), []byte("hello auth")) {
		t.Fatalf("stored message lost body:\n%s", msg.RawData)
	}
}

// TestAuthenticatedSubmissionAddsAuthenticationResults 验证 SMTP AUTH 提交
// 给本地收件人时，落库消息带 DKIM 签名与 dkim=pass 的
// Authentication-Results（入站匿名路径由上面的测试覆盖）。
func TestAuthenticatedSubmissionAddsAuthenticationResults(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)

	dom, err := stores.Domains.GetByName("example.com")
	if err != nil {
		t.Fatal(err)
	}
	privPEM, pubPEM, err := dkimgen.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	dom.DkimSelector = "default"
	dom.DkimPrivateKey = privPEM
	dom.DkimPublicKey = pubPEM
	if err := stores.Domains.Update(dom); err != nil {
		t.Fatal(err)
	}

	// 模拟 587/465 认证会话：mode=submission、authenticated=true，
	// MAIL FROM 与登录用户一致（Mail() 已强制校验）。
	sess.mode = smtpModeSubmission
	sess.authenticated = true
	sess.email = "alice@example.com"
	sess.userID = user.ID
	sess.user = user
	sess.from = "alice@example.com"

	raw := []byte("From: Alice <alice@example.com>\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: local auth\r\n" +
		"Message-ID: <local-auth@example.com>\r\n" +
		"\r\n" +
		"hello local\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}

	msgs, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("inbox = %d (err=%v), want 1", len(msgs), err)
	}
	if msgs[0].AuthDKIM != mailauth.ResultPass {
		t.Fatalf("AuthDKIM = %q, want pass (detail=%q)", msgs[0].AuthDKIM, msgs[0].AuthDetail)
	}
	if msgs[0].FromAddr != `"Alice" <alice@example.com>` {
		t.Fatalf("FromAddr = %q", msgs[0].FromAddr)
	}
	if !bytes.HasPrefix([]byte(msgs[0].RawData), []byte("Authentication-Results: example.com; dkim=pass header.d=example.com ")) {
		t.Fatalf("stored message missing Authentication-Results:\n%s", msgs[0].RawData)
	}

	// Sent 副本应同样带签名与标记。
	sent, err := stores.Mails.ListAllByUserAndFolder(user.ID, "Sent")
	if err != nil || len(sent) != 1 {
		t.Fatalf("sent = %d (err=%v), want 1", len(sent), err)
	}
	if !bytes.Contains([]byte(sent[0].RawData), []byte("dkim=pass")) {
		t.Fatalf("sent copy missing Authentication-Results:\n%s", sent[0].RawData)
	}
}

func TestAuthenticatedSubmissionRequiresSingleAccountFrom(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)
	sess.mode = smtpModeSubmission
	sess.authenticated = true
	sess.email = "alice@example.com"
	sess.userID = user.ID
	sess.user = user

	for _, headers := range []string{
		"",
		"From: bob@example.com\r\n",
		"From: Alice@example.com\r\n",
		"From: Alice <alice@example.com>, Bob <bob@example.com>\r\n",
		"From: alice@example.com\r\nfrom: alice@example.com\r\n",
	} {
		if err := sess.Mail(sess.email, nil); err != nil {
			t.Fatal(err)
		}
		if err := sess.Rcpt(sess.email, nil); err != nil {
			t.Fatal(err)
		}
		var smtpErr *smtp.SMTPError
		if err := sess.Data(bytes.NewBufferString(headers + "Subject: test\r\n\r\nbody\r\n")); !errors.As(err, &smtpErr) || smtpErr.Code != 550 {
			t.Fatalf("Data for From fields %q = %v, want 550", headers, err)
		}
	}
	if n, err := stores.Mails.CountAll(); err != nil || n != 0 {
		t.Fatalf("stored messages = %d, err = %v, want zero", n, err)
	}
}

type testEnqueuer struct {
	enabled bool
	calls   []struct {
		from string
		to   string
		raw  []byte
	}
}

func (e *testEnqueuer) Enabled() bool { return e.enabled }

func (e *testEnqueuer) Enqueue(_ *db.User, from, to string, raw []byte) (*db.OutboundMessage, error) {
	e.calls = append(e.calls, struct {
		from string
		to   string
		raw  []byte
	}{from: from, to: to, raw: raw})
	return &db.OutboundMessage{}, nil
}

// TestInboundDataTriggersForwardingRule 验证 SMTP 入站本地投递成功后，
// 命中规则的邮件进入外发队列并带 Resent-From 头。
func TestInboundDataTriggersForwardingRule(t *testing.T) {
	sess, stores, attStorage, user := newQuotaTestSession(t, 1<<20, 0)
	sess.from = "sender@remote.test"
	if _, err := stores.Forwarding.ReplaceForUser(user.ID, []db.ForwardingRule{
		{MatchSubject: "invoice", Recipients: []string{"dest@remote.test"}},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	enqueuer := &testEnqueuer{enabled: true}
	sess.backend.server.forwarder = forwarding.NewForwarder(stores, attStorage, enqueuer, nil)

	raw := []byte("From: sender@remote.test\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: Monthly Invoice\r\n" +
		"\r\n" +
		"hello forwarding\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}
	if len(enqueuer.calls) != 1 {
		t.Fatalf("enqueue calls = %d, want 1", len(enqueuer.calls))
	}
	call := enqueuer.calls[0]
	if call.from != "alice@example.com" || call.to != "dest@remote.test" {
		t.Fatalf("envelope = %s -> %s", call.from, call.to)
	}
	if !bytes.Contains(call.raw, []byte("Resent-From: alice@example.com")) ||
		!bytes.Contains(call.raw, []byte("X-MailGo-Forwarded: 1")) {
		t.Fatalf("forwarded raw missing Resent/loop headers:\n%s", call.raw)
	}
	if !bytes.Contains(call.raw, []byte("hello forwarding")) {
		t.Fatalf("forwarded raw lost body:\n%s", call.raw)
	}
}

// TestInboundDataClassifiesToCustomFolder 验证 SMTP 入站命中分类规则时
// 直接投递到目标自建文件夹，收件箱不保留副本。
func TestInboundDataClassifiesToCustomFolder(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)
	sess.from = "sender@remote.test"
	if err := stores.Mailboxes.Create(&db.Mailbox{UserID: user.ID, Name: "账单", IsSubscribed: true}); err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	if _, err := stores.AutoClassify.ReplaceForUser(user.ID, []db.AutoClassifyRule{
		{MatchSubject: "账单", TargetFolder: "账单"},
	}); err != nil {
		t.Fatalf("create classify rule: %v", err)
	}

	raw := []byte("From: sender@remote.test\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: 本月账单通知\r\n" +
		"\r\n" +
		"hello classify\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}

	msgs, err := stores.Mails.ListAllByUserAndFolder(user.ID, "账单")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("target folder messages = %d (err=%v), want 1", len(msgs), err)
	}
	if inbox, err := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX"); err != nil || len(inbox) != 0 {
		t.Fatalf("inbox messages = %d (err=%v), want 0", len(inbox), err)
	}
}

// TestInboundDataClassifiesBySenderAddress 验证按邮件头 From 发件地址分类。
func TestInboundDataClassifiesBySenderAddress(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)
	sess.from = "envelope@remote.test"
	if err := stores.Mailboxes.Create(&db.Mailbox{UserID: user.ID, Name: "同事", IsSubscribed: true}); err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	if _, err := stores.AutoClassify.ReplaceForUser(user.ID, []db.AutoClassifyRule{
		{
			MatchType:    autoclassify.MatchTypeSender,
			MatchSenders: []string{"bob@example.com"},
			TargetFolder: "同事",
		},
	}); err != nil {
		t.Fatalf("create classify rule: %v", err)
	}

	raw := []byte("From: Bob <BOB@example.com>\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: any subject\r\n" +
		"\r\n" +
		"hello sender classify\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}

	msgs, err := stores.Mails.ListAllByUserAndFolder(user.ID, "同事")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("target folder messages = %d (err=%v), want 1", len(msgs), err)
	}
}

// TestInboundDataTriggersAutoReply 验证 SMTP 入站本地投递成功后，
// 命中自动回复规则的邮件会向信封发件人发出回复。
func TestInboundDataTriggersAutoReply(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)
	sess.from = "sender@remote.test"
	if _, err := stores.AutoReplies.ReplaceForUser(user.ID, []db.AutoReplyRule{
		{MatchSubject: "hello", TextContent: "I am away."},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	enqueuer := &testEnqueuer{enabled: true}
	sess.backend.server.autoReplier = autoreply.NewDispatcher(stores, enqueuer, nil)

	raw := []byte("From: sender@remote.test\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: Hello there\r\n" +
		"Message-ID: <incoming-autoreply@remote.test>\r\n" +
		"\r\n" +
		"hello autoreply\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}
	if len(enqueuer.calls) != 1 {
		t.Fatalf("enqueue calls = %d, want 1", len(enqueuer.calls))
	}
	call := enqueuer.calls[0]
	if call.from != "alice@example.com" || call.to != "sender@remote.test" {
		t.Fatalf("envelope = %s -> %s", call.from, call.to)
	}
	if !bytes.Contains(call.raw, []byte("Auto-Submitted: auto-replied")) ||
		!bytes.Contains(call.raw, []byte("X-MailGo-Auto-Reply: 1")) {
		t.Fatalf("auto reply missing markers:\n%s", call.raw)
	}

	// 已带自动回复标记的邮件不应再次触发。
	autoRaw := append([]byte("Auto-Submitted: auto-replied\r\n"), raw...)
	if err := sess.Data(bytes.NewReader(autoRaw)); err != nil {
		t.Fatalf("Data with auto header: %v", err)
	}
	if len(enqueuer.calls) != 1 {
		t.Fatalf("automatic mail triggered another reply, calls = %d", len(enqueuer.calls))
	}
}
