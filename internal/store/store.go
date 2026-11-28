// Package store 持久化全局设置与任务清单（~/.config/bdpan-manager/config.json）
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

type Settings struct {
	BPCSPath           string `json:"bpcs_path"`          // BaiduPCS-Go 可执行文件路径
	DefaultLocalRoot   string `json:"default_local_root"` // 新任务默认保存根目录
	LogDir             string `json:"log_dir"`            // 任务日志根目录
	DefaultSchedule    string `json:"default_schedule"`   // 默认 OnCalendar
	DefaultOverwrite   string `json:"default_overwrite"`  // skip|md5|size|mtime|overwrite
	DefaultDeleteLocal bool   `json:"default_delete_local"`
	Notify             bool   `json:"notify"`        // 脚本侧系统通知（10 秒）
	TimerScope         string `json:"timer_scope"`   // user|system
	DesktopEntry       bool   `json:"desktop_entry"` // 已创建桌面快捷方式
}

type Task struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	ShareURL      string    `json:"share_url"`
	LocalDir      string    `json:"local_dir"`
	StagingRoot   string    `json:"staging_root"`
	Schedule      string    `json:"schedule"` // OnCalendar 表达式
	OverwriteMode string    `json:"overwrite_mode"`
	DeleteLocal   bool      `json:"delete_local"`
	LogFile       string    `json:"log_file"`
	Enabled       bool      `json:"enabled"`
	CreatedAt     time.Time `json:"created_at"`
	Scope         string    `json:"scope,omitempty"` // 部署层级 user|system（空=user），删除/切换时按它清理单元
	// 文件列表管理偏好（v1.1）：类型筛选与树勾选
	IncludeExt []string `json:"include_ext,omitempty"` // 仅同步这些扩展名（空=全部）
	ExcludeExt []string `json:"exclude_ext,omitempty"` // 不同步这些扩展名
	Deselected []string `json:"deselected,omitempty"`  // 未勾选的路径前缀（目录或文件）
	Reselected []string `json:"reselected,omitempty"`  // 未勾选前缀下重新勾选的例外
}

// TaskState 由生成的同步脚本写入（心跳/阶段/速度）
type TaskState struct {
	TaskID  string `json:"task_id"`
	Phase   string `json:"phase"` // start|transfer_ok|end|error|skipped
	Time    string `json:"time"`
	Message string `json:"message"`
	Speed   string `json:"speed,omitempty"`
}

type Config struct {
	Settings Settings `json:"settings"`
	Tasks    []Task   `json:"tasks"`
}

type Store struct {
	mu   sync.Mutex
	path string
	cfg  Config
}

// UserStateDir 状态目录：Linux 用 XDG_STATE_HOME；Windows 用 %LOCALAPPDATA%\bdpan-manager
func UserStateDir() string {
	if runtime.GOOS == "windows" {
		if l := os.Getenv("LOCALAPPDATA"); l != "" {
			return filepath.Join(l, "bdpan-manager")
		}
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "AppData", "Local", "bdpan-manager")
	}
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return x
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state")
}

func DefaultSettings() Settings {
	home, _ := os.UserHomeDir()
	return Settings{
		BPCSPath:           filepath.Join(home, ".local", "bin", "BaiduPCS-Go"),
		DefaultLocalRoot:   filepath.Join(home, "baidupan-archive"),
		LogDir:             filepath.Join(UserStateDir(), "bdpan-manager", "logs"),
		DefaultSchedule:    "*-*-* 18:00:00",
		DefaultOverwrite:   "skip",
		DefaultDeleteLocal: false,
		Notify:             true,
		TimerScope:         "user",
	}
}

func Open() (*Store, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(cfgDir, "bdpan-manager", "config.json")
	s := &Store{path: path, cfg: Config{Settings: DefaultSettings()}}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, s.saveLocked()
		}
		// 读失败（权限等）不能当成"全新安装"去覆盖写回
		return nil, err
	}
	if len(b) == 0 {
		return s, s.saveLocked()
	}
	if json.Unmarshal(b, &s.cfg) != nil {
		// 配置损坏：先备份再以默认配置继续。不备份的话，用户看到"任务为空"后任何
		// 一次保存都会覆盖掉原文件，任务清单永久丢失。注意 Unmarshal 失败时 s.cfg
		// 可能已被部分填充，必须显式重置，否则半残数据会被下次保存固化。
		bak := path + ".corrupt-" + time.Now().Format("20060102-150405")
		if rerr := os.Rename(path, bak); rerr == nil {
			fmt.Fprintf(os.Stderr, "警告: 配置无法解析，已备份到 %s 并以默认配置启动\n", bak)
		}
		s.cfg = Config{Settings: DefaultSettings()}
		return s, nil
	}
	// 补齐新增字段缺省
	if s.cfg.Settings.LogDir == "" {
		def := DefaultSettings()
		s.cfg.Settings.LogDir = def.LogDir
	}
	return s, nil
}

// Reload 从磁盘重读配置（多进程共用 config.json：引擎进程在 GetPrefs 等时机调用，
// 否则 GUI 运行时改的勾选/筛选永远到不了引擎）。解析失败时保留内存里的旧值。
func (s *Store) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return nil
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	if cfg.Settings.LogDir == "" {
		cfg.Settings.LogDir = DefaultSettings().LogDir
	}
	s.cfg = cfg
	return nil
}

// NewEmpty 无盘后备 store：配置系统完全不可用时兜底（可读空配置，保存会失败）
func NewEmpty() *Store {
	return &Store{cfg: Config{Settings: DefaultSettings()}}
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Settings
}

func (s *Store) SaveSettings(st Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Settings = st
	return s.saveLocked()
}

func (s *Store) Tasks() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Task, len(s.cfg.Tasks))
	copy(out, s.cfg.Tasks)
	return out
}

func (s *Store) Task(id string) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.cfg.Tasks {
		if t.ID == id {
			return t, true
		}
	}
	return Task{}, false
}

func (s *Store) UpsertTask(t Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Tasks {
		if s.cfg.Tasks[i].ID == t.ID {
			s.cfg.Tasks[i] = t
			return s.saveLocked()
		}
	}
	s.cfg.Tasks = append(s.cfg.Tasks, t)
	return s.saveLocked()
}

func (s *Store) DeleteTask(id string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Tasks {
		if s.cfg.Tasks[i].ID == id {
			t := s.cfg.Tasks[i]
			s.cfg.Tasks = append(s.cfg.Tasks[:i], s.cfg.Tasks[i+1:]...)
			return t, s.saveLocked()
		}
	}
	return Task{}, errors.New("任务不存在: " + id)
}

// UpdateTaskPrefs 只改任务的文件列表偏好（勾选/类型筛选），不触碰部署；
// 文件抽屉里高频操作用这个，避免每次勾选都 daemon-reload。
func (s *Store) UpdateTaskPrefs(id string, mutate func(*Task)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Tasks {
		if s.cfg.Tasks[i].ID == id {
			mutate(&s.cfg.Tasks[i])
			return s.saveLocked()
		}
	}
	return errors.New("任务不存在: " + id)
}

func (s *Store) Path() string { return s.path }
