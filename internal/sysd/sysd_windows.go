//go:build windows

// sysd_windows.go —— Windows 后端：任务计划程序（schtasks）。
// 一个任务一个 schtasks 条目（名为 bdpan-sync-<id>），同时承载调度与开机自启
// （XML 里 LogonTrigger，等价 Linux 侧 linger + default.target）。
// 查询走 PowerShell 的 Get-ScheduledTask（State 是枚举，不受系统语言影响；
// schtasks /Query 的表头会随 locale 本地化，不能解析）。
package sysd

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"bdpanmanager/internal/sched"
	"bdpanmanager/internal/store"
)

func runPS(script string) (string, error) {
	return run("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
}

// taskName "bdpan-sync-5424012b.service"/".timer" → 计划任务名
func taskName(name string) string {
	n := strings.TrimSuffix(name, ".service")
	return strings.TrimSuffix(n, ".timer")
}

func schtasks(args ...string) (string, error) {
	return run("schtasks", args...)
}

// ShowUnit 查询计划任务状态。State 映射：
// Running→active / Ready→inactive+enabled / Disabled→disabled / 其他照传。
func ShowUnit(scope, name string) UnitState {
	st := UnitState{Name: name, Active: "missing", Enabled: "-"}
	tn := taskName(name)
	out, err := runPS(fmt.Sprintf(`$t=Get-ScheduledTask -TaskName '%s' -ErrorAction SilentlyContinue; if($t){$i=Get-ScheduledTaskInfo -TaskName '%s'; "$($t.State)|$($i.LastTaskResult)|$($i.NextRunTime.ToString('yyyy-MM-dd HH:mm:ss'))"}`, tn, tn))
	if err != nil || !strings.Contains(out, "|") {
		return st
	}
	parts := strings.Split(strings.TrimSpace(strings.Split(out, "\n")[0]), "|")
	state, lastRes := parts[0], ""
	if len(parts) > 1 {
		lastRes = parts[1]
	}
	switch state {
	case "Running":
		st.Active = "activating" // 引擎在跑（oneshot 语义：跑完前都算启动中）
		st.Enabled = "enabled"
	case "Ready":
		st.Active = "inactive"
		st.Enabled = "enabled"
	case "Disabled":
		st.Active = "inactive"
		st.Enabled = "disabled"
	default:
		st.Active = "inactive"
		st.Enabled = state
	}
	switch lastRes {
	case "0":
		st.Result = "success"
	case "267009": // 0x41303 任务尚未运行过
		st.Result = ""
	case "":
	default:
		st.Result = "exit-code"
		st.ExitStatus = lastRes
	}
	if len(parts) > 2 && !strings.HasPrefix(parts[2], "0001-") {
		st.NextFire = parts[2]
	}
	return st
}

// Start 触发一次同步：schtasks /Run 本身异步，语义与 --no-block 一致
func Start(scope, name string) error {
	_, err := schtasks("/Run", "/TN", taskName(name))
	return wrapErr("schtasks run "+taskName(name), err)
}

// Stop 结束正在运行的实例
func Stop(scope, name string) error {
	_, err := schtasks("/End", "/TN", taskName(name))
	return wrapErr("schtasks end "+taskName(name), err)
}

func Restart(scope, name string) error {
	_ = Stop(scope, name)
	return Start(scope, name)
}

func Enable(scope, name string) error     { return changeEnable(name, true) }
func EnableNow(scope, name string) error  { return changeEnable(name, true) }
func Disable(scope, name string) error    { return changeEnable(name, false) }
func DisableNow(scope, name string) error { return changeEnable(name, false) }

func changeEnable(name string, on bool) error {
	flag := "/DISABLE"
	if on {
		flag = "/ENABLE"
	}
	_, err := schtasks("/Change", "/TN", taskName(name), flag)
	return wrapErr("schtasks change "+taskName(name), err)
}

// DaemonReload Windows 无对应概念
func DaemonReload() error { return nil }

func IsActive(scope, name string) bool {
	out, _ := runPS(fmt.Sprintf(`(Get-ScheduledTask -TaskName '%s' -ErrorAction SilentlyContinue).State -eq 'Running'`, taskName(name)))
	return strings.TrimSpace(out) == "True"
}

// Journal 读任务日志尾部（Windows 无 journald，引擎日志本身就在文件里）
func Journal(scope, unit string, lines int) []string {
	return tailTaskLog(taskName(unit), lines)
}

// JournalSince 同 Journal（按行数截取，忽略 since）
func JournalSince(scope, since string, units []string) []string {
	var out []string
	for _, u := range units {
		out = append(out, tailTaskLog(taskName(u), 100)...)
	}
	return out
}

func tailTaskLog(tn string, lines int) []string {
	id := strings.TrimPrefix(tn, "bdpan-sync-")
	if id == tn || lines <= 0 {
		return nil
	}
	p := filepath.Join(store.UserStateDir(), "logs", "task-"+id+".log")
	b, err := os.ReadFile(p)
	if err != nil {
		return []string{"(Windows：任务日志文件不存在 " + p + ")"}
	}
	all := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return all
}

// LingerState Windows 计划任务（InteractiveToken）本就随登录会话运行，恒视为开
func LingerState() (bool, error) { return true, nil }

// SetLinger Windows 无对应概念
func SetLinger(on bool) error { return nil }

func curUser() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

// ValidateCalendar 用自带 sched 解析器校验（无 systemd-analyze）。
// 前端组合器只产生 sched 支持的子集，预设也都在子集内。
func ValidateCalendar(expr string) error {
	if !sched.Supported(expr) {
		return fmt.Errorf("Windows 版支持的频次子集：*:0/N、hourly、daily、*-*-* HH:MM[:SS]、*-*-* H/N:MM[:SS]（当前: %s）", expr)
	}
	return nil
}

// NextElapse 下次触发时间（自带调度器计算）
func NextElapse(expr string) string {
	t, err := sched.Next(expr, time.Now())
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}
