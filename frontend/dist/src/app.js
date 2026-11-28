/* bdpan-manager 前端逻辑（无框架；Wails 注入 window.go / window.runtime，浏览器预览时自动降级为 mock）
   布局：迅雷式下载管理器 —— 左侧导航 / 标签页过滤 / 任务列表行 / 底部状态栏 */
"use strict";

const $ = (s) => document.querySelector(s);
const $$ = (s) => document.querySelectorAll(s);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

/* ---------------- API 适配层 ---------------- */
function realAPI() {
  const a = window.go?.main?.App;
  if (!a) return null;
  return {
    getSettings: () => a.GetSettings(),
    saveSettings: (s) => a.SaveSettings(s),
    listTasks: () => a.ListTasks(),
    getSnapshot: () => a.GetSnapshot(),
    saveTask: (t) => a.SaveTask(t),
    deleteTask: (id) => a.DeleteTask(id),
    runTaskNow: (id) => a.RunTaskNow(id),
    stopTask: (id) => a.StopTask(id),
    getTaskLog: (id, n) => a.GetTaskLog(id, n),
    getTaskFiles: (id) => a.GetTaskFiles(id),
    taskCtl: (id, req) => a.TaskCtl(id, req),
    getJournal: (n) => a.GetJournal(n),
    getStatus: () => a.GetStatus(),
    getToolInfo: () => a.GetToolInfo(),
    locateBPCS: () => a.LocateBPCS(),
    installBPCS: () => a.InstallBPCS(),
    loginStatus: () => a.LoginStatus(),
    loginWithCookies: (c) => a.LoginWithCookies(c),
    toggleLinger: (on) => a.ToggleLinger(on),
    validateCalendar: (e) => a.ValidateCalendarBridge(e),
    importLegacy: () => a.ImportLegacy(),
    uninstall: (o) => a.Uninstall(o),
    openPath: (p) => a.OpenPath(p),
  };
}

/* 浏览器预览用 mock（Wails 环境下不生效） */
function mockAPI() {
  const now = () => new Date().toLocaleString("zh-CN", { hour12: false });
  const S = {
    version: "1.0.0 (mock)",
    bpcs_path: "~/.local/bin/BaiduPCS-Go", bpcs_version: "v4.0.2", bpcs_latest: "v4.0.2",
    logged_in: true, login_info: "用户名: demo***, 总空间: 2.4TB",
    linger: true, timer_scope: "user", legacy_detected: true, notify: true,
    tasks: [
      { id: "a1b2c3d4", name: "示例归档", share_url: "https://pan.baidu.com/s/example", local_dir: "/mnt/storage/bdpan-share-sync/sync-archive", staging_root: "/apps/share-sync", schedule: "*:0/30", overwrite_mode: "skip", delete_local: false, enabled: true, running: true, timer_enabled: "enabled", next_fire: "2026-09-28 21:32:26", last_result: "success", last_exit: "0", last_exit_time: "2026-09-28 20:10:11", phase: "downloading", phase_time: now(), phase_msg: "↓ odoo_19.0+e.20260921_all.deb 42%", speed: "812.5 KB/s", log_exists: true, has_queue: true, files_total: 9, files_done: 2, files_pending: 3, files_active: 1, files_failed: 1, bytes_total: 2448600000, bytes_done: 1200000000 },
      { id: "e5f6a7b8", name: "示例：纪录片合集", share_url: "https://pan.baidu.com/s/1demo?pwd=demo", local_dir: "/mnt/storage/bdpan-share-sync/docs", staging_root: "/apps/bdpan-sync", schedule: "*-*-* 18:00:00", overwrite_mode: "md5", delete_local: false, enabled: false, running: false, timer_enabled: "disabled", next_fire: "-", last_result: "success", last_exit: "0", last_exit_time: "-", phase: "", phase_msg: "", speed: "", log_exists: false },
      { id: "c9d0e1f2", name: "失败示例：旧资源备份", share_url: "https://pan.baidu.com/s/1fail?pwd=fail", local_dir: "/mnt/storage/bdpan-share-sync/fail", staging_root: "/apps/bdpan-sync", schedule: "hourly", overwrite_mode: "skip", delete_local: false, enabled: true, running: false, timer_enabled: "enabled", next_fire: "2026-09-28 21:00:00", last_result: "failed", last_exit: "1", last_exit_time: "2026-09-28 19:00:03", phase: "error", phase_time: "2026-09-28 19:00:03", phase_msg: "转存失败：分享链接已失效", speed: "", log_exists: true, has_queue: true, files_total: 12, files_done: 5, files_pending: 7, files_active: 0, files_failed: 3, bytes_total: 900000000, bytes_done: 300000000 },
    ],
  };
  return {
    getSettings: async () => ({ bpcs_path: S.bpcs_path, default_local_root: "/mnt/storage/bdpan-share-sync", log_dir: "~/.local/state/bdpan-manager/logs", default_schedule: "*:0/30", default_overwrite: "skip", default_delete_local: false, notify: true, timer_scope: "user", desktop_entry: false }),
    saveSettings: async (s) => { S.notify = s.notify; S.timer_scope = s.timer_scope; return true; },
    listTasks: async () => S.tasks,
    getSnapshot: async () => ({ gen: 0, tasks: S.tasks }),
    saveTask: async (t) => { if (!t.id) t.id = Math.random().toString(16).slice(2, 10); const i = S.tasks.findIndex((x) => x.id === t.id); if (i >= 0) S.tasks[i] = { ...S.tasks[i], ...t }; else S.tasks.push({ last_result: "-", last_exit: "-", last_exit_time: "-", timer_enabled: t.enabled ? "enabled" : "disabled", next_fire: t.enabled ? "即将" : "-", phase: "", phase_msg: "", speed: "", log_exists: false, ...t }); return t; },
    deleteTask: async (id) => { S.tasks = S.tasks.filter((t) => t.id !== id); return true; },
    runTaskNow: async () => true,
    stopTask: async () => true,
    getTaskLog: async (id, n) => { const t = S.tasks.find((x) => x.id === id); return ["[2026-09-28 20:46:53] ════ 任务 " + (t?.name ?? "?") + " 开始 (skip 模式) ════", "[2026-09-28 20:46:55] 转存成功 -> /apps/share-sync/run-20260928-204654", "[2026-09-28 20:47:01] 下载 /Odoo/deb/odoo_19.0+e.20260918_all.deb … 812.5 KB/s", "[2026-09-28 20:52:30] 下载完成，校验 MD5 通过", "…(mock 预览)"]; },
    getJournal: async (n) => ["(mock) journalctl --user -u 'bdpan-sync-*'"],
    getStatus: async () => ({ ...S, tasks_total: S.tasks.length, tasks_enabled: S.tasks.filter((t) => t.enabled).length, tasks_running: S.tasks.filter((t) => t.running).length }),
    getToolInfo: async () => ({ path: S.bpcs_path, version: S.bpcs_version, latest: S.bpcs_latest, ok: true }),
    locateBPCS: async () => ({ path: S.bpcs_path, version: S.bpcs_version, ok: true }),
    installBPCS: async () => S.bpcs_path,
    loginStatus: async () => ({ ok: S.logged_in, info: S.login_info }),
    loginWithCookies: async () => [true, "用户名: demo***"],
    toggleLinger: async (on) => [on, ""],
    validateCalendar: async () => null,
    importLegacy: async () => ({ id: "legacy01", name: "旧版导入任务" }),
    uninstall: async () => "已移除（mock）",
    openPath: async () => true,
    getTaskFiles: async (id) => mockFilesView(id),
    taskCtl: async (id, req) => mockTaskCtl(id, req),
  };
}

