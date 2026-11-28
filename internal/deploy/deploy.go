// Package deploy 任务部署的共享核心：路径、引擎配置、systemd 单元生成/安装
// 被 GUI（app.go）与 headless（cmd/bdpan-headless）共用 —— 两端永远同引擎
package deploy

import (
	crand "crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"bdpanmanager/internal/engine"
	"bdpanmanager/internal/store"
	"bdpanmanager/internal/sysd"
)

var regexpKV = regexp.MustCompile(`^([A-Z_]+)="?(.*?)"?$`)

// 部署层级常量（转发自 sysd，调用方不用两个包来回引）
const (
	ScopeUser   = sysd.ScopeUser
	ScopeSystem = sysd.ScopeSystem
)

type Paths struct {
	ConfigDir string // ~/.config/bdpan-manager
	DataDir   string // ~/.local/share/bdpan-manager
	StateDir  string // ~/.local/state/bdpan-manager
}

func NewPaths() Paths {
	cfg, _ := os.UserConfigDir()
	home, _ := os.UserHomeDir()
	return Paths{
		ConfigDir: filepath.Join(cfg, "bdpan-manager"),
		DataDir:   filepath.Join(home, ".local", "share", "bdpan-manager"),
		StateDir:  filepath.Join(store.UserStateDir(), "bdpan-manager"),
	}
}

func (p Paths) BinDir() string { return filepath.Join(p.DataDir, "bin") }

func UnitName(id string) string { return "bdpan-sync-" + id }

// RandID 8 位随机十六进制任务 id
func RandID() string {
	b := make([]byte, 4)
	if _, err := crand.Read(b); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(b)
}

func ScriptPath(p Paths, id string) string {
	return filepath.Join(p.BinDir(), UnitName(id)+".sh")
}

// EngineBin 当前可执行文件路径（systemd 单元用它以 --sync-task 模式跑引擎）
func EngineBin() string {
	exe, err := os.Executable()
	if err == nil {
		return exe
	}
	// 失败兜底也要给绝对路径：systemd ExecStart 不接受裸命令名
	if home, e := os.UserHomeDir(); e == nil {
		return filepath.Join(home, ".local", "bin", "bdpan-manager")
	}
	return "/usr/local/bin/bdpan-manager"
}

// validIDRe 任务 ID 只允许 8 位十六进制（RandID 的产物）。ID 会被拼进单元文件名、
// state/queue 路径和 pkexec 以 root 执行的脚本，来自 config.json 的 ID 必须校验，
// 否则形如 "x$(reboot)" 或 "../../etc" 的值就是命令执行/路径穿越。
var validIDRe = regexp.MustCompile("^[0-9a-f]{8}$")

// ValidID 任务 ID 是否合法
func ValidID(id string) bool { return validIDRe.MatchString(id) }

// sanitizeUnitText 用户可控文本进单元文件前的清洗：换行会注入新的 systemd 段，
// % 会被 systemd 当说明符展开。
func sanitizeUnitText(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "%", "%%").Replace(s)
}

func LockFile(id string) string {
	return filepath.Join(lockDir(), "bdpan-sync-"+id+".lock")
}

// PrefsFromTask 任务 → 引擎偏好
func PrefsFromTask(t store.Task) engine.Prefs {
	return engine.Prefs{
		OverwriteMode: t.OverwriteMode,
		DeleteLocal:   t.DeleteLocal,
		IncludeExt:    t.IncludeExt,
		ExcludeExt:    t.ExcludeExt,
		Deselected:    t.Deselected,
		Reselected:    t.Reselected,
	}
}

// EngineConfig 任务 → 引擎配置（GetPrefs 每次下载前重读，勾选/筛选改了立即生效）
func EngineConfig(p Paths, st *store.Store, t store.Task, s store.Settings) engine.Config {
	fallback := PrefsFromTask(t)
	return engine.Config{
		TaskID: t.ID, Name: t.Name, ShareURL: t.ShareURL,
		LocalDir: t.LocalDir, StagingRoot: t.StagingRoot,
		StateDir: p.StateDir, LogFile: t.LogFile, LockDir: lockDir(),
		BPanPath: s.BPCSPath, Notify: s.Notify,
		GetPrefs: func() engine.Prefs {
			// config.json 由 GUI/headless 独立进程写，先重读磁盘，否则运行中的
			// 引擎永远看到进程启动时的旧勾选/旧筛选
			_ = st.Reload()
			if tt, ok := st.Task(t.ID); ok {
				return PrefsFromTask(tt)
			}
			return fallback
		},
	}
}

func lockDir() string {
	if runtime.GOOS == "windows" {
		return os.TempDir()
	}
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		return "/tmp"
	}
	return rt
}

