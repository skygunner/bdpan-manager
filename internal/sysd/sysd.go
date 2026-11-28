// Package sysd 定时任务后端的平台中立接口：
//   - Linux/macOS：systemd 用户/系统单元（sysd_unix.go）
//   - Windows：任务计划程序 schtasks + PowerShell 查询（sysd_windows.go）
package sysd

import (
	"fmt"
	"os/exec"
	"strings"
)

// 部署层级（Linux 概念；Windows 后端忽略）
const (
	ScopeUser   = "user"
	ScopeSystem = "system"
)

func run(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// UnitState 一个 unit 的关键状态
type UnitState struct {
	Name       string `json:"name"`
	Active     string `json:"active"`  // active|activating|inactive|failed
	Enabled    string `json:"enabled"` // enabled|disabled|static|...
	Result     string `json:"result"`  // success|exit-code|timeout|...
	ExitStatus string `json:"exit_status"`
	ExitTime   string `json:"exit_time"`
	NextFire   string `json:"next_fire"` // timer 下次触发
	Sub        string `json:"sub"`
}

func wrapErr(what string, err error) error {
	if err == nil {
		return nil
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return fmt.Errorf("systemctl %s 失败: %s", what, strings.TrimSpace(string(ee.Stderr)))
	}
	return fmt.Errorf("systemctl %s 失败: %w", what, err)
}

func attachOut(err error, out string) error {
	if err == nil {
		return nil
	}
	if strings.TrimSpace(out) != "" {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(out))
	}
	return err
}

func nonEmpty(ss []string) []string {
	var out []string
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}
