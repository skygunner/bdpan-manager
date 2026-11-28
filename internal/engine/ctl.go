// ctl.go —— 控制通道：GUI / headless CLI 把指令写进 task-<id>.ctl.json，
// 引擎在文件间隙（下载中每秒轮询）读取并执行，实现运行中刷新源/插队/暂停等。
package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 控制操作类型
const (
	CtlRefresh    = "refresh"    // 刷新同步源：转存新一轮清单并入队
	CtlPrioritize = "prioritize" // paths 提到队首；preempt=中断当前文件立即开始
	CtlUnprio     = "unprio"     // 清空全部优先级
	CtlSelect     = "select"     // 勾选状态已变化，重读任务偏好并重估队列
	CtlPause      = "pause"      // 暂停（默认中断当前文件，断点由续传标记接管）
	CtlResume     = "resume"     // 恢复
	CtlRetry      = "retry"      // paths（空=全部）失败条目重回队列
)

// CtlOp 一条控制指令
type CtlOp struct {
	Op      string   `json:"op"`
	Paths   []string `json:"paths,omitempty"`
	Preempt bool     `json:"preempt,omitempty"`
}

func CtlPath(stateDir, taskID string) string {
	return filepath.Join(stateDir, "task-"+taskID+".ctl.json")
}

var ctlMu sync.Mutex // 进程内互斥；跨进程靠下面的追加写 + rename 排干

// AppendCtl 追加控制指令（供 GUI / headless CLI 调用）。
// 文件是 JSONL（一行一条指令），O_APPEND 单条写入在 Linux 上原子，多进程并发
// 追加互不覆盖——旧版"整文件读改写"在两个进程同时追加时会丢指令。
func AppendCtl(stateDir, taskID string, ops ...CtlOp) error {
	ctlMu.Lock()
	defer ctlMu.Unlock()
	if len(ops) == 0 {
		return nil
	}
	p := CtlPath(stateDir, taskID)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	for _, op := range ops {
		line, err := json.Marshal(op)
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(b.String())
	return err
}

// DrainCtl 读取并清空待处理指令（引擎调用）。先把文件 rename 走再读：rename 原子，
// 排干期间新写入的指令落在同名新文件里，下一轮 Drain 取走，不会丢。
func DrainCtl(stateDir, taskID string) []CtlOp {
	ctlMu.Lock()
	defer ctlMu.Unlock()
	p := CtlPath(stateDir, taskID)
	tmp := fmt.Sprintf("%s.drain-%d-%d", p, os.Getpid(), time.Now().UnixNano())
	if err := os.Rename(p, tmp); err != nil {
		return nil // 没有待处理指令（或已被别的排干拿走）
	}
	defer func() { _ = os.Remove(tmp) }()
	b, err := os.ReadFile(tmp)
	if err != nil {
		return nil
	}
	var ops []CtlOp
	for _, ln := range strings.Split(string(b), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		var op CtlOp
		if json.Unmarshal([]byte(ln), &op) == nil && op.Op != "" {
			ops = append(ops, op)
		}
	}
	return ops
}
