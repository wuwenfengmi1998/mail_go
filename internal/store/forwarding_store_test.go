package store

import (
	"reflect"
	"testing"

	"mail_go/internal/db"
)

// TestForwardingReplaceAndList 验证整组替换、顺序与用户隔离。
func TestForwardingReplaceAndList(t *testing.T) {
	s := newTestStores(t)

	saved, err := s.Forwarding.ReplaceForUser(1, []db.ForwardingRule{
		{MatchSubject: "账单", Recipients: []string{"a@example.com", "b@example.com"}},
		{MatchSubject: "", Recipients: []string{"c@example.com"}},
	})
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if len(saved) != 2 || saved[0].ID == 0 || saved[1].ID == 0 {
		t.Fatalf("unexpected saved rules: %+v", saved)
	}

	got, err := s.Forwarding.ListByUser(1)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("rules = %d, want 2", len(got))
	}
	if got[0].MatchSubject != "账单" || !reflect.DeepEqual(got[0].Recipients, []string{"a@example.com", "b@example.com"}) {
		t.Fatalf("unexpected first rule: %+v", got[0])
	}
	if got[1].MatchSubject != "" || !reflect.DeepEqual(got[1].Recipients, []string{"c@example.com"}) {
		t.Fatalf("unexpected second rule: %+v", got[1])
	}

	// 其他用户看不到这些规则。
	if other, err := s.Forwarding.ListByUser(2); err != nil || len(other) != 0 {
		t.Fatalf("other user rules = %+v (err=%v), want empty", other, err)
	}

	// 再次替换：旧规则应全部消失，新 ID 重新分配。
	replaced, err := s.Forwarding.ReplaceForUser(1, []db.ForwardingRule{
		{MatchSubject: "通知", Recipients: []string{"d@example.com"}},
	})
	if err != nil {
		t.Fatalf("replace again: %v", err)
	}
	got, err = s.Forwarding.ListByUser(1)
	if err != nil {
		t.Fatalf("list after replace: %v", err)
	}
	if len(got) != 1 || got[0].MatchSubject != "通知" || got[0].ID != replaced[0].ID {
		t.Fatalf("unexpected rules after replace: %+v", got)
	}

	if err := s.Forwarding.DeleteByUser(1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got, err := s.Forwarding.ListByUser(1); err != nil || len(got) != 0 {
		t.Fatalf("rules after delete = %+v (err=%v), want empty", got, err)
	}
}

// TestDeleteUserCleansForwardingRules 验证删除用户时一并清理转发规则。
func TestDeleteUserCleansForwardingRules(t *testing.T) {
	s := newTestStores(t)
	user := &db.User{Username: "fwd", PasswordHash: "x", DomainID: 1}
	if err := s.Users.Create(user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := s.Forwarding.ReplaceForUser(user.ID, []db.ForwardingRule{
		{MatchSubject: "", Recipients: []string{"dest@example.com"}},
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
	if err := s.Users.Delete(user.ID); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	if rules, err := s.Forwarding.ListByUser(user.ID); err != nil || len(rules) != 0 {
		t.Fatalf("rules after user delete = %+v (err=%v), want empty", rules, err)
	}
}