/* mock 文件列表（浏览器预览用，结构与后端 GetTaskFiles 一致） */
function mockFilesView() {
  const mk = (path, status, size, prog, prio) => ({
    path, status, progress: prog || 0, speed: status === "active" ? "2.50MB/s" : "",
    size, size_h: size > 1e6 ? (size / 1048576).toFixed(2) + "MB" : (size / 1024).toFixed(1) + "KB",
    prio: prio || 0, error: status === "failed" ? "下载失败" : "", selected: true,
  });
  const files = [
    { ...mk("Odoo/readme.md", "done", 4200, 1), mtime: "2026-09-20 10:00:00" },
    mk("Odoo/deb/odoo_19.0+e.20260920_all.deb", "done", 288931635, 1),
    mk("Odoo/deb/odoo_19.0+e.20260921_all.deb", "active", 288931635, 0.42),
    mk("Odoo/deb/odoo_19.0+e.20260922_all.deb", "pending", 288914145),
    mk("Odoo/rpm/odoo.rpm", "pending", 900000),
    mk("Odoo/rpm/旧包.rpm", "failed", 800000),
    mk("Odoo/video/教程 01.mp4", "pending", 5e8, 0, 1),
    mk("Odoo/video/教程 02.mp4", "filtered", 5e8),
    mk("Odoo/removed.txt", "removed", 100),
  ];
  const deselected = mockDeselected;
  // 树构建（与后端同构，简化版）
  const root = { name: "", path: "", is_dir: true, children: [], stats: null, selected: true, has_unselected: false };
  const nodes = { "": root };
  const nodeFor = (dir) => {
    if (nodes[dir]) return nodes[dir];
    const i = dir.lastIndexOf("/");
    const parent = nodeFor(i < 0 ? "" : dir.slice(0, i));
    const n = { name: dir.slice(i + 1), path: dir, is_dir: true, children: [], selected: true, has_unselected: false };
    parent.children.push(n);
    nodes[dir] = n;
    return n;
  };
  const covered = (p) => deselected.some((d) => d === p || p.startsWith(d + "/"));
  for (const f of files) {
    const i = f.path.lastIndexOf("/");
    const parent = nodeFor(i < 0 ? "" : f.path.slice(0, i));
    f.selected = !covered(f.path);
    parent.children.push({ name: f.path.slice(i + 1), path: f.path, is_dir: false, file: f, selected: f.selected });
  }
  const agg = (n) => {
    const st = { total: 0, done: 0, pending: 0, active: 0, failed: 0, filtered: 0, removed: 0, unselected: 0, bytes_total: 0, bytes_done: 0 };
    if (!n.is_dir) {
      const f = n.file;
      st.total = 1;
      if (f.status !== "removed" && f.status !== "filtered") st.bytes_total = f.size;
      st[f.status] = 1;
      if (f.status === "done") st.bytes_done = f.size;
      if (f.status === "pending" && !f.selected) st.unselected = 1;
      return st;
    }
    n.children.sort((a, b) => (a.is_dir === b.is_dir ? a.name.localeCompare(b.name) : a.is_dir ? -1 : 1));
    let allSel = n.children.length > 0;
    for (const c of n.children) {
      const cs = agg(c);
      for (const k in cs) st[k] += cs[k];
      if (c.has_unselected) allSel = false;
    }
    if (n.path && covered(n.path)) allSel = false;
    n.selected = allSel;
    n.has_unselected = !allSel;
    n.stats = st;
    return st;
  };
  agg(root);
  return {
    task_id: "a1b2c3d4", round: 5, updated_at: new Date().toLocaleString("zh-CN", { hour12: false }),
    tree: root, stats: root.stats, include_ext: mockIncExt, exclude_ext: [],
    has_queue: true, empty: false,
  };
}
let mockDeselected = [], mockIncExt = [];
async function mockTaskCtl(id, req) {
  if (req.op === "select") {
    const on = req.on;
    if (on) mockDeselected = mockDeselected.filter((d) => d !== req.path && !req.path.startsWith(d + "/"));
    else mockDeselected.push(req.path);
    return req.path + (on ? " 已勾选" : " 已取消勾选");
  }
  if (req.op === "filters") { mockIncExt = req.include || []; return "筛选已更新（mock）"; }
  if (req.op === "prioritize") return req.preempt ? "已插队（mock）" : "已排到队首（mock）";
  return "ok（mock）";
}
const api = realAPI() ?? mockAPI();
const isMock = !realAPI();
const runtime = window.runtime ?? {
  EventsOn: () => {},
  Quit: () => console.log("quit"),
};

/* ---------------- 工具函数 ---------------- */
function fmtBytes(n) {
  if (!n && n !== 0) return "-";
  if (n >= 1 << 30) return (n / (1 << 30)).toFixed(2) + "GB";
  if (n >= 1 << 20) return (n / (1 << 20)).toFixed(2) + "MB";
  if (n >= 1024) return (n / 1024).toFixed(1) + "KB";
  return n + "B";
}
/* 解析 BaiduPCS-Go 打印的速度字符串（"812.5 KB/s" / "2.50MB/s"）为字节每秒 */
function parseSpeed(s) {
  const m = /([\d.]+)\s*([KMGT]?i?B)\/s/i.exec(s || "");
  if (!m) return 0;
  const mult = { b: 1, kb: 1024, mb: 1024 ** 2, gb: 1024 ** 3, tb: 1024 ** 4 }[m[2].toLowerCase().replace("i", "")] ?? 1;
  return parseFloat(m[1]) * mult;
}
const schedPresets = { "*:0/30": "每 30 分钟", hourly: "每小时", "*-*-* 00/6:00:00": "每 6 小时", "*-*-* 18:00:00": "每天 18:00" };
function schedLabel(s) {
  if (schedPresets[s]) return schedPresets[s];
  let m = s && s.match(/^\*-\*-\* (\d+)\/(\d+):(\d+):/);
  if (m) return `每 ${+m[2]} 小时 · ${String(+m[1]).padStart(2, "0")}:${String(+m[3]).padStart(2, "0")} 起`;
  m = s && s.match(/^\*-\*-\* (\d+):(\d+):/);
  if (m) return `每天 ${String(+m[1]).padStart(2, "0")}:${String(+m[2]).padStart(2, "0")}`;
  return s ? `自定义 ${s}` : "-";
}

/* ---------- 自定义同步频次：间隔/起点选择器（编辑抽屉 t- / 设置页 s- 共用） ---------- */
const clampInt = (sel, lo, hi, dft) => {
  const el = $(sel);
  let v = parseInt(el.value, 10);
  if (Number.isNaN(v)) v = dft;
  v = Math.min(hi, Math.max(lo, v));
  if (String(el.value) !== String(v)) el.value = v;
  return v;
};
function composeCustomSched(p) {
  const n = clampInt(`#${p}-int-h`, 1, 24, 6);
  const h = clampInt(`#${p}-start-h`, 0, 23, 9);
  const m = clampInt(`#${p}-start-m`, 0, 59, 0);
  const p2 = (x) => String(x).padStart(2, "0");
  if (n >= 24) return `*-*-* ${p2(h)}:${p2(m)}:00`; // 每 24 小时 = 每天定点
  return `*-*-* ${p2(h)}/${n}:${p2(m)}:00`;          // 从 h 点起每 n 小时（不跨天回绕，与 systemd 语义一致）
}
function parseCustomSched(s) {
  let m = s && s.match(/^\*-\*-\* (\d+)\/(\d+):(\d+):/);
  if (m) return { step: +m[2], startH: +m[1], startM: +m[3] };
  m = s && s.match(/^\*-\*-\* (\d+):(\d+):/);
  if (m) return { step: 24, startH: +m[1], startM: +m[2] };
  return null;
}
function previewNextSync(p) {
  const n = clampInt(`#${p}-int-h`, 1, 24, 6);
  const h = clampInt(`#${p}-start-h`, 0, 23, 9);
  const m = clampInt(`#${p}-start-m`, 0, 59, 0);
  const now = new Date();
  let next = null;
  for (let hh = h; hh <= 23; hh += Math.max(n, 1)) { // n>=24 时只有 h 一个槽位
    const t = new Date(now.getFullYear(), now.getMonth(), now.getDate(), hh, m);
    if (t > now) { next = t; break; }
  }
  if (!next) next = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, h, m);
  const p2 = (x) => String(x).padStart(2, "0");
  $(`#${p}-sched-preview`).textContent =
    `下次同步：${p2(next.getMonth() + 1)}-${p2(next.getDate())} ${p2(next.getHours())}:${p2(next.getMinutes())}`;
  // 顺手校验组合出的表达式（后端）
  api.validateCalendar(composeCustomSched(p))
    .then(() => { $(`#${p}-cal-msg`).textContent = "✓ 表达式有效"; $(`#${p}-cal-msg`).style.color = "var(--ok)"; })
    .catch((e) => { $(`#${p}-cal-msg`).textContent = String(e).replace("非法 OnCalendar: ", "✗ "); $(`#${p}-cal-msg`).style.color = "var(--err)"; });
}
// 当前生效频次：预设按钮的值，或自定义选择器组合出的表达式
function currentSched(segSel, p) {
  const v = $(segSel + " button.active")?.dataset.v;
  if (v && v !== "custom") return v;
  return composeCustomSched(p);
}
// 把已有表达式回填进选择器（预设命中走预设，否则解析进自定义框）
function fillSchedPicker(segSel, p, sched) {
  const preset = Object.keys(schedPresets).includes(sched) ? sched : "custom";
  segSet(segSel, preset);
  $(`#${p}-sched-custom`).style.display = preset === "custom" ? "" : "none";
  $(`#${p}-cal-msg`).textContent = "";
  const cs = parseCustomSched(sched);
  if (cs) {
    $(`#${p}-int-h`).value = cs.step;
    $(`#${p}-start-h`).value = cs.startH;
    $(`#${p}-start-m`).value = cs.startM;
  } else if (preset === "custom") {
    $(`#${p}-int-h`).value = 6; $(`#${p}-start-h`).value = 9; $(`#${p}-start-m`).value = 0; // 无法解析的旧表达式给安全默认
  }
  if (preset === "custom") previewNextSync(p);
}
["t", "s"].forEach((p) => {
  [`${p}-int-h`, `${p}-start-h`, `${p}-start-m`].forEach((id) => {
    document.getElementById(id)?.addEventListener("input", () => previewNextSync(p));
  });
});

