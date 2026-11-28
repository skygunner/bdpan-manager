//go:build windows

// deploy_windows.go —— Windows 部署：任务计划程序（Task Scheduler）。
// 每个任务生成一份 XML（调度触发器 + 登录触发器=开机自启 + 失败重启 +
// 错过补跑 StartWhenAvailable=Persistent 等价 + IgnoreNew=oneshot 不双跑），
// 经 `schtasks /Create /XML` 注册为当前用户任务（无需管理员权限）。
package deploy

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"bdpanmanager/internal/store"
)

// WinTaskName 计划任务名（与 sysd.taskName 约定一致）
func WinTaskName(id string) string { return UnitName(id) }

// DeployWindows 注册/更新计划任务
func DeployWindows(p Paths, t store.Task, s store.Settings) error {
	if !ValidID(t.ID) {
		return fmt.Errorf("任务 ID 非法（须为 8 位十六进制）: %q", t.ID)
	}
	xml, err := TaskSchedulerXML(t, EngineBin())
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "bdpan-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := writeUTF16(tmp.Name(), xml); err != nil {
		return err
	}
	out, err := exec.Command("schtasks", "/Create", "/TN", WinTaskName(t.ID), "/XML", tmp.Name(), "/F").CombinedOutput()
	if err != nil {
		return fmt.Errorf("注册计划任务失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	// XML Enabled=false 已表达停用；这里再显式同步一次，保证幂等
	if !t.Enabled {
		_, _ = exec.Command("schtasks", "/Change", "/TN", WinTaskName(t.ID), "/DISABLE").CombinedOutput()
	}
	return nil
}

// RemoveWindows 删除计划任务（不存在时静默）
func RemoveWindows(id string) {
	if !ValidID(id) {
		return
	}
	_, _ = exec.Command("schtasks", "/Delete", "/TN", WinTaskName(id), "/F").CombinedOutput()
}
