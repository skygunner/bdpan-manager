// Package bpcs 管理 BaiduPCS-Go 二进制：定位 / 安装 / 更新 / 登录
package bpcs

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const repoAPI = "https://api.github.com/repos/qjfoidnh/BaiduPCS-Go/releases/latest"

func run(b string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, b, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Version 返回版本号（如 v4.0.2），失败返回 ""
func Version(bin string) string {
	out, err := run(bin, 15*time.Second, "--version")
	if err != nil {
		return ""
	}
	f := strings.Fields(out)
	if len(f) >= 2 {
		return f[len(f)-1]
	}
	return strings.TrimSpace(out)
}

// Locate 按 设置路径 → ~/.local/bin → PATH 顺序查找
func Locate(configured string) (string, string) {
	cands := []string{configured}
	home, _ := os.UserHomeDir()
	cands = append(cands,
		filepath.Join(home, ".local", "bin", "BaiduPCS-Go"),
		filepath.Join(home, "go", "bin", "BaiduPCS-Go"),
		"/usr/local/bin/BaiduPCS-Go", "/usr/bin/BaiduPCS-Go")
	if p, err := exec.LookPath("BaiduPCS-Go"); err == nil {
		cands = append(cands, p)
	}
	if runtime.GOOS == "windows" {
		if exe, err := os.Executable(); err == nil {
			cands = append(cands, filepath.Join(filepath.Dir(exe), "BaiduPCS-Go.exe"))
		}
	}
	for _, c := range cands {
		if c == "" {
			continue
		}
		fi, err := os.Stat(c)
		if err != nil || fi.IsDir() {
			continue
		}
		// Windows 无执行位概念，跳过权限检查
		if runtime.GOOS != "windows" && fi.Mode()&0o111 == 0 {
			continue
		}
		if v := Version(c); v != "" {
			return c, v
		}
	}
	return "", ""
}

// LatestVersion 查询 GitHub 最新版本
func LatestVersion() (string, error) {
	cli := &http.Client{Timeout: 20 * time.Second}
	req, _ := http.NewRequest("GET", repoAPI, nil)
	req.Header.Set("User-Agent", "bdpan-manager")
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var rel struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", err
	}
	if rel.TagName == "" {
		return "", fmt.Errorf("未取到最新版本号")
	}
	return rel.TagName, nil
}

func assetName(tag string) string {
	osName := runtime.GOOS
	arch := runtime.GOARCH // amd64|arm64
	if osName == "windows" {
		arch = "amd64" // 上游未发布 windows-arm64
	}
	return fmt.Sprintf("BaiduPCS-Go-%s-%s-%s.zip", tag, osName, arch)
}

// binName BaiduPCS-Go 可执行文件名（Windows 带后缀）
func binName() string {
	if runtime.GOOS == "windows" {
		return "BaiduPCS-Go.exe"
	}
	return "BaiduPCS-Go"
}

// Install 下载并安装最新版到 destDir（默认 ~/.local/bin），返回安装后路径
func Install(destDir string, progress func(pct int, msg string)) (string, error) {
	tag, err := LatestVersion()
	if err != nil {
		return "", err
	}
	if destDir == "" {
		home, _ := os.UserHomeDir()
		destDir = filepath.Join(home, ".local", "bin")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	name := assetName(tag)
	url := fmt.Sprintf("https://github.com/qjfoidnh/BaiduPCS-Go/releases/download/%s/%s", tag, name)

	tmpDir, err := os.MkdirTemp("", "bdpan-install-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	zipPath := filepath.Join(tmpDir, name)

	if progress != nil {
		progress(10, "下载 "+name)
	}
	cli := &http.Client{Timeout: 15 * time.Minute}
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "bdpan-manager")
	resp, err := cli.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("下载失败: HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(zipPath)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, resp.Body)
	f.Close()
	if err != nil {
		return "", err
	}
	if n < 1024*1024 {
		return "", fmt.Errorf("下载内容异常（%d 字节）", n)
	}
	if progress != nil {
		progress(70, "解压中")
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("解压失败: %w", err)
	}
	defer zr.Close()
	var binPath string
	for _, zf := range zr.File {
		base := filepath.Base(zf.Name)
		if base == binName() && !zf.FileInfo().IsDir() {
			binPath = filepath.Join(tmpDir, binName())
			rc, err := zf.Open()
			if err != nil {
				return "", err
			}
			out, err := os.OpenFile(binPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				rc.Close()
				return "", err
			}
			_, err = io.Copy(out, rc)
			out.Close()
			rc.Close()
			if err != nil {
				return "", err
			}
		}
	}
	if binPath == "" {
		return "", fmt.Errorf("压缩包中未找到 BaiduPCS-Go")
	}
	if progress != nil {
		progress(90, "安装到 "+destDir)
	}
	dest := filepath.Join(destDir, binName())
	// 先写临时文件再原子 rename：copy 失败不会把已装好的二进制搞坏
	tmp := dest + ".new"
	if err := copyFile(binPath, tmp, 0o755); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if v := Version(tmp); v == "" {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("安装后版本校验失败")
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	_ = os.Remove(dest + ".bak") // 旧版备份不再需要（本次 rename 前的 dest 已被覆盖）
	if progress != nil {
		progress(100, "安装完成 "+tag)
	}
	return dest, nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// LoginWithCookies 用 cookie 字符串登录并校验
func LoginWithCookies(bin, cookies string) (bool, string, error) {
	out, err := run(bin, 60*time.Second, "login", "-cookies="+cookies)
	if err != nil && !strings.Contains(out, "成功") {
		return false, strings.TrimSpace(out), nil
	}
	// 校验
	q, qerr := run(bin, 30*time.Second, "quota")
	if qerr != nil || !strings.Contains(q, "总空间") {
		return false, strings.TrimSpace(out + "\n" + q), fmt.Errorf("登录后校验失败（quota 无「总空间」）")
	}
	user := ""
	for _, line := range strings.Split(q, "\n") {
		if strings.Contains(line, "用户名") {
			user = strings.TrimSpace(line)
		}
	}
	return true, user, nil
}

// QuotaOK 判断是否已登录
func QuotaOK(bin string) (bool, string) {
	out, err := run(bin, 30*time.Second, "quota")
	if err != nil || !strings.Contains(out, "总空间") {
		return false, ""
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "用户名") {
			return true, strings.TrimSpace(line)
		}
	}
	return true, ""
}
