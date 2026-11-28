# bdpan-manager

[简体中文](README.md) · [繁體中文](README.zh-Hant.md) · [English](README.en.md)

把百度网盘分享转存到自己的网盘，再按计划增量下载到本地。桌面界面可创建任务、查看文件树、按扩展名筛选、暂停或调整队列顺序。服务器可以用同一套任务配置运行命令行版本。目前软件界面为中文。

## 安装

Linux 在终端执行以下命令。脚本会识别架构，校验 SHA-256，将命令行程序装入当前用户的 `~/.local/bin`。无需 sudo。

```sh
curl -fsSL https://raw.githubusercontent.com/skygunner/bdpan-manager/v1.1.0/install.sh | sh
```

| 平台 | 可用程序 |
|---|---|
| Linux x86-64 | 命令行、终端界面、桌面版 |
| Linux ARM64 / ARMv7 | 命令行、终端界面 |
| Windows x64 | 桌面版、命令行 |

Linux x86-64 用户可在同一条安装命令末尾将 `sh` 改为 `sh -s -- --desktop`，同时安装桌面版。桌面版需要 glibc 2.34+、GTK 3 和 WebKitGTK 4.1。若找不到命令，执行 `export PATH="$HOME/.local/bin:$PATH"`。Windows 用户从发行页下载对应的 .exe，桌面版需要 Microsoft Edge WebView2 Runtime。[下载与校验文件](https://github.com/skygunner/bdpan-manager/releases/tag/v1.1.0)

## 第一次同步

1. 安装 BaiduPCS-Go，并将可执行文件加入 PATH，或在桌面版设置里指定路径。它负责登录、转存和下载。[BaiduPCS-Go 发行页](https://github.com/qjfoidnh/BaiduPCS-Go/releases)
2. 打开 bdpan-manager，在设置里确认百度账号已登录。可使用同一系统用户已有的 BaiduPCS-Go 登录状态，或在设置中手动登录。仅使用自己的账号，切勿将 Cookie、含提取码的链接或配置文件贴到公开 issue。
3. 新建任务，填写有权访问的分享链接、网盘中转目录和可写的本地下载目录。首次建议选择“跳过已有文件”，保存后立即运行一次。
4. 在任务的文件列表中查看进度和失败原因。确认下载目录及文件正确后再启用定时。转存需要网盘剩余空间，下载需要本地剩余空间。

## 服务器和终端

在桌面版创建任务后，将任务配置复制到服务器当前用户的 `~/.config/bdpan-manager/config.json`，调整本地目录，并在服务器完成 BaiduPCS-Go 登录。设置了 XDG_CONFIG_HOME 时使用该配置根目录。

```sh
bdpan-headless status
bdpan-headless tasks
bdpan-headless sync --task '示例归档'
bdpan-headless files --task '示例归档'
bdpan-headless daemon
```

把“示例归档”换成自己的任务名。daemon 在前台按任务计划运行。也可由 cron 调用 `bdpan-headless sync --all`。Linux 上 `bdpan-headless tui` 可交互管理队列，按 ? 查看快捷键。[命令与 Docker 部署](HEADLESS.md)

## 授权

本项目采用 PolyForm Noncommercial 1.0.0，个人非商业用途免费。商用请先通过项目 issue 联系维护者，取得单独授权。依赖项适用各自的许可证。[许可证全文](LICENSE.md)