/* ---------------- Toast（10 秒倒计时） ---------------- */
function toast(kind, title, msg = "") {
  const el = document.createElement("div");
  el.className = "toast " + (kind || "");
  el.innerHTML = `<div class="t-title">${esc(title)}</div>${msg ? `<div class="t-msg">${esc(msg)}</div>` : ""}
    <span class="t-close">✕</span><div class="t-bar"></div>`;
  el.querySelector(".t-close").onclick = () => el.remove();
  $("#toasts").appendChild(el);
  setTimeout(() => el.remove(), 10200);
}

/* ---------------- 页面切换 ---------------- */
$$(".nav-item").forEach((btn) => {
  btn.onclick = () => {
    $$(".nav-item").forEach((b) => b.classList.remove("active"));
    btn.classList.add("active");
    $$(".page").forEach((p) => p.classList.remove("active"));
    $("#page-" + btn.dataset.page).classList.add("active");
    if (btn.dataset.page === "system") renderSystem();
  };
});

/* ---------------- 下载中心：标签页过滤 + 搜索 ---------------- */
let tasks = [];
let curFilter = "all", curSearch = "";
const isFailed = (t) => t.phase === "error" || t.last_result === "failed";

function taskMatches(t) {
  if (curFilter === "running" && !t.running) return false;
  if (curFilter === "enabled" && !t.enabled) return false;
  if (curFilter === "disabled" && t.enabled) return false;
  if (curFilter === "failed" && !isFailed(t)) return false;
  if (curSearch) {
    const q = curSearch.toLowerCase();
    return [t.name, t.share_url, t.local_dir].some((s) => (s || "").toLowerCase().includes(q));
  }
  return true;
}

function renderTabs() {
  const n = {
    all: tasks.length,
    running: tasks.filter((t) => t.running).length,
    enabled: tasks.filter((t) => t.enabled).length,
    disabled: tasks.filter((t) => !t.enabled).length,
    failed: tasks.filter(isFailed).length,
  };
  for (const k in n) $("#cnt-" + k).textContent = n[k];
}

$("#task-tabs").addEventListener("click", (e) => {
  const b = e.target.closest(".tab");
  if (!b) return;
  curFilter = b.dataset.f;
  $$("#task-tabs .tab").forEach((x) => x.classList.toggle("active", x === b));
  renderTasks();
});
$("#task-search").oninput = (e) => { curSearch = e.target.value.trim(); renderTasks(); };

/* ---------------- 任务列表行 ---------------- */
const phaseText = { start: "同步中", transfer_ok: "下载中", end: "已完成", error: "失败", skipped: "跳过本轮", downloading: "下载中", refreshing: "刷新清单", paused: "已暂停" };

const ICONS = {
  down: '<svg viewBox="0 0 24 24" width="19" height="19"><path d="M12 4v11m0 0 5-5m-5 5-5-5" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/><path d="M5 19.5h14" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/></svg>',
  check: '<svg viewBox="0 0 24 24" width="19" height="19"><path d="M20 12a8 8 0 1 1-8-8" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/><path d="m8.5 12 2.6 2.6L16 9.8" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  clock: '<svg viewBox="0 0 24 24" width="19" height="19"><circle cx="12" cy="12" r="8" fill="none" stroke="currentColor" stroke-width="2"/><path d="M12 8v4l3 2" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  pause: '<svg viewBox="0 0 24 24" width="19" height="19"><path d="M9 6v12M15 6v12" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"/></svg>',
  err: '<svg viewBox="0 0 24 24" width="19" height="19"><path d="M12 4 2.7 20h18.6L12 4Zm0 6v4m0 3v.5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>',
};
function statusIcon(t) {
  if (t.running) return ICONS.down;
  if (isFailed(t)) return ICONS.err;
  if (t.timer_enabled === "misconfigured") return ICONS.err;
  if (!t.enabled) return ICONS.pause;
  return ICONS.clock;
}
function statusCls(t) {
  if (t.running) return "";
  if (isFailed(t) || t.timer_enabled === "misconfigured") return "st-err";
  if (!t.enabled) return "st-off";
  return "st-ok";
}

function modeLabel(m) {
  return { skip: "按名跳过", md5: "MD5 对比", size: "大小对比", mtime: "远端较新", overwrite: "全量覆盖" }[m] || m;
}
const modeDesc = {
  skip: "本地已有同名文件直接跳过；中断文件自动续传。最快，适合归档。",
  md5: "对比网盘与本地文件的 MD5，内容不一致才重新下载。最精确，每轮会重读本地文件。",
  size: "对比文件大小（网盘返回约值，±0.5% 容差），大小变了才覆盖。",
  mtime: "网盘修改时间比本地新时覆盖（精确到秒）。",
  overwrite: "每轮全量覆盖重下，最耗时。",
};

/* 行右侧/下方的摘要信息（队列进度、频次、下次触发、上次结果） */
function metaHTML(t) {
  const parts = [];
  if (t.has_queue && t.files_total) {
    parts.push(`${fmtBytes(t.bytes_done)} / ${fmtBytes(t.bytes_total)}`);
    parts.push(`文件 ${t.files_done}/${t.files_total}`);
    if (t.files_active) parts.push(`<span class="m-run">传输 ${t.files_active}</span>`);
    if (t.files_failed) parts.push(`<span class="m-err">失败 ${t.files_failed}</span>`);
  }
  if (t.running) parts.push('<span class="m-run">同步中…</span>');
  parts.push(esc(schedLabel(t.schedule)));
  if (!t.running && t.enabled && t.next_fire && t.next_fire !== "-") parts.push(`下次触发 ${esc(t.next_fire)}`);
  if (t.running) {
    /* 运行中不重复显示上次时间 */
  } else if (t.phase === "error" || t.last_result === "failed") {
    parts.push(`<span class="m-err">上次失败${t.phase_msg ? "：" + esc(String(t.phase_msg).slice(0, 42)) : ""}</span>`);
  } else if (t.phase === "end" && t.phase_time) {
    parts.push(`上次完成 ${esc(t.phase_time)}`);
  } else if (t.last_result === "success" && t.last_exit_time && t.last_exit_time !== "-") {
    parts.push(`上次完成 ${esc(t.last_exit_time)}`);
  }
  if (t.timer_enabled === "misconfigured") parts.push('<span class="m-err">timer 异常</span>');
  return parts.join('<span style="opacity:.35"> · </span>');
}

