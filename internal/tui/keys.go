//go:build !windows

// keys.go —— 任务列表屏与文件树屏的按键 reducer
package tui

import (
	"strings"

	"github.com/rivo/uniseg"

	"bdpanmanager/internal/engine"
)

func splitComma(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// dropLastGrapheme 去掉最后一个字形簇（退格用，中文不被截半）
func dropLastGrapheme(s string) string {
	g := uniseg.NewGraphemes(s)
	lastStart := -1
	for g.Next() {
		beg, end := g.Positions()
		_ = end
		lastStart = beg
	}
	if lastStart <= 0 {
		return ""
	}
	return s[:lastStart]
}

func (m *Model) handleTasksKey(key string) []Cmd {
	switch key {
	case "q", "ctrl+c":
		m.Quit = true
		return nil
	case "j", "down":
		if m.TaskCursor < len(m.Tasks)-1 {
			m.TaskCursor++
		}
	case "k", "up":
		if m.TaskCursor > 0 {
			m.TaskCursor--
		}
	case "g":
		m.TaskCursor = 0
	case "G":
		if len(m.Tasks) > 0 {
			m.TaskCursor = len(m.Tasks) - 1
		}
	case "?":
		m.Help = !m.Help
	case "enter", "t", "l", "right":
		if t := m.curTask(); t != nil {
			return []Cmd{{Op: "__open_tree", TaskID: t.ID}}
		}
	case "s":
		if t := m.curTask(); t != nil {
			return []Cmd{{Op: "start", TaskID: t.ID}}
		}
	case "x":
		if t := m.curTask(); t != nil {
			return []Cmd{{Op: "stop", TaskID: t.ID}}
		}
	case "r":
		if t := m.curTask(); t != nil {
			return []Cmd{{Op: "refresh", TaskID: t.ID}}
		}
	}
	return nil
}

func (m *Model) handleTreeKey(key string) []Cmd {
	r := m.curRow()
	switch key {
	case "ctrl+c":
		m.Quit = true // 与任务列表屏一致：Ctrl+C 退出整个 TUI
		return nil
	case "q", "esc":
		if m.Help {
			m.Help = false
			return nil
		}
		m.Screen = ScreenTasks
		m.say("")
		return nil
	case "j", "down":
		if m.Cursor < len(m.Rows)-1 {
			m.Cursor++
		}
	case "k", "up":
		if m.Cursor > 0 {
			m.Cursor--
		}
	case "g":
		m.Cursor = 0
	case "G":
		if len(m.Rows) > 0 {
			m.Cursor = len(m.Rows) - 1
		}
	case "?":
		m.Help = !m.Help
	case "t":
		m.FlatView = !m.FlatView
		m.Cursor = 0
		if m.FlatView {
			m.say("队列视图：按执行顺序（优先级优先）")
		} else {
			m.say("树视图")
		}
		m.RebuildRows()
	case "enter", "right", "l":
		if r == nil {
			return nil
		}
		if r.Node.IsDir && !m.FlatView {
			m.Expanded[r.Node.Path] = true
			m.RebuildRows()
		} else {
			m.toggleMark(r.Node)
		}
	case "left", "h":
		if r != nil && r.Node.IsDir && m.Expanded[r.Node.Path] {
			delete(m.Expanded, r.Node.Path)
			m.RebuildRows()
		} else if r != nil {
			// 跳到父目录行
			parent := parentOf(r.Node.Path)
			for i, row := range m.Rows {
				if row.Node.Path == parent && row.Node.IsDir {
					m.Cursor = i
					break
				}
			}
		} else {
			m.Screen = ScreenTasks
		}
	case " ":
		if r != nil {
			m.toggleMark(r.Node)
		}
	case "a":
		m.markAll(true)
	case "A":
		m.markAll(false)
	case "x":
		if r != nil {
			on := !r.Node.Selected // 全选→取消；部分/全未选→勾选
			return []Cmd{{Op: "select", TaskID: m.TreeData.TaskID, Path: r.Node.Path, On: &on}}
		}
	case "p":
		paths := m.markedPaths()
		if len(paths) == 0 {
			m.say("没有可优先的文件")
			return nil
		}
		return []Cmd{{Op: "prioritize", TaskID: m.TreeData.TaskID, Paths: paths}}
	case "P":
		paths := m.markedPaths()
		if len(paths) == 0 {
			m.say("没有可插队的文件")
			return nil
		}
		return []Cmd{{Op: "prioritize", TaskID: m.TreeData.TaskID, Paths: paths, Preempt: true}}
	case "u":
		return []Cmd{{Op: "unprio", TaskID: m.TreeData.TaskID}}
	case "f":
		m.EditStep = 1
		m.EditBuf = strings.Join(m.TreeData.IncludeExt, ",")
		m.lastInclude = m.EditBuf
		m.say("输入「仅同步」的扩展名（逗号分隔，空=全部），回车进入排除项")
		return nil
	case "r":
		return []Cmd{{Op: "refresh", TaskID: m.TreeData.TaskID}}
	case "R":
		return []Cmd{{Op: "retry", TaskID: m.TreeData.TaskID}}
	case "s":
		return []Cmd{{Op: "start", TaskID: m.TreeData.TaskID}}
	case "z":
		return []Cmd{{Op: "pause", TaskID: m.TreeData.TaskID}}
	case "Z":
		return []Cmd{{Op: "resume", TaskID: m.TreeData.TaskID}}
	}
	return nil
}

func (m *Model) toggleMark(n *engine.TreeNode) {
	if _, ok := m.Marked[n.Path]; ok {
		delete(m.Marked, n.Path)
	} else {
		m.Marked[n.Path] = true
	}
}

func (m *Model) markAll(on bool) {
	if !on {
		m.Marked = map[string]bool{}
		m.say("已清空标记")
		return
	}
	for _, r := range m.Rows {
		if r.Node.IsDir {
			continue
		}
		m.Marked[r.Node.Path] = true
	}
	m.say("已标记全部可见文件")
}

func parentOf(path string) string {
	if i := strings.LastIndex(path, "/"); i > 0 {
		return path[:i]
	}
	return ""
}
