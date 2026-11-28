//go:build !windows

// Package tui 全屏终端管理界面（任务列表 + 文件树，下载软件式交互）。
// model.go 是纯状态与按键 reducer（无终端依赖，可单测）；render.go 纯渲染；
// run.go 负责终端 raw mode / 输入 / 定时刷新。
package tui

import (
	"sort"
	"strings"
	"time"

	"bdpanmanager/internal/engine"
)

type Screen int

const (
	ScreenTasks Screen = iota
	ScreenTree
)

// TaskRow 任务列表屏的一行数据（由 Run 循环刷新注入）
type TaskRow struct {
	ID, Name, Schedule, Phase, PhaseMsg string
	Enabled, Running                    bool
	Stats                               engine.Stats
	HasQueue                            bool
}

// TreeData 文件树屏的数据快照
type TreeData struct {
	TaskID, TaskName       string
	Tree                   *engine.TreeNode
	Stats                  engine.Stats
	IncludeExt, ExcludeExt []string
	Round                  int
	UpdatedAt              string
	Empty                  bool
}

// Row 可见行（树展开状态决定）
type Row struct {
	Node  *engine.TreeNode
	Depth int
}

// Model TUI 全部状态
type Model struct {
	Screen     Screen
	Tasks      []TaskRow
	TaskCursor int

	TreeData TreeData
	Rows     []Row
	Cursor   int

	Expanded map[string]bool // 目录路径 → 展开
	FlatView bool            // 队列视图（按执行顺序平铺）
	Marked   map[string]bool // UI 批量标记（文件或目录前缀）

	Help        bool
	Msg         string
	MsgAt       time.Time
	EditStep    int // 0=无 1=输入 include 2=输入 exclude
	EditBuf     string
	lastInclude string
	Quit        bool
}

func NewModel() *Model {
	return &Model{Expanded: map[string]bool{}, Marked: map[string]bool{}}
}

// Cmd 按键产生的副作用（由 run 循环执行，经 taskctl 统一入口）
type Cmd struct {
	Op      string // taskctl 的 op：refresh/prioritize/unprio/select/filters/retry/pause/resume/start/stop
	TaskID  string
	Paths   []string
	Path    string
	On      *bool
	Preempt bool
	Include []string
	Exclude []string
}

// SetData 注入刷新后的数据（保留光标位置）
func (m *Model) SetTasks(rows []TaskRow) {
	m.Tasks = rows
	if m.TaskCursor >= len(rows) {
		m.TaskCursor = len(rows) - 1
	}
	if m.TaskCursor < 0 {
		m.TaskCursor = 0
	}
}

func (m *Model) SetTree(d TreeData) {
	prev := m.TreeData
	m.TreeData = d
	if d.TaskID != prev.TaskID {
		m.Cursor = 0
		m.Marked = map[string]bool{}
	}
	m.RebuildRows()
}

// RebuildRows 由树 + 展开状态生成可见行
func (m *Model) RebuildRows() {
	m.Rows = m.Rows[:0]
	if m.FlatView {
		// 队列视图：可下载条目按执行顺序（优先级 desc, seq asc）
		type item struct {
			f   *engine.FileEntry
			pri int
		}
		var items []item
		var walk func(n *engine.TreeNode)
		walk = func(n *engine.TreeNode) {
			if n.File != nil {
				items = append(items, item{n.File, n.File.Prio})
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		if m.TreeData.Tree != nil {
			walk(m.TreeData.Tree)
		}
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].pri != items[j].pri {
				return items[i].pri > items[j].pri
			}
			return items[i].f.Seq < items[j].f.Seq
		})
		for _, it := range items {
			m.Rows = append(m.Rows, Row{Node: &engine.TreeNode{
				Name: baseName(it.f.Path), Path: it.f.Path, File: it.f,
			}, Depth: 0})
		}
	} else {
		var rec func(n *engine.TreeNode, depth int)
		rec = func(n *engine.TreeNode, depth int) {
			for _, c := range n.Children {
				m.Rows = append(m.Rows, Row{Node: c, Depth: depth})
				if c.IsDir && m.Expanded[c.Path] {
					rec(c, depth+1)
				}
			}
		}
		if m.TreeData.Tree != nil {
			rec(m.TreeData.Tree, 0)
		}
	}
	if m.Cursor >= len(m.Rows) {
		m.Cursor = len(m.Rows) - 1
	}
	if m.Cursor < 0 {
		m.Cursor = 0
	}
}

