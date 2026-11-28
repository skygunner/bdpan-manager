//go:build windows

package deploy

import (
	"bdpanmanager/internal/store"
)

// Deploy 注册计划任务（Windows 只有用户级，scope 忽略）
func Deploy(p Paths, t store.Task, s store.Settings) error {
	return DeployWindows(p, t, s)
}

// Remove 删除计划任务
func Remove(p Paths, t store.Task) {
	RemoveWindows(t.ID)
}
