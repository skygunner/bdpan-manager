//go:build !windows

// run.go —— TUI 入口：终端 raw mode / 备用屏幕、按键解析、1.5s 数据刷新、
// 副作用经 internal/taskctl 统一执行。
package tui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/term"

	"bdpanmanager/internal/deploy"
	"bdpanmanager/internal/engine"
	"bdpanmanager/internal/store"
	"bdpanmanager/internal/taskctl"
)

// Deps TUI 运行依赖（与 GUI/headless 同一套 store 与路径）
type Deps struct {
	Store *store.Store
	Paths deploy.Paths
}

// Run 启动全屏 TUI；返回退出码
func Run(d Deps) (int, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return 1, fmt.Errorf("需要交互终端（TTY）；非交互场景请用 files/prio/select 等子命令")
	}
	old, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return 1, err
	}
	out := bufio.NewWriter(os.Stdout)
	defer func() {
		out.WriteString("\x1b[?25h\x1b[?1049l") // 恢复光标与主屏
		out.Flush()
		term.Restore(int(os.Stdin.Fd()), old)
	}()
	out.WriteString("\x1b[?1049h\x1b[?25l") // 备用屏幕，隐藏光标
	out.Flush()

	m := NewModel()

	buildTree := func(taskID string) TreeData {
		t, ok := d.Store.Task(taskID)
		if !ok {
			return TreeData{TaskID: taskID, Empty: true}
		}
		q, err := engine.LoadQueue(d.Paths.StateDir, taskID)
		if err != nil || len(q.Files) == 0 {
			return TreeData{TaskID: taskID, TaskName: t.Name, Empty: true,
				IncludeExt: t.IncludeExt, ExcludeExt: t.ExcludeExt}
		}
		prefs := deploy.PrefsFromTask(t)
		return TreeData{
			TaskID: taskID, TaskName: t.Name,
			Tree: engine.BuildTree(q.Files, prefs), Stats: q.Stats2(prefs),
			IncludeExt: t.IncludeExt, ExcludeExt: t.ExcludeExt,
			Round: q.Round, UpdatedAt: q.UpdatedAt,
		}
	}

	refresh := func() {
		var rows []TaskRow
		for _, t := range d.Store.Tasks() {
			row := TaskRow{ID: t.ID, Name: t.Name, Schedule: t.Schedule, Enabled: t.Enabled}
			row.Running = taskctl.Running(t.ID)
			if st := readStateFile(d.Paths.StateDir, t.ID); st != nil {
				row.Phase, row.PhaseMsg = st.Phase, st.Message
			}
			if q, err := engine.LoadQueue(d.Paths.StateDir, t.ID); err == nil && len(q.Files) > 0 {
				row.HasQueue = true
				row.Stats = q.Stats2(deploy.PrefsFromTask(t))
			}
			rows = append(rows, row)
		}
		m.SetTasks(rows)
		if m.Screen == ScreenTree {
			m.SetTree(buildTree(m.TreeData.TaskID))
			// 行数可能已缩短：钳制光标，否则 j 键判越界恒假、光标消失
			if m.Cursor > len(m.Rows)-1 {
				m.Cursor = len(m.Rows) - 1
			}
			if m.Cursor < 0 {
				m.Cursor = 0
			}
		}
	}
	refresh()

	execCmd := func(c Cmd) {
		if c.Op == "__open_tree" {
			m.OpenTask(buildTree(c.TaskID))
			m.Screen = ScreenTree
			return
		}
		msg, err := taskctl.Exec(d.Paths, d.Store, c.TaskID, taskctl.Request{
			Op: c.Op, Paths: c.Paths, Path: c.Path, On: c.On,
			Preempt: c.Preempt, Include: c.Include, Exclude: c.Exclude,
		})
		if err != nil {
			m.say("✗ " + err.Error())
		} else if msg != "" && msg != "任务未在运行" {
			m.say(msg)
		}
		refresh()
	}

	draw := func() {
		w, h, err := term.GetSize(int(os.Stdout.Fd()))
		if err != nil || w < 40 {
			w, h = 100, 30
		}
		out.WriteString("\x1b[H\x1b[2J")
		out.WriteString(Render(m, w, h))
		out.Flush()
	}

	keys := make(chan string, 16)
	go readKeys(keys)

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	quitSig := make(chan os.Signal, 1)
	signal.Notify(quitSig, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(quitSig)

	tick := time.NewTicker(1500 * time.Millisecond)
	defer tick.Stop()
	draw()
	for !m.Quit {
		select {
		case k, ok := <-keys:
			if !ok {
				// stdin EOF/读错误：通道已关闭，不退出会变成忙等吃满 CPU
				m.Quit = true
				break
			}
			if m.Help {
				m.Help = false
				draw()
				continue
			}
			for _, c := range m.HandleKey(k) {
				execCmd(c)
			}
			draw()
		case <-tick.C:
			refresh()
			draw()
		case <-winch:
			draw()
		case <-quitSig:
			m.Quit = true
		}
	}
	return 0, nil
}

// readKeys 解析终端输入为逻辑键名（箭头/功能键归一化，UTF-8 字符按 rune 传递）
func readKeys(ch chan<- string) {
	r := bufio.NewReader(os.Stdin)
	for {
		b, _, err := r.ReadRune()
		if err != nil {
			close(ch)
			return
		}
		switch b {
		case '\r', '\n':
			ch <- "enter"
		case 0x7f, 0x08:
			ch <- "backspace"
		case 0x03:
			ch <- "ctrl+c"
		case 0x1b:
			// ESC 序列：ESC [ A 等箭头/功能键；裸 ESC 直接返回
			if r.Buffered() == 0 {
				ch <- "esc"
				continue
			}
			next, err := r.ReadByte()
			if err != nil || (next != '[' && next != 'O') {
				ch <- "esc"
				continue
			}
			var seq []byte
			for i := 0; i < 5; i++ {
				c, err := r.ReadByte()
				if err != nil {
					break
				}
				seq = append(seq, c)
				if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '~' {
					break
				}
			}
			ch <- seqName(string(seq))
		default:
			if b < 32 {
				continue // 其他控制键忽略
			}
			// UTF-8 完整字符
			s := string(b)
			for !utf8.ValidString(s) && r.Buffered() > 0 {
				nb, _, err := r.ReadRune()
				if err != nil {
					break
				}
				s += string(nb)
			}
			ch <- s
		}
	}
}

func seqName(prefix string) string {
	switch {
	case strings.HasSuffix(prefix, "A"):
		return "up"
	case strings.HasSuffix(prefix, "B"):
		return "down"
	case strings.HasSuffix(prefix, "C"):
		return "right"
	case strings.HasSuffix(prefix, "D"):
		return "left"
	case strings.HasSuffix(prefix, "H"):
		return "home"
	case strings.HasSuffix(prefix, "F"):
		return "end"
	case strings.Contains(prefix, "5~"):
		return "pgup"
	case strings.Contains(prefix, "6~"):
		return "pgdn"
	}
	return "esc"
}

func readStateFile(stateDir, id string) *store.TaskState {
	b, err := os.ReadFile(stateDir + "/task-" + id + ".json")
	if err != nil {
		return nil
	}
	var st store.TaskState
	if json.Unmarshal(b, &st) == nil {
		return &st
	}
	return nil
}
