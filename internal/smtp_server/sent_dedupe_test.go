package smtp_server

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"mail_go/internal/db"
	dkimgen "mail_go/internal/dkim"
	"mail_go/internal/mailauth"
)

func configureTestDKIM(t *testing.T, sess *smtpSession, user *db.User) {
	t.Helper()
	dom, err := sess.backend.server.stores.Domains.GetByName("example.com")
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
	if err := sess.backend.server.stores.Domains.Update(dom); err != nil {
		t.Fatal(err)
	}
	sess.mode = smtpModeSubmission
	sess.authenticated = true
	sess.email = "alice@example.com"
	sess.userID = user.ID
	sess.user = user
	sess.from = "alice@example.com"
}

func testMultipartFromAlice() []byte {
	const boundary = "XDUP"
	return []byte(fmt.Sprintf(
		"From: Alice <alice@example.com>\r\n"+
			"To: alice@example.com\r\n"+
			"Subject: raced sent copy\r\n"+
			"Message-ID: <race-sent@example.com>\r\n"+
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

func TestAuthenticatedSubmissionSentAppendDedupe(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)
	configureTestDKIM(t, sess, user)

	raw := []byte("From: Alice <alice@example.com>\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: tb duplicate\r\n" +
		"Message-ID: <tb-dup@example.com>\r\n" +
		"\r\n" +
		"hello thunderbird\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}
	sent, err := stores.Mails.ListAllByUserAndFolder(user.ID, "Sent")
	if err != nil || len(sent) != 1 {
		t.Fatalf("Sent = %d (err=%v), want 1", len(sent), err)
	}
	if !bytes.Contains([]byte(sent[0].RawData), []byte("Authentication-Results")) {
		t.Fatalf("server Sent copy missing signature stamp:\n%s", sent[0].RawData)
	}
	serverRaw := sent[0].RawData
	uAfterSend, _ := stores.Users.GetByID(user.ID)

	// 模拟 Thunderbird 发信后通过 IMAP APPEND 保存未签名副本。
	appended := &db.Message{
		UserID:    user.ID,
		MessageID: "<tb-dup@example.com>",
		Folder:    "Sent",
		FromAddr:  "alice@example.com",
		ToAddr:    "Alice <alice@example.com>",
		Subject:   "tb duplicate",
		TextBody:  "hello thunderbird",
		RawData:   "From: alice@example.com\r\nTo: alice@example.com\r\nMessage-ID: <tb-dup@example.com>\r\n\r\nhello thunderbird\r\n",
		Date:      time.Now().UTC(),
	}
	saved, created, err := stores.Mails.CreateSentWithQuotaIfAbsent(appended)
	if err != nil || created {
		t.Fatalf("client append after SMTP: created=%v err=%v", created, err)
	}
	if saved.ID != sent[0].ID {
		t.Fatalf("client append id = %d, want existing %d", saved.ID, sent[0].ID)
	}
	sent, _ = stores.Mails.ListAllByUserAndFolder(user.ID, "Sent")
	if len(sent) != 1 || sent[0].RawData != serverRaw {
		t.Fatalf("Sent changed after client append: count=%d", len(sent))
	}
	u, _ := stores.Users.GetByID(user.ID)
	if u.UsedBytes != uAfterSend.UsedBytes {
		t.Fatalf("duplicate append charged quota: used = %d, want %d", u.UsedBytes, uAfterSend.UsedBytes)
	}
}

func TestAuthenticatedSubmissionUpgradesRacedAppendedSentCopy(t *testing.T) {
	sess, stores, attStorage, user := newQuotaTestSession(t, 1<<20, 0)
	configureTestDKIM(t, sess, user)

	raw := testMultipartFromAlice()
	// 模拟 APPEND 在 SMTP DATA 完成前先写入未签名 Sent 副本。
	appended := &db.Message{
		UserID:    user.ID,
		MessageID: "<race-sent@example.com>",
		Folder:    "Sent",
		FromAddr:  "Alice <alice@example.com>",
		ToAddr:    "alice@example.com",
		Subject:   "raced sent copy",
		TextBody:  "hello body",
		RawData:   "From: alice@example.com\r\nTo: alice@example.com\r\nMessage-ID: <race-sent@example.com>\r\n\r\nhello body\r\n",
		Date:      time.Now().UTC(),
		IsRead:    true,
		IsFlagged: true,
	}
	saved, created, err := stores.Mails.CreateSentWithQuotaIfAbsent(appended)
	if err != nil || !created {
		t.Fatalf("seed appended copy: created=%v err=%v", created, err)
	}

	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}

	sent, err := stores.Mails.ListAllByUserAndFolder(user.ID, "Sent")
	if err != nil || len(sent) != 1 {
		t.Fatalf("Sent = %d (err=%v), want 1", len(sent), err)
	}
	if sent[0].ID != saved.ID {
		t.Fatalf("SMTP created extra Sent row: id=%d, want %d", sent[0].ID, saved.ID)
	}
	if !bytes.Contains([]byte(sent[0].RawData), []byte("Authentication-Results")) ||
		!bytes.Contains([]byte(sent[0].RawData), []byte("dkim=pass")) {
		t.Fatalf("raced Sent copy was not upgraded with server signature:\n%s", sent[0].RawData)
	}
	if sent[0].AuthDKIM != mailauth.ResultPass {
		t.Fatalf("AuthDKIM = %q, want pass", sent[0].AuthDKIM)
	}
	if !sent[0].IsFlagged {
		t.Fatal("client flag lost during upgrade")
	}
	atts, err := stores.Attachments.ListByMessage(sent[0].ID)
	if err != nil || len(atts) != 1 || atts[0].FileName != "test.txt" {
		t.Fatalf("upgraded Sent attachments = %+v (err=%v), want test.txt", atts, err)
	}
	if _, err := attStorage.Read(atts[0].FilePath); err != nil {
		t.Fatalf("attachment file missing: %v", err)
	}

	// 配额应等于所有邮件正文 SizeBytes + 所有附件大小，不能重复计费。
	var expected int64
	all, err := stores.Mails.CountAll()
	if err != nil || all != 2 {
		t.Fatalf("total messages = %d (err=%v), want 2 (INBOX + Sent)", all, err)
	}
	for _, folder := range []string{"INBOX", "Sent"} {
		msgs, _ := stores.Mails.ListAllByUserAndFolder(user.ID, folder)
		for _, m := range msgs {
			expected += m.SizeBytes
			as, _ := stores.Attachments.ListByMessage(m.ID)
			for _, a := range as {
				expected += a.FileSize
			}
		}
	}
	u, _ := stores.Users.GetByID(user.ID)
	if u.UsedBytes != expected {
		t.Fatalf("used_bytes = %d, want %d (no double charge)", u.UsedBytes, expected)
	}
}

func TestAuthenticatedSubmissionSkipsLegacySentDuplicate(t *testing.T) {
	sess, stores, _, user := newQuotaTestSession(t, 1<<20, 0)
	configureTestDKIM(t, sess, user)

	seed := func(raw string) *db.Message {
		msg := &db.Message{
			UserID:    user.ID,
			MessageID: "<legacy-smtp@example.com>",
			Folder:    "Sent",
			FromAddr:  `"Alice" <alice@example.com>`,
			ToAddr:    "alice@example.com",
			Subject:   "legacy",
			TextBody:  "body",
			RawData:   raw,
			Date:      time.Now().UTC(),
		}
		if err := stores.Mails.Create(msg); err != nil {
			t.Fatal(err)
		}
		return msg
	}
	first := seed("legacy-1")
	second := seed("legacy-2")

	raw := []byte("From: Alice <alice@example.com>\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: legacy\r\n" +
		"Message-ID: <legacy-smtp@example.com>\r\n" +
		"\r\n" +
		"body\r\n")
	if err := sess.Data(bytes.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}
	sent, err := stores.Mails.ListAllByUserAndFolder(user.ID, "Sent")
	if err != nil || len(sent) != 2 {
		t.Fatalf("Sent = %d (err=%v), want legacy 2 unchanged", len(sent), err)
	}
	for _, id := range []uint{first.ID, second.ID} {
		got, err := stores.Mails.GetByID(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.SentDedupeKey != nil {
			t.Fatalf("legacy Sent row %d was modified: key=%q", id, *got.SentDedupeKey)
		}
	}
	if first.RawData == "" || second.RawData == "" {
		t.Fatal("legacy seeds unexpectedly empty")
	}
	// 只应扣收件 INBOX 副本的配额，Sent 因历史重复被跳过。
	inbox, _ := stores.Mails.ListAllByUserAndFolder(user.ID, "INBOX")
	if len(inbox) != 1 {
		t.Fatalf("INBOX = %d, want 1", len(inbox))
	}
	u, _ := stores.Users.GetByID(user.ID)
	if u.UsedBytes != inbox[0].SizeBytes {
		t.Fatalf("used_bytes = %d, want inbox %d (no new Sent charge)", u.UsedBytes, inbox[0].SizeBytes)
	}
}
