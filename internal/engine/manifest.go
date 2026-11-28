// manifest.go —— 解析 BaiduPCS-Go `ls -l` 输出生成远端清单
// 移植自 v1.0 bash 脚本的 index_dir/remote_walk：按表头字节列位置切片（LC_ALL=C），
// 兼容文件名中的空格与中文。
package engine

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// RawRow 一行清单：kind=F|D
type RawRow struct {
	Kind  string // "F" 或 "D"
	Name  string // 目录名不带尾部 /
	Size  string // 人性化大小，如 "275.53MB"；目录为 "-"
	Mtime string
	MD5   string
}

// isLSHeaderLine 表头行: "  #  FS ID  APP ID  文件大小  创建日期  修改日期  MD5…  文件(目录)"
func isLSHeaderLine(ln string) bool {
	trimmed := strings.TrimLeft(ln, " ")
	return strings.HasPrefix(trimmed, "#") && strings.Contains(ln, "FS ID") && strings.Contains(ln, "文件(目录)")
}

// hasLSHeader 输出是否包含 `ls -l` 表头。没有表头说明这次列举失败（BaiduPCS-Go
// 出错时退出码仍为 0，输出是错误文本），不能当成"空目录"——否则该子树的文件会被
// 判成源已删，镜像模式下还会被删掉本地副本。
func hasLSHeader(out string) bool {
	for _, ln := range strings.Split(out, "\n") {
		if isLSHeaderLine(ln) {
			return true
		}
	}
	return false
}

// ParseLSL 解析一次 `ls -l <dir>` 的输出（只解析该目录直接子项，不递归）。
//
// 注意：不能用表头字节列位切片——BaiduPCS-Go 的表格按“显示宽度”对齐，表头里的
// 中文列名（3 字节/字）与数据行（多为 ASCII）的字节列位不一致，长文件名还会把
// 列推宽。数据行的字段结构固定，按 token 解析才稳健：
//
//	<序号> <FSID> <APPID> <大小|-> <创建日期> <创建时间> <修改日期> <修改时间> [MD5(32hex)] <文件名…/>
//
// 文件名可含空格（取余量），目录名尾部带 /；个别云盘文件的文件名是历史遗留的
// 非 UTF-8 字节，按原始字节保留（队列持久化用 base64 旁路，见 FileEntry）。
func ParseLSL(out string) []RawRow {
	if !hasLSHeader(out) {
		return nil
	}
	var rows []RawRow
	ready := false
	for _, ln := range strings.Split(out, "\n") {
		trimmed := strings.TrimLeft(ln, " ")
		if !ready {
			if isLSHeaderLine(ln) {
				ready = true
			}
			continue
		}
		if strings.Contains(ln, "文件总数") || strings.HasPrefix(trimmed, "总:") || trimmed == "" || trimmed == "----" {
			continue
		}
		t := strings.Fields(ln)
		// 至少：序号 FSID APPID 大小 日期 时间 日期 时间 名称 = 9 个字段
		if len(t) < 9 || !isDigits(t[0]) || !isDigits(t[1]) || !isDigits(t[2]) {
			continue
		}
		if !isDate(t[4]) || !isTime(t[5]) || !isDate(t[6]) || !isTime(t[7]) {
			continue
		}
		name := strings.Join(t[8:], " ")
		md5, size := "", t[3]
		if size != "-" && isMD5(t[8]) && len(t) >= 10 {
			// 第 9 字段是 MD5（32 位 hex），其后才是文件名
			md5 = t[8]
			name = strings.Join(t[9:], " ")
		}
		if name == "" {
			continue
		}
		if strings.HasSuffix(name, "/") {
			rows = append(rows, RawRow{Kind: "D", Name: strings.TrimSuffix(name, "/")})
			continue
		}
		rows = append(rows, RawRow{Kind: "F", Name: name, Size: size,
			Mtime: t[6] + " " + t[7], MD5: md5})
	}
	return rows
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isDate(s string) bool {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	return isDigits(s[:4]) && isDigits(s[5:7]) && isDigits(s[8:])
}

func isTime(s string) bool {
	if len(s) != 8 || s[2] != ':' || s[5] != ':' {
		return false
	}
	return isDigits(s[:2]) && isDigits(s[3:5]) && isDigits(s[6:])
}

func isMD5(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Hum2Num "275.53MB" → 字节数（近似，同 v1.0 awk hum2num）；"-"/"" → 0
func Hum2Num(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" {
		return 0
	}
	f := 1.0
	switch {
	case strings.Contains(s, "TB"):
		f = 1024 * 1024 * 1024 * 1024
	case strings.Contains(s, "GB"):
		f = 1024 * 1024 * 1024
	case strings.Contains(s, "MB"):
		f = 1024 * 1024
	case strings.Contains(s, "KB"):
		f = 1024
	}
	num := ""
	for _, c := range s {
		if (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '+' || c == 'e' || c == 'E' {
			num += string(c)
		} else {
			break
		}
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	return int64(v * f)
}

// ManifestEntry 清单中的文件（相对任务根路径）
type ManifestEntry struct {
	Path  string
	SizeH string
	Size  int64
	Mtime string
	MD5   string
}

// Walker 递归列举远端目录。list(dir) 返回该目录直接子项（ParseLSL 的产物）。
type Walker struct {
	List func(dir string) ([]RawRow, error)
	// Failed 记录列举失败的子目录（根目录失败直接返回 error）。子树失败时清单
	// 必然不完整，调用方据此禁用镜像删除等破坏性动作。
	Failed []string
}

// Walk 深度优先展开 root，产出所有文件的相对路径清单
func (w *Walker) Walk(root string) ([]ManifestEntry, error) {
	var out []ManifestEntry
	var rec func(dir, prefix string, depth int) error
	rec = func(dir, prefix string, depth int) error {
		if depth > 20 {
			// 截断必须记为失败：深层文件缺席清单时 trusted=false，否则镜像模式
			// 会把本地深层文件当"源已删"删掉
			return fmt.Errorf("目录嵌套超过 20 层")
		}
		rows, err := w.List(dir)
		if err != nil {
			return fmt.Errorf("列举 %s 失败: %w", dir, err)
		}
		for _, r := range rows {
			if r.Kind == "D" {
				// 子目录列举失败只跳过该子树（同 v1.0 bash），但要记下来：
				// 清单缺了它，不能据此认为里面的文件已从分享源消失。
				if err := rec(dir+"/"+r.Name, prefix+r.Name+"/", depth+1); err != nil {
					w.Failed = append(w.Failed, dir+"/"+r.Name)
				}
				continue
			}
			out = append(out, ManifestEntry{
				Path: prefix + r.Name, SizeH: r.Size, Size: Hum2Num(r.Size),
				Mtime: r.Mtime, MD5: r.MD5,
			})
		}
		return nil
	}
	if err := rec(root, "", 0); err != nil {
		return nil, err
	}
	return out, nil
}

// ParseMtimeEpoch "2026-09-30 01:05:32" → 本地时区 Unix 秒；失败返回 0
func ParseMtimeEpoch(s string) int64 {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		return 0
	}
	return t.Unix()
}