function rowHTML(t) {
  const hasProg = t.has_queue && t.files_total > 0;
  const pct = hasProg && t.bytes_total > 0 ? Math.min(100, (t.bytes_done / t.bytes_total) * 100) : 0;
  const chips = [
    `<button class="chip ${t.enabled ? "g" : ""}" data-act="toggle" title="点击启用/停用定时">${t.enabled ? "已启用" : "已停用"}</button>`,
    `<span class="chip b" title="${esc(modeDesc[t.overwrite_mode] ?? "")}">${esc(modeLabel(t.overwrite_mode))}</span>`,
    t.delete_local ? '<span class="chip r">镜像清理</span>' : "",
    t.timer_enabled === "enabled" ? "" : t.timer_enabled === "misconfigured" ? '<span class="chip y">timer 异常</span>' : "",
    t.include_ext?.length ? `<span class="chip b">仅 ${esc(t.include_ext.join(","))}</span>` : "",
    t.exclude_ext?.length ? `<span class="chip y">除 ${esc(t.exclude_ext.join(","))}</span>` : "",
  ].filter(Boolean).join("");
  const prog = hasProg ? `
      <div class="t-prog">
        <div class="progress"><div class="bar" style="width:${pct.toFixed(1)}%"></div></div>
        <span class="t-pct">${pct.toFixed(0)}%</span>
        ${t.running && t.speed ? `<span class="t-speed">⇣ ${esc(t.speed)}</span>` : ""}
      </div>` : "";
  return `
    <div class="t-status ${statusCls(t)}">${statusIcon(t)}</div>
    <div class="t-body" data-dbl="files">
      <div class="t-line1">
        <span class="t-name" title="${esc(t.name)}">${esc(t.name)}</span>
        ${chips}
      </div>
      <div class="t-url">
        <span title="${esc(t.share_url)}">${esc(t.share_url)}</span>
        <button class="icon-btn" data-act="copy" title="复制分享链接">⧉</button>
        <button class="icon-btn" data-act="open" title="打开本地目录">📂</button>
      </div>
      ${prog}
      <div class="t-meta">${metaHTML(t)}</div>
    </div>
    <div class="t-actions">
      <div class="ta-main">
        ${t.running
          ? `<button class="btn ghost sm" data-act="stop" title="停止本次同步">⏸ 停止</button><button class="btn ghost sm" data-act="log">查看日志</button>`
          : `<button class="btn primary sm" data-act="run">▶ 立即同步</button>`}
      </div>
      <div class="ta-more">
        <button class="mini-btn" data-act="files">文件</button>
        <button class="mini-btn" data-act="edit">编辑</button>
        <button class="mini-btn danger" data-act="del">删除</button>
      </div>
    </div>`;
}

/* 增量渲染：按任务 ID 复用行节点，签名没变的行完全不动（保住悬停态/焦点/动画），
   只重建内容真正变化的行 —— 替代旧版"每 2s 整表拆了重盖"的网页式卡顿根源 */
const rowEls = new Map(); // task id -> { el, sig, order }
function bindRow(el, t) {
  const live = () => tasks.find((x) => x.id === t.id) || t;
  el.querySelector('[data-act=run]')?.addEventListener("click", () => actRun(live()));
  el.querySelector('[data-act=stop]')?.addEventListener("click", () => actStop(live()));
  el.querySelector('[data-act=log]')?.addEventListener("click", () => openLog(live()));
  el.querySelector('[data-act=files]')?.addEventListener("click", () => openFiles(live()));
  el.querySelector('[data-act=edit]')?.addEventListener("click", () => openDrawer(live()));
  el.querySelector('[data-act=copy]')?.addEventListener("click", (e) => {
    e.stopPropagation();
    navigator.clipboard?.writeText(live().share_url);
    toast("", "已复制分享链接");
  });
  el.querySelector('[data-act=open]')?.addEventListener("click", (e) => { e.stopPropagation(); api.openPath(live().local_dir); });
  el.querySelector('[data-act=del]')?.addEventListener("click", () => confirmDelete(live()));
  el.querySelector('[data-act=toggle]')?.addEventListener("click", () => actToggle(live()));
  el.querySelector('[data-dbl=files]')?.addEventListener("dblclick", () => openFiles(live()));
}
function renderTasks() {
  renderTabs();
  const list = $("#task-list");
  const filtered = tasks.filter(taskMatches);
  const empty = $("#task-empty");
  if (!filtered.length) {
    list.style.display = "none";
    empty.style.display = "";
    for (const [, e] of rowEls) e.el.remove();
    rowEls.clear();
    list.dataset.order = "";
    const noTaskAtAll = tasks.length === 0;
    $("#empty-title").textContent = noTaskAtAll ? "还没有同步任务" : "没有符合条件的任务";
    $("#empty-text").textContent = noTaskAtAll
      ? "点击右上角「新建任务」，粘贴一个百度网盘分享链接即可开始定时增量同步。"
      : "当前标签页或搜索条件下没有任务，可清除筛选查看全部。";
    $("#btn-empty-add").textContent = noTaskAtAll ? "创建第一个任务" : "清除筛选";
    return;
  }
  list.style.display = "";
  empty.style.display = "none";
  const seen = new Set();
  const order = filtered.map((t) => t.id).join(",");
  for (const t of filtered) {
    seen.add(t.id);
    let entry = rowEls.get(t.id);
    if (!entry) {
      const el = document.createElement("div");
      el.dataset.id = t.id;
      el.innerHTML = rowHTML(t);
      bindRow(el, t);
      entry = { el, sig: null, inList: false };
      rowEls.set(t.id, entry);
    }
    const sig = JSON.stringify(t);
    if (entry.sig !== sig) { // 只有内容真变了的行才重建 DOM
      entry.el.innerHTML = rowHTML(t);
      bindRow(entry.el, t);
      entry.sig = sig;
    }
    entry.el.className = "trow" + (t.running ? " running" : "");
  }
  for (const [id, e] of rowEls) {
    if (!seen.has(id)) { e.el.remove(); rowEls.delete(id); }
  }
  // 顺序变了才搬节点（appendChild 会打断 :hover，顺序没变时一个都不动）
  if (list.dataset.order !== order) {
    list.dataset.order = order;
    const frag = document.createDocumentFragment();
    for (const t of filtered) frag.appendChild(rowEls.get(t.id).el);
    list.appendChild(frag);
  }
}

async function actRun(t) {
  toast("ok", "已触发同步", t.name + " · 正在启动"); // 乐观反馈：不等后端往返
  try {
    await api.runTaskNow(t.id);
  } catch (e) { toast("err", "触发失败", String(e)); }
  refresh();
}
async function actStop(t) {
  toast("", "已停止同步", t.name); // 乐观反馈
  try {
    await api.stopTask(t.id);
  } catch (e) { toast("err", "停止失败", String(e)); }
  refresh();
}
async function actToggle(t) {
  t.enabled = !t.enabled;
  try {
    await api.saveTask(t);
    toast("ok", t.enabled ? "已启用定时" : "已停用定时", t.name);
  } catch (e) { toast("err", "操作失败", String(e)); t.enabled = !t.enabled; }
  refresh();
}
function confirmDelete(t) {
  confirmModal({
    title: "删除任务？",
    text: `将移除「${t.name}」的 systemd 服务与脚本。\n本地归档数据与日志文件会保留：\n${t.local_dir}`,
    okText: "删除任务",
    onOk: async () => {
      await api.deleteTask(t.id);
      tasks = tasks.filter((x) => x.id !== t.id); // 乐观移除，不等快照
      toast("ok", "任务已删除", t.name);
      refresh();
    },
  });
}

/* ---------------- 任务编辑抽屉 ---------------- */
function segBind(sel, onPick) {
  $$(sel + " button").forEach((b) => {
    b.onclick = () => {
      $$(sel + " button").forEach((x) => x.classList.remove("active"));
      b.classList.add("active");
      onPick?.(b.dataset.v);
    };
  });
}
function segSet(sel, v) {
  $$(sel + " button").forEach((x) => x.classList.toggle("active", x.dataset.v === v));
}
segBind("#t-seg-overwrite", (v) => { $("#t-overwrite-desc").textContent = modeDesc[v] ?? ""; });
segBind("#t-seg-schedule", (v) => {
  if (v === "custom") {
    $("#t-sched-custom").style.display = "";
    $("#t-int-h").focus();
    previewNextSync("t");
  } else {
    $("#t-sched-custom").style.display = "none";
    $("#t-cal-msg").textContent = "";
  }
});

