#!/bin/bash
# fakebpan.sh —— BaiduPCS-Go v4.0.2 仿真器（集成测试用）
# 以本地目录扮演网盘：FAKE_ROOT=网盘根，FAKE_SHARE_DIR=分享内容源。
# 输出格式（中文标记、ls -l 表头列位、\r 进度刷新）与真实 CLI 兼容。
#
# 环境变量:
#   FAKE_ROOT       网盘根目录（必填）
#   FAKE_SHARE_DIR  transfer 复制的源（必填）
#   FAKE_CWD_FILE   持久工作目录状态文件（必填）
#   FAKE_ORDER_FILE 下载完成顺序记录（必填）
#   FAKE_HITS_FILE  子命令调用记录（可选）
#   FAKE_STEPS      下载进度步数（默认 10）
#   FAKE_STEP_MS    每步毫秒（默认 100）
#   FAKE_FAIL_FLAG  该文件存在时，名字含 FAIL 的文件下载失败
set -u

FAKE_ROOT="${FAKE_ROOT:?}"
FAKE_SHARE_DIR="${FAKE_SHARE_DIR:?}"
FAKE_CWD_FILE="${FAKE_CWD_FILE:?}"
FAKE_ORDER_FILE="${FAKE_ORDER_FILE:?}"
STEPS="${FAKE_STEPS:-10}"
STEP_MS="${FAKE_STEP_MS:-100}"
STEP_SEC=$(awk -v ms="$STEP_MS" 'BEGIN{printf "%.3f", ms/1000}')

hit() { if [ -n "${FAKE_HITS_FILE:-}" ]; then echo "$1" >> "$FAKE_HITS_FILE"; fi; }
cwd() { if [ -f "$FAKE_CWD_FILE" ]; then cat "$FAKE_CWD_FILE"; else echo "/"; fi; }

hum() { # 字节数 → BaiduPCS-Go 人性化大小（2 位小数）
  awk -v b="$1" 'BEGIN{
    u="B"; v=b+0;
    if (v>=1024*1024*1024*1024) {u="TB"; v=v/1024/1024/1024/1024}
    else if (v>=1024*1024*1024) {u="GB"; v=v/1024/1024/1024}
    else if (v>=1024*1024) {u="MB"; v=v/1024/1024}
    else if (v>=1024) {u="KB"; v=v/1024}
    printf "%.2f%s", v, u}'
}

# ---- ls -l 输出生成（表头列位对齐，与真实 tabwriter 行为一致）----
HDR='  #        FS ID          APP ID     文件大小       创建日期             修改日期                MD5(可能不正确时,为空)                                                             文件(目录)  '

emit_row() { # $1=# $2=size("-"=目录) $3=创建时间 $4=修改时间 $5=md5 $6=name
  HDR="$HDR" awk -v idx="$1" -v sz="$2" -v ct="$3" -v mt="$4" -v md="$5" -v nm="$6" 'BEGIN{
    scol=index(ENVIRON["HDR"],"文件大小"); ccol=index(ENVIRON["HDR"],"创建日期");
    tcol=index(ENVIRON["HDR"],"修改日期"); mcol=index(ENVIRON["HDR"],"MD5");
    pcol=index(ENVIRON["HDR"],"文件(目录)");
    line=sprintf("  %d   100000            0", idx);
    while (length(line)<scol) line=line " "; line=line sz;   # 目录也写 "-"
    if (ct != "-") { while (length(line)<ccol) line=line " "; line=line ct }
    if (mt != "-") { while (length(line)<tcol) line=line " "; line=line mt }
    if (md != "") { while (length(line)<mcol) line=line " "; line=line md }
    while (length(line)<pcol) line=line " ";
    print line nm
  }'
}

do_ls() { # $1 = 网盘绝对路径
  local dir="$1" idx=0 name f sz mt md
  echo ""
  echo "当前目录: $dir"
  echo "----"
  echo "$HDR"
  # 目录在前、按名称排序，接近真实输出（解析器不依赖顺序）
  while IFS= read -r name; do
    [ -n "$name" ] || continue
    if [ -d "$dir/$name" ]; then
      emit_row "$idx" "-" "$(stat -c %y "$dir/$name" | cut -d. -f1)" "$(stat -c %y "$dir/$name" | cut -d. -f1)" "" "$name/"
    else
      f="$dir/$name"
      emit_row "$idx" "$(hum "$(stat -c %s "$f")")" \
        "$(stat -c %w "$f" 2>/dev/null | cut -d. -f1 | grep -v '^$' || stat -c %y "$f" | cut -d. -f1)" \
        "$(stat -c %y "$f" | cut -d. -f1)" \
        "$(md5sum "$f" 2>/dev/null | cut -d" " -f1)" "$name"
    fi
    idx=$((idx+1))
  done < <(cd "$dir" 2>/dev/null && find . -mindepth 1 -maxdepth 1 -printf '%f\n' | LC_ALL=C sort)
  echo "                     总: 0B                                                      文件总数: 0, 目录总数: 0  "
  echo "----"
}

