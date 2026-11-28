package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOpenCorruptConfigBackedUp 配置损坏时不能静默丢弃：先备份再以默认配置启动，
// 否则用户看到的"任务为空"会在下次保存时覆盖掉原文件。
func TestOpenCorruptConfigBackedUp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "bdpan-manager", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"tasks":[{"id":"abc","name":"损坏`), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Tasks()) != 0 {
		t.Fatalf("损坏配置应回落到默认（空任务）, got %d", len(s.Tasks()))
	}
	matches, _ := filepath.Glob(path + ".corrupt-*")
	if len(matches) != 1 {
		t.Fatalf("应留下备份文件, got %v", matches)
	}
	b, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "损坏") {
		t.Fatal("备份内容应是原始文件")
	}
	// 备份之后原路径不应再存在，下一次保存会写全新配置
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("原文件应已移走, err=%v", err)
	}
	if err := s.SaveSettings(s.Settings()); err != nil {
		t.Fatalf("损坏恢复后应可正常保存: %v", err)
	}
}

func TestOpenFreshCreatesConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path()); err != nil {
		t.Fatalf("首次打开应创建配置: %v", err)
	}
	if s.Settings().DefaultSchedule == "" {
		t.Fatal("默认设置应已填充")
	}
}
