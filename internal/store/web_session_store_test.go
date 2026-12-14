package store

import (
	"errors"
	"testing"
	"time"

	"mail_go/internal/db"

	"golang.org/x/crypto/bcrypt"
)

// TestWebSessionLifecycle 验证服务端会话的创建、查询、续期与删除。
func TestWebSessionLifecycle(t *testing.T) {
	s := newTestStores(t)
	user := &db.User{Username: "alice", PasswordHash: "x", IsActive: true}
	if err := s.Users.Create(user); err != nil {
		t.Fatal(err)
	}

	sess, err := s.WebSessions.Create(user.ID)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if sess.ID == "" || !sess.ExpiresAt.After(sess.LoginAt) {
		t.Fatalf("unexpected session: %+v", sess)
	}

	got, err := s.WebSessions.Get(sess.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.UserID != user.ID {
		t.Fatalf("user = %d, want %d", got.UserID, user.ID)
	}

	renewed := sess.RenewedAt.Add(2 * time.Hour)
	if err := s.WebSessions.Touch(sess.ID, renewed); err != nil {
		t.Fatalf("Touch: %v", err)
	}
	got, err = s.WebSessions.Get(sess.ID)
	if err != nil {
		t.Fatalf("Get after touch: %v", err)
	}
	if got.RenewedAt.Sub(renewed).Abs() > time.Second {
		t.Fatalf("renewed_at = %v, want %v", got.RenewedAt, renewed)
	}
	if got.LoginAt.Sub(sess.LoginAt).Abs() > time.Second {
		t.Fatalf("login_at changed by touch: %v -> %v", sess.LoginAt, got.LoginAt)
	}

	if err := s.WebSessions.Delete(sess.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.WebSessions.Get(sess.ID); !errors.Is(err, ErrWebSessionNotFound) {
		t.Fatalf("Get after delete = %v, want ErrWebSessionNotFound", err)
	}
}

// TestWebSessionReplaceOnPasswordChange 验证改密事务：旧会话全部撤销、
// 新会话可查询、密码哈希已更新。
func TestWebSessionReplaceOnPasswordChange(t *testing.T) {
	s := newTestStores(t)
	oldHash, _ := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.MinCost)
	user := &db.User{Username: "alice", PasswordHash: string(oldHash), IsActive: true}
	if err := s.Users.Create(user); err != nil {
		t.Fatal(err)
	}

	oldA, err := s.WebSessions.Create(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	oldB, err := s.WebSessions.Create(user.ID)
	if err != nil {
		t.Fatal(err)
	}

	newHash, _ := bcrypt.GenerateFromPassword([]byte("new-password"), bcrypt.MinCost)
	fresh, err := s.UpdatePasswordAndRotateSessions(user.ID, string(newHash))
	if err != nil {
		t.Fatalf("UpdatePasswordAndRotateSessions: %v", err)
	}
	for _, id := range []string{oldA.ID, oldB.ID} {
		if _, err := s.WebSessions.Get(id); !errors.Is(err, ErrWebSessionNotFound) {
			t.Fatalf("old session %s still present: %v", id, err)
		}
	}
	if _, err := s.WebSessions.Get(fresh.ID); err != nil {
		t.Fatalf("new session missing: %v", err)
	}

	loaded, err := s.Users.GetByID(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(loaded.PasswordHash), []byte("new-password")); err != nil {
		t.Fatalf("password not updated: %v", err)
	}
	if loaded.MustChangePassword {
		t.Fatal("must_change_password should be cleared after self-service change")
	}
}

// TestWebSessionDeleteByUser 验证撤销某用户全部会话。
func TestWebSessionDeleteByUser(t *testing.T) {
	s := newTestStores(t)
	user := &db.User{Username: "alice", PasswordHash: "x", IsActive: true}
	if err := s.Users.Create(user); err != nil {
		t.Fatal(err)
	}
	a, err := s.WebSessions.Create(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.WebSessions.Create(user.ID)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.WebSessions.DeleteByUser(user.ID); err != nil {
		t.Fatalf("DeleteByUser: %v", err)
	}
	for _, id := range []string{a.ID, b.ID} {
		if _, err := s.WebSessions.Get(id); !errors.Is(err, ErrWebSessionNotFound) {
			t.Fatalf("session %s still present: %v", id, err)
		}
	}
}
