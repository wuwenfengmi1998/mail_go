package handlers

// Web 文件夹增删改与邮件移动回归测试：文件夹操作经由 MailboxService，
// 与 IMAP CREATE/RENAME/DELETE 共用同一份实现；删除非空文件夹时邮件
// 先移入 Trash，系统文件夹（含 Junk）受保护。

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"mail_go/internal/db"
	"mail_go/internal/imap_server"
)

// doJSON 发送 JSON 请求并返回响应记录器。
func doJSON(t *testing.T, r http.Handler, method, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func folderPath(name string) string {
	return "/api/folders/" + url.PathEscape(name)
}

func TestWebFolderCreateRenameDelete(t *testing.T) {
	h, stores := newMailTestHandler(t)
	r := newMailTestRouter(h)

	// 创建
	if w := doJSON(t, r, http.MethodPost, "/api/folders", folderInput{Name: "工作"}); w.Code != http.StatusCreated {
		t.Fatalf("create folder status = %d, want 201", w.Code)
	}
	if _, err := stores.Mailboxes.GetByName(1, "工作"); err != nil {
		t.Fatalf("created folder missing: %v", err)
	}

	// 重名
	if w := doJSON(t, r, http.MethodPost, "/api/folders", folderInput{Name: "工作"}); w.Code != http.StatusConflict {
		t.Fatalf("duplicate folder status = %d, want 409", w.Code)
	}

	// 非空文件夹重命名：邮件随迁
	msg := seedWebMsg(t, stores, "工作")
	if w := doJSON(t, r, http.MethodPut, folderPath("工作"), folderInput{Name: "项目"}); w.Code != http.StatusOK {
		t.Fatalf("rename folder status = %d, want 200", w.Code)
	}
	if got, err := stores.Mails.GetByID(msg.ID); err != nil || got.Folder != "项目" {
		t.Fatalf("renamed msg folder = %v, want 项目", err)
	}

	// 删除非空文件夹：邮件移入 Trash，文件夹消失
	if w := doJSON(t, r, http.MethodDelete, folderPath("项目"), nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete folder status = %d, want 204", w.Code)
	}
	if got, err := stores.Mails.GetByID(msg.ID); err != nil || got.Folder != "Trash" {
		t.Fatalf("deleted folder msg = %v, want Trash", err)
	}
	if _, err := stores.Mailboxes.GetByName(1, "项目"); err == nil {
		t.Fatal("folder should be gone after delete")
	}
}

func TestWebFolderValidationAndProtection(t *testing.T) {
	h, _ := newMailTestHandler(t)
	r := newMailTestRouter(h)

	// 系统文件夹名（大小写不敏感）不能作为自定义文件夹创建
	if w := doJSON(t, r, http.MethodPost, "/api/folders", folderInput{Name: "sent"}); w.Code != http.StatusConflict {
		t.Fatalf("system name create status = %d, want 409", w.Code)
	}

	// 65 个字符（rune）超长
	tooLong := strings.Repeat("文", 65)
	if w := doJSON(t, r, http.MethodPost, "/api/folders", folderInput{Name: tooLong}); w.Code != http.StatusBadRequest {
		t.Fatalf("too long create status = %d, want 400", w.Code)
	}

	// 系统文件夹不可重命名/删除
	if w := doJSON(t, r, http.MethodPut, folderPath("Trash"), folderInput{Name: "垃圾箱"}); w.Code != http.StatusForbidden {
		t.Fatalf("system rename status = %d, want 403", w.Code)
	}
	if w := doJSON(t, r, http.MethodDelete, folderPath("Junk"), nil); w.Code != http.StatusForbidden {
		t.Fatalf("system delete status = %d, want 403", w.Code)
	}

	// 不存在
	if w := doJSON(t, r, http.MethodPut, folderPath("不存在"), folderInput{Name: "新名字"}); w.Code != http.StatusNotFound {
		t.Fatalf("missing rename status = %d, want 404", w.Code)
	}
	if w := doJSON(t, r, http.MethodDelete, folderPath("不存在"), nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing delete status = %d, want 404", w.Code)
	}
}

func TestWebMoveMessages(t *testing.T) {
	h, stores := newMailTestHandler(t)
	r := newMailTestRouter(h)
	if err := imap_server.NewMailboxService(stores).Create(1, "工作"); err != nil {
		t.Fatal(err)
	}
	m1 := seedWebMsg(t, stores, "INBOX")
	m2 := seedWebMsg(t, stores, "INBOX")

	w := doJSON(t, r, http.MethodPut, "/api/messages/move", moveMessagesInput{
		IDs:    []uint{m1.ID, m2.ID},
		Folder: "工作",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("move status = %d, want 200", w.Code)
	}
	for _, id := range []uint{m1.ID, m2.ID} {
		msg, err := stores.Mails.GetByID(id)
		if err != nil || msg.Folder != "工作" {
			t.Fatalf("moved msg %d folder = %v, want 工作", id, err)
		}
	}

	// 目标不存在
	if w := doJSON(t, r, http.MethodPut, "/api/messages/move", moveMessagesInput{
		IDs:    []uint{m1.ID},
		Folder: "不存在",
	}); w.Code != http.StatusNotFound {
		t.Fatalf("move to missing folder status = %d, want 404", w.Code)
	}

	// 他人的邮件整批拒绝
	other := &db.Message{UserID: 2, Folder: "INBOX", FromAddr: "x@example.com", ToAddr: "b@example.com"}
	if err := stores.Mails.Create(other); err != nil {
		t.Fatal(err)
	}
	if w := doJSON(t, r, http.MethodPut, "/api/messages/move", moveMessagesInput{
		IDs:    []uint{other.ID},
		Folder: "工作",
	}); w.Code != http.StatusForbidden {
		t.Fatalf("move other's msg status = %d, want 403", w.Code)
	}

	// 空列表
	if w := doJSON(t, r, http.MethodPut, "/api/messages/move", moveMessagesInput{Folder: "工作"}); w.Code != http.StatusBadRequest {
		t.Fatalf("empty move status = %d, want 400", w.Code)
	}
}

// fakePusher 记录 IMAP 推送内容，用于校验 EXPUNGE 序号顺序。
type fakePusher struct {
	expunged []fakeExpunge
	exists   []string
}

type fakeExpunge struct {
	mailbox string
	seqs    []uint32
}

func (f *fakePusher) PushNewMessage(_ string, msg *db.Message) {
	f.exists = append(f.exists, msg.Folder)
}

func (f *fakePusher) PushFlagsChanged(string, string, *db.Message) {}

func (f *fakePusher) PushExpunged(_, mailbox string, seqs []uint32) {
	f.expunged = append(f.expunged, fakeExpunge{mailbox: mailbox, seqs: append([]uint32(nil), seqs...)})
}

func TestWebMoveMessagesPushesExpungeDescending(t *testing.T) {
	h, stores := newMailTestHandler(t)
	pusher := &fakePusher{}
	h.pusher = pusher
	r := newMailTestRouter(h)
	if err := imap_server.NewMailboxService(stores).Create(1, "工作"); err != nil {
		t.Fatal(err)
	}
	m1 := seedWebMsg(t, stores, "INBOX")
	_ = seedWebMsg(t, stores, "INBOX")
	m3 := seedWebMsg(t, stores, "INBOX")

	if w := doJSON(t, r, http.MethodPut, "/api/messages/move", moveMessagesInput{
		IDs:    []uint{m1.ID, m3.ID},
		Folder: "工作",
	}); w.Code != http.StatusOK {
		t.Fatalf("move status = %d, want 200", w.Code)
	}
	if len(pusher.expunged) != 1 || pusher.expunged[0].mailbox != "INBOX" {
		t.Fatalf("expunged = %+v, want INBOX", pusher.expunged)
	}
	if got := pusher.expunged[0].seqs; len(got) != 2 || got[0] != 3 || got[1] != 1 {
		t.Fatalf("expunge seqs = %v, want [3 1]", got)
	}
	if len(pusher.exists) != 1 || pusher.exists[0] != "工作" {
		t.Fatalf("exists = %v, want 工作", pusher.exists)
	}
}

func TestWebDeleteFolderPushesExpungeDescending(t *testing.T) {
	h, stores := newMailTestHandler(t)
	pusher := &fakePusher{}
	h.pusher = pusher
	r := newMailTestRouter(h)
	if err := imap_server.NewMailboxService(stores).Create(1, "工作"); err != nil {
		t.Fatal(err)
	}
	seedWebMsg(t, stores, "工作")
	seedWebMsg(t, stores, "工作")

	if w := doJSON(t, r, http.MethodDelete, folderPath("工作"), nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", w.Code)
	}
	if len(pusher.expunged) != 1 || pusher.expunged[0].mailbox != "工作" {
		t.Fatalf("expunged = %+v, want 工作", pusher.expunged)
	}
	if got := pusher.expunged[0].seqs; len(got) != 2 || got[0] != 2 || got[1] != 1 {
		t.Fatalf("expunge seqs = %v, want [2 1]", got)
	}
	if len(pusher.exists) != 1 || pusher.exists[0] != "Trash" {
		t.Fatalf("exists = %v, want Trash", pusher.exists)
	}
}

func TestWebRestoreFromJunk(t *testing.T) {
	h, stores := newMailTestHandler(t)
	msg := seedWebMsg(t, stores, "Junk")
	r := newMailTestRouter(h)

	w := doJSON(t, r, http.MethodPost, "/api/messages/"+strconv.FormatUint(uint64(msg.ID), 10)+"/restore", nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("restore junk status = %d, want 204", w.Code)
	}
	got, err := stores.Mails.GetByID(msg.ID)
	if err != nil || got.Folder != "INBOX" {
		t.Fatalf("restored junk folder = %v, want INBOX", err)
	}
}
