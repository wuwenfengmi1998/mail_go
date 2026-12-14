package db

import (
	"path/filepath"
	"testing"

	"mail_go/config"
)

// TestInitDBMigratesSessionAndMessageSize 验证自动迁移会创建 Web 会话表
// 并给 messages 增加 size_bytes 列（升级路径）。
func TestInitDBMigratesSessionAndMessageSize(t *testing.T) {
	baseDir := t.TempDir()
	gdb, err := InitDB(
		config.DatabaseConfig{Driver: "sqlite", DSN: filepath.Join(baseDir, "mail.db")},
		config.StorageConfig{BaseDir: baseDir},
	)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}

	if !gdb.Migrator().HasTable(&WebSession{}) {
		t.Fatal("web_sessions table was not created")
	}
	if !gdb.Migrator().HasColumn(&Message{}, "size_bytes") {
		t.Fatal("messages.size_bytes column was not created")
	}
}