let settingsCache = null;
function openDrawer(t) {
  const isNew = !t;
  $("#drawer-title").textContent = isNew ? "新建任务" : "编辑任务";
  $("#t-id").value = t?.id ?? "";
  $("#t-name").value = t?.name ?? "";
  $("#t-url").value = t?.share_url ?? "";
  $("#t-local").value = t?.local_dir ?? settingsCache?.default_local_root ?? "";
  $("#t-staging").value = t?.staging_root ?? "/apps/bdpan-sync";
  $("#t-delete-local").checked = t ? t.delete_local : (settingsCache?.default_delete_local ?? false);
  $("#t-enabled").checked = t ? t.enabled : true;
  $("#t-msg").textContent = "";
  const sched = t?.schedule ?? settingsCache?.default_schedule ?? "*:0/30";
  fillSchedPicker("#t-seg-schedule", "t", sched);
  const mode = t?.overwrite_mode ?? settingsCache?.default_overwrite ?? "skip";
  segSet("#t-seg-overwrite", mode);
  $("#t-overwrite-desc").textContent = modeDesc[mode] ?? "";
  $("#drawer-mask").style.display = "block";
  requestAnimationFrame(() => $("#task-drawer").classList.add("open"));
}
function closeDrawer() {
  $("#task-drawer").classList.remove("open");
  setTimeout(() => { $("#drawer-mask").style.display = "none"; }, 240);
}
$("#drawer-close").onclick = closeDrawer;
$("#t-cancel").onclick = closeDrawer;
$("#drawer-mask").onclick = closeDrawer;
$("#btn-add-task").onclick = () => openDrawer(null);
$("#btn-empty-add").onclick = () => {
  if (tasks.length === 0) openDrawer(null);
  else { curFilter = "all"; curSearch = ""; $("#task-search").value = ""; $$("#task-tabs .tab").forEach((x) => x.classList.toggle("active", x.dataset.f === "all")); renderTasks(); }
};
$("#t-copy-url").onclick = () => { navigator.clipboard?.writeText($("#t-url").value); toast("", "已复制"); };
$("#t-save").onclick = async () => {
  const t = {
    id: $("#t-id").value, name: $("#t-name").value, share_url: $("#t-url").value,
    local_dir: $("#t-local").value, staging_root: $("#t-staging").value,
    schedule: currentSched("#t-seg-schedule", "t"),
    overwrite_mode: $("#t-seg-overwrite button.active")?.dataset.v ?? "skip",
    delete_local: $("#t-delete-local").checked, enabled: $("#t-enabled").checked,
    log_file: tasks.find((x) => x.id === $("#t-id").value)?.log_file ?? "",
  };
  try {
    await api.saveTask(t);
    toast("ok", "任务已保存", t.name + (t.enabled ? " · 定时已启用" : " · 已停用"));
    closeDrawer(); refresh();
  } catch (e) { $("#t-msg").textContent = String(e); $("#t-msg").style.color = "var(--err)"; }
};

/* ---------------- 日志抽屉 ---------------- */
let logTaskId = null, logTimer = null;
function openLog(t) {
  logTaskId = t.id;
  $("#log-task-name").textContent = "日志 · " + t.name;
  const sp = $("#log-speed");
  if (t.running && t.speed) { sp.style.display = ""; sp.textContent = "⇣ " + t.speed; } else sp.style.display = "none";
  $("#log-drawer").classList.add("open");
  loadLog();
  clearInterval(logTimer);
  logTimer = setInterval(loadLog, 1500);
  $("#log-close").onclick = () => {
    $("#log-drawer").classList.remove("open");
    clearInterval(logTimer);
  };
}
$("#log-rerun").onclick = () => { const t = tasks.find((x) => x.id === logTaskId); if (t) actRun(t); };
async function loadLog() {
  if (!logTaskId) return;
  const lines = await api.getTaskLog(logTaskId, 400);
  const el = $("#log-content");
  const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 60;
  el.textContent = lines.join("\n");
  if ($("#log-autoscroll").checked && atBottom) el.scrollTop = el.scrollHeight;
}

/* ---------------- 文件列表抽屉（下载队列管理） ---------------- */
let filesTaskId = null, filesTimer = null, filesView = null, filesSel = new Set(), filesSearch = "";
let filesExpanded = new Set(); let filesAutoExpand = true; // 首次加载自动展开前两层

function openFiles(t) {
  filesTaskId = t.id;
  filesSel = new Set();
  filesExpanded = new Set();
  filesAutoExpand = true;
  filesViewSig = ""; // 切换任务强制重渲染
  $("#files-title").textContent = "文件 · " + t.name;
  $("#files-search").value = filesSearch;
  $("#files-msg").textContent = "";
  $("#files-drawer").classList.add("open");
  loadFiles();
  clearInterval(filesTimer);
  filesTimer = setInterval(loadFiles, 2000);
}

/* 首次加载把前两层目录展开（后续新增目录保持折叠，用户可手动展开） */
function autoExpandTree(node) {
  const walk = (n, depth) => {
    if (!n.is_dir || depth >= 2) return;
    for (const c of n.children || []) {
      if (c.is_dir) {
        filesExpanded.add(c.path);
        walk(c, depth + 1);
      }
    }
  };
  walk(node, 0);
}
function closeFiles() {
  $("#files-drawer").classList.remove("open");
  clearInterval(filesTimer);
}
$("#files-close").onclick = closeFiles;
$("#files-search").oninput = (e) => { filesSearch = e.target.value.trim().toLowerCase(); renderFilesTree(); };
$("#files-sync-now").onclick = async () => {
  try {
    await api.runTaskNow(filesTaskId);
    filesMsg("已触发同步");
  } catch (e) {
    filesMsg("触发失败: " + e);
  }
};

function filesMsg(msg) { $("#files-msg").textContent = msg; setTimeout(() => { if ($("#files-msg").textContent === msg) $("#files-msg").textContent = ""; }, 6000); }

let filesViewSig = "";
async function loadFiles() {
  if (!filesTaskId) return;
  const v = await api.getTaskFiles(filesTaskId);
  const sig = JSON.stringify(v);
  if (sig === filesViewSig && filesView) return; // 数据没变：不重建整棵树
  filesViewSig = sig;
  filesView = v;
  if (filesAutoExpand && v.tree) {
    autoExpandTree(v.tree);
    filesAutoExpand = false;
  }
  // 只在用户没在输入时回填：否则 2 秒轮询会把正在敲的筛选条件清掉
  const incEl = $("#files-inc"), excEl = $("#files-exc");
  if (document.activeElement !== incEl) incEl.value = (v.include_ext || []).join(",");
  if (document.activeElement !== excEl) excEl.value = (v.exclude_ext || []).join(",");
  renderFilesSummary(v);
  renderFilesTree();
}

function renderFilesSummary(v) {
  const s = v.stats || { total: 0 };
  const pct = s.bytes_total > 0 ? Math.min(100, (s.bytes_done / s.bytes_total) * 100) : 0;
  $("#files-bar").style.width = pct.toFixed(1) + "%";
  $("#files-round").textContent = v.empty ? "无清单" : `第 ${v.round} 轮`;
  $("#files-updated").textContent = v.updated_at ? "更新于 " + v.updated_at : "";
  const chips = [];
  chips.push(`<span class="chip g">✓ 完成 ${s.done}</span>`);
  if (s.active) chips.push(`<span class="chip b">⇣ 传输中 ${s.active}</span>`);
  if (s.pending) chips.push(`<span class="chip">· 待同步 ${s.pending}</span>`);
  if (s.failed) chips.push(`<span class="chip r">✗ 失败 ${s.failed}</span>`);
  if (s.filtered) chips.push(`<span class="chip y">⊘ 过滤 ${s.filtered}</span>`);
  if (s.removed) chips.push(`<span class="chip">⊘ 源已删 ${s.removed}</span>`);
  if (s.unselected) chips.push(`<span class="chip y">☐ 未勾选 ${s.unselected}</span>`);
  chips.push(`<span class="chip">${fmtBytes(s.bytes_done)} / ${fmtBytes(s.bytes_total)} · ${pct.toFixed(0)}%</span>`);
  $("#files-chips").innerHTML = chips.join("");
}