do_transfer() {
  local dest rel f n
  dest="$FAKE_ROOT$(cwd)"
  mkdir -p "$dest"
  n=0
  # 只复制文件（目录按需创建）。cp -r 目录在目标已存在时会嵌套复制，必须避免
  while IFS= read -r f; do
    rel="${f#./}"
    mkdir -p "$dest/$(dirname "$rel")"
    cp -- "$FAKE_SHARE_DIR/$rel" "$dest/$rel"
    n=$((n+1))
  done < <(cd "$FAKE_SHARE_DIR" && find . -mindepth 1 -type f | LC_ALL=C sort)
  if [ "$n" -eq 0 ]; then echo "转存失败: 分享为空"; return 0; fi
  echo "成功, 保存了 $n 个文件 (其中包含 $n 个文件) 到 $dest"
}

do_download() { # 参数: <remote> --saveto <dir> [--ow]
  local remote="" saveto="" a
  while [ $# -gt 0 ]; do
    case "$1" in
      --saveto) saveto="$2"; shift 2 ;;
      --ow) shift ;;
      *) remote="$1"; shift ;;
    esac
  done
  local src="$FAKE_ROOT$remote"
  if [ ! -f "$src" ]; then
    echo "未匹配到路径: $remote"
    return 0
  fi
  local base total cur i
  base=$(basename "$remote")
  total=$(stat -c %s "$src")
  # 复刻真实工具对"远端路径不存在"的输出：退出码 0、无任何成败标记、不产生本地
  # 文件，只打"下载结束, 数据总量: 0B"（v4.0.2 实测，matchPathByShellPattern 不报错）
  if [ -n "${FAKE_D_NOOP_MATCH:-}" ] && [[ "$base" == *"$FAKE_D_NOOP_MATCH"* ]]; then
    echo "下载结束, 时间: 0s, 数据总量: 0B"
    return 0
  fi
  if [ -n "${FAKE_FAIL_FLAG:-}" ] && [ -e "$FAKE_FAIL_FLAG" ] && [[ "$base" == *FAIL* ]]; then
    echo "↓ $(hum $((total/4)))/$(hum "$total") 2.00MB/s"
    echo "以下文件下载失败:"
    echo " $remote"
    return 0
  fi
  trap 'echo; echo "[Notice] 已收到中断信号, 保存断点"; exit 0' INT TERM
  for i in $(seq 1 "$STEPS"); do
    cur=$(( total * i / STEPS ))
    printf '\r↓ %s/%s 2.00MB/s' "$(hum "$cur")" "$(hum "$total")"
    sleep "$STEP_SEC"
  done
  printf '\r↓ %s/%s 2.00MB/s\n' "$(hum "$total")" "$(hum "$total")"
  mkdir -p "$saveto"
  cp -- "$src" "$saveto/$base"
  echo "下载结束, 总大小: $(hum "$total")"
  echo "$remote" >> "$FAKE_ORDER_FILE"
  hit "d:$remote"
}

ls_dir_arg() { # 从 `ls -l DIR` 参数里取目录
  local dir="" a
  while [ $# -gt 0 ]; do
    case "$1" in
      -*) shift ;;
      *) dir="$1"; shift ;;
    esac
  done
  echo "$dir"
}

cmd="${1:-}"; shift || true
case "$cmd" in
  --version)
    echo "BaiduPCS-Go version v4.0.2-fake" ;;
  quota)
    hit "quota"
    echo "用户名: fake, 总空间: 2.104492TB, 已用空间: 822.359699GB, 比率: 38.160543%" ;;
  mkdir)
    hit "mkdir:$*"
    if mkdir -p "$FAKE_ROOT$1"; then echo "创建目录成功: $1"; else echo "创建目录失败"; fi ;;
  cd)
    hit "cd:$1"
    if [ -d "$FAKE_ROOT$1" ]; then echo "$1" > "$FAKE_CWD_FILE"; echo "切换工作目录: $1";
    else echo "目录不存在: $1"; fi ;;
  pwd)
    cwd ;;
  transfer)
    hit "transfer"
    do_transfer ;;
  ls)
    hit "ls:$(ls_dir_arg "$@")"
    # 复刻真实工具在风控/会话过期时的输出：退出码 0、输出错误文本（没有表头）
    if [ -n "${FAKE_LS_FAIL_MATCH:-}" ] && [[ "$(ls_dir_arg "$@")" == *"$FAKE_LS_FAIL_MATCH"* ]]; then
      echo "获取目录信息失败: 请求过于频繁, 请稍后再试"
      exit 0
    fi
    do_ls "$FAKE_ROOT$(ls_dir_arg "$@")" ;;
  d)
    do_download "$@" ;;
  rm)
    hit "rm:$*"
    rm -rf "$FAKE_ROOT$1" && echo "删除成功: $1" ;;
  *)
    echo "fakebpan: 未知命令 $cmd" >&2; exit 1 ;;
esac
