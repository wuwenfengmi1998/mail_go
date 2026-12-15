package store

import (
	"path/filepath"
	"testing"

	"mail_go/internal/db"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestIsLocalDomainMatchesConfiguredDomainAndSubdomains(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.Domain{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := NewStores(gdb)
	for _, name := range []string{"Example.COM", "mail.other.test"} {
		if err := stores.Domains.Create(&db.Domain{Name: name}); err != nil {
			t.Fatalf("create domain %q: %v", name, err)
		}
	}

	cases := []struct {
		name string
		want bool
	}{
		{"example.com", true},
		{"EXAMPLE.COM.", true},
		{"sub.example.com", true},
		{"a.b.example.com.", true},
		{"mail.other.test", true},
		{"example.com.evil.test", false},
		{"notexample.com", false},
		{"other.test", false},
		{"", false},
	}
	for _, tc := range cases {
		got, err := stores.Domains.IsLocalDomain(tc.name)
		if err != nil {
			t.Fatalf("IsLocalDomain(%q): %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("IsLocalDomain(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