const fileStatusHTML = (f) => {
  switch (f.status) {
    case "done": return '<span class="fs-done">✓ 完成</span>';
    case "active": return `<span class="fs-active">⇣ ${(f.progress * 100).toFixed(0)}%${f.speed ? " " + f.speed : ""}</span>`;
    case "failed": return `<span class="fs-failed" title="${esc(f.error)}">✗ ${esc((f.error || "失败").slice(0, 24))}</span>`;
    case "filtered": return '<span class="fs-dim">⊘ 已过滤</span>';
    case "removed": return '<span class="fs-dim">⊘ 源已删</span>';
    default: return '<span class="fs-dim">· 等待</span>';
  }
};

function renderFilesTree() {
  const box = $("#files-tree");
  if (!filesView || filesView.empty) {
    box.innerHTML = '<div class="files-empty">尚无文件清单：点「⟳ 刷新同步源」转存分享生成清单，或「立即同步」跑一轮</div>';
    return;
  }
  box.innerHTML = "";
  const frag = document.createDocumentFragment();
  renderNode(filesView.tree, 0, frag);
  box.appendChild(frag);
}

function matchSearch(node) {
  if (!filesSearch) return true;
  if (!node.is_dir) return node.name.toLowerCase().includes(filesSearch);
  // 目录：任一后代命中即显示（渲染时子文件仍会单独过滤）
  let hit = node.name.toLowerCase().includes(filesSearch);
  if (!hit) {
    const stack = [...(node.children || [])];
    while (stack.length) {
      const c = stack.pop();
      if (c.name.toLowerCase().includes(filesSearch)) return true;
      if (c.children) stack.push(...c.children);
    }
  }
  return hit;
}

function renderNode(node, depth, frag) {
  for (const c of node.children || []) {
    if (!matchSearch(c)) continue;
    const row = document.createElement("div");
    row.className = "frow" + (filesSel.has(c.path) ? " sel" : "");
    row.style.paddingLeft = (depth * 18 + 8) + "px";
    if (c.is_dir) {
      const exp = filesExpanded.has(c.path);
      const s = c.stats || {};
      const pct = s.bytes_total > 0 ? (s.bytes_done / s.bytes_total) * 100 : 0;
      const box = filesSel.has(c.path) ? "☑" : "☐";
      row.innerHTML = `
        <button class="tri" data-act="exp">${exp ? "▾" : "▸"}</button>
        <button class="fcheck" data-act="sel" title="选中/取消选中（作用于整棵子树）">${box}</button>
        <span class="ficon">📁</span>
        <span class="fname" title="${esc(c.path)}">${esc(c.name)}</span>
        <span class="fbar"><span style="width:${pct.toFixed(1)}%"></span></span>
        <span class="fcount">${s.done}/${s.total} · ${pct.toFixed(0)}%</span>
        ${s.active ? '<span class="fs-active">⇣' + s.active + "</span>" : ""}
        ${s.failed ? '<span class="fs-failed">✗' + s.failed + "</span>" : ""}
        ${s.unselected ? '<span class="fs-excluded">排除 ' + s.unselected + "</span>" : ""}`;
      row.querySelector('[data-act=exp]').onclick = (e) => {
        e.stopPropagation();
        filesExpanded.has(c.path) ? filesExpanded.delete(c.path) : filesExpanded.add(c.path);
        renderFilesTree();
      };
      row.querySelector('[data-act=sel]').onclick = (e) => {
        e.stopPropagation();
        filesSel.has(c.path) ? filesSel.delete(c.path) : filesSel.add(c.path);
        renderFilesTree();
      };
      row.onclick = (e) => selRow(e, c.path);
      frag.appendChild(row);
      if (exp) renderNode(c, depth + 1, frag);
    } else {
      const f = c.file || {};
      const pct = f.status === "active" ? (f.progress || 0) * 100 : f.status === "done" ? 100 : 0;
      row.innerHTML = `
        <button class="fcheck" data-act="sel" title="选中/取消选中（操作目标）">${filesSel.has(c.path) ? "☑" : "☐"}</button>
        <span class="ficon">📄</span>
        <span class="fname" title="${esc(c.path)}">${esc(c.name)}</span>
        <span class="fbar"><span style="width:${pct.toFixed(1)}%"></span></span>
        <span class="fsize">${esc(f.size_h || fmtBytes(f.size))}</span>
        ${fileStatusHTML(f)}
        ${c.selected ? "" : '<span class="fs-excluded" title="该文件不参与同步（不会下载；已完成文件保留）">已排除</span>'}
        ${f.prio ? '<span class="fprio">⭐</span>' : ""}`;
      row.querySelector('[data-act=sel]').onclick = (e) => {
        e.stopPropagation();
        filesSel.has(c.path) ? filesSel.delete(c.path) : filesSel.add(c.path);
        renderFilesTree();
      };
      row.onclick = (e) => selRow(e, c.path);
      frag.appendChild(row);
    }
  }
}

/* 行选择（Ctrl/Cmd 多选；目录行选中=作用于整棵子树） */
function selRow(e, path) {
  if (e && (e.ctrlKey || e.metaKey)) {
    filesSel.has(path) ? filesSel.delete(path) : filesSel.add(path);
  } else {
    filesSel = new Set([path]);
  }
  renderFilesTree();
}

/* 选中路径展开成文件路径（目录→后代文件） */
function selFilePaths() {
  const out = new Set();
  const addUnder = (node) => {
    if (!node) return;
    if (!node.is_dir) { out.add(node.path); return; }
    for (const c of node.children || []) addUnder(c);
  };
  const find = (n, path) => {
    if (n.path === path) return n;
    for (const c of n.children || []) { const r = find(c, path); if (r) return r; }
    return null;
  };
  for (const p of filesSel) addUnder(find(filesView.tree, p));
  return [...out];
}

async function filesCtl(req, okMsg) {
  try {
    const msg = await api.taskCtl(filesTaskId, req);
    filesMsg(msg || okMsg);
  } catch (e) { filesMsg("✗ " + e); }
  loadFiles();
  refresh();
}
$("#files-refresh").onclick = () => filesCtl({ op: "refresh" });
$("#files-prio").onclick = async () => {
  const paths = selFilePaths();
  if (!paths.length) return filesMsg("先勾选（行首方框）要优先的文件/目录");
  await filesCtl({ op: "prioritize", paths });
};
$("#files-preempt").onclick = async () => {
  const paths = selFilePaths();
  if (!paths.length) return filesMsg("先勾选（行首方框）要马上同步的文件/目录");
  await filesCtl({ op: "prioritize", paths, preempt: true });
};
$("#files-unprio").onclick = async () => {
  const paths = selFilePaths();
  if (!paths.length) return filesMsg("先勾选（行首方框）要取消优先的文件/目录");
  await filesCtl({ op: "unprio", paths });
};
$("#files-retry").onclick = () => filesCtl({ op: "retry" });
$("#files-check-on").onclick = async () => {
  if (!filesSel.size) return filesMsg("先勾选（行首方框）要参与同步的文件/目录");
  for (const p of filesSel) await api.taskCtl(filesTaskId, { op: "select", path: p, on: true }).catch(() => {});
  filesMsg("已把选中项设为参与同步"); loadFiles();
};
$("#files-check-off").onclick = async () => {
  if (!filesSel.size) return filesMsg("先勾选（行首方框）要排除的文件/目录");
  for (const p of filesSel) await api.taskCtl(filesTaskId, { op: "select", path: p, on: false }).catch(() => {});
  filesMsg("已把选中项设为不参与同步"); loadFiles();
};
$("#files-filter-apply").onclick = () => {
  const inc = $("#files-inc").value.split(",").map((s) => s.trim()).filter(Boolean);
  const exc = $("#files-exc").value.split(",").map((s) => s.trim()).filter(Boolean);
  filesCtl({ op: "filters", include: inc, exclude: exc });
};
$("#files-filter-clear").onclick = () => { $("#files-inc").value = ""; $("#files-exc").value = ""; filesCtl({ op: "filters", include: [], exclude: [] }); };

