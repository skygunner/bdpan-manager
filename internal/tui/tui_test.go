//go:build !windows

package tui

import (
	"strings"
	"testing"

	"bdpanmanager/internal/engine"
)

func testTreeData() TreeData {
	q := &engine.Queue{TaskID: "t1", Round: 3, UpdatedAt: "2026-09-30 00:00:00"}
	mk := func(path, status string, size int64, seq int64, prio int) *engine.FileEntry {
		return &engine.FileEntry{Path: path, Status: status, Size: size, SizeH: "1.00KB",
			Staging: "/s", Seq: seq, Prio: prio}
	}
	q.Files = []*engine.FileEntry{
		mk("a.txt", engine.StatusDone, 100, 0, 0),
		mk("dir/x.zip", engine.StatusPending, 200, 1, 0),
		mk("dir/y.zip", engine.StatusActive, 300, 2, 0),
		mk("dir/sub/z.rar", engine.StatusFailed, 400, 3, 1),
	}
	prefs := engine.Prefs{}
	return TreeData{
		TaskID: "t1", TaskName: "测试", Round: 3, UpdatedAt: "2026-09-30 00:00:00",
		Tree: engine.BuildTree(q.Files, prefs), Stats: q.Stats2(prefs),
	}
}

func TestOpenTreeDefaultExpand(t *testing.T) {
	m := NewModel()
	m.OpenTask(testTreeData())
	m.Screen = ScreenTree
	// 第一层目录默认展开，深层未展开
	var sawDirX, sawSubChild bool
	for _, r := range m.Rows {
		if r.Node.Path == "dir/x.zip" {
			sawDirX = true
		}
		if r.Node.Path == "dir/sub/z.rar" {
			sawSubChild = true
		}
	}
	if !sawDirX {
		t.Fatal("第一层目录应展开（dir/x.zip 可见）")
	}
	if sawSubChild {
		t.Fatal("深层目录默认不展开（dir/sub/z.rar 不应可见）")
	}
}

func TestKeyNavigationAndExpand(t *testing.T) {
	m := NewModel()
	m.OpenTreeForTest(testTreeData())
	// 找到 dir 行并展开
	for i, r := range m.Rows {
		if r.Node.Path == "dir" {
			m.Cursor = i
			break
		}
	}
	m.HandleKey("right")
	var sawSub bool
	for _, r := range m.Rows {
		if r.Node.Path == "dir/sub" {
			sawSub = true
		}
	}
	if !sawSub {
		t.Fatal("right 应展开 dir")
	}
	m.HandleKey("left") // 收起
	for _, r := range m.Rows {
		if r.Node.Path == "dir/sub" {
			t.Fatal("left 应收起 dir")
		}
	}
	m.HandleKey("j")
	m.HandleKey("k")
}

func TestMarkAndPrioritize(t *testing.T) {
	m := NewModel()
	m.OpenTreeForTest(testTreeData())
	// 标记 dir/x.zip
	for i, r := range m.Rows {
		if r.Node.Path == "dir/x.zip" {
			m.Cursor = i
			break
		}
	}
	m.HandleKey(" ") // 标记
	cmds := m.HandleKey("p")
	if len(cmds) != 1 || cmds[0].Op != "prioritize" {
		t.Fatalf("p 应产生 prioritize: %+v", cmds)
	}
	if len(cmds[0].Paths) != 1 || cmds[0].Paths[0] != "dir/x.zip" {
		t.Fatalf("paths=%v", cmds[0].Paths)
	}
	if cmds[0].Preempt {
		t.Fatal("p 不应抢占")
	}
	cmds = m.HandleKey("P")
	if len(cmds) != 1 || !cmds[0].Preempt {
		t.Fatalf("P 应抢占: %+v", cmds)
	}
	// 标记目录 → 展开为全部后代文件
	for i, r := range m.Rows {
		if r.Node.Path == "dir" {
			m.Cursor = i
			break
		}
	}
	m.HandleKey(" ") // 标记 dir
	cmds = m.HandleKey("p")
	joined := strings.Join(cmds[0].Paths, ",")
	if !strings.Contains(joined, "dir/x.zip") || !strings.Contains(joined, "dir/sub/z.rar") {
		t.Fatalf("目录标记应展开后代: %v", cmds[0].Paths)
	}
}

func TestToggleSelectCmd(t *testing.T) {
	m := NewModel()
	m.OpenTreeForTest(testTreeData())
	for i, r := range m.Rows {
		if r.Node.Path == "dir" {
			m.Cursor = i
			break
		}
	}
	cmds := m.HandleKey("x") // dir 全选 → 取消
	if len(cmds) != 1 || cmds[0].Op != "select" || cmds[0].Path != "dir" || *cmds[0].On {
		t.Fatalf("x 语义错: %+v", cmds)
	}
}

