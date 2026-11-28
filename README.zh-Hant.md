# bdpan-manager

[简体中文](README.md) · [繁體中文](README.zh-Hant.md) · [English](README.en.md)

把百度網盤分享轉存到自己的網盤，再按計劃增量下載到本地。桌面介面可建立任務、檢視檔案樹、按副檔名篩選、暫停或調整佇列順序。伺服器可以用同一套任務配置執行命令列版本。目前軟體介面為中文。

## 安裝

Linux 在終端執行以下命令。指令碼會識別架構，校驗 SHA-256，將命令列程式裝入當前使用者的 `~/.local/bin`。無需 sudo。

```sh
curl -fsSL https://raw.githubusercontent.com/skygunner/bdpan-manager/v1.1.0/install.sh | sh
```

| 平臺 | 可用程式 |
|---|---|
| Linux x86-64 | 命令列、終端介面、桌面版 |
| Linux ARM64 / ARMv7 | 命令列、終端介面 |
| Windows x64 | 桌面版、命令列 |

Linux x86-64 使用者可在同一條安裝命令末尾將 `sh` 改為 `sh -s -- --desktop`，同時安裝桌面版。桌面版需要 glibc 2.34+、GTK 3 和 WebKitGTK 4.1。若找不到命令，執行 `export PATH="$HOME/.local/bin:$PATH"`。Windows 使用者從發行頁下載對應的 .exe，桌面版需要 Microsoft Edge WebView2 Runtime。[下載與校驗檔案](https://github.com/skygunner/bdpan-manager/releases/tag/v1.1.0)

## 第一次同步

1. 安裝 BaiduPCS-Go，並將執行檔加入 PATH，或在桌面版設定裡指定路徑。它負責登入、轉存和下載。[BaiduPCS-Go 發行頁](https://github.com/qjfoidnh/BaiduPCS-Go/releases)
2. 開啟 bdpan-manager，在設定裡確認百度賬號已登入。可使用同一系統使用者已有的 BaiduPCS-Go 登入狀態，或在設定中手動登入。僅使用自己的賬號，切勿將 Cookie、含提取碼的連結或配置檔案貼到公開 issue。
3. 新建任務，填寫有權訪問的分享連結、網盤中轉目錄和可寫的本地下載目錄。首次建議選擇“跳過已有檔案”，儲存後立即執行一次。
4. 在任務的檔案列表中檢視進度和失敗原因。確認下載目錄及檔案正確後再啟用定時。轉存需要網盤剩餘空間，下載需要本地剩餘空間。

## 伺服器和終端

在桌面版建立任務後，將任務配置複製到伺服器當前使用者的 `~/.config/bdpan-manager/config.json`，調整本地目錄，並在伺服器完成 BaiduPCS-Go 登入。設定了 XDG_CONFIG_HOME 時使用該配置根目錄。

```sh
bdpan-headless status
bdpan-headless tasks
bdpan-headless sync --task '示例归档'
bdpan-headless files --task '示例归档'
bdpan-headless daemon
```

把“示例归档”換成自己的任務名。daemon 在前臺按任務計劃執行。也可由 cron 呼叫 `bdpan-headless sync --all`。Linux 上 `bdpan-headless tui` 可互動管理佇列，按 ? 檢視快捷鍵。[命令與 Docker 部署](HEADLESS.md)

## 授權

本專案採用 PolyForm Noncommercial 1.0.0，個人非商業用途免費。商用請先通過專案 issue 聯絡維護者，取得單獨授權。依賴項適用各自的許可證。[許可證全文](LICENSE.md)
