//go:build !windows

package sysd

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func systemctlIn(scope string, args ...string) (string, error) {
	if scope == ScopeSystem {
		return run("systemctl", args...)
	}
	return systemctl(args...)
}

func journalctlIn(scope string, args ...string) (string, error) {
	if scope == ScopeSystem {
		return run("journalctl", args...)
	}
	return run("journalctl", append([]string{"--user"}, args...)...)
}

func systemctl(args ...string) (string, error) {
	return run("systemctl", append([]string{"--user"}, args...)...)
}

// ShowUnit 查询指定层级下 unit 状态（service 或 timer 通用）
func ShowUnit(scope, name string) UnitState {
	st := UnitState{Name: name, Active: "missing", Enabled: "-"}
	out, err := systemctlIn(scope, "show", name, "--no-pager",
		"-p", "ActiveState", "-p", "SubState", "-p", "UnitFileState",
		"-p", "Result", "-p", "ExecMainStatus", "-p", "ExecMainExitTimestamp")
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			kv := strings.SplitN(line, "=", 2)
			if len(kv) != 2 {
				continue
			}
			switch kv[0] {
			case "ActiveState":
				if kv[1] != "" {
					st.Active = kv[1]
				}
			case "SubState":
				st.Sub = kv[1]
			case "UnitFileState":
				st.Enabled = kv[1]
			case "Result":
				st.Result = kv[1]
			case "ExecMainStatus":
				st.ExitStatus = kv[1]
			case "ExecMainExitTimestamp":
				st.ExitTime = kv[1]
			}
		}
	}
	// timer 下次触发（locale 无关：读微秒时间戳）
	if strings.HasSuffix(name, ".timer") {
		if out, err := systemctlIn(scope, "show", name, "--value", "-p", "NextElapseUSecRealtime"); err == nil {
			v := strings.TrimSpace(out)
			var us int64
			if _, perr := fmt.Sscanf(v, "%d", &us); perr == nil && us > 0 {
				st.NextFire = time.UnixMicro(us).Format("2006-01-02 15:04:05")
			} else {
				st.NextFire = "-"
			}
		}
	}
	return st
}

// StartStopEnableDisable 常见操作（失败时携带 systemd 的输出便于排障）。
// Start 用 --no-block：oneshot 单元的 start job 要等主进程退出才算完成，
// 同步一轮可能跑 10+ 小时，调用方（GUI/TUI/CLI）必须立即返回。
func Start(scope, name string) error {
	_, err := systemctlIn(scope, "start", "--no-block", name)
	return wrapErr("start --no-block "+name, err)
}
func Stop(scope, name string) error {
	_, err := systemctlIn(scope, "stop", name)
	return wrapErr("stop "+name, err)
}
func Restart(scope, name string) error {
	_, err := systemctlIn(scope, "restart", "--no-block", name)
	return wrapErr("restart "+name, err)
}
func EnableNow(scope, name string) error {
	_, err := systemctlIn(scope, "enable", "--now", name)
	return wrapErr("enable --now "+name, err)
}
func DisableNow(scope, name string) error {
	_, err := systemctlIn(scope, "disable", "--now", name)
	return wrapErr("disable --now "+name, err)
}
func Enable(scope, name string) error {
	_, err := systemctlIn(scope, "enable", name)
	return wrapErr("enable "+name, err)
}
func Disable(scope, name string) error {
	_, err := systemctlIn(scope, "disable", name)
	return wrapErr("disable "+name, err)
}

func DaemonReload() error {
	out, err := systemctl("daemon-reload")
	return wrapErr("daemon-reload", attachOut(err, out))
}

// IsActive 服务是否在跑（含 activating）
func IsActive(scope, name string) bool {
	out, _ := systemctlIn(scope, "is-active", name)
	out = strings.TrimSpace(out)
	return out == "active" || out == "activating"
}

// Journal 取某 unit 最近日志
func Journal(scope, unit string, lines int) []string {
	if lines <= 0 {
		lines = 200
	}
	out, err := journalctlIn(scope, "-u", unit,
		"-n", fmt.Sprint(lines), "--no-pager", "-o", "short-precise")
	if err != nil && out == "" {
		return []string{"(无日志: " + err.Error() + ")"}
	}
	return nonEmpty(strings.Split(out, "\n"))
}

// JournalSince 取指定时间以来相关 unit 的日志
func JournalSince(scope, since string, units []string) []string {
	args := []string{"--since", since, "--no-pager", "-o", "short-precise"}
	for _, u := range units {
		args = append(args, "-u", u)
	}
	out, err := journalctlIn(scope, args...)
	if err != nil && out == "" {
		return []string{"(无日志: " + err.Error() + ")"}
	}
	return nonEmpty(strings.Split(out, "\n"))
}

// LingerState 是否允许未登录时运行用户级服务
func LingerState() (bool, error) {
	out, err := run("loginctl", "show-user", curUser(), "--property=Linger")
	if err != nil {
		return false, err
	}
	return strings.Contains(out, "Linger=yes"), nil
}

func SetLinger(on bool) error {
	flag := "disable-linger"
	if on {
		flag = "enable-linger"
	}
	out, err := run("loginctl", flag, curUser())
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func curUser() string {
	out, _ := run("id", "-un")
	return strings.TrimSpace(out)
}

// ValidateCalendar 校验 OnCalendar 表达式（借 systemd-analyze calendar）
func ValidateCalendar(expr string) error {
	out, err := run("systemd-analyze", "calendar", expr)
	if err != nil {
		return fmt.Errorf("非法 OnCalendar: %s", strings.TrimSpace(out))
	}
	return nil
}

func NextElapse(expr string) string {
	// systemd-analyze 输出随 locale 变化，强制 C 才能按字面匹配 "Next elapse"
	cmd := exec.Command("systemd-analyze", "calendar", expr)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	out, _ := cmd.CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "Next elapse") {
			return strings.TrimSpace(strings.SplitN(line, ":", 2)[1])
		}
	}
	return ""
}

var _ = time.Now
