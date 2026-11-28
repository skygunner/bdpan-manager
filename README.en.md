# bdpan-manager

[简体中文](README.md) · [繁體中文](README.zh-Hant.md) · [English](README.en.md)

Archive a Baidu Netdisk share on your own account and download new files on a schedule. The desktop app lets you create tasks, inspect the file tree, filter extensions and pause or reprioritize downloads. The command-line client uses the same configuration. The application interface is in Chinese.

## Install

On Linux, run the following command. The installer selects the binary for your architecture, verifies its SHA-256 digest and installs it in `~/.local/bin` without sudo.

```sh
curl -fsSL https://raw.githubusercontent.com/skygunner/bdpan-manager/v1.1.0/install.sh | sh
```

| Platform | Available clients |
|---|---|
| Linux x86-64 | CLI, terminal UI and desktop |
| Linux ARM64 and ARMv7 | CLI and terminal UI |
| Windows x64 | Desktop and CLI |

For the Linux x86-64 desktop app, replace the final `sh` with `sh -s -- --desktop` to install both clients. The desktop app requires glibc 2.34 or later, GTK 3 and WebKitGTK 4.1. If the shell cannot find the command, run `export PATH="$HOME/.local/bin:$PATH"`. On Windows, download the appropriate .exe. The desktop app needs the Microsoft Edge WebView2 Runtime. [Downloads and checksums](https://github.com/skygunner/bdpan-manager/releases/tag/v1.1.0)

## First sync

1. Install BaiduPCS-Go. Put it on PATH or select its executable in desktop settings (设置). It handles authentication, cloud transfers and downloads. [BaiduPCS-Go releases](https://github.com/qjfoidnh/BaiduPCS-Go/releases)
2. Start bdpan-manager and check the login status in settings. Use an existing BaiduPCS-Go session under the same OS account or sign in manually in settings. Keep cookies, share links with access codes and configuration files out of public issues.
3. Create a task with a share you have permission to access, a staging folder in your Netdisk account and a writable local destination. Start with the policy that skips existing files. Save the task and run it once.
4. Open the task’s file list to check progress or diagnose failures. Verify the downloaded files before enabling the schedule. Both cloud staging and local downloads need free space.

## Run on a server

Create tasks in the desktop app, copy the task configuration to `~/.config/bdpan-manager/config.json` on the server, update the destination paths and sign in to BaiduPCS-Go there. If set, XDG_CONFIG_HOME overrides the configuration root.

```sh
bdpan-headless status
bdpan-headless tasks
bdpan-headless sync --task 'My archive'
bdpan-headless files --task 'My archive'
bdpan-headless daemon
```

Substitute your task name for My archive. The daemon runs scheduled tasks in the foreground. Alternatively, use cron to run `bdpan-headless sync --all`. On Linux, open `bdpan-headless tui` and press ? for keyboard shortcuts. [CLI and Docker reference in Chinese](HEADLESS.md)

## License

PolyForm Noncommercial 1.0.0 permits personal noncommercial use free of charge. Contact the maintainer through a project issue for a separate commercial license before commercial use. Dependencies retain their respective licenses. [Full license](LICENSE.md)
