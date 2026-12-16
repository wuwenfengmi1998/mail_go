package store

import (
	"path/filepath"
	"testing"

	"mail_go/internal/avatar"
	"mail_go/internal/db"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newAvatarStoreForTest(t *testing.T) *Stores {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.AvatarSetting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewStores(gdb)
}

func TestAvatarSettingsDefaultsAndUpdate(t *testing.T) {
	stores := newAvatarStoreForTest(t)
	settings, err := stores.Avatar.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if settings.Enabled {
		t.Fatal("external avatars should be disabled by default")
	}
	if settings.Proxy {
		t.Fatal("proxy should be disabled by default")
	}
	if settings.URLTemplate != avatar.DefaultURLTemplate {
		t.Fatalf("url template = %q, want default", settings.URLTemplate)
	}

	enabled := true
	proxy := true
	tpl := "https://cdn.example.com/{hash}?s={size}"
	settings, err = stores.Avatar.UpdateSettings(&enabled, &tpl, &proxy)
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if !settings.Enabled || !settings.Proxy || settings.URLTemplate != tpl {
		t.Fatalf("unexpected settings: %+v", settings)
	}

	settings, err = stores.Avatar.UpdateSettings(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !settings.Enabled || !settings.Proxy || settings.URLTemplate != tpl {
		t.Fatalf("nil update should keep settings: %+v", settings)
	}
}