// EnsureExpandedTo 打开任务时默认展开第一层
func (m *Model) OpenTask(d TreeData) {
	m.TreeData = d
	m.Expanded = map[string]bool{}
	m.Marked = map[string]bool{}
	m.FlatView = false
	m.Cursor = 0
	if d.Tree != nil {
		for _, c := range d.Tree.Children {
			if c.IsDir {
				m.Expanded[c.Path] = true
			}
		}
	}
	m.RebuildRows()
}

func (m *Model) curRow() *Row {
	if m.Cursor < 0 || m.Cursor >= len(m.Rows) {
		return nil
	}
	return &m.Rows[m.Cursor]
}

func (m *Model) curTask() *TaskRow {
	if m.TaskCursor < 0 || m.TaskCursor >= len(m.Tasks) {
		return nil
	}
	return &m.Tasks[m.TaskCursor]
}

func (m *Model) say(msg string) {
	m.Msg, m.MsgAt = msg, time.Now()
}

// markedPaths 标记集合 → 文件路径列表（目录展开为后代文件；无标记用当前行）
func (m *Model) markedPaths() []string {
	if len(m.Marked) == 0 {
		if r := m.curRow(); r != nil {
			return pathsUnder(r.Node)
		}
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for p := range m.Marked {
		n := m.findNode(p)
		if n == nil {
			continue
		}
		for _, fp := range pathsUnder(n) {
			if !seen[fp] {
				seen[fp] = true
				out = append(out, fp)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (m *Model) findNode(path string) *engine.TreeNode {
	if m.TreeData.Tree == nil {
		return nil
	}
	if path == "" {
		return m.TreeData.Tree
	}
	var rec func(n *engine.TreeNode) *engine.TreeNode
	rec = func(n *engine.TreeNode) *engine.TreeNode {
		if n.Path == path {
			return n
		}
		for _, c := range n.Children {
			if r := rec(c); r != nil {
				return r
			}
		}
		return nil
	}
	return rec(m.TreeData.Tree)
}

// pathsUnder 节点（目录/文件）覆盖的文件路径
func pathsUnder(n *engine.TreeNode) []string {
	if !n.IsDir {
		if n.File != nil {
			return []string{n.Path}
		}
		return nil
	}
	var out []string
	var rec func(x *engine.TreeNode)
	rec = func(x *engine.TreeNode) {
		if x.File != nil {
			out = append(out, x.Path)
		}
		for _, c := range x.Children {
			rec(c)
		}
	}
	rec(n)
	return out
}

func baseName(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// HandleKey 按键 reducer：纯状态转移 + 产生的副作用命令
func (m *Model) HandleKey(key string) []Cmd {
	if m.EditStep > 0 {
		return m.handleEditKey(key)
	}
	switch m.Screen {
	case ScreenTasks:
		return m.handleTasksKey(key)
	default:
		return m.handleTreeKey(key)
	}
}

func (m *Model) handleEditKey(key string) []Cmd {
	switch key {
	case "enter":
		buf := m.EditBuf
		if m.EditStep == 1 {
			m.lastInclude = buf
			m.EditStep = 2
			m.EditBuf = strings.Join(m.TreeData.ExcludeExt, ",")
			m.say("已记「仅同步」，继续输入要排除的扩展名（回车完成，esc 取消）")
			return nil
		}
		m.EditStep = 0
		inc := m.lastInclude
		m.lastInclude = ""
		return []Cmd{{Op: "filters", TaskID: m.TreeData.TaskID,
			Include: splitComma(inc), Exclude: splitComma(buf)}}
	case "esc":
		m.EditStep = 0
		m.lastInclude = ""
		m.say("已取消筛选编辑")
		return nil
	case "backspace":
		m.EditBuf = dropLastGrapheme(m.EditBuf)
		return nil
	case "up", "down", "left", "right", "tab", "ctrl+c":
		return nil
	default:
		if len([]rune(key)) == 1 { // 只收单字符；"pgup"/"home" 等键名不能当文本追加
			m.EditBuf += key
		}
		return nil
	}
}
