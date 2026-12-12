package store

import (
	"testing"
	"time"

	"mail_go/internal/db"
)

// TestAutoReplyReplaceAndList 验证整组替换、日期字段与用户隔离。
func TestAutoReplyReplaceAndList(t *testing.T) {
	s := newTestStores(t)

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	saved, err := s.AutoReplies.ReplaceForUser(1, []db.AutoReplyRule{
		{MatchSubject: "账单", TextContent: "您好", HtmlContent: "<p>您好</p>", StartAt: &start, EndAt: &end},
		{MatchSubject: "", TextContent: "全部"},
	})
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if len(saved) != 2 || saved[0].ID == 0 || saved[1].ID == 0 {
		t.Fatalf("unexpected saved rules: %+v", saved)
	}
	if saved[0].StartAt == nil || !saved[0].StartAt.Equal(start) || saved[0].EndAt == nil || !saved[0].EndAt.Equal(end) {
		t.Fatalf("date range not persisted: %+v", saved[0])
	}

	got, err := s.AutoReplies.ListByUser(1)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("rules = %d, want 2", len(got))
	}
	if got[1].StartAt != nil || got[1].EndAt != nil {
		t.Fatalf("permanent rule should have nil dates: %+v", got[1])
	}
	if other, err := s.AutoReplies.ListByUser(2); err != nil || len(other) != 0 {
		t.Fatalf("other user rules = %+v (err=%v), want empty", other, err)
	}

	replaced, err := s.AutoReplies.ReplaceForUser(1, []db.AutoReplyRule{
		{MatchSubject: "通知", TextContent: "新内容"},
	})
	if err != nil {
		t.Fatalf("replace again: %v", err)
	}
	got, err = s.AutoReplies.ListByUser(1)
	if err != nil || len(got) != 1 || got[0].ID != replaced[0].ID || got[0].MatchSubject != "通知" {
		t.Fatalf("unexpected rules after replace: %+v (err=%v)", got, err)
	}

	if err := s.AutoReplies.DeleteByUser(1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got, err := s.AutoReplies.ListByUser(1); err != nil || len(got) != 0 {
		t.Fatalf("rules after delete = %+v (err=%v), want empty", got, err)
	}
}

// TestDeleteUserCleansAutoReplyRules 验证删除用户时一并清理自动回复规则。
func TestDeleteUserCleansAutoReplyRules(t *testing.T) {
	s := newTestStores(t)
	user := &db.User{Username: "reply", PasswordHash: "x", DomainID: 1}
	if err := s.Users.Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := s.AutoReplies.ReplaceForUser(user.ID, []db.AutoReplyRule{
		{MatchSubject: "", TextContent: "hello"},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	if err := s.Users.Delete(user.ID); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	if rules, err := s.AutoReplies.ListByUser(user.ID); err != nil || len(rules) != 0 {
		t.Fatalf("rules after user delete = %+v (err=%v), want empty", rules, err)
	}
}