func TestFilterEditorFlow(t *testing.T) {
	m := NewModel()
	m.OpenTreeForTest(testTreeData())
	if cmds := m.HandleKey("f"); len(cmds) != 0 || m.EditStep != 1 {
		t.Fatal("f 应进入编辑")
	}
	for _, ch := range "mp4,zip" {
		m.HandleKey(string(ch))
	}
	if cmds := m.HandleKey("enter"); len(cmds) != 0 || m.EditStep != 2 {
		t.Fatal("回车应进入排除编辑")
	}
	for _, ch := range "tmp" {
		m.HandleKey(string(ch))
	}
	cmds := m.HandleKey("enter")
	if len(cmds) != 1 || cmds[0].Op != "filters" {
		t.Fatalf("应产生 filters: %+v", cmds)
	}
	if strings.Join(cmds[0].Include, ",") != "mp4,zip" || strings.Join(cmds[0].Exclude, ",") != "tmp" {
		t.Fatalf("include=%v exclude=%v", cmds[0].Include, cmds[0].Exclude)
	}
	// esc 取消
	m.HandleKey("f")
	cmds = m.HandleKey("esc")
	if m.EditStep != 0 || len(cmds) != 0 {
		t.Fatal("esc 应取消编辑")
	}
}

func TestBackspaceCJK(t *testing.T) {
	if got := dropLastGrapheme("中文abc"); got != "中文ab" {
		t.Fatalf("got %q", got)
	}
	if got := dropLastGrapheme("中文"); got != "中" {
		t.Fatalf("got %q", got)
	}
	if got := dropLastGrapheme("x"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestFlatViewOrdering(t *testing.T) {
	m := NewModel()
	m.OpenTreeForTest(testTreeData())
	m.HandleKey("t") // 队列视图
	if !m.FlatView {
		t.Fatal("t 应切换队列视图")
	}
	// z.rar 有优先级 → 首行
	if m.Rows[0].Node.Path != "dir/sub/z.rar" {
		t.Fatalf("队列视图首行应为高优先级文件: %s", m.Rows[0].Node.Path)
	}
	m.HandleKey("t") // 切回
	if m.FlatView {
		t.Fatal("应切回树视图")
	}
}

func TestQuitAndBack(t *testing.T) {
	m := NewModel()
	m.Tasks = []TaskRow{{ID: "t1", Name: "x"}}
	m.HandleKey("q")
	if !m.Quit {
		t.Fatal("任务屏 q 应退出")
	}
	m2 := NewModel()
	m2.OpenTreeForTest(testTreeData())
	m2.HandleKey("q")
	if m2.Screen != ScreenTasks {
		t.Fatal("树屏 q 应返回任务屏")
	}
}

// ---------- 渲染 ----------

func TestRenderTree(t *testing.T) {
	m := NewModel()
	m.OpenTreeForTest(testTreeData())
	frame := Render(m, 120, 30)
	for _, want := range []string{"测试", "dir", "a.txt", "█", "✓", "·", "✗"} {
		if !strings.Contains(stripANSI(frame), want) {
			t.Errorf("帧缺少 %q", want)
		}
	}
	if strings.Count(frame, "\n") < 5 {
		t.Fatal("帧行数异常")
	}
}

func TestRenderTasks(t *testing.T) {
	m := NewModel()
	m.SetTasks([]TaskRow{
		{ID: "t1", Name: "任务甲", Enabled: true, Running: true, Phase: "downloading",
			PhaseMsg: "↓ a.txt 42%", Stats: engine.Stats{Total: 10, Done: 4, BytesTotal: 100, BytesDone: 50}, HasQueue: true},
	})
	frame := Render(m, 120, 30)
	clean := stripANSI(frame)
	for _, want := range []string{"任务甲", "●", "downloading", "50%"} {
		if !strings.Contains(clean, want) {
			t.Errorf("任务屏缺少 %q:\n%s", want, clean)
		}
	}
}

func TestRenderHelpAndEditor(t *testing.T) {
	m := NewModel()
	m.OpenTreeForTest(testTreeData())
	m.Help = true
	if !strings.Contains(stripANSI(Render(m, 120, 30)), "帮助") {
		t.Fatal("帮助屏")
	}
	m2 := NewModel()
	m2.OpenTreeForTest(testTreeData())
	m2.EditStep = 1
	m2.EditBuf = "mp4"
	frame := stripANSI(Render(m2, 120, 30))
	if !strings.Contains(frame, "仅同步扩展名") || !strings.Contains(frame, "mp4") {
		t.Fatalf("编辑行渲染错:\n%s", frame)
	}
}

func TestRenderNarrowNoPanic(t *testing.T) {
	m := NewModel()
	m.OpenTreeForTest(testTreeData())
	for _, w := range []int{20, 40, 80, 200} {
		_ = Render(m, w, 10) // 不应 panic
	}
}

// OpenTreeForTest 测试辅助：打开并进入树屏
func (m *Model) OpenTreeForTest(d TreeData) {
	m.OpenTask(d)
	m.Screen = ScreenTree
}
