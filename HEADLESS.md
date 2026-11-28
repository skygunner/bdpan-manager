# bdpan-headless 无 GUI 引擎

与 GUI（bdpan-manager）**同一套引擎**：同一个 `config.json`、同一个 Go 同步引擎
（每任务 flock + 全局串行锁 / 心跳状态 / 文件队列 / 通知）、同一套任务模型。
GUI 管任务，headless 跑任务，两边可互换。

> v1.1 起 bash 脚本模板退役：systemd 单元直接 `ExecStart=<二进制> --sync-task <id>`。
> 旧单元在 headless sync / GUI 启动时自动迁移（用户级），系统级在下次保存任务时迁移。
> 锁文件路径不变，新旧引擎互不冲突。

## 二进制

```bash
# 构建（纯 Go，无 CGO；Linux 和 Windows 可交叉编译）
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bdpan-headless ./cmd/bdpan-headless
```

无桌面依赖（不加载 webkit/gtk），服务器上只需 `ca-certificates`（锁用 Go 的 flock 系统调用，不依赖 util-linux 命令）。

## 子命令

| 命令 | 用途 |
|---|---|
| `sync --task <id\|名称>` | 手动跑一轮指定任务（即使任务停用也可强制跑） |
| `sync --all` | 跑全部已启用任务（串行，全局锁保证同一时间只有一个同步） |
| `daemon` | 内置调度器：按每个任务的 OnCalendar 到期即跑（Docker 用） |
| `tasks` / `status` | 查看任务与登录/工具状态 |
| `--version` | 版本信息 |
| `files --task X` | **文件树/清单**：每文件状态与进度（`--flat` 按执行顺序，`--status S` 过滤，`--depth N/--expand`） |
| `refresh --task X` | **刷新同步源**：把分享里的新文件并入队列（运行中→ctl 指令；空闲→转存生成清单，不下载） |
| `prio --task X --paths a,b [--preempt]`（或 `--clear`） | **优先/插队**：`--preempt` 中断当前文件立即开始 |
| `select --task X --paths dir [--on]` | **勾选/取消勾选**（目录作用于整棵子树） |
| `filter --task X [--include e1,e2] [--exclude e3] [--clear]` | **类型筛选**：仅同步/排除扩展名 |
| `pause --task X` / `resume --task X` | 暂停/恢复运行中的同步（断点保存） |
| `tui` | 全屏终端管理界面（任务列表 + 文件树，`?` 看快捷键） |
| `login -cookies "BDUSS=…; STOKEN=…"` | 无浏览器环境下登录百度账号 |
| `import-legacy [--enable] [--clean]` | 把旧版 bdpan-share-sync 部署迁移为新任务 |

配置与 GUI 完全同源：`$XDG_CONFIG_HOME/bdpan-manager/config.json`（默认 `~/.config/...`）。
文件队列与控制通道在 `$XDG_STATE_HOME/bdpan-manager/task-<id>.queue.json` 与
`task-<id>.ctl.json`（GUI 文件抽屉、CLI、TUI 都是对这两个文件的同一套操作）。
在桌面机上 GUI 添加的任务，把 config.json 拷到服务器即可直接使用（登录态在
`~/.config/BaiduPCS-Go/`，同样拷贝即可，或用 `login` 子命令重新登录）。

## 服务器部署（推荐：外部 cron / systemd timer）

```bash
# 1. 安装
install -m 755 bdpan-headless /usr/local/bin/
# 2. 登录（BDUSS+STOKEN 从你浏览器 cookie 拿）
bdpan-headless login -bduss=xxx -stoken=yyy
# 3. 导入或添加任务（配置文件可直接从桌面机拷贝）
# 4. cron（注意 TZ 或用 CRON_TZ）
0 18 * * * /usr/local/bin/bdpan-headless sync --all >> /var/log/bdpan-sync.log 2>&1
```

或 systemd timer：

```ini
# /etc/systemd/system/bdpan-sync.service
[Service]
Type=oneshot
ExecStart=/usr/local/bin/bdpan-headless sync --all
TimeoutStartSec=24h
# 运行中崩溃（非重启）自动重试；重启场景由开机自启覆盖
Restart=on-failure
RestartSec=5min

[Install]
WantedBy=multi-user.target
```

注意：headless 不为任务创建新的 systemd 单元（任务由 GUI 添加或 import-legacy 导入）；
sync/daemon 首次运行会把 v1.0 旧单元自动迁移为引擎模式。调度交给宿主机 cron/timer；
引擎内的全局串行锁保证「上一轮没跑完，下一轮触发直接跳过」。

## Docker 部署

```bash
docker compose up -d --build
# 首次登录（宿主机浏览器 cookie）：
docker exec -it bdpan bdpan-headless login -cookies "BDUSS=…; STOKEN=…"
# 手动跑一轮：
docker exec -it bdpan bdpan-headless sync --all
```

- `HOME=/config`：任务配置 + BaiduPCS-Go 登录态都在 `/config` 卷里，升级镜像不丢。
- `TZ` 决定「每天 18:00」的锚点，compose 里按需修改。
- `daemon` 调度器支持 OnCalendar 子集：`*:0/N`、`hourly`、`daily`、
  `*-*-* HH:MM[:SS]`、`*-*-* H/N:MM[:SS]`（GUI 预设全部覆盖）。
  更复杂的表达式请改用宿主机 cron + `sync --all`。
- 通知：容器里没有 notify-send，引擎自动降级为仅写日志。

## 与 GUI 的分工

| 场景 | 用什么 |
|---|---|
| 桌面机日常管理与同步 | GUI（bdpan-manager，systemd user timer） |
| 服务器/Docker 归档 | bdpan-headless（cron 或 daemon） |
| 两边迁移 | 拷 `~/.config/bdpan-manager/config.json` + `~/.config/BaiduPCS-Go/` |