/* ---------------- 通用确认弹窗 ---------------- */
let modalOk = null;
function confirmModal({ title, text, okText = "确认", checks = [], onOk }) {
  $("#modal-title").textContent = title;
  $("#modal-text").textContent = text;
  $("#modal-ok").textContent = okText;
  const box = $("#modal-checks");
  box.innerHTML = "";
  const states = [];
  checks.forEach((c) => {
    const label = document.createElement("label");
    const cb = document.createElement("input");
    cb.type = "checkbox"; cb.checked = c.checked ?? false;
    cb.onchange = () => states[idx] = cb.checked;
    const idx = states.push(cb.checked) - 1;
    label.appendChild(cb);
    label.appendChild(document.createTextNode(c.label));
    box.appendChild(label);
  });
  modalOk = async () => { $("#modal-mask").style.display = "none"; await onOk?.(states); };
  $("#modal-mask").style.display = "block";
}
$("#modal-cancel").onclick = () => ($("#modal-mask").style.display = "none");
$("#modal-ok").onclick = () => modalOk?.();

/* ---------------- 设置页 ---------------- */
function segSetSave(sel, key) {
  segBind(sel, (v) => { settingsCache[key] = v; });
}
async function fillSettings() {
  settingsCache = await api.getSettings();
  $("#in-bpcs-path").value = settingsCache.bpcs_path ?? "";
  $("#in-default-local").value = settingsCache.default_local_root ?? "";
  $("#in-logdir").value = settingsCache.log_dir ?? "";
  $("#in-notify").checked = !!settingsCache.notify;
  $("#in-delete-local").checked = !!settingsCache.default_delete_local;
  $("#in-desktop").checked = !!settingsCache.desktop_entry;
  segSet("#seg-overwrite", settingsCache.default_overwrite ?? "skip");
  $("#overwrite-desc").textContent = modeDesc[settingsCache.default_overwrite] ?? "";
  fillSchedPicker("#seg-schedule", "s", settingsCache.default_schedule ?? "*:0/30");
  segSet("#seg-scope", settingsCache.timer_scope ?? "user");
  segSetSave("#seg-overwrite", "default_overwrite");
  $("#seg-overwrite").addEventListener("click", () => {
    settingsCache.default_overwrite = $("#seg-overwrite button.active")?.dataset.v ?? "skip";
    $("#overwrite-desc").textContent = modeDesc[settingsCache.default_overwrite] ?? "";
  });
  segBind("#seg-schedule", (v) => {
    settingsCache.default_schedule = v === "custom" ? composeCustomSched("s") : v;
    if (v === "custom") { $("#s-sched-custom").style.display = ""; $("#s-int-h").focus(); previewNextSync("s"); }
    else { $("#s-sched-custom").style.display = "none"; $("#s-cal-msg").textContent = ""; }
  });
  segBind("#seg-scope", (v) => { settingsCache.timer_scope = v; });
  // 账号状态
  const ls = await api.loginStatus();
  setLoginChip(ls.ok, ls.info);
  // linger + 平台差异：Windows 用计划任务（随登录运行），linger/scope 无意义
  const st = await api.getStatus();
  if (st.platform === "windows") {
    $("#row-linger").style.display = "none";
    $("#row-scope").style.display = "none";
  }
  $("#in-linger").checked = !!st.linger;
  // desktop_entry 只存在设置里（getStatus 不返回），上面 fillSettings 已回填
}
function setLoginChip(ok, info) {
  const chip = $("#login-chip");
  chip.textContent = ok ? "已登录" : "未登录";
  chip.className = "chip " + (ok ? "g" : "r");
  chip.title = info ?? "";
  $("#foot-text").textContent = ok ? "百度账号已登录" : "百度账号未登录";
  $("#foot-led").className = "led " + (ok ? "ok" : "err");
}
$("#btn-login").onclick = async () => {
  const whole = $("#in-cookies").value.trim();
  const cookies = whole || `BDUSS=${$("#in-bduss").value.trim()}; STOKEN=${$("#in-stoken").value.trim()}`;
  const msg = $("#login-msg");
  msg.textContent = "登录中…"; msg.style.color = "var(--muted)";
  const [ok, info] = await api.loginWithCookies(cookies);
  if (ok) {
    msg.textContent = "✓ 登录成功 " + (info ?? ""); msg.style.color = "var(--ok)";
    toast("ok", "百度账号登录成功", info ?? "");
    setLoginChip(true, info);
    $("#in-bduss").value = $("#in-stoken").value = $("#in-cookies").value = "";
  } else {
    msg.textContent = "✗ 登录失败 " + (info ?? ""); msg.style.color = "var(--err)";
    toast("err", "百度账号登录失败", info ?? "请检查 BDUSS/STOKEN");
  }
};
$("#btn-bpcs-locate").onclick = async () => {
  const info = await api.locateBPCS();
  $("#bpcs-chip").textContent = info.ok ? "正常" : "未找到";
  $("#bpcs-chip").className = "chip " + (info.ok ? "g" : "r");
  $("#in-bpcs-path").value = info.path ?? $("#in-bpcs-path").value;
  $("#bpcs-version").textContent = info.version ?? "-";
  toast(info.ok ? "ok" : "err", info.ok ? "已找到 BaiduPCS-Go" : "未找到", info.path ?? "");
};
$("#btn-bpcs-install").onclick = doInstall;
$("#btn-bpcs-update").onclick = doInstall;
async function doInstall() {
  const bar = $("#bpcs-progress"), inner = $("#bpcs-bar");
  bar.style.display = ""; inner.style.width = "5%";
  $("#bpcs-msg").textContent = "下载中…";
  try {
    const path = await api.installBPCS();
    inner.style.width = "100%";
    $("#bpcs-msg").textContent = "✓ 安装/更新完成: " + path; $("#bpcs-msg").style.color = "var(--ok)";
    toast("ok", "BaiduPCS-Go 安装完成", path);
    fillToolInfo();
  } catch (e) {
    $("#bpcs-msg").textContent = "✗ " + String(e); $("#bpcs-msg").style.color = "var(--err)";
    toast("err", "安装失败", String(e));
  }
  setTimeout(() => (bar.style.display = "none"), 2000);
}
async function fillToolInfo() {
  const info = await api.getToolInfo();
  $("#bpcs-version").textContent = info.version ?? "-";
  $("#bpcs-latest").textContent = info.latest ?? "-";
  $("#bpcs-latest").style.color = info.latest && info.version && info.latest !== info.version ? "var(--warn)" : "var(--text)";
  const chip = $("#bpcs-chip");
  if (info.ok) {
    const upd = info.latest && info.latest !== info.version;
    chip.textContent = upd ? "可更新" : "最新"; chip.className = "chip " + (upd ? "y" : "g");
  } else { chip.textContent = "未安装"; chip.className = "chip r"; }
}
$("#btn-open-default-local").onclick = () => api.openPath($("#in-default-local").value);
$("#btn-open-logdir").onclick = () => api.openPath($("#in-logdir").value);
$("#btn-open-logdir2").onclick = () => api.openPath($("#in-logdir").value);
$("#in-linger").onchange = async (e) => {
  const [on, err] = await api.toggleLinger(e.target.checked);
  $("#in-linger").checked = on;
  $("#linger-msg").textContent = err ? "✗ " + err : (on ? "✓ 已开启" : "已关闭");
  $("#linger-msg").style.color = err ? "var(--err)" : "var(--ok)";
};
$("#btn-save-settings").onclick = async () => {
  const s = {
    ...settingsCache,
    bpcs_path: $("#in-bpcs-path").value.trim(),
    default_local_root: $("#in-default-local").value.trim(),
    log_dir: $("#in-logdir").value.trim(),
    default_overwrite: $("#seg-overwrite button.active")?.dataset.v ?? "skip",
    default_schedule: currentSched("#seg-schedule", "s") || "*:0/30",
    default_delete_local: $("#in-delete-local").checked,
    notify: $("#in-notify").checked,
    timer_scope: $("#seg-scope button.active")?.dataset.v ?? "user",
    desktop_entry: $("#in-desktop").checked,
  };
  try {
    await api.saveSettings(s);
    settingsCache = s;
    $("#settings-msg").textContent = "✓ 已保存"; $("#settings-msg").style.color = "var(--ok)";
    toast("ok", "设置已保存");
    setTimeout(() => ($("#settings-msg").textContent = ""), 2500);
  } catch (e) {
    $("#settings-msg").textContent = "✗ " + String(e); $("#settings-msg").style.color = "var(--err)";
  }
};

