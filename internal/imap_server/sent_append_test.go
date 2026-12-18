package imap_server

import (
	"testing"

	"mail_go/internal/db"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func appendRawToMailbox(t *testing.T, c *imapclient.Client, mailbox, raw string, flags []imap.Flag) *imap.AppendData {
	t.Helper()
	cmd := c.Append(mailbox, int64(len(raw)), &imap.AppendOptions{Flags: flags})
	if _, err := cmd.Write([]byte(raw)); err != nil {
		t.Fatalf("append write: %v", err)
	}
	if err := cmd.Close(); err != nil {
		t.Fatalf("append close: %v", err)
	}
	data, err := cmd.Wait()
	if err != nil {
		t.Fatalf("append wait: %v", err)
	}
	return data
}

func TestSentAppendDeduplicatesByMessageIDAndRecipients(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	c := loginAndSelect(t, addr)

	raw1 := "From: Alice <alice@example.com>\r\n" +
		"To: Bob <bob@example.com>\r\n" +
		"Cc: carol@example.com\r\n" +
		"Subject: sent duplicate\r\n" +
		"Message-ID: <sent-dup@example.com>\r\n" +
		"Date: Fri, 18 Dec 2026 10:00:00 +0000\r\n" +
		"\r\n" +
		"hello body\r\n"
	first := appendRawToMailbox(t, c, "Sent", raw1, []imap.Flag{imap.FlagSeen})
	if first.UID == 0 {
		t.Fatal("first append returned zero UID")
	}
	u1, err := stores.Users.GetByID(1)
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := stores.Mails.ListAllByUserAndFolder(1, "Sent")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("Sent after first append = %d (err=%v), want 1", len(msgs), err)
	}
	if u1.UsedBytes != msgs[0].SizeBytes {
		t.Fatalf("used_bytes = %d, want %d", u1.UsedBytes, msgs[0].SizeBytes)
	}
	firstRaw := msgs[0].RawData

	// 客户端 APPEND 的副本可能带签名/不同显示名/地址顺序，仍应返回已有 UID。
	raw2 := "DKIM-Signature: v=1; a=rsa-sha256; d=example.com; s=default; b=abc\r\n" +
		"From: alice@example.com\r\n" +
		"To: carol@example.com, BOB@example.com\r\n" +
		"Subject: sent duplicate\r\n" +
		"Message-ID: <sent-dup@example.com>\r\n" +
		"Date: Fri, 18 Dec 2026 10:00:00 +0000\r\n" +
		"\r\n" +
		"different client copy\r\n"
	second := appendRawToMailbox(t, c, "Sent", raw2, []imap.Flag{imap.FlagSeen})
	if second.UID != first.UID {
		t.Fatalf("duplicate append UID = %d, want existing %d", second.UID, first.UID)
	}
	if n, _ := stores.Mails.CountByUserAndFolder(1, "Sent"); n != 1 {
		t.Fatalf("Sent count after duplicate append = %d, want 1", n)
	}
	u2, _ := stores.Users.GetByID(1)
	if u2.UsedBytes != u1.UsedBytes {
		t.Fatalf("duplicate append charged quota: used = %d, want %d", u2.UsedBytes, u1.UsedBytes)
	}
	msgs, _ = stores.Mails.ListAllByUserAndFolder(1, "Sent")
	if len(msgs) == 1 && msgs[0].RawData != firstRaw {
		t.Fatalf("duplicate append overwrote existing server copy")
	}

	// 同一 Message-ID 发给不同收件人应各自保存（Gitea 场景）。
	raw3 := "From: alice@example.com\r\n" +
		"To: other@example.com\r\n" +
		"Subject: sent duplicate\r\n" +
		"Message-ID: <sent-dup@example.com>\r\n" +
		"\r\n" +
		"to another recipient\r\n"
	third := appendRawToMailbox(t, c, "Sent", raw3, nil)
	if third.UID == first.UID {
		t.Fatalf("different recipient reused UID %d", third.UID)
	}
	if n, _ := stores.Mails.CountByUserAndFolder(1, "Sent"); n != 2 {
		t.Fatalf("Sent count after different recipient = %d, want 2", n)
	}

	// 非 Sent 文件夹不去重。
	inboxRaw := "From: alice@example.com\r\n" +
		"To: bob@example.com\r\n" +
		"Subject: inbox\r\n" +
		"Message-ID: <inbox-dup@example.com>\r\n" +
		"\r\n" +
		"inbox body\r\n"
	appendRawToMailbox(t, c, "INBOX", inboxRaw, nil)
	appendRawToMailbox(t, c, "INBOX", inboxRaw, nil)
	if n, _ := stores.Mails.CountByUserAndFolder(1, "INBOX"); n != 2 {
		t.Fatalf("INBOX count = %d, want 2 (no dedupe outside Sent)", n)
	}
}

func TestSentAppendMatchesLegacyDuplicateWithoutAddingThird(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	c := loginAndSelect(t, addr)

	legacy := func(raw string) *db.Message {
		msg := &db.Message{
			UserID:    1,
			MessageID: "<legacy-sent@example.com>",
			Folder:    "Sent",
			FromAddr:  "alice@example.com",
			ToAddr:    "bob@example.com",
			Subject:   "legacy",
			TextBody:  "body",
			RawData:   raw,
		}
		if err := stores.Mails.Create(msg); err != nil {
			t.Fatalf("seed legacy: %v", err)
		}
		return msg
	}
	first := legacy("legacy raw 1")
	_ = legacy("legacy raw 2")

	raw := "From: alice@example.com\r\n" +
		"To: Bob <bob@example.com>\r\n" +
		"Subject: legacy\r\n" +
		"Message-ID: <legacy-sent@example.com>\r\n" +
		"\r\n" +
		"client append\r\n"
	appended := appendRawToMailbox(t, c, "Sent", raw, nil)
	if appended.UID != imap.UID(first.ID) {
		t.Fatalf("append UID = %d, want legacy id %d", appended.UID, first.ID)
	}
	if n, _ := stores.Mails.CountByUserAndFolder(1, "Sent"); n != 2 {
		t.Fatalf("Sent count after legacy duplicate append = %d, want 2 (unchanged)", n)
	}
	u, _ := stores.Users.GetByID(1)
	if u.UsedBytes != 0 {
		t.Fatalf("legacy dedupe charged quota: used = %d", u.UsedBytes)
	}
}
