package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bdpanmanager/internal/store"
)

func TestTerminalize(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"纯普通行", "a\nb\n", []string{"a", "b"}},
		{"尾部无换行", "a\nb", []string{"a", "b"}},
		{"\r 覆盖只留最终态", "a\rb\rc\n", []string{"c"}},
		{"进度条场景", "line1\n↓ 1MB/2MB 1KB/s\r↓ 1.5MB/2MB 2KB/s\r↓ 2MB/2MB ok\nline2", []string{"line1", "↓ 2MB/2MB ok", "line2"}},
		{"超长行截断", strings.Repeat("x", 1000) + "\n", []string{strings.Repeat("x", 600)}},
		{"空输入", "", nil},
	}
	for _, c := range cases {
		got := terminalize(c.in, 600)
		if len(got) != len(c.want) {
			t.Fatalf("%s: 行数不符 got=%d want=%d (%q)", c.name, len(got), len(c.want), got)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: 第 %d 行不符 got=%q want=%q", c.name, i, got[i], c.want[i])
			}
		}
	}
}

func TestTerminalizeUTF8Safe(t *testing.T) {
	in := "中文日志\r覆盖" + strings.Repeat("汉", 700)
	got := terminalize(in, 600)
	if len(got) != 1 {
		t.Fatalf("应为 1 行, got %d", len(got))
	}
	if strings.ContainsRune(got[0], '\uFFFD') {
		t.Fatalf("出现替换符，UTF-8 被截坏: %q", got[0][:30])
	}
}

// TestSnapshotStable 状态没变时两次采集的 Tasks 序列化必须一致：
// watchLoop 靠字节比对决定要不要推送快照，序列化不稳定会退化成每 2s 必推。
func TestSnapshotStable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	_ = os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	a := NewApp("test")
	st, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	a.store = st
	base := store.Task{ID: "abcd1234", Name: "测试", ShareURL: "https://pan.baidu.com/s/1x?pwd=y",
		LocalDir: filepath.Join(dir, "local"), Schedule: "*-*-* 18:00:00", OverwriteMode: "skip", Enabled: true}
	if err := a.store.UpsertTask(base); err != nil {
		t.Fatal(err)
	}
	b1, err := json.Marshal(a.collectSnapshot().Tasks)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // 跨过任何秒级时间戳抖动
	b2, err := json.Marshal(a.collectSnapshot().Tasks)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("状态未变时快照序列化不一致:\n%s\n%s", b1, b2)
	}
	if len(b1) == 0 {
		t.Fatal("快照不应为空")
	}
}