/* 卸载 */
$("#btn-uninstall").onclick = () => {
  confirmModal({
    title: "卸载 bdpan-sync 套件",
    text: "将移除所有任务的 systemd 服务与脚本。\n⚠ 归档数据（各任务的本地目录）永远保留，不会被触碰。",
    okText: "执行卸载",
    checks: [
      { label: "同时清理旧版 bdpan-share-sync（脚本/单元/配置）", checked: false },
      { label: "删除 BaiduPCS-Go 二进制", checked: false },
      { label: "删除日志与状态文件", checked: false },
      { label: "删除本程序配置（任务清单将丢失）", checked: false },
    ],
    onOk: async (states) => {
      const [cleanLegacy, rmBpcs, rmLogs, rmCfg] = states;
      const msg = await api.uninstall({ clean_legacy: cleanLegacy, remove_bpcs: rmBpcs, remove_logs: rmLogs, remove_config: rmCfg });
      toast("ok", "卸载完成", "详见系统通知");
      if (rmCfg) setTimeout(() => runtime.Quit(), 1500);
      refresh();
    },
  });
};

/* ---------------- 系统状态页 ---------------- */
async function renderSystem() {
  const st = await api.getStatus();
  const cards = [];
  cards.push(sysCard("应用", st.version, st.legacy_detected ? "检测到旧版 bdpan-share-sync 部署，可一键导入" : "运行正常", []));
  cards.push(sysCard("百度账号", st.logged_in ? "已登录" : "未登录", st.login_info || "到「设置」登录", st.logged_in ? [["查看设置", 'switchPage("settings")']] : [["去登录", 'switchPage("settings")']]));
  cards.push(sysCard("BaiduPCS-Go", st.bpcs_version || "未安装", st.bpcs_latest ? `最新 ${st.bpcs_latest}${st.bpcs_up_to_date ? " · 已是最新" : " · 可更新"}` : (st.bpcs_path || ""), [["一键安装/更新", 'doInstall()']]));
  cards.push(sysCard("运行中任务", `${st.tasks_running} / ${st.tasks_total}`, `共 ${st.tasks_total} 个任务，${st.tasks_enabled} 个已启用定时`, [["查看任务", 'switchPage("tasks")']]));
  cards.push(sysCard("Linger（未登录运行）", st.linger ? "已开启" : "已关闭", st.linger ? "注销/锁屏后 timer 照常执行" : "建议开启，保证定时同步不中断", st.linger ? [] : [["去开启", 'switchPage("settings")']]));
  cards.push(sysCard("Timer 层级", st.timer_scope === "system" ? "系统级" : "用户级", "在「设置」中调整", []));
  $("#sys-cards").innerHTML = cards.join("");
  $$("#sys-cards [data-run]").forEach((b) => (b.onclick = () => eval(b.dataset.run))); // eslint-disable-line
  loadJournal();
}
function sysCard(title, big, sub, acts) {
  return `<div class="card sys-card"><div class="card-head"><h3>${esc(title)}</h3></div>
    <div class="big">${esc(big)}</div><div class="sub">${esc(sub)}</div>
    <div class="acts">${acts.map(([t, r]) => `<button class="btn ghost sm" data-run="${esc(r)}">${esc(t)}</button>`).join("")}</div></div>`;
}
function switchPage(p) { document.querySelector(`.nav-item[data-page=${p}]`).click(); }
async function loadJournal() {
  const lines = await api.getJournal(300);
  const el = $("#system-log");
  el.textContent = lines.join("\n") || "(无日志)";
  el.scrollTop = el.scrollHeight;
}
$("#btn-refresh-status").onclick = renderSystem;
$("#btn-journal-today").onclick = loadJournal;

/* ---------------- 事件 ---------------- */
// 快照推送：后端 watchLoop 检测到变化才发，前端只做增量渲染，不再轮询 listTasks
runtime.EventsOn?.("snapshot", (snap) => {
  if (!snap || !Array.isArray(snap.tasks)) return;
  tasks = snap.tasks;
  renderTasks();
  updateStatusBar();
});
runtime.EventsOn?.("task-event", (ev) => {
  const map = {
    start: ["", "🔄 开始同步: ", 0], transfer_ok: ["", "📥 下载中: ", 0],
    end: ["ok", "✅ 同步完成: ", 10000], error: ["err", "❌ 同步失败: ", 10000], skipped: ["", "⏭ 本轮跳过: ", 0],
  };
  const [kind, prefix, dur] = map[ev.phase] ?? ["", ev.phase + ": ", 0];
  if (dur) toast(kind, prefix + ev.task_name, ev.message + " · 10 秒");
  refresh();
});
runtime.EventsOn?.("install-progress", (p) => {
  const bar = $("#bpcs-progress"), inner = $("#bpcs-bar");
  bar.style.display = "";
  if (p.pct < 0) { inner.style.width = "0%"; $("#bpcs-msg").textContent = "✗ " + p.msg; $("#bpcs-msg").style.color = "var(--err)"; return; }
  inner.style.width = p.pct + "%";
  $("#bpcs-msg").textContent = p.msg;
});

/* ---------------- 旧部署横幅 ---------------- */
async function checkLegacy() {
  const st = await api.getStatus();
  $("#app-ver").textContent = st.version;
  $("#side-ver").textContent = st.version;
  $("#btn-legacy-import").style.display = st.legacy_detected ? "" : "none";
}
$("#btn-legacy-import").onclick = () => {
  confirmModal({
    title: "导入旧版 bdpan-share-sync",
    text: "将读取 ~/.config/bdpan-share-sync.conf 生成一个新任务（默认停用），\n并自动停用旧的 bdpan-share-sync.timer 避免重复拉取。\n旧脚本与单元保留，直到你在「卸载」中清理。",
    okText: "导入",
    onOk: async () => {
      try {
        const t = await api.importLegacy();
        toast("ok", "导入成功", t.name + "（已停用，请编辑启用）");
        refresh();
      } catch (e) { toast("err", "导入失败", String(e)); }
    },
  });
};

/* ---------------- 底部状态栏 ---------------- */
function updateStatusBar() {
  const running = tasks.filter((t) => t.running);
  let total = 0;
  for (const t of running) total += parseSpeed(t.speed);
  $("#sb-speed").textContent = total > 0 ? fmtBytes(total) + "/s" : "0 KB/s";
  $("#sb-tasks").textContent = `共 ${tasks.length} 个任务`;
  const rEl = $("#sb-running");
  rEl.textContent = `${running.length} 个进行中`;
  rEl.classList.toggle("has-run", running.length > 0);
  // 侧栏徽标：有进行中的显示进行中数量，否则显示总数
  $("#nav-task-count").textContent = running.length > 0 ? running.length : tasks.length;
}

/* ---------------- 刷新循环 ---------------- */
let lastSettingsPoll = 0; // getStatus 内含 quota 子进程 + GitHub 版本查询，必须节流
// refresh 只做本地重渲染：任务数据由后端 snapshot 事件推送（变更才发），
// 这里不再拉 listTasks —— 旧实现每次点击都全量往返 + 整表重建，是卡顿根源
async function refresh() {
  renderTasks();
  updateStatusBar();
  // 设置页的登录状态最多 30s 刷一次
  if (document.querySelector("#page-settings.active") && Date.now() - lastSettingsPoll > 30000) {
    lastSettingsPoll = Date.now();
    const st = await api.getStatus();
    setLoginChip(st.logged_in, st.login_info);
  }
}
(async function init() {
  await fillSettings();
  try {
    const snap = await api.getSnapshot();
    tasks = snap.tasks;
  } catch (e) { /* 快照失败时保持空列表，事件推送会补上 */ }
  renderTasks();
  updateStatusBar();
  fillToolInfo();
  checkLegacy();
  if (location.hash) {
    if (location.hash === "#files") {
      switchPage("tasks");
      if (tasks.length) openFiles(tasks[0]);
    } else {
      switchPage(location.hash.slice(1));
    }
  }
  // 30s 兜底轮询：事件万一丢失也能自愈（正常情况下全靠 snapshot 推送）
  setInterval(() => {
    if (document.querySelector("#page-tasks.active")) {
      api.getSnapshot().then((snap) => {
        tasks = snap.tasks;
        renderTasks();
        updateStatusBar();
      }).catch(() => {});
    }
  }, 30000);
})();