// UnitTexts 生成 service/timer 文本；ExecStart 直接以 --sync-task 模式跑引擎二进制
func UnitTexts(t store.Task, engineBin string) (svc, tmr string) {
	name := sanitizeUnitText(t.Name)
	svc = fmt.Sprintf(`[Unit]
Description=bdpan-sync: %s (%s)
After=network-online.target
# 崩溃自动重试限流：30 分钟内最多 3 次自动重启，防止永久失败（远端已删/风控）
# 时"重试→失败→通知"每 5 分钟无限循环
StartLimitIntervalSec=30min
StartLimitBurst=3

[Service]
Type=oneshot
ExecStart="%s" --sync-task %s
# 慢速同步可能跑 10+ 小时；24h 兜底上限，被杀会保留 staging 下轮续传
TimeoutStartSec=24h
# 运行中崩溃（非重启）5 分钟后自动重试；重启场景由开机自启覆盖
Restart=on-failure
RestartSec=5min

# 开机（含未登录，配合 linger）自动续传；oneshot 幂等，与 timer 并存不双跑
[Install]
WantedBy=default.target
`, name, t.ID, engineBin, t.ID)
	tmr = fmt.Sprintf(`[Unit]
Description=bdpan-sync timer: %s

[Timer]
OnCalendar=%s
Persistent=true
RandomizedDelaySec=120
Unit=%s.service

[Install]
WantedBy=timers.target
`, name, t.Schedule, UnitName(t.ID))
	return svc, tmr
}

// MigrateUnits 把 v1.0（bash 脚本 ExecStart）单元迁移到引擎模式（用户级免授权；
// 系统级需要 pkexec，留给下次保存任务时迁移）。返回迁移数。
func MigrateUnits(p Paths, st *store.Store) int {
	if runtime.GOOS == "windows" {
		return 0 // v1.0 bash 单元迁移是 Linux 遗留概念
	}
	s := st.Settings()
	if s.TimerScope == "system" {
		return 0
	}
	n := 0
	for _, t := range st.Tasks() {
		svcPath := filepath.Join(UserUnitDir(), UnitName(t.ID)+".service")
		b, err := os.ReadFile(svcPath)
		if err != nil || strings.Contains(string(b), "--sync-task") {
			continue
		}
		if err := DeployUser(p, t, s); err == nil {
			n++
		}
	}
	return n
}

// UserUnitDir systemd 用户单元的真实目录（~/.config/systemd/user），
// 注意不是应用配置目录的子目录——systemd 用户管理器只扫描这个固定路径
func UserUnitDir() string {
	cfg, _ := os.UserConfigDir()
	return filepath.Join(cfg, "systemd", "user")
}

// DeployUser 用户级部署：写 ~/.config/systemd/user 单元 + reload + enable/disable
func DeployUser(p Paths, t store.Task, s store.Settings) error {
	if !ValidID(t.ID) {
		return fmt.Errorf("任务 ID 非法（须为 8 位十六进制）: %q", t.ID)
	}
	home, _ := os.UserHomeDir()
	svcText, tmrText := UnitTexts(t, EngineBin())
	svcText = strings.Replace(svcText, "[Service]\n", "[Service]\nEnvironment=HOME="+home+"\n", 1)

	unitDir := UserUnitDir()
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		return err
	}
	name := UnitName(t.ID)
	if err := os.WriteFile(filepath.Join(unitDir, name+".service"), []byte(svcText), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(unitDir, name+".timer"), []byte(tmrText), 0o644); err != nil {
		return err
	}
	// 清理 v1.0 的 bash 脚本残留
	_ = os.Remove(ScriptPath(p, t.ID))
	if err := sysd.DaemonReload(); err != nil {
		return fmt.Errorf("daemon-reload 失败: %w", err)
	}
	if t.Enabled {
		if err := sysd.Enable(ScopeUser, name+".service"); err != nil {
			return err
		}
		return sysd.EnableNow(ScopeUser, name+".timer")
	}
	if err := sysd.DisableNow(ScopeUser, name+".timer"); err != nil {
		return err
	}
	return sysd.Disable(ScopeUser, name+".service")
}

// RemoveUser 移除用户级单元与旧版脚本残留
func RemoveUser(p Paths, id string) {
	if !ValidID(id) {
		return // 非法 ID 从未以合法单元名部署过；拼接路径反而会越界
	}
	name := UnitName(id)
	_ = sysd.DisableNow(ScopeUser, name+".timer")
	_ = sysd.Disable(ScopeUser, name+".service")
	_ = sysd.Stop(ScopeUser, name+".service")
	_ = os.Remove(filepath.Join(UserUnitDir(), name+".service"))
	_ = os.Remove(filepath.Join(UserUnitDir(), name+".timer"))
	_ = os.Remove(ScriptPath(p, id))
	_ = os.Remove(filepath.Join(p.StateDir, "task-"+id+".json"))
	_ = os.Remove(engine.QueuePath(p.StateDir, id))
	_ = os.Remove(engine.CtlPath(p.StateDir, id))
	_ = os.Remove(LockFile(id))
	_ = sysd.DaemonReload()
}

