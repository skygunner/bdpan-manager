//go:build !windows

package deploy

import (
	"bdpanmanager/internal/store"
)

// Deploy 按 TimerScope 部署（Linux/macOS：systemd 单元）
func Deploy(p Paths, t store.Task, s store.Settings) error {
	if s.TimerScope == "system" {
		return DeploySystem(p, t, s)
	}
	return DeployUser(p, t, s)
}

// Remove 按任务记录的层级移除单元，另一层级尽力清一遍（治愈历史孤儿）
func Remove(p Paths, t store.Task) {
	primary := t.Scope
	if primary != ScopeSystem {
		primary = ScopeUser
	}
	if primary == ScopeSystem {
		RemoveSystem(t.ID)
	} else {
		RemoveUser(p, t.ID)
	}
	other := ScopeUser
	if primary == ScopeUser {
		other = ScopeSystem
	}
	if other == ScopeSystem {
		RemoveSystem(t.ID)
	} else {
		RemoveUser(p, t.ID)
	}
}
