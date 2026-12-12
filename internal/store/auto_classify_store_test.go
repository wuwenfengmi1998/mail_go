package store

import (
	"testing"

	"mail_go/internal/db"
)

func createAutoClassifyUser(t *testing.T, s *Stores) *db.User {
	t.Helper()
	domain := &db.Domain{Name: "classify.test"}
	if err := s.Domains.Create(domain); err != nil {
		t.Fatalf("create domain: %v", err)
	}
	user := &db.User{Username: "classify", PasswordHash: "x", DomainID: domain.ID, IsActive: true}
	if err := s.Users.Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return user
}

// TestAutoClassifyReplaceAndOrder 验证整组替换、列表顺序与用户隔离。
func TestAutoClassifyReplaceAndOrder(t *testing.T) {
	s := newTestStores(t)

	saved, err := s.AutoClassify.ReplaceForUser(1, []db.AutoClassifyRule{
		{MatchSubject: "账单", TargetFolder: "账单"},
		{MatchSubject: "通知", TargetFolder: "通知"},
	})
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if len(saved) != 2 || saved[0].ID == 0 || saved[1].ID == 0 {
		t.Fatalf("unexpected saved rules: %+v", saved)
	}

	// 调整顺序后重新保存，ListByUser 必须返回新顺序。
	if _, err := s.AutoClassify.ReplaceForUser(1, []db.AutoClassifyRule{
		{MatchSubject: "通知", TargetFolder: "通知"},
		{MatchSubject: "账单", TargetFolder: "账单"},
	}); err != nil {
		t.Fatalf("replace reordered: %v", err)
	}
	got, err := s.AutoClassify.ListByUser(1)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 2 || got[0].MatchSubject != "通知" || got[1].MatchSubject != "账单" {
		t.Fatalf("unexpected order: %+v", got)
	}

	if other, err := s.AutoClassify.ListByUser(2); err != nil || len(other) != 0 {
		t.Fatalf("other user rules = %+v (err=%v), want empty", other, err)
	}

	if err := s.AutoClassify.DeleteByUser(1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got, err := s.AutoClassify.ListByUser(1); err != nil || len(got) != 0 {
		t.Fatalf("rules after delete = %+v (err=%v), want empty", got, err)
	}
}

// TestAutoClassifySenderFieldsPersist 验证发件地址与匹配方式持久化，
// 以及旧规则空 MatchType 的数据库默认值为 subject。
func TestAutoClassifySenderFieldsPersist(t *testing.T) {
	s := newTestStores(t)
	if _, err := s.AutoClassify.ReplaceForUser(1, []db.AutoClassifyRule{
		{MatchType: "sender", MatchSenders: []string{"a@example.com", "b@example.com"}, TargetFolder: "X"},
	}); err != nil {
		t.Fatalf("replace sender rule: %v", err)
	}
	rules, err := s.AutoClassify.ListByUser(1)
	if err != nil || len(rules) != 1 {
		t.Fatalf("list sender rule = %+v (err=%v)", rules, err)
	}
	if rules[0].MatchType != "sender" || len(rules[0].MatchSenders) != 2 {
		t.Fatalf("unexpected sender rule: %+v", rules[0])
	}

	if _, err := s.AutoClassify.ReplaceForUser(1, []db.AutoClassifyRule{
		{MatchSubject: "legacy", TargetFolder: "X"},
	}); err != nil {
		t.Fatalf("replace legacy rule: %v", err)
	}
	rules, err = s.AutoClassify.ListByUser(1)
	if err != nil || len(rules) != 1 {
		t.Fatalf("list legacy rule = %+v (err=%v)", rules, err)
	}
	if rules[0].MatchType != "subject" {
		t.Fatalf("legacy match type = %q, want subject", rules[0].MatchType)
	}
}

// TestAutoClassifyUserDeleteCleanup 验证删除用户时清理分类规则。
func TestAutoClassifyUserDeleteCleanup(t *testing.T) {
	s := newTestStores(t)
	user := createAutoClassifyUser(t, s)
	if _, err := s.AutoClassify.ReplaceForUser(user.ID, []db.AutoClassifyRule{
		{MatchSubject: "x", TargetFolder: "X"},
	}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := s.Users.Delete(user.ID); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	if rules, err := s.AutoClassify.ListByUser(user.ID); err != nil || len(rules) != 0 {
		t.Fatalf("rules after user delete = %+v (err=%v), want empty", rules, err)
	}
}

// TestAutoClassifyFolderRenameSync 验证文件夹重命名后规则目标跟随更新。
func TestAutoClassifyFolderRenameSync(t *testing.T) {
	s := newTestStores(t)
	user := createAutoClassifyUser(t, s)
	if err := s.Mailboxes.Create(&db.Mailbox{UserID: user.ID, Name: "项目", IsSubscribed: true}); err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	if _, err := s.AutoClassify.ReplaceForUser(user.ID, []db.AutoClassifyRule{
		{MatchSubject: "项目", TargetFolder: "项目"},
	}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := s.Mailboxes.Rename(user.ID, "项目", "工作"); err != nil {
		t.Fatalf("rename mailbox: %v", err)
	}
	rules, err := s.AutoClassify.ListByUser(user.ID)
	if err != nil || len(rules) != 1 || rules[0].TargetFolder != "工作" {
		t.Fatalf("rules after rename = %+v (err=%v), want target 工作", rules, err)
	}
}

// TestAutoClassifyFolderDeleteSync 验证删除文件夹时清理对应规则。
func TestAutoClassifyFolderDeleteSync(t *testing.T) {
	s := newTestStores(t)
	user := createAutoClassifyUser(t, s)
	if err := s.Mailboxes.Create(&db.Mailbox{UserID: user.ID, Name: "临时", IsSubscribed: true}); err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	if _, err := s.AutoClassify.ReplaceForUser(user.ID, []db.AutoClassifyRule{
		{MatchSubject: "临时", TargetFolder: "临时"},
		{MatchSubject: "保留", TargetFolder: "保留"},
	}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := s.Mailboxes.Delete(user.ID, "临时"); err != nil {
		t.Fatalf("delete mailbox: %v", err)
	}
	rules, err := s.AutoClassify.ListByUser(user.ID)
	if err != nil || len(rules) != 1 || rules[0].TargetFolder != "保留" {
		t.Fatalf("rules after delete = %+v (err=%v), want only 保留", rules, err)
	}
}

// TestAutoClassifyFolderDeleteAndMoveSync 验证 Web 删除非空文件夹时同样清理规则。
func TestAutoClassifyFolderDeleteAndMoveSync(t *testing.T) {
	s := newTestStores(t)
	user := createAutoClassifyUser(t, s)
	if err := s.Mailboxes.Create(&db.Mailbox{UserID: user.ID, Name: "归档", IsSubscribed: true}); err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	if _, err := s.AutoClassify.ReplaceForUser(user.ID, []db.AutoClassifyRule{
		{MatchSubject: "归档", TargetFolder: "归档"},
	}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := s.Mailboxes.DeleteAndMoveMessages(user.ID, "归档", "Trash"); err != nil {
		t.Fatalf("delete and move mailbox: %v", err)
	}
	if rules, err := s.AutoClassify.ListByUser(user.ID); err != nil || len(rules) != 0 {
		t.Fatalf("rules after folder delete = %+v (err=%v), want empty", rules, err)
	}
}