// DeploySystem 系统级部署（pkexec 图形授权）
func DeploySystem(p Paths, t store.Task, s store.Settings) error {
	if !ValidID(t.ID) {
		return fmt.Errorf("任务 ID 非法（须为 8 位十六进制）: %q", t.ID)
	}
	home, _ := os.UserHomeDir()
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("LOGNAME")
	}
	svcText, tmrText := UnitTexts(t, EngineBin())
	svcText = strings.Replace(svcText, "[Service]\n", "[Service]\nUser="+user+"\nEnvironment=HOME="+home+"\n", 1)
	svcText = strings.Replace(svcText, "WantedBy=default.target", "WantedBy=multi-user.target", 1)

	tmp, err := os.MkdirTemp("", "bdpan-sysunits-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	name := UnitName(t.ID)
	_ = os.WriteFile(filepath.Join(tmp, name+".service"), []byte(svcText), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, name+".timer"), []byte(tmrText), 0o644)
	action := "systemctl disable --now " + name + ".timer 2>/dev/null || true\nsystemctl disable " + name + ".service 2>/dev/null || true"
	if t.Enabled {
		action = "systemctl enable --now " + name + ".timer\nsystemctl enable " + name + ".service"
	}
	sh := fmt.Sprintf(`#!/bin/bash
set -e
install -m 644 %s/%s.service /etc/systemd/system/
install -m 644 %s/%s.timer /etc/systemd/system/
systemctl daemon-reload
%s
`, tmp, name, tmp, name, action)
	shPath := filepath.Join(tmp, "install.sh")
	_ = os.WriteFile(shPath, []byte(sh), 0o755)
	out, err := exec.Command("pkexec", "bash", shPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("pkexec 授权或安装失败: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// RemoveSystem 移除系统级单元
func RemoveSystem(id string) {
	if !ValidID(id) {
		return
	}
	name := UnitName(id)
	sh := fmt.Sprintf(`#!/bin/bash
systemctl disable --now %s.timer 2>/dev/null || true
systemctl disable %s.service 2>/dev/null || true
systemctl stop %s.service 2>/dev/null || true
rm -f /etc/systemd/system/%s.service /etc/systemd/system/%s.timer
systemctl daemon-reload
`, name, name, name, name, name)
	tmp, _ := os.MkdirTemp("", "bdpan-rm-*")
	defer os.RemoveAll(tmp)
	p := filepath.Join(tmp, "rm.sh")
	_ = os.WriteFile(p, []byte(sh), 0o755)
	_, _ = exec.Command("pkexec", "bash", p).CombinedOutput()
}

// Legacy 旧版 bdpan-share-sync 的路径与迁移
const (
	LegacyConf      = ".config/bdpan-share-sync.conf"
	LegacyUnitBase  = ".config/systemd/user/bdpan-share-sync"
	LegacyScriptBin = ".local/bin/bdpan-share-sync.sh"
)

func LegacyDetected() bool {
	home, _ := os.UserHomeDir()
	_, e1 := os.Stat(filepath.Join(home, LegacyConf))
	_, e2 := os.Stat(filepath.Join(home, LegacyUnitBase+".timer"))
	return e1 == nil && e2 == nil
}

// ParseLegacyConf 解析旧 conf（KEY="value" 行）
func ParseLegacyConf() (map[string]string, error) {
	home, _ := os.UserHomeDir()
	b, err := os.ReadFile(filepath.Join(home, LegacyConf))
	if err != nil {
		return nil, fmt.Errorf("未找到旧版配置文件: %w", err)
	}
	kv := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := regexpKV.FindStringSubmatch(line)
		if len(m) == 3 {
			kv[m[1]] = m[2]
		}
	}
	return kv, nil
}

// StopLegacy 停用旧 timer/service
func StopLegacy() {
	_ = sysd.DisableNow(ScopeUser, "bdpan-share-sync.timer")
	_ = sysd.Stop(ScopeUser, "bdpan-share-sync.service")
}

// RemoveLegacy 清理旧单元/脚本/配置（不动数据）
func RemoveLegacy() {
	home, _ := os.UserHomeDir()
	StopLegacy()
	_ = os.Remove(filepath.Join(home, LegacyUnitBase+".service"))
	_ = os.Remove(filepath.Join(home, LegacyUnitBase+".timer"))
	_ = os.Remove(filepath.Join(home, LegacyScriptBin))
	_ = os.Remove(filepath.Join(home, LegacyConf))
	_ = sysd.DaemonReload()
}
