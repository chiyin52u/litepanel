const state = {
  token: localStorage.getItem("panel_token") || "",
  user: localStorage.getItem("panel_user") || "",
  page: "overview",
  timer: null,
  rows: [],
  stats: {},
  tasks: [],
  taskAbort: null,
  picked: {},
  showSystem: false,
  procOpen: false,
  procSort: "cpu",
  procs: [],
  listens: [],
  procTimer: null,
  logTimer: null,
  termDispose: null,
  cm: null,
  cmDirty: false,
  cmSaving: false,
  composeCm: null,
  composeDirty: false,
  composeServices: [],
  composeRows: [],
  gatewaySites: [],
  containersFp: "",
  panelName: "LitePanel",
  rowFold: {},
  statHistory: {},
  helpTipBtn: null,
};

const pageMeta = {
  overview: { title: "概览", icon: "bi-speedometer2" },
  containers: { title: "容器", icon: "bi-box-seam" },
  images: { title: "镜像", icon: "bi-layers" },
  networks: { title: "网络", icon: "bi-diagram-2" },
  volumes: { title: "存储卷", icon: "bi-hdd" },
  compose: { title: "Compose", icon: "bi-stack" },
  databases: { title: "数据库", icon: "bi-database" },
  files: { title: "文件", icon: "bi-folder2-open" },
  gateway: { title: "网关", icon: "bi-signpost-split" },
  backup: { title: "备份", icon: "bi-archive" },
};
const titles = Object.fromEntries(Object.entries(pageMeta).map(([key, item]) => [key, item.title]));

function pageTitle(page) {
  const meta = pageMeta[page] || { title: page, icon: "bi-circle" };
  return `<i class="bi ${meta.icon}" aria-hidden="true"></i><span>${esc(meta.title)}</span>`;
}

function modalTitle(icon, text, helpText) {
  return `<i class="bi ${icon}" aria-hidden="true"></i><span>${esc(text)}</span>${pageHelp(helpText)}`;
}

function emptyCell(cols, text, icon = "bi-inbox") {
  return `<tr><td class="empty" colspan="${cols}"><i class="bi ${icon}" aria-hidden="true"></i><span>${esc(text)}</span></td></tr>`;
}

const $ = (sel) => document.querySelector(sel);

function esc(s) {
  return String(s ?? "").replace(/[&<>"']/g, (ch) => ({
    "&": "&amp;",
    "<": "&lt;",
    ">": "&gt;",
    '"': "&quot;",
    "'": "&#39;",
  }[ch]));
}

function fmtBytes(n) {
  n = Number(n) || 0;
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i += 1;
  }
  return (i === 0 ? n.toFixed(0) : n.toFixed(n >= 10 ? 1 : 2)) + " " + units[i];
}

function fmtTime(v) {
  if (!v) return "—";
  const d = typeof v === "number" ? new Date(v * 1000) : new Date(v);
  if (Number.isNaN(d.getTime())) return String(v);
  const p = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function fmtUptime(sec) {
  sec = Number(sec) || 0;
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (d) return `${d} 天 ${h} 小时`;
  if (h) return `${h} 小时 ${m} 分钟`;
  return `${m} 分钟`;
}

function shortId(id) {
  return String(id || "").replace(/^sha256:/, "").slice(0, 12);
}

function meter(percent) {
  const p = Math.max(0, Math.min(100, Number(percent) || 0));
  const level = p >= 90 ? "bad" : p >= 70 ? "warn" : "ok";
  return `<div class="meter ${level}"><span style="width:${p.toFixed(1)}%"></span></div>`;
}

function toast(msg, type) {
  const el = document.createElement("div");
  el.className = "toast" + (type ? " " + type : "");
  el.textContent = msg;
  $("#toasts").appendChild(el);
  setTimeout(() => el.remove(), 3200);
}

function clearSession() {
  state.token = "";
  state.user = "";
  localStorage.removeItem("panel_token");
  localStorage.removeItem("panel_user");
}

async function api(path, opts = {}) {
  let res;
  try {
    res = await fetch(path, {
      method: opts.method || "GET",
      headers: {
        "Content-Type": "application/json",
        ...(state.token ? { Authorization: "Bearer " + state.token } : {}),
      },
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
    });
  } catch {
    throw new Error("网络请求失败");
  }
  const ct = res.headers.get("content-type") || "";
  if (!res.ok) {
    let msg = res.statusText || "请求失败";
    let output = "";
    if (ct.includes("json")) {
      const data = await res.json();
      msg = data.error || msg;
      output = data.output || "";
    }
    if (res.status === 401) {
      clearSession();
      showLogin();
    }
    const err = new Error(msg);
    err.status = res.status;
    err.output = output;
    throw err;
  }
  if (ct.includes("json")) return res.json();
  return res.text();
}

/** 按钮防抖：请求进行中禁用，避免连点。已自行 disabled 的提交也可再包一层。 */
function runBusy(btn, fn) {
  if (btn && (btn.disabled || btn.dataset.busy === "1")) return Promise.resolve();
  if (btn) {
    btn.dataset.busy = "1";
    delete btn.dataset.busyKeep;
    btn.disabled = true;
    btn.classList.add("is-busy");
  }
  return Promise.resolve()
    .then(() => fn())
    .finally(() => {
      if (!btn) return;
      const keep = btn.dataset.busyKeep === "1";
      btn.classList.remove("is-busy");
      delete btn.dataset.busy;
      delete btn.dataset.busyKeep;
      if (btn.isConnected && !keep) btn.disabled = false;
    });
}

function bindBusy(el, handler) {
  if (!el) return;
  el.onclick = (event) => runBusy(el, () => handler(event));
}

const actionBusyKeys = new Set();

function withBusyKey(key, fn) {
  const id = String(key || "").trim();
  if (!id) return Promise.resolve().then(fn);
  if (actionBusyKeys.has(id)) return Promise.resolve();
  actionBusyKeys.add(id);
  return Promise.resolve()
    .then(fn)
    .finally(() => actionBusyKeys.delete(id));
}

function panelName() {
  return (state.panelName || "").trim() || "LitePanel";
}

function applyPanelName(name) {
  state.panelName = (name || "").trim() || "LitePanel";
  const brand = $("#side-brand");
  if (brand) brand.textContent = state.panelName;
  const loginBrand = $("#login-brand");
  if (loginBrand) loginBrand.textContent = state.panelName;
  if (!state.token) {
    document.title = state.panelName;
    return;
  }
  if (state.page && titles[state.page]) {
    document.title = titles[state.page] + " · " + state.panelName;
  } else {
    document.title = state.panelName;
  }
}

function closeSettingsPanel() {
  const panel = $("#settings-panel");
  const btn = $("#settings-btn");
  if (panel) panel.classList.add("hidden");
  if (btn) btn.setAttribute("aria-expanded", "false");
}

function toggleSettingsPanel() {
  const panel = $("#settings-panel");
  if (!panel) return;
  const open = panel.classList.toggle("hidden") === false;
  const btn = $("#settings-btn");
  if (btn) btn.setAttribute("aria-expanded", open ? "true" : "false");
  if (open) closeTaskPanel();
}

function showLogin() {
  clearInterval(state.timer);
  clearInterval(state.dockerTimer);
  state.dockerTimer = null;
  if (state.taskAbort) {
    state.taskAbort.abort();
    state.taskAbort = null;
  }
  state.tasks = [];
  closeTaskPanel();
  closeSettingsPanel();
  $("#app").classList.add("hidden");
  $("#login").classList.remove("hidden");
  applyPanelName(state.panelName);
}

function showApp() {
  $("#login").classList.add("hidden");
  $("#app").classList.remove("hidden");
  $("#who").textContent = state.user;
  applyPanelName(state.panelName);
  connectTasks();
}

function taskStatus(status) {
  if (status === "ok") return ["完成", "run", "bi-check-circle-fill"];
  if (status === "error") return ["失败", "bad", "bi-x-circle-fill"];
  return ["进行中", "pause", "bi-arrow-repeat"];
}

function renderTasks() {
  const running = state.tasks.filter((task) => task.status === "running").length;
  const count = $("#task-count");
  if (count) {
    count.textContent = String(running);
    count.classList.toggle("hidden", running === 0);
  }
  const panel = $("#task-panel");
  if (!panel) return;
  const items = state.tasks.length
    ? state.tasks.map((task) => {
      const [label, kind, icon] = taskStatus(task.status);
      const lines = (task.lines || []).join("\n");
      const detail = [task.detail, fmtTime(task.updatedAt)].filter(Boolean).join(" · ");
      return `<article class="task-item">
        <div class="task-row">
          <div class="task-main">
            <div class="task-title" title="${esc(task.title)}">${esc(task.title)}</div>
            ${detail ? `<p class="task-detail">${esc(detail)}</p>` : ""}
          </div>
          <span class="pill task-status ${kind}" title="${esc(label)}" aria-label="${esc(label)}"><i class="bi ${icon}" aria-hidden="true"></i><span>${esc(label)}</span></span>
        </div>
        ${lines ? `<pre class="task-lines">${esc(lines)}</pre>` : ""}
      </article>`;
    }).join("")
    : `<p class="task-empty">还没有任务</p>`;
  panel.innerHTML = `<div class="task-head"><i class="bi bi-list-task"></i> 任务中心</div><div class="task-list">${items}</div>`;
}

function noteTask(task, announce) {
  if (!task || !task.id) return;
  const prev = state.tasks.find((item) => item.id === task.id);
  state.tasks = [task, ...state.tasks.filter((item) => item.id !== task.id)].slice(0, 40);
  renderTasks();
  if (announce && prev && prev.status === "running" && task.status !== "running") {
    toast(task.status === "ok" ? `${task.title}已完成` : `${task.title}失败：${task.error || task.detail}`, task.status === "ok" ? "ok" : "err");
    if ($("#modal").classList.contains("hidden") && task.page && state.page === task.page) {
      if (task.page === "gateway") pageGateway();
      if (task.page === "images") pageImages(false);
      if (task.page === "containers") pageContainers(false);
      if (task.page === "compose") pageCompose();
      if (task.page === "databases") pageDatabases();
      if (task.page === "files") pageFiles();
      if (task.page === "volumes") pageVolumes();
      if (task.page === "backup") pageBackup();
    }
  }
}

function openTaskPanel() {
  $("#task-panel").classList.remove("hidden");
  renderTasks();
}

function closeTaskPanel() {
  const panel = $("#task-panel");
  if (panel) panel.classList.add("hidden");
}

function handleTaskEvent(chunk) {
  const lines = chunk.split("\n");
  let event = "message";
  const data = [];
  lines.forEach((line) => {
    if (line.startsWith("event:")) event = line.slice(6).trim();
    if (line.startsWith("data:")) data.push(line.slice(5).trim());
  });
  if (!data.length || event === "message") return;
  let payload;
  try { payload = JSON.parse(data.join("\n")); } catch { return; }
  if (event === "snapshot") {
    state.tasks = Array.isArray(payload) ? payload : [];
    renderTasks();
    return;
  }
  if (event === "task") noteTask(payload, true);
}

async function connectTasks() {
  if (state.taskAbort) state.taskAbort.abort();
  const ctrl = new AbortController();
  state.taskAbort = ctrl;
  const token = state.token;
  while (!ctrl.signal.aborted && state.token === token) {
    try {
      const res = await fetch("/api/tasks/events", {
        headers: { Authorization: "Bearer " + token },
        signal: ctrl.signal,
      });
      if (res.status === 401) {
        clearSession();
        showLogin();
        return;
      }
      if (!res.ok || !res.body) throw new Error("任务通道中断");
      const reader = res.body.getReader();
      const dec = new TextDecoder();
      let buf = "";
      while (true) {
        const { value, done } = await reader.read();
        if (done) break;
        buf += dec.decode(value, { stream: true });
        const parts = buf.split("\n\n");
        buf = parts.pop();
        parts.forEach(handleTaskEvent);
      }
    } catch (err) {
      if (ctrl.signal.aborted) return;
    }
    await new Promise((resolve) => setTimeout(resolve, 2000));
  }
}

function openModal(title, body, foot, wide) {
  const heading = $("#modal-title");
  if (/<[a-z]/i.test(String(title))) heading.innerHTML = title;
  else heading.textContent = title;
  $("#modal-body").innerHTML = body;
  $("#modal-foot").innerHTML = foot;
  const dialog = $("#modal .dialog");
  dialog.classList.remove("wide", "xwide", "tall");
  if (wide === "xwide" || wide === "log") dialog.classList.add("xwide");
  else if (wide) dialog.classList.add("wide");
  if (wide === "log") dialog.classList.add("tall");
  $("#modal").classList.remove("hidden");
}

function closeModal(force) {
  if (!force && state.cmDirty && !state.cmSaving) {
    if (!window.confirm("有未保存的修改，确定关闭？")) return;
  }
  state.procOpen = false;
  clearInterval(state.procTimer);
  stopLogLive();
  disposeTerminal();
  disposeCodeMirror();
  hideHelpFloat();
  $("#modal").classList.add("hidden");
  $("#modal .dialog").classList.remove("wide", "xwide", "tall");
}

function disposeTerminal() {
  if (!state.termDispose) return;
  try { state.termDispose(); } catch {}
  state.termDispose = null;
}

function disposeCodeMirror() {
  if (state.cm) {
    try { state.cm.destroy(); } catch {}
  }
  state.cm = null;
  state.cmDirty = false;
  state.cmSaving = false;
}

function disposeComposeEditor() {
  if (state.composeCm) {
    try { state.composeCm.destroy(); } catch {}
  }
  state.composeCm = null;
  state.composeDirty = false;
}

function createPanelCM(host, opts = {}) {
  if (window.LitePanelCM && typeof window.LitePanelCM.create === "function") {
    return window.LitePanelCM.create(host, opts);
  }
  host.innerHTML = `<textarea class="code cm-fallback"></textarea>`;
  const area = host.querySelector("textarea");
  area.value = opts.doc || "";
  area.oninput = () => {
    if (typeof opts.onChange === "function") opts.onChange(area.value);
  };
  let searchQuery = "";
  area.addEventListener("keydown", (event) => {
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") {
      event.preventDefault();
      if (typeof opts.onSave === "function") opts.onSave();
    }
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "f") {
      event.preventDefault();
      if (typeof opts.onFind === "function") opts.onFind();
    }
  });
  const findInArea = (backward) => {
    const q = searchQuery;
    if (!q) return false;
    const text = area.value;
    const lower = text.toLowerCase();
    const needle = q.toLowerCase();
    let from = area.selectionEnd;
    let idx = -1;
    if (backward) {
      const start = Math.max(0, area.selectionStart - 1);
      idx = lower.lastIndexOf(needle, start);
      if (idx < 0) idx = lower.lastIndexOf(needle);
    } else {
      idx = lower.indexOf(needle, from);
      if (idx < 0) idx = lower.indexOf(needle);
    }
    if (idx < 0) return false;
    area.focus();
    area.setSelectionRange(idx, idx + q.length);
    return true;
  };
  return {
    getValue: () => area.value,
    setValue: (text) => { area.value = text; },
    setSearch: (query) => { searchQuery = String(query || ""); },
    findNext: () => findInArea(false),
    findPrevious: () => findInArea(true),
    focus: () => area.focus(),
    destroy() {},
  };
}

function composeYaml() {
  if (state.composeCm) return state.composeCm.getValue();
  const el = $("#f-yaml");
  return el ? el.value : "";
}

function stopLogLive() {
  if (state.logTimer) {
    clearInterval(state.logTimer);
    state.logTimer = null;
  }
}

const LOG_VIEW_MAX = 1000;

function prepareLogView(raw, filter, maxLines) {
  let lines = String(raw || "").replace(/\r\n/g, "\n").split("\n");
  if (lines.length && lines[lines.length - 1] === "") lines.pop();
  const total = lines.length;
  const q = String(filter || "").trim().toLowerCase();
  if (q) lines = lines.filter((line) => line.toLowerCase().includes(q));
  const matched = lines.length;
  const limit = Math.max(50, maxLines || LOG_VIEW_MAX);
  const clipped = lines.length > limit;
  if (clipped) lines = lines.slice(-limit);
  const empty = q ? "（无匹配行）" : "（暂无日志）";
  return {
    text: lines.length ? lines.join("\n") : empty,
    total,
    matched,
    shown: lines.length,
    clipped,
  };
}

function openLogViewer(opts) {
  const title = opts.title || "日志";
  const backLabel = opts.onBack ? "返回" : "关闭";
  const useXterm = typeof Terminal === "function";
  const tailChoices = opts.tailChoices || [200, 400, 800];
  const defaultTail = opts.defaultTail || 400;
  stopLogLive();
  disposeTerminal();
  openModal(modalTitle("bi-terminal", title, "靠近底部时自动跟随新日志。清空显示只隐藏此前内容，不删除磁盘日志。"), `
    <div class="log-viewer">
      <div class="log-controls">
        <div class="log-search-wrap">
          <i class="bi bi-search" aria-hidden="true"></i>
          <input type="search" id="log-filter" class="log-filter" placeholder="过滤关键字" autocomplete="off">
        </div>
        <div class="log-options">
          ${opts.extraOptions || ""}
          <label class="log-tail">行数
            <select id="log-tail">
              ${tailChoices.map((n) => `<option value="${n}"${n === defaultTail ? " selected" : ""}>${n}</option>`).join("")}
            </select>
          </label>
          ${useXterm ? "" : `<label class="check log-wrap"><input type="checkbox" id="log-wrap" checked> 换行</label>`}
          <label class="check log-live"><input type="checkbox" id="log-live" checked> 自动刷新</label>
        </div>
        ${useXterm ? `<div class="term-tools log-term-tools">
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="log-font-down" title="缩小字体" aria-label="缩小字体">A-</button>
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="log-font-up" title="放大字体" aria-label="放大字体">A+</button>
        </div>` : ""}
      </div>
      <div class="log-status" id="log-meta"></div>
      ${useXterm
    ? `<div class="term-frame log-term-frame" id="log-term-frame"><div id="log-term" class="xterm-host"></div></div>`
    : `<div class="log-frame">
        <div class="log-frame-head">
          <span class="log-frame-title"><i class="bi bi-terminal" aria-hidden="true"></i> 输出</span>
        </div>
        <pre class="log log-pane" id="logbox">加载中…</pre>
      </div>`}
    </div>`,
    `${opts.onClear ? `<button type="button" class="btn btn-outline-danger btn-icon" id="log-clear" title="清空显示" aria-label="清空显示"><i class="bi bi-eraser"></i></button>` : ""}
     ${opts.onDownload ? `<button type="button" class="btn btn-outline-secondary btn-icon" id="log-download" title="下载" aria-label="下载"><i class="bi bi-download"></i></button>` : ""}
     <button type="button" class="btn btn-outline-secondary btn-icon" id="log-refresh" title="刷新" aria-label="刷新"><i class="bi bi-arrow-clockwise"></i></button>
     <button type="button" class="btn btn-outline-secondary" id="log-back">${backLabel}</button>`, "log");

  const meta = $("#log-meta");
  const filterEl = $("#log-filter");
  const tailEl = $("#log-tail");
  const wrapEl = $("#log-wrap");
  const liveEl = $("#log-live");
  let raw = "";
  let painted = "";
  let filterTimer = 0;
  let gen = 0;
  let loading = false;
  let fontSize = 13;
  let term = null;
  let fit = null;
  let ro = null;

  const liveMeta = () => $("#log-meta") || meta;
  const liveBox = () => $("#logbox");
  const termNearBottom = () => {
    if (!term) return true;
    try {
      const buf = term.buffer.active;
      return buf.viewportY >= Math.max(0, buf.baseY - 1);
    } catch {
      return true;
    }
  };

  const writeLines = (text, { append, stick }) => {
    const lines = String(text || "").split("\n");
    if (!append) {
      term.reset();
      term.write("\x1b[0m");
    }
    for (let i = 0; i < lines.length; i++) {
      if (append && i === 0 && lines[i] === "") continue;
      term.writeln(lines[i]);
    }
    if (stick) term.scrollToBottom();
  };

  const paint = (stickBottom) => {
    const info = liveMeta();
    const view = prepareLogView(raw, filterEl.value, LOG_VIEW_MAX);
    const chips = [`共 ${view.total} 行`];
    if (String(filterEl.value || "").trim()) chips.push(`匹配 ${view.matched}`);
    chips.push(`显示 ${view.shown}`);
    if (view.clipped) chips.push("已截断");
    if (liveEl?.checked) chips.push("自动刷新中");
    if (info) {
      info.innerHTML = chips.map((item) => `<span class="log-chip">${esc(item)}</span>`).join("");
    }

    if (term) {
      const follow = stickBottom || termNearBottom();
      const next = view.text;
      const canAppend = painted
        && next.length >= painted.length
        && next.startsWith(painted)
        && !String(filterEl.value || "").trim();
      if (canAppend && next !== painted) {
        writeLines(next.slice(painted.length), { append: true, stick: follow });
      } else if (next !== painted || stickBottom) {
        writeLines(next, { append: false, stick: follow || stickBottom });
      }
      painted = next;
      return;
    }

    const pane = liveBox();
    if (!pane) return;
    const atBottom = stickBottom || (pane.scrollTop + pane.clientHeight >= pane.scrollHeight - 24);
    pane.textContent = view.text;
    if (atBottom) pane.scrollTop = pane.scrollHeight;
  };

  const setBusy = (busy, msg) => {
    const info = liveMeta();
    if (busy && info) {
      info.innerHTML = `<span class="log-chip">${esc(msg || "加载中…")}</span>`;
    }
  };

  const doFit = () => {
    try { if (fit) fit.fit(); } catch {}
  };

  if (useXterm) {
    const FitCtor = window.FitAddon && (window.FitAddon.FitAddon || window.FitAddon);
    term = new Terminal({
      cursorBlink: false,
      disableStdin: true,
      convertEol: true,
      fontSize,
      lineHeight: 1.25,
      fontFamily: "Cascadia Code, Consolas, 'Courier New', monospace",
      theme: TERM_THEME,
      scrollback: 5000,
      allowProposedApi: true,
    });
    fit = FitCtor ? new FitCtor() : null;
    if (fit) term.loadAddon(fit);
    term.open($("#log-term"));
    doFit();
    const frame = $("#log-term-frame");
    const onWinResize = () => doFit();
    window.addEventListener("resize", onWinResize);
    ro = typeof ResizeObserver === "function" ? new ResizeObserver(() => doFit()) : null;
    if (ro && frame) ro.observe(frame);
    state.termDispose = () => {
      window.removeEventListener("resize", onWinResize);
      if (ro) ro.disconnect();
      try { term.dispose(); } catch {}
      term = null;
    };
    const applyFont = (next) => {
      fontSize = Math.min(22, Math.max(11, next));
      term.options.fontSize = fontSize;
      doFit();
    };
    $("#log-font-down").onclick = () => applyFont(fontSize - 1);
    $("#log-font-up").onclick = () => applyFont(fontSize + 1);
  }

  const load = async (silent) => {
    if (loading && silent) return;
    const my = ++gen;
    loading = true;
    if (!silent) {
      setBusy(true, "加载中…");
      if (!term) {
        const pane = liveBox();
        if (pane) pane.textContent = "加载中…";
      }
    }
    try {
      const text = await opts.fetchLogs(Number(tailEl.value) || 400);
      if (my !== gen) return;
      raw = text || "";
      requestAnimationFrame(() => {
        if (my !== gen) return;
        paint(silent ? false : true);
      });
    } catch (err) {
      if (my !== gen) return;
      if (!silent) {
        raw = "";
        painted = "";
        const msg = err.output || err.message || String(err);
        if (term) {
          writeLines(msg, { append: false, stick: true });
          painted = msg;
        } else {
          const pane = liveBox();
          if (pane) pane.textContent = msg;
        }
        const m = liveMeta();
        if (m) m.innerHTML = "";
      }
      throw err;
    } finally {
      if (my === gen) loading = false;
    }
  };

  const armLive = () => {
    stopLogLive();
    if (!liveEl?.checked) {
      paint(false);
      return;
    }
    state.logTimer = setInterval(() => {
      if (!pageVisible()) return;
      if ($("#modal")?.classList.contains("hidden") || (!$("#log-term") && !$("#logbox"))) {
        stopLogLive();
        return;
      }
      if (!liveEl.checked) {
        stopLogLive();
        return;
      }
      load(true).catch(() => {});
    }, 4000);
    paint(false);
  };

  filterEl.oninput = () => {
    clearTimeout(filterTimer);
    filterTimer = setTimeout(() => {
      painted = "";
      paint(false);
    }, 120);
  };
  if (wrapEl) wrapEl.onchange = () => {
    const pane = liveBox();
    if (pane) pane.classList.toggle("nowrap", !wrapEl.checked);
  };
  liveEl.onchange = armLive;
  tailEl.onchange = () => {
    painted = "";
    load(false).catch((err) => toast(err.message, "err"));
  };
  bindBusy($("#log-refresh"), () => {
    painted = "";
    return load(false).catch((err) => toast(err.message, "err"));
  });
  $("#log-back").onclick = () => {
    stopLogLive();
    disposeTerminal();
    if (opts.onBack) opts.onBack();
    else closeModal();
  };
  if (opts.onDownload) {
    bindBusy($("#log-download"), () => opts.onDownload());
  }
  if (opts.onClear) {
    bindBusy($("#log-clear"), async () => {
      if (!await confirmBox(opts.clearConfirm || "清空日志显示？之后只显示新产生的内容（不删除磁盘上的日志文件）。")) return;
      try {
        await opts.onClear();
        toast("已清空显示", "ok");
        raw = "";
        painted = "";
        await load(false);
      } catch (err) {
        toast(err.output || err.message, "err");
      }
    });
  }
  load(false).catch(() => {}).finally(armLive);
}

function confirmBox(text) {
  return new Promise((resolve) => {
    let layer = $("#confirm-layer");
    if (!layer) {
      layer = document.createElement("div");
      layer.id = "confirm-layer";
      layer.className = "confirm-layer hidden";
      layer.innerHTML = `<div class="confirm-card" role="dialog" aria-modal="true">
        <h3><i class="bi bi-exclamation-triangle"></i> 请确认</h3>
        <p id="confirm-text"></p>
        <div class="confirm-actions">
          <button type="button" class="btn btn-outline-secondary" id="c-no">取消</button>
          <button type="button" class="btn btn-outline-danger" id="c-yes">确定</button>
        </div>
      </div>`;
      document.body.appendChild(layer);
    }
    const done = (ok) => {
      layer.classList.add("hidden");
      resolve(ok);
    };
    $("#confirm-text").textContent = text;
    layer.classList.remove("hidden");
    $("#c-no").onclick = () => done(false);
    bindBusy($("#c-yes"), () => done(true));
  });
}

function banner(msg) {
  return `<div class="alert alert-warning py-2 mb-3" role="alert">${esc(msg)}</div>`;
}

function pageHelp(text) {
  const tip = String(text || "").trim();
  if (!tip) return "";
  return `<button type="button" class="help-tip" data-tip="${esc(tip)}" aria-label="帮助"><i class="bi bi-question-circle"></i></button>`;
}

function ensureHelpFloat() {
  let el = $("#help-float");
  if (el) return el;
  el = document.createElement("div");
  el.id = "help-float";
  el.className = "help-float hidden";
  el.setAttribute("role", "tooltip");
  document.body.appendChild(el);
  return el;
}

function hideHelpFloat() {
  const el = $("#help-float");
  if (!el) return;
  el.classList.add("hidden");
  el.textContent = "";
  state.helpTipBtn = null;
}

function showHelpFloat(btn) {
  const tip = btn && btn.getAttribute("data-tip");
  if (!tip) return;
  const el = ensureHelpFloat();
  el.textContent = tip;
  el.classList.remove("hidden");
  state.helpTipBtn = btn;
  const box = btn.getBoundingClientRect();
  const pad = 8;
  const w = el.offsetWidth || 280;
  const h = el.offsetHeight || 48;
  let left = box.left;
  let top = box.bottom + 8;
  if (left + w > window.innerWidth - pad) left = window.innerWidth - pad - w;
  if (left < pad) left = pad;
  if (top + h > window.innerHeight - pad) top = Math.max(pad, box.top - h - 8);
  el.style.left = `${Math.round(left)}px`;
  el.style.top = `${Math.round(top)}px`;
}

function bindHelpTips() {
  document.addEventListener("mouseover", (event) => {
    const btn = event.target.closest && event.target.closest(".help-tip");
    if (btn) {
      if (state.helpTipBtn !== btn) showHelpFloat(btn);
      return;
    }
    if (event.target.closest && event.target.closest("#help-float")) return;
    if (state.helpTipBtn) hideHelpFloat();
  });
  document.addEventListener("focusin", (event) => {
    const btn = event.target.closest && event.target.closest(".help-tip");
    if (btn) showHelpFloat(btn);
  });
  document.addEventListener("focusout", (event) => {
    if (event.target.closest && event.target.closest(".help-tip")) {
      setTimeout(() => {
        if (!document.activeElement || !document.activeElement.closest || !document.activeElement.closest(".help-tip")) {
          hideHelpFloat();
        }
      }, 0);
    }
  });
  document.addEventListener("scroll", () => {
    if (state.helpTipBtn) hideHelpFloat();
  }, true);
  window.addEventListener("resize", hideHelpFloat);
}

function toolbar(placeholder, actionLabel, helpText) {
  return `<div class="toolbar">
    <input class="form-control form-control-sm search" id="q" placeholder="${esc(placeholder)}">
    ${pageHelp(helpText)}
    <span class="spacer"></span>
    <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="reload" title="刷新" aria-label="刷新"><i class="bi bi-arrow-clockwise"></i></button>
    ${actionLabel ? `<button type="button" class="btn btn-sm btn-success btn-icon" id="create" title="${esc(actionLabel)}" aria-label="${esc(actionLabel)}"><i class="bi bi-plus-lg"></i></button>` : ""}
  </div>`;
}

function menuBlockingRefresh() {
  return !!document.querySelector("details.more[open], #ctx-menu");
}

function pageVisible() {
  return typeof document.hidden === "undefined" || !document.hidden;
}

function arm(fn, ms) {
  clearInterval(state.timer);
  state.timer = setInterval(() => {
    if (!pageVisible()) return;
    if (!$("#modal").classList.contains("hidden")) return;
    if (menuBlockingRefresh()) return;
    fn(true);
  }, ms);
}

function setDockerPill(info) {
  const el = $("#docker-pill");
  if (info && info.ok) {
    el.className = "pill run";
    el.textContent = "Docker " + (info.version || "已连接");
  } else {
    el.className = "pill bad";
    el.textContent = "Docker 未连接";
    el.title = (info && info.error) || "";
  }
}

async function refreshDocker() {
  try { setDockerPill(await api("/api/docker/ping")); } catch { setDockerPill(null); }
}

function watchDocker() {
  refreshDocker();
  if (!state.dockerTimer) state.dockerTimer = setInterval(refreshDocker, 15000);
}

function fmtAddresses(items) {
  if (!items || !items.length) return '<span class="muted">—</span>';
  return items.map((item) => `<div>${esc(item.ip)}</div><div class="sub">${esc(item.network)}</div>`).join("");
}

function fmtPorts(ports) {
  if (!ports || !ports.length) return '<span class="muted">—</span>';
  return ports.map((p) => {
    const pub = p.public ? `${p.ip ? p.ip + ":" : ""}${p.public}->` : "";
    return esc(pub + p.private + "/" + p.type);
  }).join("<br>");
}

function pill(stateName, status) {
  const cls = { running: "run", paused: "pause", restarting: "warn", dead: "bad" }[stateName] || (stateName === "restarting" ? "warn" : "stop");
  return `<span class="pill ${cls}">${esc(status || stateName || "未知")}</span>`;
}

async function pageOverview(soft) {
  if (soft && !pageVisible()) return;
  let data;
  try {
    data = await api("/api/overview");
  } catch (err) {
    if (!soft) $("#content").innerHTML = banner(err.message);
    return;
  }
  const h = data.host || {};
  const d = data.docker || {};
  setDockerPill(d);
  const certWarn = certAlertsHTML(data.certAlerts || []);
  $("#content").innerHTML = `
    <div class="overview">
      ${certWarn}
      <header class="overview-hero panel">
        <div class="overview-hero-main">
          <div class="overview-kicker"><i class="bi bi-hdd-rack"></i> 主机概览${h.os === "windows" ? pageHelp("当前进程跑在 Windows 上，适合开发调试。正式使用请部署到 Linux 主机。") : ""}</div>
          <h2 class="overview-title">${esc(h.hostname || "本机")}</h2>
          <p class="overview-sub">${esc((h.platform || h.os || "—").trim())} · 已运行 ${esc(fmtUptime(h.uptime))}${h.time ? ` · ${esc(h.timezone || "")}` : ""}</p>
        </div>
        <div class="overview-hero-actions">
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="open-host-term" ${h.os === "windows" ? "disabled" : ""} title="${h.os === "windows" ? "仅 Linux 可用" : "主机终端"}" aria-label="主机终端"><i class="bi bi-terminal"></i></button>
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="open-procs" title="进程 ${h.procCount || 0}" aria-label="进程"><i class="bi bi-list-ul"></i></button>
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="open-service-logs" title="系统日志" aria-label="系统日志"><i class="bi bi-journal-text"></i></button>
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="open-cleanup" title="系统清理" aria-label="系统清理"><i class="bi bi-trash3"></i></button>
        </div>
      </header>
      <section class="overview-section">
        <div class="overview-section-head"><h3>资源</h3><span class="sub">实时占用</span></div>
        <div class="cards cards-4">
          <article class="card"><div class="card-label"><i class="bi bi-cpu"></i> CPU</div><div class="card-value">${(h.cpuPercent || 0).toFixed(1)}%</div><div class="card-sub">${h.cpuCores || 0} 核</div>${meter(h.cpuPercent)}</article>
          <article class="card"><div class="card-label"><i class="bi bi-memory"></i> 内存</div><div class="card-value">${(h.memPercent || 0).toFixed(1)}%</div><div class="card-sub">${fmtBytes(h.memUsed)} / ${fmtBytes(h.memTotal)}</div>${meter(h.memPercent)}</article>
          <article class="card"><div class="card-label"><i class="bi bi-hdd"></i> 磁盘 ${esc(h.diskPath || "")}</div><div class="card-value">${(h.diskPercent || 0).toFixed(1)}%</div><div class="card-sub">${fmtBytes(h.diskUsed)} / ${fmtBytes(h.diskTotal)}</div>${meter(h.diskPercent)}</article>
          <article class="card"><div class="card-label"><i class="bi bi-activity"></i> 负载</div><div class="card-value">${(h.load1 || 0).toFixed(2)}</div><div class="card-sub">${(h.load5 || 0).toFixed(2)} / ${(h.load15 || 0).toFixed(2)}</div></article>
        </div>
      </section>
      <section class="overview-section">
        <div class="overview-section-head"><h3>吞吐</h3><span class="sub">${h.ratesReady ? "近几秒速率" : "约 8 秒后开始计算"}</span></div>
        <div class="cards cards-3">
          <article class="card"><div class="card-label"><i class="bi bi-reception-4"></i> 网络</div><div class="card-value">${fmtRate(h.netRecv, h.ratesReady)}</div><div class="card-sub">${h.ratesReady ? "发送 " + fmtRate(h.netSent, true) : "采集中"}</div></article>
          <article class="card"><div class="card-label"><i class="bi bi-device-hdd"></i> 磁盘 IO</div><div class="card-value">${fmtRate(h.diskRead, h.ratesReady)}</div><div class="card-sub">${h.ratesReady ? "写入 " + fmtRate(h.diskWrite, true) : "采集中"}</div></article>
          <article class="card"><div class="card-label"><i class="bi bi-arrow-left-right"></i> 交换分区</div><div class="card-value">${h.swapTotal ? (h.swapPercent || 0).toFixed(1) + "%" : "未启用"}</div><div class="card-sub">${h.swapTotal ? `${fmtBytes(h.swapUsed)} / ${fmtBytes(h.swapTotal)}` : "没有交换空间"}</div>${h.swapTotal ? meter(h.swapPercent) : ""}</article>
        </div>
      </section>
      <section class="grid-2 overview-panels">
        <article class="panel">
          <h3><i class="bi bi-pc-display"></i> 主机信息</h3>
          <dl class="facts">
            <div><dt>主机名</dt><dd>${esc(h.hostname || "—")}</dd></div>
            <div><dt>面板</dt><dd id="panel-version">${esc(state.panelVersion || "…")}</dd></div>
            <div><dt>系统时间</dt><dd>${esc(h.time || "—")}${h.timezone ? `<div class="sub">${esc(h.timezone)}</div>` : ""}</dd></div>
            <div><dt>系统</dt><dd>${esc((h.platform || h.os || "—").trim())}</dd></div>
            <div><dt>内核</dt><dd>${esc(h.kernel || "—")}</dd></div>
            <div><dt>运行时间</dt><dd>${esc(fmtUptime(h.uptime))}</dd></div>
            <div><dt>文件系统</dt><dd>${mountLines(h.mounts)}</dd></div>
          </dl>
        </article>
        <article class="panel">
          <div class="panel-head">
            <h3><i class="bi bi-box-seam"></i> Docker</h3>
            <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="docker-settings" title="Docker 设置" aria-label="Docker 设置"><i class="bi bi-gear"></i></button>
          </div>
          ${d.ok ? "" : banner(d.error || "无法连接 Docker")}
          <div class="stats">
            <div><b>${d.running || 0}</b><span>运行中</span></div>
            <div><b>${d.stopped || 0}</b><span>已停止</span></div>
            <div><b>${d.images || 0}</b><span>镜像</span></div>
            <div><b>${data.compose ? "可用" : "未安装"}</b><span>Compose</span></div>
          </div>
          <dl class="facts">
            <div><dt>版本</dt><dd>${esc(d.version || "—")}</dd></div>
            <div><dt>名称</dt><dd>${esc(d.name || "—")}</dd></div>
            <div><dt>系统</dt><dd>${esc(d.os || "—")}</dd></div>
            <div><dt>数据目录</dt><dd>${esc(d.rootDir || "—")}</dd></div>
          </dl>
        </article>
      </section>
    </div>`;
  const openProcs = $("#open-procs");
  if (openProcs) bindBusy(openProcs, () => openProcesses());
  const openHostTerm = $("#open-host-term");
  if (openHostTerm && !openHostTerm.disabled) bindBusy(openHostTerm, () => openHostTerminal());
  const openCleanup = $("#open-cleanup");
  if (openCleanup) bindBusy(openCleanup, () => openSystemCleanup());
  const openLogs = $("#open-service-logs");
  if (openLogs) bindBusy(openLogs, () => openServiceLogs());
  const dockerSettings = $("#docker-settings");
  if (dockerSettings) bindBusy(dockerSettings, () => openDockerSettings());
  paintPanelUpdate(state.panelUpdate || null);
}

function setPanelVersionText(version) {
  if (!version) return;
  state.panelVersion = version;
  const ver = $("#ver");
  if (ver) ver.textContent = version;
  const panel = $("#panel-version");
  if (panel) panel.textContent = version;
}

function paintPanelUpdate(info) {
  const btn = $("#panel-update");
  const current = info?.current || state.panelVersion || "";
  if (current) setPanelVersionText(current);
  if (!btn) return;
  btn.classList.remove("side-ver-update", "side-ver-err");
  btn.onclick = null;
  btn.title = "";
  const label = (text) => {
    btn.innerHTML = text;
  };
  if (state.panelUpdating) {
    btn.disabled = true;
    label("正在更新…");
    btn.title = "面板正在更新";
    return;
  }
  if (state.panelUpdateChecking) {
    btn.disabled = true;
    label("检查中…");
    btn.title = "正在检查更新";
    return;
  }
  if (info && info.available && info.supported) {
    btn.disabled = false;
    btn.classList.add("side-ver-update");
    label(`更新到 ${esc(info.latest)}`);
    btn.title = `发现新版本 ${info.latest}，点击安装`;
    btn.onclick = () => runBusy(btn, () => startPanelUpdate(info));
    return;
  }
  btn.disabled = false;
  btn.onclick = () => runBusy(btn, () => checkPanelUpdate());
  if (!info) {
    label(`v<span id="ver">${esc(current || "…")}</span>`);
    btn.title = "点击检查更新";
    return;
  }
  if (info.error) {
    btn.classList.add("side-ver-err");
    label(`v<span id="ver">${esc(current || "…")}</span>`);
    btn.title = info.supported === false ? (info.error || "不能在线更新") : (info.error || "检查更新失败，点击重试");
    return;
  }
  label(`v<span id="ver">${esc(info.current || current || "…")}</span>`);
  btn.title = `已是最新 ${info.current || current}，点击重新检查`;
}

async function checkPanelUpdate() {
  if (state.panelUpdating || state.panelUpdateChecking) return;
  state.panelUpdateChecking = true;
  paintPanelUpdate(state.panelUpdate || null);
  try {
    const info = await api("/api/update");
    state.panelUpdate = info;
    state.panelUpdateAt = Date.now();
    if (info.current) state.panelVersion = info.current;
    if (info.available && info.supported) toast(`发现新版本 ${info.latest}`, "ok");
    else if (!info.error) toast("已是最新版本", "ok");
    else toast(info.error, "err");
  } catch (err) {
    state.panelUpdate = { error: err.message || "无法检查更新", supported: true, current: state.panelVersion || "" };
    toast(err.message || "无法检查更新", "err");
  } finally {
    state.panelUpdateChecking = false;
    paintPanelUpdate(state.panelUpdate || null);
  }
}

async function loadPanelUpdate(force) {
  if (force) return checkPanelUpdate();
  paintPanelUpdate(state.panelUpdate || null);
}

async function startPanelUpdate(info) {
  const btn = $("#panel-update");
  if (!info || !info.latest) return;
  if (!await confirmBox(`更新到 ${info.latest}？面板会中断一会儿，正在运行的容器不会重启。`)) return;
  try {
    await api("/api/update", { method: "POST" });
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  if (btn) btn.dataset.busyKeep = "1";
  state.panelUpdating = true;
  toast("正在更新，面板会短暂中断");
  paintPanelUpdate(info);
  waitForPanelVersion(info.latest);
}

async function waitForPanelVersion(version) {
  const ticket = (state.panelUpdateTicket || 0) + 1;
  state.panelUpdateTicket = ticket;
  const deadline = Date.now() + 180000;
  while (Date.now() < deadline && ticket === state.panelUpdateTicket) {
    await new Promise((resolve) => setTimeout(resolve, 2000));
    try {
      const res = await fetch("/api/health", { cache: "no-store" });
      if (!res.ok) continue;
      const data = await res.json();
      if (data.version === version) {
        toast("已更新到 " + version, "ok");
        location.reload();
        return;
      }
    } catch { /* 面板正在重启 */ }
  }
  if (ticket !== state.panelUpdateTicket) return;
  state.panelUpdating = false;
  toast("更新尚未完成，可查看服务器 /tmp/litepanel-self-update.log", "err");
  loadPanelUpdate(true);
}

async function openServiceLogs() {
  let data;
  try { data = await api("/api/service-logs"); }
  catch (err) { toast(err.message, "err"); return; }
  const items = data.items || [];
  if (!items.length) {
    openModal(modalTitle("bi-journal-text", "系统日志"), `<p class="hint">暂无可用组件日志。</p>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`);
    $("#m-cancel").onclick = closeModal;
    return;
  }
  const rows = items.map((item) => `<button type="button" class="svc-log-item" data-id="${esc(item.id)}">
    <span class="svc-log-ico"><i class="bi ${item.source === "container" ? "bi-box" : "bi-terminal"}"></i></span>
    <span class="svc-log-main"><strong>${esc(item.label)}</strong><span class="sub">${esc(item.description || "")}</span></span>
    <i class="bi bi-chevron-right"></i>
  </button>`).join("");
  openModal(modalTitle("bi-journal-text", "系统日志", "LitePanel / Docker 读取 journal；OpenResty 读取容器标准输出。清空显示只隐藏此前内容，不删除磁盘日志。"), `<div class="svc-log-list">${rows}</div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`, true);
  $("#m-cancel").onclick = closeModal;
  document.querySelectorAll("#modal .svc-log-item").forEach((btn) => {
    btn.onclick = () => openServiceLogView(btn.dataset.id, items.find((x) => x.id === btn.dataset.id)?.label || btn.dataset.id);
  });
}

function openServiceLogView(id, label) {
  openLogViewer({
    title: "日志 · " + label,
    fetchLogs: async (tail) => {
      const data = await api("/api/service-logs/" + encodeURIComponent(id) + "?tail=" + tail);
      return data.content || "";
    },
    onClear: () => api("/api/service-logs/" + encodeURIComponent(id) + "/clear", { method: "POST" }),
    clearConfirm: `清空 ${label} 的日志显示？之后只显示新产生的内容（不删除磁盘日志）。`,
    onBack: () => openServiceLogs(),
  });
}

async function openSystemCleanup() {
  let data;
  try { data = await api("/api/cleanup"); }
  catch (err) { toast(err.message, "err"); return; }
  const items = (data.items || []).filter((item) => item && item.available !== false && item.id !== "system-unsupported");
  if (data.dockerError) {
    toast("Docker 扫描失败：" + data.dockerError, "err");
  }
  if (!items.length) {
    openModal(modalTitle("bi-trash3", "系统清理"), `<p class="hint">当前没有可清理项，或主机不支持系统清理。</p>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`);
    $("#m-cancel").onclick = closeModal;
    return;
  }
  const optOut = new Set(["docker-volumes", "old-kernels", "panel-backups"]);
  const rows = items.map((item) => {
    const bytes = Number(item.bytes) > 0 ? fmtBytes(item.bytes) : (item.id === "docker-networks" ? "—" : "约 0 B");
    const count = item.count ? `${item.count} 项` : "";
    const checked = optOut.has(item.id) ? "" : "checked";
    return `<label class="check cleanup-item">
      <input type="checkbox" data-clean="${esc(item.id)}" ${checked}>
      <span class="cleanup-main">
        <strong>${esc(item.label)}</strong>
        <span class="sub">${esc(item.description || "")}${item.hint ? " · " + esc(item.hint) : ""}</span>
      </span>
      <span class="cleanup-meta"><span>${esc(count)}</span><span>${esc(bytes)}</span></span>
    </label>`;
  }).join("");
  openModal(modalTitle("bi-trash3", "系统清理", "先勾选要清理的内容。体积为估算值，实际释放以执行为准。数据卷、旧内核、过期备份默认不勾选。"), `<form class="form">
    <div class="cleanup-list wide">${rows}</div>
  </form>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-outline-danger" id="m-ok"><i class="bi bi-trash3"></i> 开始清理</button>`, true);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    const selected = [...document.querySelectorAll("#modal [data-clean]:checked")].map((el) => el.dataset.clean);
    if (!selected.length) return toast("请至少选择一项", "err");
    if (selected.includes("docker-volumes") && !await confirmBox("将删除未使用的数据卷，其中可能有业务数据。确认继续？")) return;
    if (selected.includes("old-kernels") && !await confirmBox("将卸载未在运行的旧内核包。若需救援启动，请确认后再继续。")) return;
    if (selected.includes("panel-backups") && !await confirmBox("将删除超过 30 天的面板备份文件，删除后无法恢复。确认继续？")) return;
    if (!await confirmBox(`确认清理选中的 ${selected.length} 项？此操作不可恢复。`)) return;
    try {
      const started = await api("/api/cleanup", { method: "POST", body: { items: selected } });
      closeModal();
      noteTask(started.task);
      openTaskPanel();
      toast("正在清理", "ok");
    } catch (err) {
      toast(err.output || err.message, "err");
    }
  });
}

async function openDockerSettings() {
  let data;
  try { data = await api("/api/docker/settings"); }
  catch (err) { toast(err.message, "err"); return; }
  const s = data.settings || {};
  const mirrors = (s.registryMirrors || []).join("\n");
  const insecure = (s.insecureRegistries || []).join("\n");
  const liveHelp = (s.liveMirrors || []).length
    ? `当前引擎生效的镜像源：${(s.liveMirrors || []).join("，")}。每行一个 http(s) 地址；留空表示清除。只会改 daemon.json 对应项。私有 HTTP 仓库写主机名或 host:port，每行一个。`
    : `保存后需重启 Docker 才会生效。配置文件：${s.path || "/etc/docker/daemon.json"}。每行一个 http(s) 地址；留空表示清除。只会改 daemon.json 对应项。私有 HTTP 仓库写主机名或 host:port，每行一个。`;
  openModal(modalTitle("bi-gear", "Docker 设置"), formShell([
    {
      id: "mirror",
      icon: "bi-hdd-network",
      label: "镜像源",
      help: liveHelp,
      html: `<label class="wide">registry-mirrors<textarea id="dk-mirrors" class="code" spellcheck="false" placeholder="https://mirror.aliyuncs.com">${esc(mirrors)}</textarea></label>
        <label class="wide">insecure-registries<textarea id="dk-insecure" class="code" spellcheck="false" placeholder="192.168.1.10:5000">${esc(insecure)}</textarea></label>`,
    },
    {
      id: "log",
      icon: "bi-journal-text",
      label: "日志",
      help: "对应 log-opts 的 max-size / max-file。两项都留空则去掉这两项；若写入会确保 log-driver 为 json-file。重启会短暂中断容器管理接口，容器通常按重启策略恢复。保存前会备份 daemon.json.bak。",
      html: `<label>单文件大小上限<input id="dk-log-size" value="${esc(s.logMaxSize || "")}" placeholder="10m"></label>
        <label>保留文件数<input id="dk-log-file" inputmode="numeric" value="${esc(s.logMaxFile || "")}" placeholder="3"></label>
        <div class="wide checks"><label class="check"><input type="checkbox" id="dk-restart"> 保存后重启 Docker</label></div>`,
    },
  ], "dk-form"), `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button>
    <button type="button" class="btn btn-outline-secondary btn-icon" id="dk-restart-now" title="仅重启" aria-label="仅重启"><i class="bi bi-arrow-repeat"></i></button>
    <button type="button" class="btn btn-success" id="m-save"><i class="bi bi-check-lg"></i> 保存</button>`, true);
  bindFormNav("dk-form");
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-save"), () => saveDockerSettings());
  bindBusy($("#dk-restart-now"), () => restartDockerNow());
}

function linesToList(text) {
  return String(text || "").split(/\r?\n/).map((s) => s.trim()).filter(Boolean);
}

async function saveDockerSettings() {
  return withBusyKey("docker:settings", async () => {
    const restart = !!($("#dk-restart") && $("#dk-restart").checked);
    if (restart && !await confirmBox("保存并重启 Docker？容器管理会短暂不可用。")) return;
    const body = {
      registryMirrors: linesToList($("#dk-mirrors").value),
      insecureRegistries: linesToList($("#dk-insecure").value),
      logMaxSize: $("#dk-log-size").value.trim(),
      logMaxFile: $("#dk-log-file").value.trim(),
      restart,
    };
    try {
      const data = await api("/api/docker/settings", { method: "PUT", body });
      closeModal();
      if (data.task) {
        noteTask(data.task);
        openTaskPanel();
        toast("已保存，正在重启 Docker", "ok");
      } else {
        toast("已保存。重启后生效", "ok");
      }
      pageOverview(true);
    } catch (err) {
      toast(err.output || err.message, "err");
    }
  });
}

async function restartDockerNow() {
  return withBusyKey("docker:restart", async () => {
    if (!await confirmBox("仅重启 Docker 服务？容器管理会短暂不可用。")) return;
    try {
      const data = await api("/api/docker/restart", { method: "POST", body: {} });
      closeModal();
      noteTask(data.task);
      openTaskPanel();
      toast("正在重启 Docker", "ok");
    } catch (err) {
      toast(err.output || err.message, "err");
    }
  });
}

function fmtRate(n, ready) {
  if (!ready) return "采集中";
  return fmtBytes(n) + "/s";
}

function mountLines(list) {
  if (!list || !list.length) return "—";
  return list.map((item) => `${esc(item.path)} ${Number(item.percent || 0).toFixed(0)}%（${esc(item.fs || "")}）`).join("<br>");
}

function openProcesses() {
  state.procOpen = true;
  state.procSort = state.procSort || "cpu";
  openModal(modalTitle("bi-list-ul", "进程"), `
    <div class="toolbar">
      <input class="search" id="proc-q" placeholder="搜索进程、用户、命令或端口">
      <label class="check"><input type="checkbox" id="proc-kernel">显示内核线程</label>
      <span class="spacer"></span>
      <button type="button" class="btn btn-sm btn-outline-secondary" data-sort="cpu">按 CPU</button>
      <button type="button" class="btn btn-sm btn-outline-secondary" data-sort="mem">按内存</button>
    </div>
    <p class="hint" id="proc-hint">正在读取进程…</p>
    <div class="table-wrap proc-wrap"><table class="table table-hover table-sm mb-0"><thead><tr>
      <th>PID</th><th>用户</th><th>状态</th><th>CPU</th><th>内存</th><th>常驻内存</th><th>运行</th><th>进程</th>
    </tr></thead><tbody id="proc-body"></tbody></table></div>
    <h3 class="proc-title">监听端口</h3>
    <div class="table-wrap listen-wrap"><table class="table table-hover table-sm mb-0"><thead><tr>
      <th>协议</th><th>地址</th><th>端口</th><th>进程</th><th>PID</th>
    </tr></thead><tbody id="listen-body"></tbody></table></div>`,
    `<button type="button" class="btn btn-outline-secondary" id="c-no">关闭</button>`, true);
  $("#modal .dialog").classList.add("xwide");
  $("#c-no").onclick = closeModal;
  $("#proc-q").addEventListener("input", paintProcesses);
  $("#proc-kernel").addEventListener("change", paintProcesses);
  document.querySelectorAll("#modal-body [data-sort]").forEach((btn) => {
    btn.onclick = () => { state.procSort = btn.dataset.sort; paintProcesses(); };
  });
  clearInterval(state.procTimer);
  loadProcesses();
  state.procTimer = setInterval(loadProcesses, 5000);
}

async function loadProcesses() {
  if (!state.procOpen || !pageVisible()) return;
  try {
    const data = await api("/api/processes");
    if (!state.procOpen) return;
    state.procs = data.items || [];
    state.listens = data.listens || [];
    paintProcesses();
  } catch (err) {
    const hint = $("#proc-hint");
    if (hint) hint.textContent = err.message;
  }
}

function paintProcesses() {
  const body = $("#proc-body");
  if (!body) return;
  const q = ($("#proc-q")?.value || "").toLowerCase();
  const showKernel = !!$("#proc-kernel")?.checked;
  document.querySelectorAll("#modal-body [data-sort]").forEach((btn) => {
    btn.classList.toggle("btn-success", btn.dataset.sort === state.procSort);
    btn.classList.toggle("btn-outline-secondary", btn.dataset.sort !== state.procSort);
  });
  const hiddenKernel = state.procs.filter((row) => row.kernel).length;
  let rows = state.procs.filter((row) => {
    if (!showKernel && row.kernel) return false;
    const text = `${row.pid} ${row.user} ${row.name} ${row.status} ${row.cmdline || ""}`.toLowerCase();
    return !q || text.includes(q);
  });
  rows.sort((a, b) => state.procSort === "mem" ? (b.mem - a.mem) || (b.rss - a.rss) : (b.cpu - a.cpu) || (b.rss - a.rss));
  body.innerHTML = rows.length ? rows.map((row) => `<tr class="${procRowClass(row)}">
      <td>${row.pid}</td>
      <td>${esc(row.user || "—")}</td>
      <td>${esc(row.status || "—")}</td>
      <td>${Number(row.cpu || 0).toFixed(1)}%</td>
      <td>${Number(row.mem || 0).toFixed(1)}%</td>
      <td>${fmtBytes(row.rss)}</td>
      <td>${esc(fmtUptime(row.running))}</td>
      <td><div class="name">${esc(row.name || "—")}</div>${row.cmdline ? `<div class="sub" title="${esc(row.cmdline)}">${esc(row.cmdline)}</div>` : ""}</td>
    </tr>`).join("") : `<tr><td class="empty" colspan="8">没有匹配的进程</td></tr>`;
  const listens = state.listens.filter((row) => {
    const text = `${row.proto} ${row.addr} ${row.port} ${row.name || ""} ${row.pid}`.toLowerCase();
    return !q || text.includes(q);
  });
  $("#listen-body").innerHTML = listens.length ? listens.map((row) => `<tr>
      <td>${esc(row.proto || "tcp")}</td>
      <td>${esc(row.addr || "—")}</td>
      <td>${row.port || 0}</td>
      <td>${esc(row.name || "—")}</td>
      <td>${row.pid || "—"}</td>
    </tr>`).join("") : `<tr><td class="empty" colspan="5">没有监听端口</td></tr>`;
  const hint = $("#proc-hint");
  if (hint) {
    const kernelNote = showKernel ? "" : `，已隐藏内核线程 ${hiddenKernel} 个`;
    hint.textContent = `共 ${state.procs.length} 个进程，当前显示 ${rows.length} 个${kernelNote}。CPU 按单核 100% 计算。命令行中的密码已隐藏，这里只能查看。`;
  }
}

function procRowClass(row) {
  if (row.status === "僵尸" || row.cpu >= 90 || row.mem >= 40) return "bad";
  if (row.cpu >= 50 || row.mem >= 20) return "warn";
  return "";
}

function moreMenu(html) {
  if (!html) return "";
  return `<details class="more"><summary><i class="bi bi-three-dots"></i> 更多</summary><div class="more-menu">${html}</div></details>`;
}

function systemContainer(row) {
  return row.origin === "database" || row.origin === "gateway";
}

function paintContainers(force) {
  if (!force && menuBlockingRefresh()) return;
  const q = ($("#q")?.value || "").toLowerCase();
  const rows = state.rows.filter((row) => {
    if (!state.showSystem && systemContainer(row)) {
      const reveal = (state.revealContainer || "").toLowerCase();
      if (!reveal || (row.name || "").toLowerCase() !== reveal) return false;
    }
    const ips = (row.addresses || []).map((item) => `${item.ip} ${item.network}`).join(" ");
    return !q || `${row.name} ${row.image} ${row.status} ${ips}`.toLowerCase().includes(q);
  });
  const storms = (state.rows || []).filter((row) => row.restartStorm);
  const stormBox = $("#c-storm");
  if (stormBox) {
    stormBox.classList.toggle("hidden", !storms.length);
    if (storms.length) {
      const names = storms.map((row) => `${esc(row.name || shortId(row.id))}（${row.restartCount || 0} 次）`).join("、");
      stormBox.innerHTML = `<div class="banner warn"><i class="bi bi-exclamation-triangle"></i> 检测到重启风暴：${names}。会拖高 dockerd CPU，建议立即停止自动重启。</div>
        <div class="ops">${storms.map((row) => `<button type="button" class="btn btn-sm btn-danger" data-act="quell-storm" data-id="${esc(row.id)}" data-name="${esc(row.name)}"><i class="bi bi-stop-circle"></i> 停止 ${esc(row.name || shortId(row.id))} 自动重启</button>`).join("")}</div>`;
    }
  }
  const toggle = $("#toggle-system");
  if (toggle) {
    toggle.innerHTML = state.showSystem ? `<i class="bi bi-eye-slash"></i>` : `<i class="bi bi-eye"></i>`;
    toggle.title = state.showSystem ? "隐藏系统容器" : "展示系统容器";
    toggle.setAttribute("aria-label", toggle.title);
  }
  const body = $("#c-body");
  if (!body) return;
  body.innerHTML = rows.length ? rows.map((row) => {
    const running = row.state === "running";
    const id = esc(row.id);
    const name = esc(row.name);
    const statusText = row.restartStorm
      ? `${row.status || row.state} · 重启风暴 ${row.restartCount || 0} 次`
      : (row.restartCount > 0 ? `${row.status || row.state} · 已重启 ${row.restartCount} 次` : row.status);
    return `<tr data-cid="${id}" class="ctx-row${row.restartStorm ? " row-warn" : ""}">
      <td><input type="checkbox" data-pick="${id}" ${state.picked[row.id] ? "checked" : ""}></td>
      <td><div class="name clip-line">${esc(row.name || shortId(row.id))}</div><div class="sub clip-line" title="${id}">${esc(shortId(row.id))}</div></td>
      <td><div class="clip-line" title="${esc(row.image)}">${esc(row.image)}</div></td>
      <td data-col="state"><div class="clip-line">${pill(row.restartStorm ? "restarting" : row.state, statusText)}</div>${healthPill(row.healthStatus)}</td>
      <td>${foldText(portLines(row.ports), "port:" + row.id)}</td>
      <td>${foldText(addressLines(row.addresses), "addr:" + row.id)}</td>
      <td data-col="cpu">${statCell(row.id, row.name, "cpu")}</td>
      <td data-col="mem">${statCell(row.id, row.name, "mem")}</td>
      <td class="ops">
        ${row.restartStorm ? `<button type="button" class="btn btn-sm btn-danger" data-act="quell-storm" data-id="${id}" data-name="${name}"><i class="bi bi-stop-circle"></i> 停自动重启</button>` : ""}
        ${moreMenu(containerMenuHTML(row, running))}
      </td>
    </tr>`;
  }).join("") : emptyCell(9, state.rows.some(systemContainer) && !state.showSystem ? "没有业务容器" : "没有容器", "bi-box-seam");
}

function containerById(id) {
  return (state.rows || []).find((row) => row.id === id);
}

function portLines(ports) {
  return (ports || []).map((p) => {
    const pub = p.public ? `${p.ip ? p.ip + ":" : ""}${p.public}->` : "";
    return pub + p.private + "/" + p.type;
  });
}

function addressLines(items) {
  return (items || []).map((item) => item.ip + (item.network ? " · " + item.network : ""));
}

function foldText(lines, key) {
  const items = (lines || []).filter(Boolean);
  if (!items.length) return '<span class="muted">—</span>';
  const open = !!state.rowFold[key];
  const shown = items.length <= 2 || open ? items : items.slice(0, 2);
  let html = shown.map((line) => `<div class="clip-line" title="${esc(line)}">${esc(line)}</div>`).join("");
  if (items.length > 2) {
    html += `<button type="button" class="fold-toggle" data-fold="${esc(key)}">${open ? "收起" : `展开 ${items.length - 2} 项`}</button>`;
  }
  return html;
}

function healthText(status) {
  return { healthy: "健康", unhealthy: "异常", starting: "检查中" }[status] || "未配置";
}

function healthPill(status) {
  const map = { healthy: ["run", "健康"], unhealthy: ["bad", "异常"], starting: ["warn", "检查中"] };
  const item = map[status];
  if (!item) return "";
  return `<div class="clip-line"><span class="pill ${item[0]}">${item[1]}</span></div>`;
}

function recordStatHistory(items) {
  const now = Date.now();
  state.statHistory = state.statHistory || {};
  Object.entries(items || {}).forEach(([id, stat]) => {
    const arr = state.statHistory[id] || [];
    const last = arr[arr.length - 1];
    if (!last || now - last.t >= 8000) {
      arr.push({
        t: now,
        cpu: Number(stat.cpu) || 0,
        mem: Number(stat.memPercent) || 0,
        memUsed: Number(stat.memUsed) || 0,
      });
    }
    while (arr.length > 36) arr.shift();
    state.statHistory[id] = arr;
  });
}

function sparkline(points, key) {
  if (!points || points.length < 2) return "";
  const vals = points.map((p) => Number(p[key]) || 0);
  const max = Math.max(1, ...vals);
  const w = 76;
  const h = 16;
  const step = w / (vals.length - 1);
  const d = vals.map((v, i) => `${i ? "L" : "M"}${(i * step).toFixed(1)},${(h - 1 - (v / max) * (h - 2)).toFixed(1)}`).join(" ");
  return `<svg class="spark" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}" aria-hidden="true"><path d="${d}" /></svg>`;
}

function statCell(id, name, kind) {
  const stat = state.stats[id];
  const hist = (state.statHistory && state.statHistory[id]) || [];
  const text = !stat
    ? "—"
    : (kind === "cpu"
      ? stat.cpu.toFixed(1) + "%"
      : `${fmtBytes(stat.memUsed)} ${Number(stat.memPercent || 0).toFixed(0)}%`);
  return `<div class="cell-stat" data-act="chart" data-id="${esc(id)}" data-name="${esc(name || "")}" title="查看资源曲线"><div>${esc(text)}</div>${sparkline(hist, kind === "cpu" ? "cpu" : "mem")}</div>`;
}

function containerMenuHTML(row, running) {
  const paused = row.state === "paused";
  const id = esc(row.id);
  const name = esc(row.name);
  const image = esc(row.image || "");
  const managed = !row.origin;
  return `
    ${managed ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="update" data-id="${id}" data-name="${name}" data-image="${image}"><i class="bi bi-cloud-arrow-down"></i> 更新镜像</button>` : ""}
    ${managed ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="recreate" data-id="${id}" data-name="${name}"><i class="bi bi-arrow-repeat"></i> 只重建</button>` : ""}
    ${managed ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="edit" data-id="${id}"><i class="bi bi-pencil"></i> 编辑</button>` : ""}
    ${managed ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="commit" data-id="${id}" data-name="${name}" data-image="${image}"><i class="bi bi-box"></i> 提交为镜像</button>` : ""}
    ${paused ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="unpause" data-id="${id}"><i class="bi bi-play"></i> 恢复</button>` : ""}
    ${running ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="pause" data-id="${id}"><i class="bi bi-pause"></i> 暂停</button>` : ""}
    ${running || row.state === "restarting" ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="stop" data-id="${id}"><i class="bi bi-stop"></i> 停止</button>` : `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="start" data-id="${id}"><i class="bi bi-play"></i> 启动</button>`}
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="restart" data-id="${id}"><i class="bi bi-arrow-clockwise"></i> 重启</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="logs" data-id="${id}" data-name="${name}"><i class="bi bi-journal-text"></i> 日志</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="logs-down" data-id="${id}" data-name="${name}"><i class="bi bi-download"></i> 下载日志</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="chart" data-id="${id}" data-name="${name}"><i class="bi bi-graph-up"></i> 资源曲线</button>
    ${running ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="term" data-id="${id}" data-name="${name}"><i class="bi bi-terminal"></i> 终端</button>` : ""}
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="detail" data-id="${id}"><i class="bi bi-info-circle"></i> 详情</button>
    ${managed ? `<button type="button" class="btn btn-sm btn-outline-danger" data-act="remove" data-id="${id}" data-name="${name}"><i class="bi bi-trash"></i> 删除</button>` : ""}`;
}

function onContainerContextMenu(event) {
  const rowEl = event.target.closest("tr.ctx-row");
  if (!rowEl || !rowEl.dataset.cid) return;
  const row = containerById(rowEl.dataset.cid);
  if (!row) return;
  openCtxMenu(event, rowEl, containerMenuHTML(row, row.state === "running"), (btn) => onContainerClick({ target: btn }));
}

function containersFingerprint(rows) {
  return (rows || []).map((row) => [
    row.id, row.state, row.status, row.image, row.name,
    (row.ports || []).map((p) => `${p.public || ""}:${p.private}/${p.type}`).join(","),
    (row.addresses || []).map((a) => `${a.ip}@${a.network}`).join(","),
  ].join("|")).join("\n");
}

function paintContainerStatsOnly() {
  const body = $("#c-body");
  if (!body) return;
  body.querySelectorAll("tr[data-cid]").forEach((tr) => {
    const id = tr.dataset.cid;
    const row = containerById(id);
    const name = row ? row.name : "";
    const cpuEl = tr.querySelector("[data-col=cpu]");
    const memEl = tr.querySelector("[data-col=mem]");
    if (cpuEl) cpuEl.innerHTML = statCell(id, name, "cpu");
    if (memEl) memEl.innerHTML = statCell(id, name, "mem");
  });
}

function runningContainerIds(rows) {
  return (rows || []).filter((row) => row.state === "running" && row.id).map((row) => row.id);
}

async function fetchContainerStats(ids) {
  const list = ids && ids.length ? ids : runningContainerIds(state.rows);
  if (!list.length) {
    state.stats = {};
    return;
  }
  const qs = "?ids=" + list.map(encodeURIComponent).join(",");
  const data = await api("/api/container-stats" + qs);
  state.stats = data.items || {};
  recordStatHistory(state.stats);
}

async function pageContainers(soft) {
  if (soft && !pageVisible()) return;
  try {
    const data = await api("/api/containers");
    state.rows = data.items || [];
  } catch (err) {
    if (!soft) $("#content").innerHTML = banner(err.message);
    return;
  }
  const fp = containersFingerprint(state.rows);
  const needShell = !soft || !$("#c-body");
  const needFullPaint = needShell || fp !== state.containersFp;
  state.containersFp = fp;

  if (needShell) {
    $("#content").innerHTML = toolbar("搜索容器或镜像", "创建容器", "右键或「更多」可重建、提交镜像、下载日志和查看资源曲线。端口和 IP 超过两行会折叠。业务容器默认「失败最多重启 1 次」。") + `
      <div id="c-storm" class="hidden storm-box"></div>
      <div class="table-wrap"><table class="table table-hover table-sm mb-0" id="c-table"><thead><tr>
        <th><input type="checkbox" data-pick="all" title="全选"></th>
        <th>名称</th><th>镜像</th><th>状态</th><th>端口</th><th>内网 IP</th><th>CPU</th><th>内存</th><th>操作</th>
      </tr></thead><tbody id="c-body"></tbody></table></div>`;
    $("#create").insertAdjacentHTML("beforebegin", `<button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="toggle-system" title="展示系统容器" aria-label="展示系统容器"><i class="bi bi-eye"></i></button><button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="export-compose" title="打包 Compose" aria-label="打包 Compose"><i class="bi bi-filetype-yml"></i></button>`);
    $("#toggle-system").onclick = () => {
      state.showSystem = !state.showSystem;
      paintContainers(true);
    };
    $("#q").oninput = () => {
      state.revealContainer = "";
      paintContainers(true);
    };
    $("#reload").onclick = () => pageContainers(false);
    bindBusy($("#create"), () => openCreateContainer());
    bindBusy($("#export-compose"), () => openExportCompose());
    $("#c-table").onclick = onContainerTable;
    $("#c-table").oncontextmenu = onContainerContextMenu;
    $("#c-storm").onclick = onContainerClick;
  }
  if (state.revealContainer && $("#q")) $("#q").value = state.revealContainer;
  if (needFullPaint) paintContainers(true);
  fetchContainerStats(runningContainerIds(state.rows)).then(() => {
    paintContainerStatsOnly();
  }).catch(() => {});
}

function onContainerTable(event) {
  const fold = event.target.closest("[data-fold]");
  if (fold) {
    const key = fold.dataset.fold;
    state.rowFold[key] = !state.rowFold[key];
    paintContainers(true);
    return;
  }
  const box = event.target.closest("[data-pick]");
  if (!box) return onContainerClick(event);
  if (box.dataset.pick === "all") {
    const visible = [...document.querySelectorAll("#c-body [data-pick]")].map((el) => el.dataset.pick);
    visible.forEach((id) => {
      if (box.checked) state.picked[id] = true;
      else delete state.picked[id];
    });
    paintContainers(true);
    return;
  }
  if (box.checked) state.picked[box.dataset.pick] = true;
  else delete state.picked[box.dataset.pick];
}

function downloadText(name, text, type) {
  const blob = new Blob([text], { type: type || "text/yaml" });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function composeFileName(name) {
  const base = (name || "docker-compose").trim().replace(/[\\/:*?"<>|]+/g, "-") || "docker-compose";
  return /\.ya?ml$/i.test(base) ? base : base + ".yml";
}

function composeProjectNameOK(name) {
  return /^[a-z0-9][a-z0-9_-]{0,62}$/.test(String(name || "").trim());
}

function composeProjectNameHint() {
  return "须小写字母、数字、下划线或中横线，并以字母或数字开头（Docker Compose 限制，不能大写）";
}

function guardComposeProjectName(raw) {
  const name = String(raw || "").trim();
  if (!name) {
    toast("请填写项目名称", "err");
    return "";
  }
  if (!composeProjectNameOK(name)) {
    toast(composeProjectNameHint(), "err");
    return "";
  }
  return name;
}

async function openExportCompose() {
  const ids = Object.keys(state.picked);
  if (!ids.length) {
    toast("请先勾选容器", "err");
    return;
  }
  let data;
  try {
    data = await api("/api/compose/export", { method: "POST", body: { ids } });
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  state.exportOverwrite = "";
  disposeCodeMirror();
  openModal(modalTitle("bi-filetype-yml", "打包 Compose", `已选 ${ids.length} 个容器。同名容器还在运行时，直接启动会因为名称冲突失败。`), `<form class="form" id="export-form">
      <label><span class="label-text">项目名称${pageHelp(composeProjectNameHint())}</span><input id="f-name" value="export" maxlength="63" spellcheck="false" placeholder="export"></label>
      <div id="cm-host" class="cm-host cm-host-modal"></div>
    </form>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button>
     <button type="button" class="btn btn-outline-secondary" id="m-down">下载</button>
     <button type="button" class="btn btn-success" id="m-save">保存到 Compose</button>`, "log");
  state.cm = createPanelCM($("#cm-host"), {
    doc: data.content || "",
    filename: "docker-compose.yml",
    onChange() { state.cmDirty = true; },
  });
  state.cmDirty = false;
  setTimeout(() => state.cm && state.cm.focus(), 0);
  const exportName = $("#f-name");
  if (exportName) {
    exportName.oninput = () => {
      const v = exportName.value.trim();
      exportName.classList.toggle("is-invalid", v.length > 0 && !composeProjectNameOK(v));
      exportName.title = v && !composeProjectNameOK(v) ? composeProjectNameHint() : "";
    };
  }
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-down"), () => downloadText(composeFileName($("#f-name").value), state.cm ? state.cm.getValue() : ""));
  bindBusy($("#m-save"), () => saveExportedCompose());
}

async function saveExportedCompose() {
  const name = guardComposeProjectName($("#f-name").value);
  if (!name) return;
  const content = state.cm ? state.cm.getValue() : "";
  try {
    const items = (await api("/api/compose")).items || [];
    if (items.some((item) => item.name === name) && state.exportOverwrite !== name) {
      state.exportOverwrite = name;
      toast("同名项目已存在，再点一次保存会覆盖", "err");
      return;
    }
    await api("/api/compose", { method: "POST", body: { name, content } });
    state.exportOverwrite = "";
    state.picked = {};
    closeModal();
    toast("已保存到 Compose", "ok");
  } catch (err) {
    toast(err.message, "err");
  }
}

async function onContainerClick(event) {
  const btn = event.target.closest("[data-act]");
  if (!btn) return;
  return runBusy(btn, async () => {
    const id = btn.dataset.id;
    const act = btn.dataset.act;
    const name = btn.dataset.name || shortId(id);
    const lock = `container:${id}:${act}`;
    return withBusyKey(lock, async () => {
      try {
        if (act === "logs") return openLogs(id, name);
        if (act === "logs-down") return downloadContainerLogs(id, name);
        if (act === "chart") return openResourceChart(id, name);
        if (act === "commit") return openCommitContainer(id, name, btn.dataset.image);
        if (act === "recreate") return recreateContainer(id, name);
        if (act === "edit") return openEditContainer(id);
        if (act === "detail") return openDetail(id);
        if (act === "term") return openContainerTerminal(id, name);
        if (act === "update") {
          const image = btn.dataset.image || "当前镜像";
          if (!await confirmBox(`拉取 ${image} 的最新镜像，并在有新版本时按原配置重建 ${name}？端口、挂载和网络保持不变。镜像没有变化时不会重启。`)) return;
          const data = await api("/api/containers/" + encodeURIComponent(id) + "/update", { method: "POST" });
          noteTask(data.task);
          openTaskPanel();
          toast("正在更新容器", "ok");
          return;
        }
        if (act === "remove") {
          if (!await confirmBox(`删除容器 ${name}？运行中的容器会被强制停止。`)) return;
          await api("/api/containers/" + encodeURIComponent(id) + "?force=1", { method: "DELETE" });
          toast("已删除", "ok");
          return pageContainers(false);
        }
        if (act === "quell-storm") {
          if (!await confirmBox(`停止 ${name} 的自动重启？会把重启策略改为 no 并强制停止容器，避免崩溃循环拖垮 Docker。`)) return;
          await api("/api/containers/" + encodeURIComponent(id) + "/quell-storm", { method: "POST" });
          toast("已停止自动重启", "ok");
          return pageContainers(false);
        }
        await api("/api/containers/" + encodeURIComponent(id) + "/" + act, { method: "POST" });
        toast("操作已提交", "ok");
        pageContainers(true);
      } catch (err) {
        toast(err.message, "err");
      }
    });
  });
}

function imageSelectHTML(images, containers) {
  const usedRefs = new Set();
  (containers || []).forEach((row) => {
    const image = String(row.image || "").trim();
    if (!image) return;
    usedRefs.add(image);
    if (image.startsWith("sha256:")) usedRefs.add(image.slice(7));
  });
  const choices = [];
  images.forEach((image, index) => {
    const tags = (image.tags || []).filter((tag) => tag && tag !== "<none>");
    const refs = tags.length ? tags : (image.id ? [image.id] : []);
    const count = Number(image.containers);
    let used = count > 0;
    if (count < 0 || Number.isNaN(count)) {
      const id = String(image.id || "");
      used = tags.some((tag) => usedRefs.has(tag)) || usedRefs.has(id) || usedRefs.has(id.replace(/^sha256:/, ""));
    }
    refs.forEach((ref) => {
      choices.push({
        ref,
        label: tags.length ? ref : `未命名 ${shortId(image.id)}`,
        used,
        index,
      });
    });
  });
  choices.sort((a, b) => (a.used === b.used ? a.index - b.index : (a.used ? 1 : -1)));
  const option = (item) => `<option value="${esc(item.ref)}">${esc(item.label)}</option>`;
  const group = (label, items) => items.length ? `<optgroup label="${label}">${items.map(option).join("")}</optgroup>` : "";
  const unused = choices.filter((item) => !item.used);
  const used = choices.filter((item) => item.used);
  if (!choices.length) return `<option value="">还没有已下载的镜像</option>`;
  return `<option value="">请选择镜像</option>${group("未使用", unused)}${group("使用中", used)}`;
}

async function openCreateContainer(prefill) {
  let nets = [];
  let images = [];
  let containers = [];
  try {
    [nets, images, containers] = await Promise.all([
      api("/api/networks").then((data) => data.items || []).catch(() => []),
      api("/api/images").then((data) => data.items || []),
      api("/api/containers").then((data) => data.items || []).catch(() => []),
    ]);
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  const checks = nets.filter((item) => item.name !== "host" && item.name !== "none").map((item) => {
    const shared = item.name === "litepanel";
    const lock = shared ? "disabled" : "";
    return `<label class="check"><input type="checkbox" value="${esc(item.name)}" ${shared ? "checked" : ""} ${lock}>${esc(item.name)}${shared ? "（统一网络）" : ""}</label>`;
  }).join("");
  openModal(modalTitle("bi-box-seam", "创建容器"), formShell([
    {
      id: "base",
      icon: "bi-sliders",
      label: "基本",
      help: "只列出本机已下载镜像，未使用的排在前面。业务容器默认失败只重启 1 次，避免崩溃循环拖垮 dockerd。",
      html: `<label>名称<input id="f-name" placeholder="可留空，由 Docker 生成"></label>
        <label class="wide">镜像<select id="f-image">${imageSelectHTML(images, containers)}</select></label>
        <label class="wide">启动命令<input id="f-cmd" placeholder="空格分隔，留空则使用镜像默认命令"></label>
        <label>重启策略<select id="f-restart">
          <option value="on-failure:1">失败最多重启 1 次</option>
          <option value="on-failure:5">失败最多重启 5 次</option>
          <option value="unless-stopped">unless-stopped（无限）</option>
          <option value="always">always（无限）</option>
          <option value="on-failure:0">on-failure（无限）</option>
          <option value="no">no（不自动重启）</option>
        </select></label>
        <div class="wide checks"><label class="check"><input type="checkbox" id="f-start" checked>创建后立即启动</label></div>`,
    },
    {
      id: "net",
      icon: "bi-diagram-2",
      label: "网络",
      help: "除宿主机网络和无网络外，都会留在统一网络 litepanel，IP 由 Docker 分配。",
      html: `<label class="wide">网络方式<select id="f-mode">
          <option value="networks">加入选定网络</option>
          <option value="host">宿主机网络</option>
          <option value="none">无网络</option>
        </select></label>
        <div class="wide checks" id="f-nets">${checks || '<span class="sub">没有可选网络</span>'}</div>
        ${lineFieldHTML("le-ports", "ports", "端口", "每行一个映射。绑定可选全部网卡或仅本机。也可切换到文本模式批量粘贴。")}`,
    },
    {
      id: "data",
      icon: "bi-hdd",
      label: "数据",
      html: `${lineFieldHTML("le-env", "env", "环境变量", "变量值明文显示，便于核对。")}
        ${lineFieldHTML("le-vol", "mounts", "挂载", "本机目录请写绝对路径，例如 /opt/litepanel/apps/web；目录不存在时会自动创建。数据卷直接写卷名。")}`,
    },
    {
      id: "run",
      icon: "bi-cpu",
      label: "运行",
      help: "健康检查留空则使用镜像默认。内存 / CPU 填 0 或不填表示不限制。",
      html: `<label>内存上限（MB）<input id="f-mem" inputmode="numeric" placeholder="0 表示不限制"></label>
        <label>CPU 上限（核）<input id="f-cpu" inputmode="decimal" placeholder="例如 0.5，空表示不限制"></label>
        <label class="wide">健康检查命令<input id="f-health" placeholder="留空表示使用镜像默认，例如 curl -f http://127.0.0.1/ || exit 1"></label>
        <label>检查间隔（秒）<input id="f-health-interval" inputmode="numeric" value="30"></label>
        <label>超时（秒）<input id="f-health-timeout" inputmode="numeric" value="10"></label>
        <label>重试次数<input id="f-health-retries" inputmode="numeric" value="3"></label>
        <label>启动宽限（秒）<input id="f-health-start" inputmode="numeric" value="0"></label>`,
    },
    {
      id: "more",
      icon: "bi-shield-exclamation",
      label: "高级",
      help: "特权模式会放宽容器权限，只在确实需要时开启。",
      html: `<div class="wide checks"><label class="check"><input type="checkbox" id="f-priv">特权模式（谨慎开启）</label></div>`,
    },
  ], "create-form"), `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok"><i class="bi bi-plus-lg"></i> 创建</button>`, true);
  bindFormNav("create-form");
  bindLineEditor("le-ports", "");
  bindLineEditor("le-env", "TZ=Asia/Shanghai");
  bindLineEditor("le-vol", "");
  $("#f-restart").value = "on-failure:1";
  if (prefill) {
    const sel = $("#f-image");
    const want = String(prefill);
    if (sel && ![...sel.options].some((opt) => opt.value === want)) {
      sel.insertAdjacentHTML("afterbegin", `<option value="${esc(want)}">${esc(want)}</option>`);
    }
    if (sel) sel.value = want;
  }
  $("#f-mode").value = "networks";
  const toggleNets = () => $("#f-nets").classList.toggle("hidden", $("#f-mode").value !== "networks");
  $("#f-mode").onchange = toggleNets;
  toggleNets();
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), () => submitContainer());
}

async function submitContainer() {
  const image = $("#f-image").value.trim();
  if (!image) return toast("请选择镜像", "err");
  const btn = $("#m-ok");
  btn.disabled = true;
  try {
    const result = await api("/api/containers", {
      method: "POST",
      body: {
        name: $("#f-name").value.trim(),
        image,
        ports: lineEditorValue("le-ports"),
        env: lineEditorValue("le-env"),
        volumes: lineEditorValue("le-vol"),
        command: $("#f-cmd").value.trim(),
        networkMode: $("#f-mode").value,
        networks: [...new Set([...document.querySelectorAll("#f-nets input:checked")].map((item) => item.value).concat($("#f-mode").value === "networks" ? ["litepanel"] : []))],
        restart: $("#f-restart").value,
        privileged: $("#f-priv").checked,
        memoryMB: Number($("#f-mem").value || 0),
        cpuMillis: cpuMillisFromInput($("#f-cpu").value),
        health: healthFromForm(),
        start: $("#f-start").checked,
      },
    });
    closeModal();
    noteTask(result.task);
    openTaskPanel();
    toast("正在创建容器", "ok");
  } catch (err) {
    toast(err.message, "err");
    btn.disabled = false;
  }
}

async function openEditContainer(id) {
  let detail, images, networks;
  try {
    [detail, images, networks] = await Promise.all([
      api("/api/containers/" + encodeURIComponent(id)),
      api("/api/images").then((data) => data.items || []),
      api("/api/networks").then((data) => data.items || []),
    ]);
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  if (detail.origin === "database") return toast("数据库请在数据库页面编辑", "err");
  if (detail.origin === "gateway") return toast("网关请在网关设置中编辑", "err");
  const containers = state.rows || [];
  const mode = detail.networkMode === "host" || detail.networkMode === "none" ? detail.networkMode : "networks";
  const checks = networks.filter((item) => item.name !== "host" && item.name !== "none").map((item) => {
    const shared = item.name === "litepanel";
    const on = shared || (detail.networks || []).includes(item.name) ? "checked" : "";
    const lock = shared ? "disabled" : "";
    return `<label class="check"><input type="checkbox" value="${esc(item.name)}" ${on} ${lock}>${esc(item.name)}${shared ? "（统一网络）" : ""}</label>`;
  }).join("");
  const cpu = detail.cpuMillis ? (Number(detail.cpuMillis) / 1000).toString() : "";
  const health = detail.health || {};
  openModal(modalTitle("bi-pencil", "编辑容器"), formShell([
    {
      id: "base",
      icon: "bi-sliders",
      label: "基本",
      help: "改端口、挂载、命令或健康检查会重建容器；只改内存/CPU/重启策略可热更新。除宿主机网络和无网络外，都会留在统一网络 litepanel。",
      html: `<label>名称<input id="f-name" value="${esc(detail.name || "")}"></label>
        <label>镜像<select id="f-image">${imageSelectHTML(images, containers)}</select></label>
        <label>重启策略<select id="f-restart">
          <option value="on-failure:1">失败最多重启 1 次</option>
          <option value="on-failure:5">失败最多重启 5 次</option>
          <option value="unless-stopped">unless-stopped（无限）</option>
          <option value="always">always（无限）</option>
          <option value="on-failure:0">on-failure（无限）</option>
          <option value="no">no（不自动重启）</option>
        </select></label>
        <label>运行用户<input id="f-user" value="${esc(detail.user || "")}" placeholder="留空使用镜像默认用户"></label>
        <label class="wide">工作目录<input id="f-dir" value="${esc(detail.workingDir || "")}" placeholder="留空使用镜像默认目录"></label>
        <label class="wide">入口命令<input id="f-entry" value="${esc((detail.entrypoint || []).join(" "))}" placeholder="留空使用镜像默认入口"></label>
        <label class="wide">启动命令<input id="f-cmd" value="${esc((detail.cmd || []).join(" "))}" placeholder="留空使用镜像默认命令"></label>`,
    },
    {
      id: "net",
      icon: "bi-diagram-2",
      label: "网络",
      help: "除宿主机网络和无网络外，都会留在统一网络 litepanel，IP 由 Docker 分配。",
      html: `<label class="wide">网络方式<select id="f-mode">
          <option value="networks">加入选定网络</option>
          <option value="host">宿主机网络</option>
          <option value="none">无网络</option>
        </select></label>
        <div class="wide checks" id="f-nets">${checks || '<span class="sub">没有可选网络</span>'}</div>
        ${lineFieldHTML("le-ports", "ports", "端口", "每行一个映射。绑定可选全部网卡或仅本机。也可切换到文本模式批量粘贴。")}`,
    },
    {
      id: "data",
      icon: "bi-hdd",
      label: "数据",
      html: `${lineFieldHTML("le-vol", "mounts", "挂载", "本机目录请写绝对路径，例如 /opt/litepanel/apps/web；目录不存在时会自动创建。数据卷直接写卷名。")}
        ${lineFieldHTML("le-env", "env", "环境变量", "变量值明文显示，便于核对。")}`,
    },
    {
      id: "run",
      icon: "bi-cpu",
      label: "运行",
      help: "健康检查留空表示关闭。内存 / CPU 填 0 或不填表示不限制。改健康检查会重建容器。",
      html: `<label>内存上限（MB）<input id="f-mem" inputmode="numeric" value="${esc(String(detail.memoryMB || ""))}" placeholder="0 表示不限制"></label>
        <label>CPU 上限（核）<input id="f-cpu" inputmode="decimal" value="${esc(cpu)}" placeholder="例如 0.5，空表示不限制"></label>
        <label class="wide">健康检查命令<input id="f-health" value="${esc(health.test || "")}" placeholder="留空表示关闭，例如 curl -f http://127.0.0.1/ || exit 1"></label>
        <label>检查间隔（秒）<input id="f-health-interval" inputmode="numeric" value="${esc(String(health.intervalSec || 30))}"></label>
        <label>超时（秒）<input id="f-health-timeout" inputmode="numeric" value="${esc(String(health.timeoutSec || 10))}"></label>
        <label>重试次数<input id="f-health-retries" inputmode="numeric" value="${esc(String(health.retries || 3))}"></label>
        <label>启动宽限（秒）<input id="f-health-start" inputmode="numeric" value="${esc(String(health.startPeriodSec || 0))}"></label>`,
    },
    {
      id: "more",
      icon: "bi-shield-exclamation",
      label: "高级",
      help: "特权模式会放宽容器权限，只在确实需要时开启。",
      html: `<div class="wide checks">
          <label class="check"><input type="checkbox" id="f-priv" ${detail.privileged ? "checked" : ""}>特权模式</label>
        </div>`,
    },
  ], "edit-form"),
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button>
     <label class="check edit-start"><input type="checkbox" id="f-start" checked>保存后启动</label>
     <button type="button" class="btn btn-success" id="m-ok"><i class="bi bi-check-lg"></i> 保存</button>`, true);
  bindFormNav("edit-form");
  const image = detail.image || "";
  const select = $("#f-image");
  select.value = image;
  if (image && select.value !== image) {
    const option = document.createElement("option");
    option.value = image;
    option.textContent = image;
    select.prepend(option);
    select.value = image;
  }
  const restartSelect = $("#f-restart");
  const restartValue = detail.restartPolicy || "no";
  restartSelect.value = restartValue;
  if (restartSelect.value !== restartValue) {
    const option = document.createElement("option");
    option.value = restartValue;
    option.textContent = restartValue;
    restartSelect.prepend(option);
    restartSelect.value = restartValue;
  }
  $("#f-mode").value = mode;
  bindLineEditor("le-ports", (detail.portLines || []).join("\n"));
  bindLineEditor("le-vol", (detail.mountLines || []).join("\n"));
  bindLineEditor("le-env", (detail.env || []).join("\n"));
  const toggleNets = () => $("#f-nets").classList.toggle("hidden", $("#f-mode").value !== "networks");
  $("#f-mode").onchange = toggleNets;
  toggleNets();
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), () => submitEdit(id));
}

function cpuMillisFromInput(raw) {
  const text = String(raw || "").trim();
  if (text === "") return 0;
  const value = Math.round(Number(text) * 1000);
  return Number.isFinite(value) ? value : 0;
}

function healthFromForm() {
  return {
    test: ($("#f-health")?.value || "").trim(),
    intervalSec: Number($("#f-health-interval")?.value || 0),
    timeoutSec: Number($("#f-health-timeout")?.value || 0),
    retries: Number($("#f-health-retries")?.value || 0),
    startPeriodSec: Number($("#f-health-start")?.value || 0),
  };
}

async function submitEdit(id) {
  const image = $("#f-image").value.trim();
  if (!image) return toast("请选择镜像", "err");
  const btn = $("#m-ok");
  btn.disabled = true;
  try {
    const data = await api("/api/containers/" + encodeURIComponent(id), {
      method: "PUT",
      body: {
        name: $("#f-name").value.trim(),
        image,
        ports: lineEditorValue("le-ports"),
        env: lineEditorValue("le-env"),
        volumes: lineEditorValue("le-vol"),
        restart: $("#f-restart").value,
        command: $("#f-cmd").value.trim(),
        entrypoint: $("#f-entry").value.trim(),
        user: $("#f-user").value.trim(),
        workingDir: $("#f-dir").value.trim(),
        networkMode: $("#f-mode").value,
        networks: [...new Set([...document.querySelectorAll("#f-nets input:checked")].map((item) => item.value).concat($("#f-mode").value === "networks" ? ["litepanel"] : []))],
        privileged: $("#f-priv").checked,
        memoryMB: Number($("#f-mem").value || 0),
        cpuMillis: cpuMillisFromInput($("#f-cpu").value),
        health: healthFromForm(),
        start: $("#f-start").checked,
      },
    });
    closeModal();
    noteTask(data.task);
    openTaskPanel();
    toast("正在保存容器", "ok");
  } catch (err) {
    toast(err.message, "err");
    btn.disabled = false;
  }
}

function openLogs(id, name) {
  openLogViewer({
    title: "日志 · " + name,
    fetchLogs: async (tail) => {
      const data = await api("/api/containers/" + encodeURIComponent(id) + "/logs?tail=" + tail);
      return data.logs || "";
    },
    onClear: () => api("/api/containers/" + encodeURIComponent(id) + "/logs/clear", { method: "POST" }),
    clearConfirm: `清空 ${name} 的日志显示？之后只显示新产生的内容（不删除磁盘日志文件）。`,
    onDownload: () => downloadContainerLogs(id, name),
  });
}

async function downloadContainerLogs(id, name) {
  const data = await api("/api/containers/" + encodeURIComponent(id) + "/logs/download");
  const text = data.logs || "";
  if (!text.trim()) {
    toast("没有可下载的日志", "err");
    return;
  }
  const base = String(name || "container").replace(/[\\/:*?"<>|]+/g, "-") || "container";
  downloadText(base + ".log", text, "text/plain");
  toast("已下载最近日志", "ok");
}

async function recreateContainer(id, name) {
  if (!await confirmBox(`按当前配置重建 ${name}？不会拉取镜像。运行中的容器会先停止再启动，端口、挂载和环境变量保持不变。`)) return;
  const data = await api("/api/containers/" + encodeURIComponent(id) + "/recreate", { method: "POST" });
  noteTask(data.task);
  openTaskPanel();
  toast("正在重建容器", "ok");
}

function openCommitContainer(id, name, image) {
  const suggested = image && !String(image).startsWith("sha256:") ? image : (name || "app") + ":local";
  openModal(modalTitle("bi-box", "提交为镜像", "把容器当前文件系统保存成新镜像，提交时会短暂暂停容器。可再到镜像页打标签或导出。"), `<div class="form">
    <label class="wide">容器<input value="${esc(name || "")}" readonly></label>
    <label class="wide">镜像标签<input id="f-commit-tag" value="${esc(suggested)}" spellcheck="false" placeholder="repo/app:1.0"></label>
    <label class="wide">说明（可选）<input id="f-commit-comment" placeholder="本次改动"></label>
  </div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">提交</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    const tag = $("#f-commit-tag").value.trim();
    if (!tag) return toast("请填写镜像标签", "err");
    try {
      const data = await api("/api/containers/" + encodeURIComponent(id) + "/commit", {
        method: "POST",
        body: { tag, comment: $("#f-commit-comment").value.trim() },
      });
      closeModal();
      if (data.task) {
        noteTask(data.task);
        openTaskPanel();
      }
      toast("正在提交为镜像", "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

function openResourceChart(id, name) {
  const points = (state.statHistory && state.statHistory[id]) || [];
  const help = points.length < 2
    ? "曲线还在累积。容器页大约每 10 秒记录一次，保留最近约 6 分钟。请保持容器运行并停留在此页。"
    : `绿线是 CPU（单核百分比），蓝线是内存占用百分比。共 ${points.length} 个点。`;
  const chart = points.length < 2
    ? `<p class="hint">暂无足够采样点</p>`
    : `<div class="resource-chart">${resourceChartSVG(points)}</div>`;
  openModal(modalTitle("bi-graph-up", "资源曲线 · " + (name || shortId(id)), help), chart,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`, true);
  $("#m-cancel").onclick = closeModal;
}

function resourceChartSVG(points) {
  const w = 520;
  const h = 160;
  const pad = 28;
  const cpu = points.map((p) => Number(p.cpu) || 0);
  const mem = points.map((p) => Number(p.mem) || 0);
  const max = Math.max(10, ...cpu, ...mem);
  const x = (i) => pad + (i * (w - pad * 2)) / Math.max(1, points.length - 1);
  const y = (v) => h - pad - (v / max) * (h - pad * 2);
  const path = (vals) => vals.map((v, i) => `${i ? "L" : "M"}${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(" ");
  const grid = [0, 0.5, 1].map((part) => {
    const yy = y(max * part).toFixed(1);
    const label = Math.round(max * (1 - part));
    return `<line x1="${pad}" y1="${yy}" x2="${w - 8}" y2="${yy}" class="chart-grid"/><text x="4" y="${Number(yy) + 4}" class="chart-label">${label}</text>`;
  }).join("");
  return `<svg class="chart" viewBox="0 0 ${w} ${h}" role="img">
    ${grid}
    <path d="${path(mem)}" class="chart-mem"/>
    <path d="${path(cpu)}" class="chart-cpu"/>
  </svg>
  <div class="chart-legend"><span class="chart-cpu-key">CPU</span><span class="chart-mem-key">内存</span></div>`;
}

async function openDetail(id) {
  try {
    const d = await api("/api/containers/" + encodeURIComponent(id));
    const mounts = (d.mounts || []).map((m) => `${m.source} → ${m.destination}${m.rw ? "" : "（只读）"}`).join("\n") || "—";
    const cmd = [...(d.entrypoint || []), ...(d.cmd || [])].join(" ") || "—";
    const rows = [
      ["名称", d.name], ["镜像", d.image], ["状态", d.status || d.state], ["健康", healthText(d.healthStatus)], ["启动时间", fmtTime(d.startedAt)],
      ["退出码", d.exitCode], ["启动错误", d.error || "—"], ["重启策略", d.restartPolicy], ["重启次数", d.restartCount],
      ["特权模式", d.privileged ? "是" : "否"],
      ["内网 IP", (d.addresses || []).map((item) => `${item.ip}（${item.network}）`).join("\n") || "—"],
      ["网络", (d.networks || []).join("、") || "—"],
      ["命令", cmd], ["端口", (d.ports || []).map((p) => `${p.public ? p.public + "→" : ""}${p.private}/${p.type}`).join("、") || "—"],
      ["挂载", mounts], ["环境变量", (d.env || []).join("\n") || "—"], ["ID", d.id],
    ];
    openModal(modalTitle("bi-info-circle", "容器详情"), `${d.error ? `<div class="alert alert-danger py-2 mb-3" role="alert">${esc(d.error)}</div>` : ""}<dl class="detail">${rows.map(([k, v]) => `<div><dt>${esc(k)}</dt><dd>${esc(v)}</dd></div>`).join("")}</dl>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`, true);
    $("#m-cancel").onclick = closeModal;
  } catch (err) {
    toast(err.message, "err");
  }
}

function openContainerTerminal(id, name) {
  openWebTerminal({
    title: "终端 · " + name,
    path: "/api/containers/" + encodeURIComponent(id) + "/terminal",
    hint: "彩色 ls / ll · vim / top · 空闲 30 分钟断开",
  });
}

function openHostTerminal() {
  openWebTerminal({
    title: "主机终端",
    path: "/api/host/terminal",
    hint: "彩色 ls / ll · 权限与面板进程相同 · 空闲 30 分钟断开",
  });
}

const TERM_THEME = {
  background: "#0b1210",
  foreground: "#d7e7dc",
  cursor: "#7dcea0",
  cursorAccent: "#0b1210",
  selectionBackground: "rgba(125, 206, 160, 0.32)",
  black: "#1a2420",
  red: "#e06c75",
  green: "#7dcea0",
  yellow: "#e5c07b",
  blue: "#61afef",
  magenta: "#c678dd",
  cyan: "#56b6c2",
  white: "#d7e7dc",
  brightBlack: "#5c6f66",
  brightRed: "#f07880",
  brightGreen: "#98e0b4",
  brightYellow: "#f0d78c",
  brightBlue: "#79c0ff",
  brightMagenta: "#d2a8ff",
  brightCyan: "#6fd3df",
  brightWhite: "#f0f7f2",
};

function openWebTerminal({ title, path, hint }) {
  if (typeof Terminal !== "function") {
    toast("终端组件未加载，请刷新页面", "err");
    return;
  }
  disposeTerminal();
  openModal(modalTitle("bi-terminal", title, hint || "彩色 ls / ll · 空闲 30 分钟断开"), `
    <div class="term-console">
      <div class="term-toolbar">
        <span class="term-hint" id="term-status">正在连接…</span>
        <span class="term-legend" title="ls 颜色说明">
          <span class="tl dir">目录</span>
          <span class="tl exec">可执行</span>
          <span class="tl link">链接</span>
          <span class="tl archive">压缩包</span>
          <span class="tl image">图片</span>
        </span>
        <div class="term-tools">
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="term-font-down" title="缩小字体" aria-label="缩小字体">A-</button>
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="term-font-up" title="放大字体" aria-label="放大字体">A+</button>
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="term-clear" title="清屏" aria-label="清屏"><i class="bi bi-eraser"></i></button>
        </div>
      </div>
      <div class="term-frame" id="term-frame"><div id="term" class="xterm-host"></div></div>
    </div>`,
    `<button type="button" class="btn btn-outline-secondary btn-icon" id="term-reconnect" title="重连" aria-label="重连"><i class="bi bi-arrow-repeat"></i></button>
     <button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`, "log");

  const status = $("#term-status");
  const frame = $("#term-frame");
  const FitCtor = window.FitAddon && (window.FitAddon.FitAddon || window.FitAddon);
  let fontSize = 14;
  const term = new Terminal({
    cursorBlink: true,
    convertEol: true,
    fontSize,
    lineHeight: 1.25,
    fontFamily: "Cascadia Code, Consolas, 'Courier New', monospace",
    theme: TERM_THEME,
    allowProposedApi: true,
    scrollback: 5000,
  });
  const fit = FitCtor ? new FitCtor() : null;
  if (fit) term.loadAddon(fit);
  term.open($("#term"));
  const doFit = () => {
    try { if (fit) fit.fit(); } catch {}
  };
  doFit();

  let ws = null;
  let closed = false;
  const encoder = new TextEncoder();
  const setStatus = (text, cls) => {
    status.textContent = text;
    status.className = "term-hint" + (cls ? " " + cls : "");
  };

  const sendResize = () => {
    if (!ws || ws.readyState !== 1) return;
    ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
  };

  const applyFont = (next) => {
    fontSize = Math.min(22, Math.max(11, next));
    term.options.fontSize = fontSize;
    doFit();
    sendResize();
  };

  const connect = () => {
    if (closed) return;
    if (ws) {
      try { ws.close(); } catch {}
      ws = null;
    }
    if (!state.token) {
      setStatus("未登录", "bad");
      return;
    }
    setStatus("正在连接…");
    const qs = new URLSearchParams({
      token: state.token,
      cols: String(term.cols || 120),
      rows: String(term.rows || 40),
    });
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    ws = new WebSocket(`${proto}//${location.host}${path}?${qs}`);
    ws.binaryType = "arraybuffer";
    ws.onopen = () => {
      setStatus("已连接", "ok");
      doFit();
      sendResize();
      term.focus();
    };
    ws.onmessage = (ev) => {
      if (typeof ev.data === "string") {
        try {
          const msg = JSON.parse(ev.data);
          if (msg && msg.type === "error") {
            setStatus(msg.message || "错误", "bad");
            term.writeln("\r\n\x1b[31m" + (msg.message || "错误") + "\x1b[0m");
          }
        } catch {
          term.write(ev.data);
        }
        return;
      }
      term.write(new Uint8Array(ev.data));
    };
    ws.onerror = () => setStatus("连接异常", "bad");
    ws.onclose = (ev) => {
      ws = null;
      if (closed) return;
      const reason = ev.reason || (ev.code === 1000 ? "已断开" : "连接已关闭");
      setStatus(reason, "bad");
      term.writeln("\r\n\x1b[33m[" + reason + "]\x1b[0m");
    };
  };

  const onData = term.onData((data) => {
    if (ws && ws.readyState === 1) ws.send(encoder.encode(data));
  });
  const onResize = term.onResize(() => sendResize());
  const onWinResize = () => {
    doFit();
    sendResize();
  };
  window.addEventListener("resize", onWinResize);
  const ro = typeof ResizeObserver === "function" ? new ResizeObserver(() => {
    doFit();
    sendResize();
  }) : null;
  if (ro && frame) ro.observe(frame);

  state.termDispose = () => {
    closed = true;
    window.removeEventListener("resize", onWinResize);
    if (ro) ro.disconnect();
    try { onData.dispose(); } catch {}
    try { onResize.dispose(); } catch {}
    if (ws) {
      try { ws.close(); } catch {}
      ws = null;
    }
    try { term.dispose(); } catch {}
  };

  $("#m-cancel").onclick = closeModal;
  $("#term-reconnect").onclick = () => {
    term.reset();
    connect();
  };
  $("#term-font-up").onclick = () => applyFont(fontSize + 1);
  $("#term-font-down").onclick = () => applyFont(fontSize - 1);
  $("#term-clear").onclick = () => {
    term.clear();
    term.focus();
  };
  setTimeout(() => {
    doFit();
    connect();
  }, 0);
}

function paintSimple(rows, cols, rowHTML, empty, force) {
  if (!force && menuBlockingRefresh()) return;
  const q = ($("#q")?.value || "").toLowerCase();
  const picked = rows.filter((row) => !q || JSON.stringify(row).toLowerCase().includes(q));
  $("#c-body").innerHTML = picked.length ? picked.map(rowHTML).join("") : emptyCell(cols, empty);
}

async function pageImages(soft) {
  let rows = [];
  try {
    rows = (await api("/api/images")).items || [];
  } catch (err) {
    if (!soft) $("#content").innerHTML = banner(err.message);
    return;
  }
  state.rows = rows;
  if (!soft || !$("#c-body")) {
    $("#content").innerHTML = toolbar("搜索镜像", "拉取镜像", "可拉取、导入、导出、打标签和查看详情。导入支持浏览器上传或服务器上的镜像包。点容器数可看谁在用。右键或「更多」里操作。") + `
      <div class="table-wrap"><table class="table table-hover table-sm mb-0" id="c-table"><thead><tr>
        <th>标签</th><th>ID</th><th>大小</th><th>创建时间</th><th>容器</th><th></th>
      </tr></thead><tbody id="c-body"></tbody></table></div>`;
    $("#create").insertAdjacentHTML("beforebegin", `
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="import-image" title="导入" aria-label="导入"><i class="bi bi-upload"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="registry-login" title="仓库登录" aria-label="仓库登录"><i class="bi bi-key"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="prune-images" title="清理未使用" aria-label="清理未使用"><i class="bi bi-trash3"></i></button>`);
    $("#reload").onclick = () => pageImages(false);
    bindBusy($("#prune-images"), () => pruneImages());
    bindBusy($("#import-image"), () => openImportImage());
    bindBusy($("#registry-login"), () => openRegistryLogin());
    refreshRegistryButton();
    bindBusy($("#create"), () => openPull());
    $("#c-table").oncontextmenu = onImageContextMenu;
    $("#c-table").onclick = onImageClick;
    $("#q").oninput = () => paintImages();
  }
  hideCtxMenu();
  paintImages();
}

function imagePrimaryRef(row) {
  const tags = (row.tags || []).filter((tag) => tag && tag !== "<none>");
  return tags[0] || row.id || "";
}

function imageNamedTags(row) {
  return (row.tags || []).filter((tag) => tag && tag !== "<none>");
}

function imageOpsHTML(ref, tag, hasTags) {
  const untag = hasTags
    ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="untag" data-ref="${esc(ref)}"><i class="bi bi-tags"></i> 删除标签</button>`
    : "";
  return `
      <button type="button" class="btn btn-sm btn-outline-secondary" data-act="detail" data-ref="${esc(ref)}" data-tag="${esc(tag)}"><i class="bi bi-info-circle"></i> 详情</button>
      <button type="button" class="btn btn-sm btn-outline-secondary" data-act="users" data-ref="${esc(ref)}"><i class="bi bi-box-seam"></i> 谁在用</button>
      <button type="button" class="btn btn-sm btn-outline-secondary" data-act="create" data-ref="${esc(ref)}" data-tag="${esc(tag)}"><i class="bi bi-plus-lg"></i> 创建容器</button>
      <button type="button" class="btn btn-sm btn-outline-secondary" data-act="tag" data-ref="${esc(ref)}" data-tag="${esc(tag)}"><i class="bi bi-tag"></i> 添加标签</button>
      <button type="button" class="btn btn-sm btn-outline-secondary" data-act="export" data-ref="${esc(ref)}" data-tag="${esc(tag)}"><i class="bi bi-download"></i> 导出</button>
      <button type="button" class="btn btn-sm btn-outline-secondary" data-act="push" data-ref="${esc(ref)}" data-tag="${esc(tag)}"><i class="bi bi-cloud-upload"></i> 推送</button>
      ${untag}
      <button type="button" class="btn btn-sm btn-outline-danger" data-act="remove" data-ref="${esc(ref)}"><i class="bi bi-trash"></i> 删除镜像</button>`;
}

function paintImages() {
  paintSimple(state.rows, 6, (row) => {
    const ref = imagePrimaryRef(row);
    const tags = imageNamedTags(row);
    const used = row.containers < 0
      ? "—"
      : `<button type="button" class="btn btn-link btn-sm p-0" data-act="users" data-ref="${esc(row.id)}">${row.containers}</button>`;
    return `<tr class="ctx-row" data-ref="${esc(row.id)}" data-tag="${esc(ref)}">
    <td>${(row.tags || []).map(esc).join("<br>") || "—"}</td>
    <td title="${esc(row.id)}">${esc(shortId(row.id))}</td>
    <td>${esc(fmtBytes(row.size))}</td>
    <td>${esc(fmtTime(row.created))}</td>
    <td>${used}</td>
    <td class="ops">${moreMenu(imageOpsHTML(row.id, ref, tags.length))}</td>
  </tr>`;
  }, "没有镜像", true);
}

function imageLabel(row) {
  const tags = (row.tags || []).filter((tag) => tag && tag !== "<none>");
  return tags.length ? tags.join("、") : `无标签 ${shortId(row.id)}`;
}

async function pruneImages() {
  const targets = state.rows.filter((row) => row.containers === 0);
  if (!targets.length) {
    toast("没有可清理的镜像", "ok");
    return;
  }
  const lines = targets.map((row) => `<li>${esc(imageLabel(row))} · ${esc(fmtBytes(row.size))}</li>`).join("");
  openModal(
    "清理未使用镜像",
    `<p>将删除 ${targets.length} 个没有被容器使用的镜像，包括没有标签的镜像。正在使用的镜像会保留。</p><ul class="prune-list">${lines}</ul>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-outline-danger" id="m-ok">清理</button>`
  );
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), () => submitPrune());
}

async function submitPrune() {
  const btn = $("#m-ok");
  btn.disabled = true;
  try {
    const data = await api("/api/images/prune", { method: "POST" });
    closeModal();
    const n = data.deleted || 0;
    toast(n ? `已清理 ${n} 个镜像，释放 ${fmtBytes(data.reclaimed)}` : "没有可清理的镜像", "ok");
    pageImages(false);
  } catch (err) {
    toast(err.message, "err");
    btn.disabled = false;
  }
}

function onImageContextMenu(event) {
  const row = event.target.closest("tr.ctx-row");
  if (!row || !row.dataset.ref) return;
  const img = (state.rows || []).find((item) => item.id === row.dataset.ref);
  const hasTags = !!(img && imageNamedTags(img).length);
  openCtxMenu(event, row, imageOpsHTML(row.dataset.ref, row.dataset.tag || "", hasTags), (btn) => runImageAct(btn.dataset.act, btn.dataset.ref, btn.dataset.tag));
}

function onImageClick(event) {
  const btn = event.target.closest("[data-act]");
  if (!btn || !btn.dataset.act) return;
  runImageAct(btn.dataset.act, btn.dataset.ref, btn.dataset.tag);
}

function runImageAct(act, ref, tag) {
  if (act === "detail") return openImageDetail(ref || tag);
  if (act === "users") return openImageUsers(ref);
  if (act === "create") return openCreateContainer(tag && tag !== "<none>" ? tag : ref);
  if (act === "tag") return openTagImage(ref, tag);
  if (act === "export") return openExportImage(ref || tag, tag);
  if (act === "push") return openPushImage(ref, tag);
  if (act === "untag") return openUntagImage(ref);
  if (act === "remove") return removeImage(ref);
}

async function removeImage(ref) {
  if (!ref) return;
  return withBusyKey(`image:remove:${ref}`, async () => {
    if (!await confirmBox("删除这个镜像及其全部标签？被容器使用时会强制删除。")) return;
    try {
      await api("/api/images/remove", { method: "POST", body: { ref, force: true } });
      toast("已删除", "ok");
      pageImages(false);
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

function openUntagImage(ref) {
  const row = (state.rows || []).find((item) => item.id === ref);
  if (!row) return;
  const tags = imageNamedTags(row);
  if (!tags.length) return toast("该镜像没有可删除的标签", "err");
  if (tags.length === 1) return untagImage(tags[0], "");
  renderUntagModal(ref, tags);
}

function renderUntagModal(imageId, tags) {
  openModal(
    modalTitle("bi-tags", "删除标签", "删除标签不会影响其它标签。若删掉最后一个标签且镜像未被容器使用，镜像本身也会被清理。"),
    `<ul class="prune-list">${tags.map((tag) => `
       <li class="d-flex align-items-center justify-content-between gap-2">
         <span>${esc(tag)}</span>
         <button type="button" class="btn btn-sm btn-outline-danger btn-icon" data-untag="${esc(tag)}" title="删除" aria-label="删除"><i class="bi bi-x-lg"></i></button>
       </li>`).join("")}</ul>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`
  );
  $("#m-cancel").onclick = closeModal;
  $("#modal-body").onclick = (event) => {
    const btn = event.target.closest("[data-untag]");
    if (!btn) return;
    untagImage(btn.dataset.untag, imageId);
  };
}

async function untagImage(tag, imageId) {
  if (!tag) return;
  return withBusyKey(`image:untag:${tag}`, async () => {
    if (!await confirmBox(`删除标签「${tag}」？若这是最后一个标签且未被使用，镜像也会被删除。`)) return;
    try {
      await api("/api/images/untag", { method: "POST", body: { tag } });
      toast("已删除标签", "ok");
      await pageImages(false);
      if (!imageId) {
        closeModal();
        return;
      }
      const img = (state.rows || []).find((item) => item.id === imageId);
      const left = img ? imageNamedTags(img) : [];
      if (left.length > 1) renderUntagModal(imageId, left);
      else closeModal();
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

function openPull() {
  openModal(modalTitle("bi-cloud-arrow-down", "拉取镜像", "拉取在后台进行，进度显示在右上角的任务中心。"), `<div class="form"><label>镜像<input id="f-pull" placeholder="redis:7-alpine"></label></div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">拉取</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), () => pullImage());
}

async function pullImage() {
  const image = $("#f-pull").value.trim();
  if (!image) return toast("请填写镜像名", "err");
  const btn = $("#m-ok");
  btn.disabled = true;
  try {
    const data = await api("/api/images/pull", { method: "POST", body: { image } });
    closeModal();
    noteTask(data.task);
    openTaskPanel();
    toast("正在拉取镜像", "ok");
  } catch (err) {
    toast(err.message, "err");
    btn.disabled = false;
  }
}

function defaultExportFileName(ref) {
  let name = String(ref || "image").trim();
  name = name.replace(/[\\/:@]+/g, "_").replace(/^[._-]+|[._-]+$/g, "");
  if (!name || name === "<none>") name = "image";
  if (name.length > 120) name = name.slice(0, 120);
  return name + ".tar";
}

function openExportImage(ref, tag) {
  if (!ref) return;
  const label = (tag && tag !== "<none>") ? tag : ref;
  const startDir = state.lastImageExportDir || state.filePath || "/opt";
  openModal(modalTitle("bi-download", "导出镜像", "导出到服务器目录后可在「文件」里查看；也可直接下载到当前浏览器。"), `<div class="form">
    <label class="wide">镜像<input value="${esc(label)}" readonly></label>
    <label class="wide">保存目录
      <div class="path-pick">
        <input id="f-export-dir" value="${esc(startDir)}" spellcheck="false" placeholder="/opt">
        <button type="button" class="btn btn-outline-secondary btn-icon" id="f-export-pick" title="选择目录" aria-label="选择目录"><i class="bi bi-folder2-open"></i></button>
      </div>
    </label>
    <div id="f-export-browser" class="path-browser hidden"></div>
    <label class="wide">文件名<input id="f-export-name" value="${esc(defaultExportFileName(label))}" spellcheck="false"></label>
    <label class="check"><input type="checkbox" id="f-export-force"> 若文件已存在则覆盖</label>
  </div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button>
     <button type="button" class="btn btn-outline-secondary btn-icon" id="m-download" title="下载到浏览器" aria-label="下载到浏览器"><i class="bi bi-box-arrow-down"></i></button>
     <button type="button" class="btn btn-success btn-icon" id="m-ok" title="保存到服务器" aria-label="保存到服务器"><i class="bi bi-hdd"></i></button>`);
  $("#m-cancel").onclick = closeModal;
  $("#f-export-pick").onclick = () => {
    const start = ($("#f-export-dir").value || "").trim() || startDir;
    paintDirBrowser({
      boxId: "f-export-browser",
      inputId: "f-export-dir",
      path: start,
      fallback: "/opt",
    });
  };
  bindBusy($("#m-download"), () => downloadImageToBrowser(ref));
  bindBusy($("#m-ok"), () => exportImageToServer(ref));
}

async function downloadImageToBrowser(ref) {
  if (!ref) return;
  try {
    const data = await api("/api/images/export", { method: "POST", body: { ref } });
    const a = document.createElement("a");
    a.href = data.url;
    a.download = data.name || "image.tar";
    document.body.appendChild(a);
    a.click();
    a.remove();
    toast("开始下载镜像包", "ok");
  } catch (err) {
    toast(err.message, "err");
  }
}

async function exportImageToServer(ref) {
  if (!ref) return;
  const dir = ($("#f-export-dir").value || "").trim();
  const name = ($("#f-export-name").value || "").trim();
  if (!dir) return toast("请选择保存目录", "err");
  if (!name) return toast("请填写文件名", "err");
  try {
    const data = await api("/api/images/export-local", {
      method: "POST",
      body: {
        ref,
        dir,
        name,
        force: !!( $("#f-export-force") && $("#f-export-force").checked ),
      },
    });
    state.lastImageExportDir = dir;
    closeModal();
    if (data.task) {
      noteTask(data.task);
      openTaskPanel();
    }
    toast(data.path ? `正在导出到 ${data.path}` : "正在导出镜像", "ok");
  } catch (err) {
    toast(err.message, "err");
  }
}

async function paintDirBrowser({ boxId, inputId, path, fallback }) {
  const box = document.getElementById(boxId);
  const input = document.getElementById(inputId);
  if (!box || !input) return;
  let cur = path || fallback || "/opt";
  let data;
  try {
    data = await api("/api/files?path=" + encodeURIComponent(cur));
  } catch (err) {
    if (fallback && cur !== fallback) {
      return paintDirBrowser({ boxId, inputId, path: fallback, fallback });
    }
    toast(err.message, "err");
    return;
  }
  cur = data.path || cur;
  const parent = data.parent && data.parent !== cur ? data.parent : "";
  const dirs = (data.items || []).filter((item) => item.isDir);
  box.classList.remove("hidden");
  box.innerHTML = `
    <div class="path-browser-bar">
      <button type="button" class="btn btn-sm btn-outline-secondary" id="${boxId}-up" ${parent ? "" : "disabled"}><i class="bi bi-arrow-up"></i></button>
      <code class="path-browser-cur" title="${esc(cur)}">${esc(cur)}</code>
      <button type="button" class="btn btn-sm btn-success" id="${boxId}-use">使用此目录</button>
      <button type="button" class="btn btn-sm btn-outline-secondary" id="${boxId}-close">关闭</button>
    </div>
    <div class="path-browser-list">${dirs.map((item) => `
      <button type="button" class="path-browser-item" data-path="${esc(item.path)}"><i class="bi bi-folder2"></i><span>${esc(item.name)}</span></button>
    `).join("") || `<p class="hint">没有子目录</p>`}</div>`;
  const up = document.getElementById(boxId + "-up");
  if (up) bindBusy(up, () => parent && paintDirBrowser({ boxId, inputId, path: parent, fallback }));
  document.getElementById(boxId + "-use").onclick = () => {
    input.value = cur;
    box.classList.add("hidden");
    box.innerHTML = "";
  };
  document.getElementById(boxId + "-close").onclick = () => {
    box.classList.add("hidden");
    box.innerHTML = "";
  };
  box.querySelectorAll("[data-path]").forEach((btn) => {
    btn.onclick = () => paintDirBrowser({ boxId, inputId, path: btn.dataset.path, fallback });
  });
}

function openImportImage() {
  const startDir = state.lastImageImportDir || state.filePath || "/opt";
  openModal(modalTitle("bi-upload", "导入镜像", "可从浏览器上传，或选择服务器上已有的 .tar / .tar.gz 包（原文件会保留）。"), `<div class="form">
    <div class="wide checks">
      <label class="check"><input type="radio" name="imp-mode" value="upload" checked> 从浏览器上传</label>
      <label class="check"><input type="radio" name="imp-mode" value="server"> 从服务器选择</label>
    </div>
    <div id="imp-upload">
      <label class="wide">镜像包<input id="f-image-file" type="file" accept=".tar,.tar.gz,.tgz,application/x-tar"></label>
      <p class="hint" id="f-image-progress"></p>
    </div>
    <div id="imp-server" class="hidden">
      <label class="wide">镜像包路径
        <div class="path-pick">
          <input id="f-image-path" spellcheck="false" placeholder="/opt/images/app.tar">
          <button type="button" class="btn btn-outline-secondary btn-icon" id="f-image-path-pick" title="选择" aria-label="选择"><i class="bi bi-folder2-open"></i></button>
        </div>
      </label>
      <div id="f-image-browser" class="path-browser hidden"></div>
    </div>
  </div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">导入</button>`);
  $("#m-cancel").onclick = closeModal;
  const syncMode = () => {
    const server = document.querySelector('input[name="imp-mode"]:checked')?.value === "server";
    $("#imp-upload").classList.toggle("hidden", server);
    $("#imp-server").classList.toggle("hidden", !server);
  };
  document.querySelectorAll('input[name="imp-mode"]').forEach((el) => { el.onchange = syncMode; });
  $("#f-image-path-pick").onclick = () => paintArchiveBrowser({
    boxId: "f-image-browser",
    inputId: "f-image-path",
    path: startDir,
    fallback: "/opt",
  });
  bindBusy($("#m-ok"), () => importImage());
}

async function importImage() {
  const server = document.querySelector('input[name="imp-mode"]:checked')?.value === "server";
  if (server) return importImageFromServer();
  const input = $("#f-image-file");
  const file = input && input.files && input.files[0];
  if (!file) return toast("请选择镜像文件", "err");
  const progress = $("#f-image-progress");
  const btn = $("#m-ok");
  btn.disabled = true;
  try {
    const body = new FormData();
    body.append("file", file, file.name);
    const data = await xhrForm("/api/images/load", body, (loaded, total) => {
      if (!progress) return;
      if (!total) {
        progress.textContent = `已上传 ${fmtBytes(loaded)}`;
        return;
      }
      progress.textContent = `上传 ${Math.min(100, Math.round(loaded / total * 100))}% · ${fmtBytes(loaded)} / ${fmtBytes(total)}`;
    });
    closeModal();
    if (data.task) {
      noteTask(data.task);
      openTaskPanel();
    }
    toast("正在导入镜像", "ok");
  } catch (err) {
    toast(err.message, "err");
    btn.disabled = false;
  }
}

async function importImageFromServer() {
  const path = ($("#f-image-path").value || "").trim();
  if (!path) return toast("请选择服务器上的镜像包", "err");
  const btn = $("#m-ok");
  btn.disabled = true;
  try {
    const data = await api("/api/images/load-path", { method: "POST", body: { path } });
    const slash = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
    if (slash > 0) state.lastImageImportDir = path.slice(0, slash);
    closeModal();
    if (data.task) {
      noteTask(data.task);
      openTaskPanel();
    }
    toast("正在导入镜像", "ok");
  } catch (err) {
    toast(err.message, "err");
    btn.disabled = false;
  }
}

async function paintArchiveBrowser({ boxId, inputId, path, fallback }) {
  const box = document.getElementById(boxId);
  const input = document.getElementById(inputId);
  if (!box || !input) return;
  let cur = path || fallback || "/opt";
  let data;
  try {
    data = await api("/api/files?path=" + encodeURIComponent(cur));
  } catch (err) {
    if (fallback && cur !== fallback) return paintArchiveBrowser({ boxId, inputId, path: fallback, fallback });
    toast(err.message, "err");
    return;
  }
  cur = data.path || cur;
  const parent = data.parent && data.parent !== cur ? data.parent : "";
  const items = data.items || [];
  const dirs = items.filter((item) => item.isDir);
  const files = items.filter((item) => !item.isDir && /\.(tar|tar\.gz|tgz)$/i.test(item.name));
  const row = (item, icon) => `<button type="button" class="path-browser-item" data-path="${esc(item.path)}" data-dir="${item.isDir ? "1" : "0"}"><i class="bi ${icon}"></i><span>${esc(item.name)}</span></button>`;
  box.classList.remove("hidden");
  box.innerHTML = `
    <div class="path-browser-bar">
      <button type="button" class="btn btn-sm btn-outline-secondary" id="${boxId}-up" ${parent ? "" : "disabled"}><i class="bi bi-arrow-up"></i></button>
      <code class="path-browser-cur" title="${esc(cur)}">${esc(cur)}</code>
      <button type="button" class="btn btn-sm btn-outline-secondary" id="${boxId}-close">关闭</button>
    </div>
    <div class="path-browser-list">${dirs.map((item) => row(item, "bi-folder2")).join("")}${files.map((item) => row(item, "bi-file-earmark-zip")).join("") || (dirs.length ? "" : `<p class="hint">没有子目录或镜像包</p>`)}</div>`;
  const up = document.getElementById(boxId + "-up");
  if (up) bindBusy(up, () => parent && paintArchiveBrowser({ boxId, inputId, path: parent, fallback }));
  document.getElementById(boxId + "-close").onclick = () => {
    box.classList.add("hidden");
    box.innerHTML = "";
  };
  box.querySelectorAll("[data-path]").forEach((btn) => {
    btn.onclick = () => {
      if (btn.dataset.dir === "1") paintArchiveBrowser({ boxId, inputId, path: btn.dataset.path, fallback });
      else {
        input.value = btn.dataset.path;
        box.classList.add("hidden");
        box.innerHTML = "";
      }
    };
  });
}

function openTagImage(ref, tag) {
  const source = tag && tag !== "<none>" ? tag : (ref || "");
  if (!source) return;
  openModal(modalTitle("bi-tag", "添加标签", "只给现有镜像再加一个名字，不会复制镜像内容，也不会推送到仓库。"), `<div class="form">
    <label class="wide">源镜像<input value="${esc(source)}" readonly></label>
    <label class="wide">新标签<input id="f-new-tag" placeholder="registry.example.com/ns/app:1.0" spellcheck="false"></label>
  </div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">添加</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    const target = $("#f-new-tag").value.trim();
    if (!target) return toast("请填写新标签", "err");
    try {
      await api("/api/images/tag", { method: "POST", body: { source, target } });
      closeModal();
      toast("已添加标签", "ok");
      pageImages(false);
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

function joinLines(items) {
  return (items || []).filter(Boolean).join("\n") || "—";
}

async function openImageDetail(ref) {
  if (!ref) return;
  let detail;
  try {
    detail = await api("/api/images/inspect?ref=" + encodeURIComponent(ref));
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  const arch = [detail.os, detail.architecture].filter(Boolean).join("/");
  const block = (title, text) => `<div class="wide"><div class="sub">${esc(title)}</div><pre class="image-detail-pre">${esc(text)}</pre></div>`;
  openModal(modalTitle("bi-info-circle", "镜像详情"), `<dl class="detail">
    <div><dt>ID</dt><dd>${esc(detail.id || "—")}</dd></div>
    <div><dt>标签</dt><dd>${esc((detail.tags || []).join("、") || "—")}</dd></div>
    <div><dt>Digest</dt><dd>${esc((detail.digests || []).join("、") || "—")}</dd></div>
    <div><dt>系统 / 架构</dt><dd>${esc(arch || "—")}</dd></div>
    <div><dt>大小</dt><dd>${esc(fmtBytes(detail.size))}</dd></div>
    <div><dt>层数</dt><dd>${detail.layers || 0}</dd></div>
    <div><dt>创建时间</dt><dd>${esc(fmtTime(detail.created))}</dd></div>
    <div><dt>用户</dt><dd>${esc(detail.user || "—")}</dd></div>
    <div><dt>工作目录</dt><dd>${esc(detail.workingDir || "—")}</dd></div>
    <div><dt>入口</dt><dd>${esc(joinLines(detail.entrypoint))}</dd></div>
    <div><dt>命令</dt><dd>${esc(joinLines(detail.cmd))}</dd></div>
    <div><dt>暴露端口</dt><dd>${esc((detail.exposedPorts || []).join("、") || "—")}</dd></div>
    <div><dt>数据卷</dt><dd>${esc((detail.volumes || []).join("、") || "—")}</dd></div>
    ${detail.author ? `<div><dt>作者</dt><dd>${esc(detail.author)}</dd></div>` : ""}
  </dl>${block("环境变量", joinLines(detail.env))}`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`, true);
  $("#m-cancel").onclick = closeModal;
}

const containerStateText = {
  running: "运行中",
  exited: "已退出",
  created: "已创建",
  paused: "已暂停",
  restarting: "重启中",
  dead: "已停止",
};

async function openImageUsers(ref) {
  if (!ref) return;
  let data;
  try {
    data = await api("/api/images/users?id=" + encodeURIComponent(ref));
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  const items = data.items || [];
  if (!items.length) {
    toast("没有容器在使用这个镜像", "ok");
    return;
  }
  openModal(modalTitle("bi-box-seam", "谁在用", `共 ${items.length} 个容器使用这个镜像。`), `<ul class="prune-list">${items.map((item) => `
    <li>${esc(item.name || shortId(item.id))} · ${esc(containerStateText[item.state] || item.state || "—")} · ${esc(item.image || "")}</li>`).join("")}</ul>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button><button type="button" class="btn btn-outline-secondary" id="m-go">打开容器页</button>`);
  $("#m-cancel").onclick = closeModal;
  $("#m-go").onclick = () => {
    closeModal();
    location.hash = "#/containers";
  };
}

async function refreshRegistryButton() {
  try {
    const data = await api("/api/images/registries");
    state.registries = data.items || [];
  } catch {
    state.registries = state.registries || [];
  }
  const btn = $("#registry-login");
  if (!btn) return;
  const n = (state.registries || []).length;
  btn.innerHTML = `<i class="bi bi-key"></i>`;
  btn.title = n ? `仓库登录（已登录 ${n}）` : "仓库登录";
  btn.setAttribute("aria-label", btn.title);
}

function registryListHTML(items) {
  if (!items.length) return `<p class="hint">暂无已登录仓库</p>`;
  return `<ul class="prune-list">${items.map((item) => `
    <li class="d-flex align-items-center justify-content-between gap-2">
      <span>${esc(item.registry)} · ${esc(item.username || "")}</span>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-logout="${esc(item.registry)}" title="退出" aria-label="退出"><i class="bi bi-box-arrow-right"></i></button>
    </li>`).join("")}</ul>`;
}

async function openRegistryLogin() {
  let items = state.registries || [];
  try {
    const data = await api("/api/images/registries");
    items = data.items || [];
    state.registries = items;
  } catch {}
  openModal(modalTitle("bi-key", "仓库登录", "登录信息仅保存在当前面板进程内存中，重启后面板需重新登录。推送私有仓库前请先登录。"), `<div class="form">
    <div class="wide" id="reg-list">${registryListHTML(items)}</div>
    <label class="wide">仓库地址<input id="f-reg" placeholder="docker.io 或 registry.example.com:5000" value="docker.io"></label>
    <label>用户名<input id="f-reg-user" autocomplete="username"></label>
    <label>密码 / Token<input id="f-reg-pass" type="password" autocomplete="current-password"></label>
  </div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">登录</button>`);
  $("#m-cancel").onclick = closeModal;
  const list = $("#reg-list");
  if (list) list.onclick = (event) => logoutRegistry(event);
  bindBusy($("#m-ok"), async () => {
    try {
      const data = await api("/api/images/login", {
        method: "POST",
        body: {
          registry: $("#f-reg").value.trim(),
          username: $("#f-reg-user").value.trim(),
          password: $("#f-reg-pass").value,
        },
      });
      closeModal();
      refreshRegistryButton();
      toast(`已登录 ${data.registry || "仓库"}`, "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

async function logoutRegistry(event) {
  const btn = event.target.closest("[data-logout]");
  if (!btn) return;
  try {
    await api("/api/images/logout", { method: "POST", body: { registry: btn.dataset.logout } });
    await refreshRegistryButton();
    const list = $("#reg-list");
    if (list) list.innerHTML = registryListHTML(state.registries || []);
    toast("已退出仓库", "ok");
  } catch (err) {
    toast(err.message, "err");
  }
}

function openPushImage(ref, tag) {
  const source = tag && tag !== "<none>" ? tag : (ref || "");
  openModal(modalTitle("bi-cloud-upload", "推送镜像", "若目标与源不同，会先打标签再推送。进度在任务中心查看。"), `<div class="form">
    <label class="wide">源镜像<input id="f-push-source" value="${esc(source)}" readonly></label>
    <label class="wide">目标镜像<input id="f-push-target" value="${esc(source)}" placeholder="registry.example.com/ns/app:1.0"></label>
    <label class="wide">仓库地址（可选）<input id="f-push-reg" placeholder="留空则按目标镜像自动识别"></label>
    <label>用户名（可选）<input id="f-push-user" autocomplete="username" placeholder="已登录可留空"></label>
    <label>密码（可选）<input id="f-push-pass" type="password" autocomplete="current-password" placeholder="已登录可留空"></label>
  </div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">推送</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    const target = $("#f-push-target").value.trim();
    if (!target) return toast("请填写目标镜像名", "err");
    try {
      const data = await api("/api/images/push", {
        method: "POST",
        body: {
          source: $("#f-push-source").value.trim(),
          image: target,
          registry: $("#f-push-reg").value.trim(),
          username: $("#f-push-user").value.trim(),
          password: $("#f-push-pass").value,
        },
      });
      closeModal();
      noteTask(data.task);
      openTaskPanel();
      toast("正在推送镜像", "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

const builtinNetworks = new Set(["bridge", "host", "none", "nat", "litepanel"]);

function networkAttachable(name) {
  return name !== "host" && name !== "none";
}

async function pageNetworks() {
  let rows = [];
  try { rows = (await api("/api/networks")).items || []; }
  catch (err) { $("#content").innerHTML = banner(err.message); return; }
  state.rows = rows;
  $("#content").innerHTML = toolbar("搜索网络", "创建网络", "点容器数可看谁在用。右键或「更多」可查看详情、接入或断开容器。系统网络 bridge / host / none / litepanel 不能删除。") + `
    <div class="table-wrap"><table class="table table-hover table-sm mb-0" id="c-table"><thead><tr>
      <th>名称</th><th>驱动</th><th>子网</th><th>网关</th><th>容器</th><th>范围</th><th></th>
    </tr></thead><tbody id="c-body"></tbody></table></div>`;
  $("#reload").onclick = pageNetworks;
  bindBusy($("#create"), () => openNetwork());
  $("#q").oninput = paintNetworks;
  $("#c-table").onclick = onNetworkClick;
  $("#c-table").oncontextmenu = onNetworkContextMenu;
  hideCtxMenu();
  paintNetworks();
}

function networkMenuHTML(row) {
  const id = esc(row.id);
  const name = esc(row.name);
  const canDelete = !builtinNetworks.has(row.name);
  const attach = networkAttachable(row.name);
  return `
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="detail" data-id="${id}" data-name="${name}"><i class="bi bi-info-circle"></i> 详情</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="users" data-id="${id}" data-name="${name}"><i class="bi bi-box-seam"></i> 谁在用</button>
    ${attach ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-act="connect" data-id="${id}" data-name="${name}"><i class="bi bi-plugin"></i> 接入容器</button>` : ""}
    ${canDelete ? `<button type="button" class="btn btn-sm btn-outline-danger" data-act="remove" data-id="${id}" data-name="${name}"><i class="bi bi-trash"></i> 删除</button>` : ""}`;
}

function paintNetworks() {
  paintSimple(state.rows, 7, (row) => {
    const used = `<button type="button" class="btn btn-link btn-sm p-0" data-act="users" data-id="${esc(row.id)}" data-name="${esc(row.name)}">${Number(row.containers) || 0}</button>`;
    return `<tr class="ctx-row" data-id="${esc(row.id)}" data-name="${esc(row.name)}">
    <td class="name">${esc(row.name)}${row.internal ? ` <span class="sub">内部</span>` : ""}</td>
    <td>${esc(row.driver)}</td><td>${esc(row.subnet || "—")}</td>
    <td>${esc(row.gateway || "—")}</td><td>${used}</td><td>${esc(row.scope)}</td>
    <td class="ops">${moreMenu(networkMenuHTML(row))}</td>
  </tr>`;
  }, "没有网络", true);
}

function onNetworkContextMenu(event) {
  const rowEl = event.target.closest("tr.ctx-row");
  if (!rowEl || !rowEl.dataset.id) return;
  const row = (state.rows || []).find((item) => item.id === rowEl.dataset.id) || {
    id: rowEl.dataset.id,
    name: rowEl.dataset.name,
  };
  openCtxMenu(event, rowEl, networkMenuHTML(row), (btn) => runNetworkAct(btn.dataset.act, btn.dataset.id, btn.dataset.name));
}

function onNetworkClick(event) {
  const btn = event.target.closest("[data-act]");
  if (!btn || !btn.dataset.act) return;
  runNetworkAct(btn.dataset.act, btn.dataset.id, btn.dataset.name);
}

function runNetworkAct(act, id, name) {
  if (act === "detail") return openNetworkDetail(id);
  if (act === "users") return openNetworkUsers(id, name);
  if (act === "connect") return openNetworkConnect(id, name);
  if (act === "remove") return removeNetwork(id, name);
}

async function removeNetwork(id, name) {
  if (!id) return;
  return withBusyKey(`network:remove:${id}`, async () => {
    if (!await confirmBox(`删除网络 ${name}？`)) return;
    try {
      await api("/api/networks/" + encodeURIComponent(id), { method: "DELETE" });
      toast("已删除", "ok");
      pageNetworks();
    } catch (err) { toast(err.message, "err"); }
  });
}

function openNetwork() {
  openModal(modalTitle("bi-diagram-2", "创建网络"), `<form class="form">
    <label>名称<input id="f-name" placeholder="app_net"></label>
    <label>驱动<select id="f-driver"><option>bridge</option><option>macvlan</option><option>ipvlan</option></select></label>
    <label>子网<input id="f-subnet" placeholder="172.28.0.0/16，可留空"></label>
    <label>网关<input id="f-gw" placeholder="172.28.0.1，可留空"></label>
  </form>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">创建</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    try {
      await api("/api/networks", { method: "POST", body: {
        name: $("#f-name").value.trim(), driver: $("#f-driver").value,
        subnet: $("#f-subnet").value.trim(), gateway: $("#f-gw").value.trim(),
      }});
      closeModal();
      toast("网络已创建", "ok");
      pageNetworks();
    } catch (err) { toast(err.message, "err"); }
  });
}

async function openNetworkDetail(id) {
  if (!id) return;
  let detail;
  try {
    detail = await api("/api/networks/" + encodeURIComponent(id));
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  const members = detail.members || [];
  const memberHTML = members.length
    ? `<ul class="prune-list">${members.map((item) => `
        <li>${esc(item.name || shortId(item.id))} · ${esc(item.ipv4 || "无 IP")} · ${esc(containerStateText[item.state] || item.state || "—")}</li>`).join("")}</ul>`
    : `<p class="hint">还没有容器接入。</p>`;
  openModal(modalTitle("bi-info-circle", "网络详情 · " + (detail.name || "")), `<dl class="detail">
    <div><dt>名称</dt><dd>${esc(detail.name || "—")}</dd></div>
    <div><dt>ID</dt><dd>${esc(detail.id || "—")}</dd></div>
    <div><dt>驱动</dt><dd>${esc(detail.driver || "—")}</dd></div>
    <div><dt>范围</dt><dd>${esc(detail.scope || "—")}</dd></div>
    <div><dt>子网</dt><dd>${esc(detail.subnet || "—")}</dd></div>
    <div><dt>网关</dt><dd>${esc(detail.gateway || "—")}</dd></div>
    <div><dt>IP 范围</dt><dd>${esc(detail.ipRange || "—")}</dd></div>
    <div><dt>内部网络</dt><dd>${detail.internal ? "是" : "否"}</dd></div>
    <div><dt>IPv6</dt><dd>${detail.enableIPv6 ? "开启" : "关闭"}</dd></div>
    <div><dt>创建时间</dt><dd>${esc(fmtTime(detail.created))}</dd></div>
    <div><dt>容器数</dt><dd>${members.length}</dd></div>
  </dl>
  <div class="wide"><div class="sub">接入的容器</div>${memberHTML}</div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>
     ${networkAttachable(detail.name) ? `<button type="button" class="btn btn-outline-secondary" id="m-connect"><i class="bi bi-plugin"></i> 接入容器</button>` : ""}`, true);
  $("#m-cancel").onclick = closeModal;
  if ($("#m-connect")) $("#m-connect").onclick = () => openNetworkConnect(detail.id || id, detail.name);
}

async function openNetworkUsers(id, name) {
  if (!id) return;
  let detail;
  try {
    detail = await api("/api/networks/" + encodeURIComponent(id));
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  const members = detail.members || [];
  const title = "谁在用 · " + (detail.name || name || "");
  if (!members.length) {
    openModal(modalTitle("bi-box-seam", title), `<p class="hint">还没有容器接入这个网络。</p>`,
      `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>
       ${networkAttachable(detail.name || name) ? `<button type="button" class="btn btn-success" id="m-connect">接入容器</button>` : ""}`);
    $("#m-cancel").onclick = closeModal;
    if ($("#m-connect")) $("#m-connect").onclick = () => openNetworkConnect(detail.id || id, detail.name || name);
    return;
  }
  const canDetach = networkAttachable(detail.name || name);
  openModal(modalTitle("bi-box-seam", title, `共 ${members.length} 个容器接入。`), `<ul class="prune-list" id="net-users">${members.map((item) => `
    <li class="d-flex align-items-center justify-content-between gap-2">
      <span>${esc(item.name || shortId(item.id))} · ${esc(item.ipv4 || "无 IP")} · ${esc(containerStateText[item.state] || item.state || "—")}</span>
      ${canDetach ? `<button type="button" class="btn btn-sm btn-outline-danger btn-icon" data-disconnect="${esc(item.id)}" data-cname="${esc(item.name || shortId(item.id))}" title="断开" aria-label="断开"><i class="bi bi-x-lg"></i></button>` : ""}
    </li>`).join("")}</ul>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>
     <button type="button" class="btn btn-outline-secondary" id="m-go">打开容器页</button>
     ${canDetach ? `<button type="button" class="btn btn-success" id="m-connect">接入容器</button>` : ""}`);
  $("#m-cancel").onclick = closeModal;
  $("#m-go").onclick = () => {
    closeModal();
    location.hash = "#/containers";
  };
  if ($("#m-connect")) $("#m-connect").onclick = () => openNetworkConnect(detail.id || id, detail.name || name);
  const list = $("#net-users");
  if (list) {
    list.onclick = async (event) => {
      const btn = event.target.closest("[data-disconnect]");
      if (!btn) return;
      if (!await confirmBox(`把 ${btn.dataset.cname} 从网络 ${detail.name || name} 断开？`)) return;
      try {
        await api("/api/networks/" + encodeURIComponent(detail.id || id) + "/disconnect", {
          method: "POST",
          body: { container: btn.dataset.disconnect, force: true },
        });
        toast("已断开", "ok");
        openNetworkUsers(detail.id || id, detail.name || name);
        pageNetworks();
      } catch (err) {
        toast(err.message, "err");
      }
    };
  }
}

async function openNetworkConnect(id, name) {
  if (!id) return;
  let containers = [];
  let detail;
  try {
    [containers, detail] = await Promise.all([
      api("/api/containers").then((data) => data.items || []),
      api("/api/networks/" + encodeURIComponent(id)).catch(() => ({ members: [] })),
    ]);
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  const attached = new Set((detail.members || []).map((item) => item.id));
  const choices = containers.filter((row) => {
    if (attached.has(row.id)) return false;
    if ((row.networks || []).includes(detail.name || name)) return false;
    if (row.networkMode === "host" || row.networkMode === "none") return false;
    return true;
  });
  const options = choices.length
    ? choices.map((row) => `<option value="${esc(row.id)}">${esc(row.name || shortId(row.id))} · ${esc(row.state || "")}</option>`).join("")
    : `<option value="">没有可接入的容器</option>`;
  openModal(modalTitle("bi-plugin", "接入容器 · " + (detail.name || name || ""), "host / none 模式的容器不能再接入其它网络。接入 litepanel 后可用容器名互通。"), `<div class="form">
    <label class="wide">容器<select id="f-net-c">${options}</select></label>
    <label class="wide">固定 IPv4（可选）<input id="f-net-ip" placeholder="例如 172.18.0.20，留空由 Docker 分配" spellcheck="false"></label>
  </div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok" ${choices.length ? "" : "disabled"}>接入</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    const container = $("#f-net-c").value.trim();
    if (!container) return toast("请选择容器", "err");
    try {
      await api("/api/networks/" + encodeURIComponent(id) + "/connect", {
        method: "POST",
        body: { container, ipv4: $("#f-net-ip").value.trim() },
      });
      closeModal();
      toast("已接入网络", "ok");
      pageNetworks();
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

async function pageVolumes() {
  let rows = [];
  try { rows = (await api("/api/volumes")).items || []; }
  catch (err) { $("#content").innerHTML = banner(err.message); return; }
  state.rows = rows;
  $("#content").innerHTML = toolbar("搜索存储卷", "创建存储卷", "创建后使用 local 驱动。右键或操作列可查看谁在用、浏览、导出。删除前请确认没有容器仍在使用。") + `
    <div class="table-wrap"><table class="table table-hover table-sm mb-0" id="c-table"><thead><tr>
      <th>名称</th><th>驱动</th><th>大小</th><th>容器</th><th>创建时间</th><th></th>
    </tr></thead><tbody id="c-body"></tbody></table></div>`;
  $("#reload").onclick = pageVolumes;
  bindBusy($("#create"), () => openVolume());
  $("#q").oninput = paintVolumes;
  $("#c-table").onclick = onVolumeClick;
  $("#c-table").oncontextmenu = onVolumeContextMenu;
  hideCtxMenu();
  paintVolumes();
}

function volumeMenuHTML(name) {
  const n = esc(name);
  return `
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="detail" data-name="${n}"><i class="bi bi-info-circle"></i> 详情</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="users" data-name="${n}"><i class="bi bi-box-seam"></i> 谁在用</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="browse" data-name="${n}"><i class="bi bi-folder2-open"></i> 浏览</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="export" data-name="${n}"><i class="bi bi-download"></i> 导出</button>
    <button type="button" class="btn btn-sm btn-outline-danger" data-act="del" data-name="${n}"><i class="bi bi-trash"></i> 删除</button>`;
}

function paintVolumes() {
  paintSimple(state.rows, 6, (row) => `<tr class="ctx-row" data-vol="${esc(row.name)}" data-name="${esc(row.name)}">
    <td class="name">${esc(row.name)}</td>
    <td>${esc(row.driver || "local")}</td>
    <td>${esc(fmtBytes(row.size || 0))}</td>
    <td>${row.containers ? `<button type="button" class="btn btn-sm btn-link p-0" data-act="users" data-name="${esc(row.name)}">${row.containers}</button>` : "0"}</td>
    <td>${esc(fmtTime(row.created))}</td>
    <td class="ops">${moreMenu(volumeMenuHTML(row.name))}</td>
  </tr>`, "没有存储卷", true);
}

function onVolumeContextMenu(event) {
  const rowEl = event.target.closest("tr.ctx-row");
  if (!rowEl || !rowEl.dataset.name) return;
  openCtxMenu(event, rowEl, volumeMenuHTML(rowEl.dataset.name), (btn) => onVolumeClick({ target: btn }));
}

async function onVolumeClick(event) {
  const btn = event.target.closest("button[data-act]");
  if (!btn) return;
  const name = btn.dataset.name;
  const act = btn.dataset.act;
  return runBusy(btn, async () => {
    if (act === "users" || act === "detail") return openVolumeDetail(name);
    if (act === "browse") return openVolumeBrowse(name);
    if (act === "export") return openVolumeExport(name);
    if (act === "del") return deleteVolume(name);
  });
}

async function deleteVolume(name) {
  return withBusyKey(`volume:del:${name}`, async () => {
    const row = (state.rows || []).find((item) => item.name === name);
    const used = row && row.containers > 0;
    if (!await confirmBox(used
      ? `存储卷 ${name} 仍有 ${row.containers} 个容器在使用。强制删除会丢失数据，确定继续？`
      : `删除存储卷 ${name}？卷里的数据会丢失。`)) return;
    try {
      await api("/api/volumes/" + encodeURIComponent(name) + "?force=1", { method: "DELETE" });
      toast("已删除", "ok");
      pageVolumes();
    } catch (err) { toast(err.message, "err"); }
  });
}

function openVolume() {
  openModal(modalTitle("bi-hdd", "创建存储卷", "使用 local 驱动。创建后可挂载到容器，或在此浏览与导出内容。"), `<form class="form"><label>名称<input id="f-name" placeholder="app_data"></label>
    </form>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">创建</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    try {
      await api("/api/volumes", { method: "POST", body: { name: $("#f-name").value.trim(), driver: "local" } });
      closeModal();
      toast("存储卷已创建", "ok");
      pageVolumes();
    } catch (err) { toast(err.message, "err"); }
  });
}

async function openVolumeDetail(name) {
  let detail;
  try { detail = await api("/api/volumes/" + encodeURIComponent(name)); }
  catch (err) { toast(err.message, "err"); return; }
  const users = detail.users || [];
  const userList = users.length
    ? `<ul class="prune-list">${users.map((item) => `
        <li>${esc(item.name || shortId(item.id))} · ${esc(item.destination || "—")}${item.rw === false ? " · 只读" : ""} · ${esc(containerStateText[item.state] || item.state || "—")}</li>`).join("")}</ul>`
    : `<p class="hint">还没有容器使用这个卷</p>`;
  openModal(modalTitle("bi-hdd", "存储卷 · " + name, `大小 ${fmtBytes(detail.size || 0)} · 引用 ${detail.refCount || 0}`), `<dl class="detail">
    <div><dt>驱动</dt><dd>${esc(detail.driver || "local")}</dd></div>
    <div><dt>挂载点</dt><dd>${esc(detail.mountpoint || "—")}</dd></div>
    <div><dt>范围</dt><dd>${esc(detail.scope || "—")}</dd></div>
    <div><dt>创建时间</dt><dd>${esc(fmtTime(detail.created))}</dd></div>
    <div><dt>大小</dt><dd>${esc(fmtBytes(detail.size || 0))}</dd></div>
  </dl>
  <h3 class="proc-title">谁在用</h3>${userList}`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>
     <button type="button" class="btn btn-outline-secondary btn-icon" id="m-browse" title="浏览" aria-label="浏览"><i class="bi bi-folder2-open"></i></button>
     <button type="button" class="btn btn-outline-secondary" id="m-go">打开容器页</button>`, true);
  $("#m-cancel").onclick = closeModal;
  $("#m-browse").onclick = () => openVolumeBrowse(name);
  $("#m-go").onclick = () => { closeModal(); location.hash = "#/containers"; };
}

async function openVolumeBrowse(name, path = "") {
  let data;
  try {
    data = await api("/api/volumes/" + encodeURIComponent(name) + "/files?path=" + encodeURIComponent(path || ""));
  } catch (err) {
    toast(err.message, "err");
    return;
  }
  const crumbs = (data.crumbs || []).map((c) =>
    `<button type="button" class="btn btn-sm btn-link p-0" data-vol-path="${esc(c.path || "")}">${esc(c.name)}</button>`
  ).join(' <span class="muted">/</span> ');
  const items = data.items || [];
  const rows = items.map((item) => {
    const icon = item.isDir ? "bi-folder2" : "bi-file-earmark";
    const open = item.isDir
      ? `<button type="button" class="btn btn-sm btn-link p-0" data-vol-path="${esc(item.path)}"><i class="bi ${icon}"></i> ${esc(item.name)}</button>`
      : `<span><i class="bi ${icon}"></i> ${esc(item.name)}</span>`;
    return `<tr>
      <td>${open}</td>
      <td>${item.isDir ? "—" : esc(fmtBytes(item.size))}</td>
      <td class="sub">${esc(fmtTime(item.modTime))}</td>
    </tr>`;
  }).join("") || emptyCell(3, "空目录", "bi-folder2-open");
  openModal(modalTitle("bi-folder2-open", "浏览 · " + name), `
    <div class="toolbar filebar">
      <div class="crumbs">${crumbs}</div>
      <span class="spacer"></span>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="vol-export" title="导出整卷" aria-label="导出整卷"><i class="bi bi-download"></i></button>
    </div>
    <div class="table-wrap"><table class="table table-hover table-sm mb-0"><thead><tr>
      <th>名称</th><th>大小</th><th>修改时间</th>
    </tr></thead><tbody id="vol-files">${rows}</tbody></table></div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`, true);
  $("#m-cancel").onclick = closeModal;
  $("#vol-export").onclick = () => openVolumeExport(name);
  const go = (rel) => openVolumeBrowse(name, rel || "");
  document.querySelectorAll("#modal [data-vol-path]").forEach((btn) => {
    btn.onclick = () => go(btn.dataset.volPath || "");
  });
}

function openVolumeExport(name) {
  const startDir = state.lastVolumeExportDir || state.filePath || "/opt";
  openModal(modalTitle("bi-download", "导出卷 · " + name, "将卷内容打包为 tar.gz，保存到服务器目录。进度在任务中心查看。"), `<div class="form">
    <label class="wide">保存目录
      <div class="path-pick">
        <input id="f-vol-export-dir" value="${esc(startDir)}" spellcheck="false" placeholder="/opt">
        <button type="button" class="btn btn-outline-secondary btn-icon" id="f-vol-export-pick" title="选择目录" aria-label="选择目录"><i class="bi bi-folder2-open"></i></button>
      </div>
    </label>
    <div id="f-vol-export-browser" class="path-browser hidden"></div>
    <label class="wide">文件名<input id="f-vol-export-name" value="${esc(name + ".tar.gz")}" spellcheck="false"></label>
    <label class="check"><input type="checkbox" id="f-vol-export-force"> 若文件已存在则覆盖</label>
  </div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button>
     <button type="button" class="btn btn-success" id="m-ok">导出</button>`);
  $("#m-cancel").onclick = closeModal;
  $("#f-vol-export-pick").onclick = () => {
    const start = ($("#f-vol-export-dir").value || "").trim() || startDir;
    paintDirBrowser({
      boxId: "f-vol-export-browser",
      inputId: "f-vol-export-dir",
      path: start,
      fallback: "/opt",
    });
  };
  bindBusy($("#m-ok"), async () => {
    const dir = ($("#f-vol-export-dir").value || "").trim();
    const fileName = ($("#f-vol-export-name").value || "").trim();
    if (!dir) return toast("请选择保存目录", "err");
    if (!fileName) return toast("请填写文件名", "err");
    try {
      const data = await api("/api/volumes/" + encodeURIComponent(name) + "/export", {
        method: "POST",
        body: {
          dir,
          name: fileName,
          force: !!( $("#f-vol-export-force") && $("#f-vol-export-force").checked ),
        },
      });
      state.lastVolumeExportDir = dir;
      closeModal();
      if (data.task) {
        noteTask(data.task);
        openTaskPanel();
      }
      toast(data.path ? `正在导出到 ${data.path}` : "正在导出卷", "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

const composeTemplate = `services:
  app:
    image: nginx:alpine
    ports:
      - "8088:80"
    networks:
      - panel
    restart: unless-stopped
networks:
  panel:
    driver: bridge
`;

function composeStatusLine(st) {
  if (!st) return "状态未知";
  const parts = [`${st.running || 0} 运行`, `${st.stopped || 0} 停止`];
  if (st.healthy) parts.push(`健康 ${st.healthy}`);
  if (st.unhealthy) parts.push(`异常 ${st.unhealthy}`);
  if (!st.total) return "尚未启动";
  return parts.join(" · ");
}

function composeStateText(state) {
  const map = {
    running: "运行中", exited: "已停止", created: "已创建", paused: "已暂停",
    restarting: "重启中", dead: "已终止", removing: "删除中", missing: "未创建",
  };
  return map[String(state || "").toLowerCase()] || (state || "—");
}

function composeHealthText(health) {
  const h = String(health || "").toLowerCase();
  if (h === "healthy") return "健康";
  if (h === "unhealthy") return "异常";
  if (h === "starting") return "检查中";
  return health ? health : "—";
}

async function pageCompose() {
  disposeComposeEditor();
  let items = [];
  try { items = (await api("/api/compose")).items || []; }
  catch (err) { $("#content").innerHTML = banner(err.message); return; }
  state.composeRows = items;
  $("#content").innerHTML = `<div class="split">
    <div class="split-side">
      <div class="compose-side-actions">
        <button type="button" class="btn btn-sm btn-success btn-icon" id="new-compose" title="新建项目" aria-label="新建项目"><i class="bi bi-plus-lg"></i></button>
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="upload-compose" title="上传编排" aria-label="上传编排"><i class="bi bi-upload"></i></button>
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="reload-compose" title="刷新状态" aria-label="刷新状态"><i class="bi bi-arrow-clockwise"></i></button>
        ${pageHelp("左侧可看运行/停止与健康概况。保存与启动前会校验 YAML。可对单个服务启动、停止、重启、拉取与看日志。")}
      </div>
      <div id="compose-list"></div>
    </div>
    <div class="split-main" id="compose-editor"><div class="editor"><p class="hint"><i class="bi bi-stack"></i> 选择左侧项目，或新建一份编排。</p></div></div>
  </div>`;
  paintComposeList(items);
  bindBusy($("#new-compose"), () => showComposeEditor("", composeTemplate, true, []));
  bindBusy($("#upload-compose"), () => openComposeUploadModal());
  bindBusy($("#reload-compose"), () => pageCompose());
  $("#compose-list").onclick = async (event) => {
    const btn = event.target.closest("[data-name]");
    if (!btn) return;
    try {
      const item = await api("/api/compose/" + encodeURIComponent(btn.dataset.name));
      showComposeEditor(item.name, item.content, false, item.services || []);
    } catch (err) { toast(err.message, "err"); }
  };
}

function paintComposeList(items) {
  $("#compose-list").innerHTML = (items || []).map((item) => {
    const st = item.status;
    const tone = st && st.unhealthy ? "bad" : (st && st.running ? "ok" : "");
    return `<button type="button" class="project" data-name="${esc(item.name)}">
      <strong><i class="bi bi-filetype-yml"></i> ${esc(item.name)}</strong>
      <div class="sub compose-status ${tone}">${esc(composeStatusLine(st))}</div>
      <div class="sub">${esc(fmtTime(item.updatedAt))}</div>
    </button>`;
  }).join("") || `<p class="hint">还没有项目</p>`;
}

function showComposeEditor(name, content, fresh, services) {
  if (state.composeCm && state.composeDirty) {
    if (!window.confirm("有未保存的修改，确定切换？")) return;
  }
  disposeComposeEditor();
  state.composeServices = services || [];
  document.querySelectorAll(".project").forEach((el) => el.classList.toggle("active", el.dataset.name === name));
  $("#compose-editor").innerHTML = `<div class="editor compose-ed">
    <label><span class="label-text">项目名称${pageHelp(composeProjectNameHint() + " · Ctrl/Cmd+S 保存")}</span><input id="f-name" value="${esc(name)}" ${fresh ? "" : "readonly"} maxlength="63" spellcheck="false" placeholder="my-app"></label>
    <div id="compose-cm-host" class="cm-host compose-cm-host"></div>
    <div class="ops">
      <button type="button" class="btn btn-sm btn-success btn-icon" id="c-save" title="保存并校验" aria-label="保存并校验"><i class="bi bi-check-lg"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="c-check" title="校验配置" aria-label="校验配置"><i class="bi bi-shield-check"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="c-down" title="下载" aria-label="下载"><i class="bi bi-download"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="up" title="启动全部" aria-label="启动全部"><i class="bi bi-play"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="restart" title="重启全部" aria-label="重启全部"><i class="bi bi-arrow-repeat"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="pull" title="拉取镜像" aria-label="拉取镜像"><i class="bi bi-cloud-download"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="down" title="停止并删除容器" aria-label="停止并删除容器"><i class="bi bi-stop"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="logs" title="日志" aria-label="日志"><i class="bi bi-terminal"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="c-refresh-svc" title="刷新服务" aria-label="刷新服务"><i class="bi bi-arrow-clockwise"></i></button>
      <button type="button" class="btn btn-sm btn-outline-danger btn-icon" id="c-del" title="删除项目" aria-label="删除项目"><i class="bi bi-trash"></i></button>
    </div>
    <div id="compose-services" class="compose-services"></div>
  </div>`;
  state.composeCm = createPanelCM($("#compose-cm-host"), {
    doc: content || "",
    filename: "docker-compose.yml",
    onChange() { state.composeDirty = true; },
    onSave: saveCompose,
  });
  state.composeDirty = false;
  setTimeout(() => state.composeCm && state.composeCm.focus(), 0);
  const nameInput = $("#f-name");
  if (fresh && nameInput) {
    nameInput.oninput = () => {
      const v = nameInput.value.trim();
      nameInput.classList.toggle("is-invalid", v.length > 0 && !composeProjectNameOK(v));
      nameInput.title = v && !composeProjectNameOK(v) ? composeProjectNameHint() : "";
    };
    nameInput.oninput();
  }
  bindBusy($("#c-save"), () => saveCompose());
  bindBusy($("#c-check"), () => checkCompose());
  $("#c-down").onclick = () => downloadText(composeFileName($("#f-name").value), composeYaml());
  bindBusy($("#c-del"), () => deleteCompose());
  bindBusy($("#c-refresh-svc"), () => refreshComposeServices());
  $("#compose-editor").onclick = async (event) => {
    const btn = event.target.closest("[data-run]");
    if (!btn) return;
    await runBusy(btn, () => runCompose(btn.dataset.run, btn, btn.dataset.service || ""));
  };
  paintComposeServices(state.composeServices);
}

function paintComposeServices(services) {
  const box = $("#compose-services");
  if (!box) return;
  const name = ($("#f-name") && $("#f-name").value.trim()) || "";
  if (!name || ($("#f-name") && !$("#f-name").readOnly && !services.length)) {
    box.innerHTML = `<p class="hint compose-ed-hint">保存并启动后，这里会列出各服务状态，可单独操作。</p>`;
    return;
  }
  const rows = services || [];
  if (!rows.length) {
    box.innerHTML = `<p class="hint compose-ed-hint">还没有服务实例。点启动后可在此按服务操作。</p>`;
    return;
  }
  box.innerHTML = `<div class="table-wrap compose-svc-table"><table class="table table-hover table-sm mb-0"><thead><tr>
    <th>服务</th><th>状态</th><th>健康</th><th></th>
  </tr></thead><tbody>${rows.map((row) => `<tr>
    <td><strong>${esc(row.service)}</strong><div class="sub">${esc(row.name || "")}</div></td>
    <td>${esc(composeStateText(row.state))}<div class="sub">${esc(row.status || "")}</div></td>
    <td>${esc(composeHealthText(row.health))}</td>
    <td class="ops">
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="up" data-service="${esc(row.service)}" title="启动" aria-label="启动"><i class="bi bi-play"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="stop" data-service="${esc(row.service)}" title="停止" aria-label="停止"><i class="bi bi-pause"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="restart" data-service="${esc(row.service)}" title="重启" aria-label="重启"><i class="bi bi-arrow-repeat"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="pull" data-service="${esc(row.service)}" title="拉取镜像" aria-label="拉取镜像"><i class="bi bi-cloud-download"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-run="logs" data-service="${esc(row.service)}" title="日志" aria-label="日志"><i class="bi bi-terminal"></i></button>
    </td>
  </tr>`).join("")}</tbody></table></div>`;
}

async function refreshComposeServices() {
  const name = guardComposeProjectName($("#f-name").value);
  if (!name) return;
  try {
    const data = await api("/api/compose/" + encodeURIComponent(name) + "/status");
    state.composeServices = data.services || [];
    paintComposeServices(state.composeServices);
    toast(composeStatusLine(data.status), "ok");
  } catch (err) {
    toast(err.message, "err");
  }
}

function openComposeUploadModal() {
  openUploadDialog({
    title: "上传编排",
    hint: "支持拖拽 .yml / .yaml 文件。读入后请确认项目名称再保存。",
    dropSub: "单次一个编排文件，不超过 512KB",
    accept: ".yml,.yaml,text/yaml",
    multiple: false,
    startLabel: "读入",
    successToast: false,
    filter(file) {
      const name = String(file.name || "").toLowerCase();
      if (!name.endsWith(".yml") && !name.endsWith(".yaml")) return "请选择 .yml 或 .yaml 文件";
      if (file.size > 512 * 1024) return "编排文件不能超过 512KB";
      return "";
    },
    async uploadOne(item, ctx) {
      item.label = "读取中";
      ctx.paint();
      let text = "";
      try { text = await item.file.text(); }
      catch { throw new Error("文件无法读取"); }
      if (!text.includes("services:")) throw new Error("文件里需要有 services");
      item.done = item.total;
      item._composeText = text;
      item.label = "已读入";
      ctx.paint();
    },
    onSuccess(items) {
      const item = items[0];
      if (!item) return;
      const stem = item.file.name.replace(/\.ya?ml$/i, "");
      const name = composeProjectNameOK(stem) ? stem : "";
      closeModal();
      showComposeEditor(name, item._composeText || "", true, []);
      toast(name ? "已读入文件，确认后保存" : "已读入文件，请填写符合规则的项目名称后保存", "ok");
    },
  });
}

async function checkCompose() {
  return withBusyKey("compose:check", async () => {
    const name = guardComposeProjectName($("#f-name").value);
    if (!name) return;
    try {
      await api("/api/compose/" + encodeURIComponent(name) + "/config", {
        method: "POST",
        body: { content: composeYaml() },
      });
      toast("配置校验通过", "ok");
    } catch (err) {
      openOutput("config", (err.output ? err.output + "\n" : "") + (err.message || ""));
    }
  });
}

async function saveCompose() {
  return withBusyKey("compose:save", async () => {
    const name = guardComposeProjectName($("#f-name").value);
    if (!name) return;
    try {
      const data = await api("/api/compose", { method: "POST", body: { name, content: composeYaml() } });
      state.composeDirty = false;
      toast(data.networkFixed ? "已保存并校验，并改用项目网络 panel" : "已保存并校验", "ok");
      const keep = composeYaml();
      await pageCompose();
      const item = await api("/api/compose/" + encodeURIComponent(name));
      showComposeEditor(item.name, item.content || keep, false, item.services || []);
    } catch (err) {
      if (err.output || String(err.message || "").includes("校验")) {
        openOutput("config", (err.output ? err.output + "\n" : "") + (err.message || ""));
      } else {
        toast(err.message, "err");
      }
    }
  });
}

async function runCompose(action, btn, service) {
  const name = guardComposeProjectName($("#f-name").value);
  if (!name) return;
  const svc = String(service || "").trim();
  return withBusyKey(`compose:${name}:${action}:${svc}`, async () => {
    if (action === "logs") {
      openComposeLogs(name, svc);
      return;
    }
    try {
      if (action === "up" || action === "restart" || action === "pull") {
        try {
          await api("/api/compose/" + encodeURIComponent(name) + "/config", { method: "POST", body: {} });
        } catch (err) {
          openOutput("config", (err.output ? err.output + "\n" : "") + (err.message || ""));
          return;
        }
      }
      const body = {};
      if (svc) body.service = svc;
      const data = await api(`/api/compose/${encodeURIComponent(name)}/${action}`, { method: "POST", body });
      noteTask(data.task);
      openTaskPanel();
      toast("任务已开始", "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

function openComposeLogs(project, service) {
  const services = (state.composeServices || []).map((row) => row.service).filter(Boolean);
  const uniq = [...new Set(services)];
  let current = String(service || "").trim();
  const serviceSelect = `<label class="log-svc">服务
    <select id="log-service">
      <option value="">全部</option>
      ${uniq.map((name) => `<option value="${esc(name)}"${name === current ? " selected" : ""}>${esc(name)}</option>`).join("")}
    </select>
  </label>`;
  openLogViewer({
    title: current ? `Compose · ${project} · ${current}` : `Compose · ${project}`,
    tailChoices: [200, 400, 800, 1500, 2000],
    defaultTail: 800,
    extraOptions: uniq.length ? serviceSelect : "",
    fetchLogs: async (tail) => {
      const q = new URLSearchParams({ tail: String(tail || 800) });
      if (current) q.set("service", current);
      const data = await api("/api/compose/" + encodeURIComponent(project) + "/logs?" + q.toString());
      return data.output || "";
    },
    onDownload: async () => {
      const q = new URLSearchParams({ tail: "2000" });
      if (current) q.set("service", current);
      const data = await api("/api/compose/" + encodeURIComponent(project) + "/logs?" + q.toString());
      const base = project + (current ? "-" + current : "") + "-logs.txt";
      downloadText(base, data.output || "");
    },
  });
  const sel = $("#log-service");
  if (sel) {
    sel.onchange = () => {
      current = sel.value.trim();
      const refresh = $("#log-refresh");
      if (refresh) refresh.click();
    };
  }
}

function openOutput(action, text) {
  openModal(modalTitle("bi-terminal", "Compose · " + action), `<pre class="log"></pre>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`, true);
  $("#modal-body pre").textContent = text || "（无输出）";
  $("#m-cancel").onclick = closeModal;
}

function deleteCompose() {
  const name = $("#f-name").value.trim();
  openModal("删除项目", `<p>删除 <b>${esc(name)}</b>。可以只删面板里的编排文件，或先执行 compose down。</p>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button>
     <button type="button" class="btn btn-outline-secondary" id="m-file">只删除文件</button>
     <button type="button" class="btn btn-outline-danger" id="m-down">停止并删除</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-file"), () => finishDelete(name, false));
  bindBusy($("#m-down"), () => finishDelete(name, true));
}

async function finishDelete(name, down) {
  return withBusyKey(`compose:del:${name}:${down ? "down" : "file"}`, async () => {
    closeModal();
    try {
      const data = await api("/api/compose/" + encodeURIComponent(name) + (down ? "?down=1" : ""), { method: "DELETE" });
      if (data.task) {
        noteTask(data.task);
        openTaskPanel();
        toast("正在停止并删除", "ok");
        return;
      }
      toast("已删除", "ok");
      pageCompose();
    } catch (err) { toast(err.message, "err"); }
  });
}

function openPassword() {
  closeSettingsPanel();
  openModal(modalTitle("bi-key", "修改密码"), `<form class="form">
    <label>原密码<input id="f-old" type="password"></label>
    <label>新密码<input id="f-new" type="password" placeholder="至少 6 位"></label>
  </form>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">保存</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    try {
      await api("/api/password", { method: "PUT", body: { old: $("#f-old").value, new: $("#f-new").value } });
      closeModal();
      toast("密码已更新，请重新登录", "ok");
      clearSession();
      showLogin();
    } catch (err) { toast(err.message, "err"); }
  });
}

function openPanelName() {
  closeSettingsPanel();
  openModal(modalTitle("bi-pencil-square", "修改面板名称", "显示在登录页、侧栏和浏览器标题，最多 32 个字符。"), `<form class="form">
    <label>面板名称<input id="f-panel-name" maxlength="32" value="${esc(panelName())}" placeholder="LitePanel" required></label>
  </form>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">保存</button>`);
  $("#m-cancel").onclick = closeModal;
  const input = $("#f-panel-name");
  if (input) {
    input.focus();
    input.select();
  }
  bindBusy($("#m-ok"), async () => {
    const name = ($("#f-panel-name").value || "").trim();
    if (!name) {
      toast("请输入面板名称", "err");
      return;
    }
    try {
      const data = await api("/api/settings", { method: "PUT", body: { name } });
      applyPanelName(data.name || name);
      closeModal();
      toast("面板名称已更新", "ok");
    } catch (err) { toast(err.message, "err"); }
  });
}

async function pageFiles() {
  const query = state.filePath ? "?path=" + encodeURIComponent(state.filePath) : "";
  let data;
  try {
    data = await api("/api/files" + query);
  } catch (err) {
    $("#content").innerHTML = banner(err.message) + fileToolbar("");
    bindFileToolbar();
    return;
  }
  state.filePath = data.path;
  const rows = data.items || [];
  const parent = data.parent ? `<tr><td colspan="4"><button type="button" class="file-name" data-open="${esc(data.parent)}"><i class="bi bi-arrow-90deg-up file-ico up"></i><span>上级目录</span></button></td></tr>` : "";
  $("#content").innerHTML = fileToolbar(data) + `
    <div class="table-wrap"><table class="table table-hover table-sm mb-0" id="file-table"><thead><tr>
      <th>名称</th><th>大小</th><th>权限</th><th>修改时间</th>
    </tr></thead><tbody>${parent}${rows.map((item) => `<tr class="ctx-row" data-path="${esc(item.path)}" data-name="${esc(item.name)}" data-dir="${item.isDir ? "1" : "0"}" data-link="${item.isLink ? "1" : "0"}">
      <td>${fileLabel(item)}${item.link ? `<div class="sub">→ ${esc(item.link)}</div>` : ""}</td>
      <td>${item.isDir ? "—" : esc(fmtBytes(item.size))}</td>
      <td class="sub">${esc(item.mode)}</td>
      <td>${esc(fmtTime(item.modTime))}</td>
    </tr>`).join("") || emptyCell(4, "空目录", "bi-folder2-open")}</tbody></table></div>`;
  hideCtxMenu();
  bindFileToolbar();
  const fileHelp = pageHelp("在文件或目录上右键可编辑、下载、压缩、解压、重命名或删除。压缩和解压在任务中心执行，文件会留在当前目录。");
  if (fileHelp) $("#reload")?.insertAdjacentHTML("beforebegin", fileHelp);
  const table = $("#file-table");
  table.onclick = onFileClick;
  table.oncontextmenu = onFileContextMenu;
}

function fileToolbar(data) {
  const listing = data && typeof data === "object" ? data : null;
  const root = listing && listing.crumbs && listing.crumbs[0] ? listing.crumbs[0].path : (listing && listing.sep === "\\" ? "C:\\" : "/");
  const parent = listing ? listing.parent : "";
  return `<div class="toolbar filebar">
    <div class="file-nav">
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="file-root" data-path="${esc(root)}" title="根目录" aria-label="根目录"><i class="bi bi-house"></i></button>
      <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="file-up" data-path="${esc(parent || "")}" title="上级目录" aria-label="上级目录" ${parent ? "" : "disabled"}><i class="bi bi-arrow-up"></i></button>
      <div class="crumbs">${renderCrumbs(listing)}</div>
    </div>
    <input id="path-jump" value="${esc(state.filePath || "")}" placeholder="绝对路径，例如 /opt">
    <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="path-go" title="打开" aria-label="打开"><i class="bi bi-arrow-return-left"></i></button>
    <span class="spacer"></span>
    <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="reload" title="刷新" aria-label="刷新"><i class="bi bi-arrow-clockwise"></i></button>
    <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="mkdir" title="新建目录" aria-label="新建目录"><i class="bi bi-folder-plus"></i></button>
    <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="mkfile" title="新建文件" aria-label="新建文件"><i class="bi bi-file-earmark-plus"></i></button>
    <button type="button" class="btn btn-sm btn-success btn-icon" id="upload" title="上传" aria-label="上传"><i class="bi bi-upload"></i></button>
  </div>`;
}

function renderCrumbs(data) {
  return ((data && data.crumbs) || []).map((item, index) => {
    const gap = index ? `<i class="bi bi-chevron-right crumb-sep"></i>` : "";
    const icon = index ? "bi-folder2" : "bi-hdd";
    return `${gap}<button type="button" class="crumb" data-path="${esc(item.path)}" title="${esc(item.path)}"><i class="bi ${icon}"></i><span>${esc(item.name)}</span></button>`;
  }).join("");
}

function isExecutable(item) {
  if (!item || item.isDir || item.isLink) return false;
  const mode = item.mode || "";
  return mode.length >= 10 && (mode[3] === "x" || mode[6] === "x" || mode[9] === "x");
}

function fileIcon(item) {
  if (item.isDir) return item.isLink ? "bi-folder-symlink" : "bi-folder-fill";
  if (item.isLink) return "bi-link-45deg";
  if (isExecutable(item)) return "bi-terminal";
  if (isArchive(item.name)) return "bi-file-earmark-zip";
  if (isImageFile(item.name)) return "bi-file-earmark-image";
  return "bi-file-earmark";
}

function fileLabel(item) {
  const kind = item.isDir ? "dir" : (isImageFile(item.name) ? "image" : (isExecutable(item) ? "exec" : (item.isLink ? "link" : "file")));
  const inner = `<i class="bi ${fileIcon(item)} file-ico ${kind}"></i><span>${esc(item.name)}</span>`;
  if (item.isDir) return `<button type="button" class="file-name" data-open="${esc(item.path)}">${inner}</button>`;
  if (isImageFile(item.name)) {
    return `<button type="button" class="file-name" data-preview="${esc(item.path)}" data-name="${esc(item.name)}">${inner}</button>`;
  }
  return `<span class="file-name">${inner}</span>`;
}

function isEditableFile(name) {
  if (isArchive(name) || isImageOrMedia(name)) return false;
  const lower = String(name || "").toLowerCase();
  return ![
    ".woff", ".woff2", ".ttf", ".otf", ".eot",
    ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx",
    ".exe", ".dll", ".so", ".dylib", ".bin", ".dat", ".db", ".sqlite",
  ].some((ext) => lower.endsWith(ext));
}

function editorLangLabel(path) {
  const base = String(path || "").split(/[\\/]/).pop() || "";
  const lower = base.toLowerCase();
  if (lower.endsWith(".json")) return "JSON";
  if (lower.endsWith(".yml") || lower.endsWith(".yaml")) return "YAML";
  if (lower.endsWith(".xml") || lower.endsWith(".svg")) return "XML";
  if (lower.endsWith(".html") || lower.endsWith(".htm")) return "HTML";
  if (lower.endsWith(".css")) return "CSS";
  if (lower.endsWith(".md")) return "Markdown";
  if (lower.endsWith(".js") || lower.endsWith(".mjs") || lower.endsWith(".cjs")) return "JavaScript";
  if (lower.endsWith(".ts") || lower.endsWith(".tsx")) return "TypeScript";
  if (lower.endsWith(".php")) return "PHP";
  if (lower.endsWith(".go")) return "Go";
  if (lower.endsWith(".py")) return "Python";
  if (lower.endsWith(".sh") || lower.endsWith(".bash")) return "Shell";
  if (lower.endsWith(".sql")) return "SQL";
  if (lower.endsWith(".toml")) return "TOML";
  if (lower === "dockerfile" || lower.endsWith(".dockerfile")) return "Dockerfile";
  if (lower.includes("nginx") && lower.endsWith(".conf")) return "Nginx";
  if (lower.endsWith(".conf") || lower.endsWith(".ini") || lower.endsWith(".cfg") || lower.endsWith(".env")) return "配置";
  return "文本";
}

function bindFileToolbar() {
  const go = () => {
    state.filePath = $("#path-jump").value.trim();
    pageFiles();
  };
  bindBusy($("#path-go"), () => go());
  $("#path-jump").addEventListener("keydown", (event) => {
    if (event.key === "Enter") go();
  });
  $("#reload").onclick = pageFiles;
  bindBusy($("#mkdir"), () => nameModal("新建目录", "目录名", async (name) => {
    await api("/api/files/mkdir", { method: "POST", body: { path: childPath(name) } });
    toast("目录已创建", "ok");
    pageFiles();
  }));
  bindBusy($("#mkfile"), () => nameModal("新建文件", "文件名", async (name) => {
    await api("/api/files/file", { method: "POST", body: { path: childPath(name), content: "" } });
    toast("文件已创建", "ok");
    pageFiles();
  }));
  bindBusy($("#upload"), () => openUploadModal());
  const jump = (btn) => {
    if (!btn || btn.disabled || !btn.dataset.path) return;
    state.filePath = btn.dataset.path;
    pageFiles();
  };
  $("#file-root").onclick = () => jump($("#file-root"));
  $("#file-up").onclick = () => jump($("#file-up"));
  document.querySelectorAll(".crumb").forEach((btn) => {
    btn.onclick = () => { state.filePath = btn.dataset.path; pageFiles(); };
  });
}

function isArchive(name) {
  const lower = String(name || "").toLowerCase();
  return [".zip", ".tar", ".tar.gz", ".tgz", ".tar.xz", ".txz", ".tar.bz2", ".tbz2", ".7z", ".rar", ".gz", ".xz", ".bz2", ".zst"].some((ext) => lower.endsWith(ext));
}

function isImageFile(name) {
  const lower = String(name || "").toLowerCase();
  return [".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico"].some((ext) => lower.endsWith(ext));
}

function isImageOrMedia(name) {
  const lower = String(name || "").toLowerCase();
  if (isImageFile(lower)) return true;
  return [".mp4", ".webm", ".mkv", ".mov", ".mp3", ".wav", ".flac", ".ogg"].some((ext) => lower.endsWith(ext));
}

function childPath(name) {
  const sep = state.filePath.includes("\\") ? "\\" : "/";
  if (state.filePath.endsWith(sep)) return state.filePath + name;
  return state.filePath + sep + name;
}

function nameModal(title, label, submit) {
  openModal(title, `<label>${esc(label)}<input id="f-name"></label>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">确定</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    const name = $("#f-name").value.trim();
    if (!name) return toast("名称不能为空", "err");
    try {
      closeModal();
      await submit(name);
    } catch (err) { toast(err.message, "err"); }
  });
}

function hideCtxMenu() {
  const menu = $("#ctx-menu");
  if (menu) menu.remove();
  document.querySelectorAll("tr.ctx-row.active").forEach((row) => row.classList.remove("active"));
}

function placeCtxMenu(menu, x, y) {
  const width = Math.max(menu.offsetWidth, 148);
  const height = menu.offsetHeight || 180;
  let left = x;
  let top = y;
  if (left + width > window.innerWidth - 8) left = Math.max(8, window.innerWidth - 8 - width);
  if (left < 8) left = 8;
  if (top + height > window.innerHeight - 8) top = Math.max(8, y - height);
  if (top < 8) top = 8;
  menu.style.left = `${left}px`;
  menu.style.top = `${top}px`;
}

function showCtxMenu(x, y, html, onPick) {
  hideCtxMenu();
  const menu = document.createElement("div");
  menu.id = "ctx-menu";
  menu.className = "more-menu ctx-menu";
  menu.innerHTML = html;
  document.body.appendChild(menu);
  placeCtxMenu(menu, x, y);
  menu.onclick = async (event) => {
    const btn = event.target.closest("button");
    if (!btn || !menu.contains(btn)) return;
    event.preventDefault();
    event.stopPropagation();
    hideCtxMenu();
    if (onPick) await onPick(btn);
  };
}

function openCtxMenu(event, row, html, onPick) {
  if (!row || !html) return;
  event.preventDefault();
  document.querySelectorAll("tr.ctx-row.active").forEach((item) => item.classList.remove("active"));
  row.classList.add("active");
  showCtxMenu(event.clientX, event.clientY, html, onPick);
}

function fileActionMenu(item) {
  const path = esc(item.path);
  const name = esc(item.name);
  const buttons = [];
  if (!item.isDir) {
    if (isImageFile(item.name)) {
      buttons.push(`<button type="button" class="btn btn-sm btn-outline-secondary" data-preview="${path}" data-name="${name}"><i class="bi bi-eye"></i> 预览</button>`);
    }
    if (isEditableFile(item.name)) {
      buttons.push(`<button type="button" class="btn btn-sm btn-outline-secondary" data-edit="${path}"><i class="bi bi-pencil"></i> 编辑</button>`);
    }
    buttons.push(`<button type="button" class="btn btn-sm btn-outline-secondary" data-down="${path}" data-name="${name}"><i class="bi bi-download"></i> 下载</button>`);
  }
  if (!item.isLink) {
    buttons.push(`<button type="button" class="btn btn-sm btn-outline-secondary" data-pack="${path}" data-name="${name}"><i class="bi bi-file-earmark-zip"></i> 压缩</button>`);
  }
  if (!item.isDir && isArchive(item.name)) {
    buttons.push(`<button type="button" class="btn btn-sm btn-outline-secondary" data-unpack="${path}" data-name="${name}"><i class="bi bi-box-arrow-up"></i> 解压</button>`);
  }
  buttons.push(`<button type="button" class="btn btn-sm btn-outline-secondary" data-rename="${path}" data-name="${name}"><i class="bi bi-input-cursor-text"></i> 重命名</button>`);
  buttons.push(`<button type="button" class="btn btn-sm btn-outline-danger" data-del="${path}" data-name="${name}"><i class="bi bi-trash"></i> 删除</button>`);
  return buttons.join("");
}

function onFileContextMenu(event) {
  const row = event.target.closest("tr.ctx-row");
  if (!row || !row.dataset.path) return;
  openCtxMenu(event, row, fileActionMenu({
    path: row.dataset.path,
    name: row.dataset.name,
    isDir: row.dataset.dir === "1",
    isLink: row.dataset.link === "1",
  }), (btn) => onFileClick({ target: btn }));
}

async function onFileClick(event) {
  hideCtxMenu();
  const open = event.target.closest("[data-open]");
  if (open) { state.filePath = open.dataset.open; return pageFiles(); }
  const previewBtn = event.target.closest("[data-preview]");
  if (previewBtn && previewBtn.dataset.preview) {
    return runBusy(previewBtn, () => previewRemoteImage(previewBtn.dataset.preview, previewBtn.dataset.name || ""));
  }
  const btn = event.target.closest("[data-edit], [data-down], [data-pack], [data-unpack], [data-rename], [data-del]");
  if (!btn) return;
  return runBusy(btn, async () => {
    if (btn.dataset.edit) return editRemoteFile(btn.dataset.edit);
    if (btn.dataset.down) {
      return withBusyKey(`file:down:${btn.dataset.down}`, async () => {
        try { await downloadRemote(btn.dataset.down, btn.dataset.name); }
        catch (err) { toast(err.message, "err"); }
      });
    }
    if (btn.dataset.pack) return openCompress(btn.dataset.pack, btn.dataset.name);
    if (btn.dataset.unpack) return extractRemote(btn.dataset.unpack, btn.dataset.name);
    if (btn.dataset.rename) {
      return nameModal("重命名", "新名称", async (name) => {
        await api("/api/files/rename", { method: "POST", body: { path: btn.dataset.rename, name } });
        toast("已重命名", "ok");
        pageFiles();
      });
    }
    if (!btn.dataset.del) return;
    return withBusyKey(`file:del:${btn.dataset.del}`, async () => {
      if (!await confirmBox(`删除 ${btn.dataset.name}？目录会连同里面的内容一起删除。`)) return;
      try {
        await api("/api/files?path=" + encodeURIComponent(btn.dataset.del), { method: "DELETE" });
        toast("已删除", "ok");
        pageFiles();
      } catch (err) { toast(err.message, "err"); }
    });
  });
}

function openCompress(path, name) {
  const base = name.replace(/\.tar\.gz$/i, "").replace(/\.tgz$/i, "").replace(/\.zip$/i, "");
  openModal(modalTitle("bi-file-zip", "压缩", `${name} 会压缩到当前目录。`), `<form class="form">
    <label>格式<select id="f-format"><option value="zip">zip</option><option value="tar.gz">tar.gz</option></select></label>
    <label>文件名<input id="f-name" value="${esc(base)}"></label>
  </form>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">压缩</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    try {
      const data = await api("/api/files/compress", { method: "POST", body: {
        path, format: $("#f-format").value, name: $("#f-name").value.trim(),
      } });
      closeModal();
      noteTask(data.task);
      openTaskPanel();
      toast("正在压缩", "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

async function extractRemote(path, name) {
  return withBusyKey(`file:extract:${path}`, async () => {
    if (!await confirmBox(`解压 ${name} 到当前目录？已有的同名文件不会被覆盖。`)) return;
    try {
      const data = await api("/api/files/extract", { method: "POST", body: { path } });
      noteTask(data.task);
      openTaskPanel();
      toast("正在解压", "ok");
    } catch (err) { toast(err.message, "err"); }
  });
}

async function previewRemoteImage(path, name) {
  try {
    const data = await api("/api/files/download-ticket", { method: "POST", body: { path } });
    const url = String(data.url || "") + (String(data.url || "").includes("?") ? "&" : "?") + "inline=1";
    const title = name || data.name || path;
    openModal(modalTitle("bi-image", "预览 · " + title), `
      <div class="file-preview">
        <img src="${esc(url)}" alt="${esc(title)}" loading="lazy">
      </div>
      <p class="hint file-preview-meta">${esc(path)}${data.size ? " · " + esc(fmtBytes(data.size)) : ""}</p>
    `, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>
       <button type="button" class="btn btn-outline-secondary" id="m-down"><i class="bi bi-download"></i> 下载</button>`, "log");
    $("#m-cancel").onclick = closeModal;
    bindBusy($("#m-down"), async () => {
      try { await downloadRemote(path, name || data.name); }
      catch (err) { toast(err.message, "err"); }
    });
    const img = $("#modal .file-preview img");
    if (img) {
      img.onerror = () => {
        const box = $("#modal .file-preview");
        if (box) box.innerHTML = `<p class="hint">图片加载失败，请尝试下载查看。</p>`;
      };
    }
  } catch (err) { toast(err.message, "err"); }
}

async function editRemoteFile(path) {
  try {
    const data = await api("/api/files/content?path=" + encodeURIComponent(path));
    const lang = editorLangLabel(path);
    const baseName = String(path || "").split(/[\\/]/).pop() || path;
    disposeCodeMirror();
    openModal(modalTitle("bi-pencil-square", "编辑 · " + baseName, "Ctrl/Cmd+F 搜索 · Ctrl/Cmd+S 保存 · 超过 2MB 或二进制文件不可编辑"), `
      <div class="file-editor">
        <div class="file-editor-bar">
          <span class="file-editor-path" title="${esc(path)}">${esc(path)}</span>
          <span class="file-editor-meta" id="cm-meta">${esc(lang)} · 未修改</span>
        </div>
        <div class="file-editor-search">
          <i class="bi bi-search" aria-hidden="true"></i>
          <input type="search" id="cm-search" placeholder="搜索内容" autocomplete="off">
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="cm-search-prev" title="上一个" aria-label="上一个"><i class="bi bi-chevron-up"></i></button>
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="cm-search-next" title="下一个" aria-label="下一个"><i class="bi bi-chevron-down"></i></button>
        </div>
        <div id="cm-host" class="cm-host"></div>
      </div>`,
      `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button>
       <button type="button" class="btn btn-success" id="m-ok"><i class="bi bi-check-lg"></i> 保存</button>`, "log");

    const meta = $("#cm-meta");
    const searchInput = $("#cm-search");
    const paintMeta = () => {
      meta.textContent = lang + " · " + (state.cmDirty ? "未保存" : "未修改");
      meta.classList.toggle("dirty", !!state.cmDirty);
    };

    const applySearch = (move) => {
      if (!state.cm || typeof state.cm.setSearch !== "function") return;
      state.cm.setSearch(searchInput.value);
      if (move === "prev" && typeof state.cm.findPrevious === "function") state.cm.findPrevious();
      else if (move === "next" && typeof state.cm.findNext === "function") state.cm.findNext();
    };

    const save = async () => {
      if (!state.cm || state.cmSaving) return;
      state.cmSaving = true;
      const btn = $("#m-ok");
      if (btn) btn.disabled = true;
      try {
        await api("/api/files/content", { method: "PUT", body: { path, content: state.cm.getValue() } });
        state.cmDirty = false;
        paintMeta();
        toast("已保存", "ok");
        closeModal(true);
      } catch (err) {
        toast(err.message, "err");
      } finally {
        state.cmSaving = false;
        if (btn) btn.disabled = false;
      }
    };

    state.cm = createPanelCM($("#cm-host"), {
      doc: data.content || "",
      path,
      filename: baseName,
      onChange() {
        state.cmDirty = true;
        paintMeta();
      },
      onSave: save,
      onFind() {
        searchInput.focus();
        searchInput.select();
      },
    });
    searchInput.addEventListener("input", () => applySearch());
    searchInput.addEventListener("keydown", (event) => {
      if (event.key === "Enter") {
        event.preventDefault();
        applySearch(event.shiftKey ? "prev" : "next");
      } else if (event.key === "Escape") {
        event.preventDefault();
        searchInput.blur();
        state.cm && state.cm.focus();
      }
    });
    $("#cm-search-next").onclick = () => applySearch("next");
    $("#cm-search-prev").onclick = () => applySearch("prev");
    setTimeout(() => state.cm && state.cm.focus(), 0);
    paintMeta();
    $("#m-cancel").onclick = () => closeModal();
    bindBusy($("#m-ok"), () => save());
  } catch (err) { toast(err.message, "err"); }
}

async function downloadRemote(path) {
  const data = await api("/api/files/download-ticket", { method: "POST", body: { path } });
  const link = document.createElement("a");
  link.href = data.url;
  document.body.appendChild(link);
  link.click();
  link.remove();
  toast("已开始下载 " + (data.name || ""), "ok");
}

const UPLOAD_SIMPLE_LIMIT = 100 * 1024 * 1024;
const UPLOAD_CHUNK_CONCURRENCY = 3;

function openUploadDialog(opts = {}) {
  const title = opts.title || "上传文件";
  const icon = opts.icon || "bi-upload";
  const hint = opts.hint || "";
  const dropHint = opts.dropHint || "拖拽文件到此处，或点击选择";
  const dropSub = opts.dropSub || "支持拖拽；上传过程显示进度";
  const accept = opts.accept || "";
  const multiple = opts.multiple !== false;
  const showOverwrite = !!opts.showOverwrite;
  const startLabel = opts.startLabel || "开始上传";
  const filter = typeof opts.filter === "function" ? opts.filter : null;
  const uploadOne = opts.uploadOne;
  const onSuccess = opts.onSuccess;
  const successToast = opts.successToast;
  const closeOnSuccess = opts.closeOnSuccess === true;

  const helpText = String(hint || "").replace(/<[^>]+>/g, "").replace(/\s+/g, " ").trim();
  openModal(modalTitle(icon, title, helpText), `<div class="upload-panel">
    <div class="upload-drop" id="upload-drop" tabindex="0">
      <i class="bi bi-cloud-arrow-up"></i>
      <div>${esc(dropHint)}</div>
      <div class="sub">${esc(dropSub)}</div>
    </div>
    <input id="upload-input" type="file" ${multiple ? "multiple" : ""} ${accept ? `accept="${esc(accept)}"` : ""} hidden>
    ${showOverwrite ? `<label class="check"><input type="checkbox" id="upload-overwrite">同名文件直接覆盖</label>` : ""}
    <div class="upload-list" id="upload-list"></div>
  </div>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button><button type="button" class="btn btn-success" id="m-ok" disabled><i class="bi bi-upload"></i> ${esc(startLabel)}</button>`, true);

  const queue = [];
  const drop = $("#upload-drop");
  const input = $("#upload-input");
  const list = $("#upload-list");
  const startBtn = $("#m-ok");

  const paint = () => {
    list.innerHTML = queue.map((item, index) => {
      const pct = item.total ? Math.min(100, Math.round((item.done / item.total) * 100)) : 0;
      const status = item.error ? "err" : (item.status === "done" ? "ok" : (item.status === "uploading" ? "run" : ""));
      return `<div class="upload-item ${status}" data-i="${index}">
        <div class="upload-item-top">
          <div class="name" title="${esc(item.file.name)}">${esc(item.file.name)}</div>
          <div class="meta">${esc(fmtBytes(item.file.size))} · ${esc(item.label || "待上传")}</div>
          <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-rm="${index}" title="移除" ${item.status === "uploading" ? "disabled" : ""}><i class="bi bi-x"></i></button>
        </div>
        <div class="upload-bar"><span style="width:${pct}%"></span></div>
      </div>`;
    }).join("") || `<p class="hint">还没有选择文件</p>`;
    startBtn.disabled = !queue.some((item) => item.status === "pending");
    list.querySelectorAll("[data-rm]").forEach((btn) => {
      btn.onclick = () => {
        const i = Number(btn.dataset.rm);
        if (queue[i] && queue[i].status !== "uploading") {
          queue.splice(i, 1);
          paint();
        }
      };
    });
  };

  const addFiles = (files) => {
    const listFiles = [...files || []];
    if (!multiple && listFiles.length) {
      queue.length = 0;
      listFiles.splice(1);
    }
    listFiles.forEach((file) => {
      if (!file || !file.name) return;
      if (filter) {
        const msg = filter(file);
        if (msg) {
          toast(msg, "err");
          return;
        }
      }
      queue.push({ file, status: "pending", done: 0, total: file.size || 1, label: "待上传", error: "" });
    });
    paint();
  };

  drop.onclick = () => input.click();
  input.onchange = () => { addFiles(input.files); input.value = ""; };
  ["dragenter", "dragover"].forEach((name) => {
    drop.addEventListener(name, (event) => {
      event.preventDefault();
      drop.classList.add("dragover");
    });
  });
  ["dragleave", "drop"].forEach((name) => {
    drop.addEventListener(name, (event) => {
      event.preventDefault();
      drop.classList.remove("dragover");
    });
  });
  drop.addEventListener("drop", (event) => addFiles(event.dataTransfer && event.dataTransfer.files));

  $("#m-cancel").onclick = closeModal;
  startBtn.onclick = () => runBusy(startBtn, async () => {
    if (typeof opts.beforeStart === "function") {
      const ok = await opts.beforeStart();
      if (!ok) return;
    }
    const overwrite = showOverwrite && $("#upload-overwrite") ? $("#upload-overwrite").checked : false;
    const ctx = { overwrite, paint };
    let ok = 0;
    let fail = 0;
    const doneItems = [];
    for (let i = 0; i < queue.length; i++) {
      const item = queue[i];
      if (item.status !== "pending") continue;
      item.status = "uploading";
      item.label = "上传中";
      item.error = "";
      paint();
      try {
        await uploadOne(item, ctx);
        item.status = "done";
        item.done = item.total;
        item.label = item.label === "已读入" ? "已读入" : "完成";
        ok++;
        doneItems.push(item);
      } catch (err) {
        if (err.status === 409 && showOverwrite && !overwrite) {
          item.status = "pending";
          item.done = 0;
          item.label = "已存在，勾选覆盖后重试";
          item.error = err.message;
          fail++;
        } else {
          item.status = "err";
          item.label = err.message || "失败";
          item.error = item.label;
          fail++;
        }
      }
      paint();
    }
    if (ok) {
      if (successToast === false) {
        // caller handles messaging
      } else if (typeof successToast === "function") {
        const msg = successToast(ok, doneItems);
        if (msg) toast(msg, "ok");
      } else if (successToast) {
        toast(String(successToast).replace("%d", String(ok)), "ok");
      } else {
        toast(`已处理 ${ok} 个文件`, "ok");
      }
      if (typeof onSuccess === "function") onSuccess(doneItems);
      if (closeOnSuccess) closeModal();
    }
    if (fail && !ok) toast("上传失败", "err");
    if (startBtn.isConnected) {
      // 无待传项时保持禁用，避免 finally 立刻放开
      if (!queue.some((item) => item.status === "pending")) startBtn.dataset.busyKeep = "1";
    }
  });
  paint();
}

function openUploadModal() {
  const target = state.filePath || "/";
  openUploadDialog({
    title: "上传文件",
    hint: `目标目录：<code>${esc(target)}</code>。可拖拽多个文件，超过 100MB 自动分块上传。`,
    dropSub: "支持多文件；大文件分块传输并显示进度",
    multiple: true,
    showOverwrite: true,
    successToast: (n) => `已上传 ${n} 个文件`,
    async uploadOne(item, ctx) {
      await uploadOneFile(item, state.filePath, ctx.overwrite, ctx.paint);
    },
    onSuccess() { pageFiles(); },
  });
}

function openBackupUploadModal() {
  openUploadDialog({
    title: "上传备份",
    icon: "bi-archive",
    hint: "请上传 LitePanel 导出的 <code>.tar.gz</code> 备份文件。可拖拽，并显示上传进度。",
    dropSub: "支持多个 .tar.gz；大文件请保持页面打开直到完成",
    accept: ".tar.gz,application/gzip",
    multiple: true,
    successToast: (n) => `已上传 ${n} 个备份`,
    filter(file) {
      const name = String(file.name || "").toLowerCase();
      if (!name.endsWith(".tar.gz")) return "请上传 .tar.gz 备份文件";
      return "";
    },
    async uploadOne(item, ctx) {
      const body = new FormData();
      body.append("file", item.file);
      await xhrForm("/api/backups/upload", body, (loaded, total) => {
        item.done = loaded;
        item.total = total || item.file.size || 1;
        item.label = `上传中 ${Math.min(100, Math.round((item.done / item.total) * 100))}%`;
        ctx.paint();
      });
    },
    onSuccess() { pageBackup(); },
  });
}

function uploadOneFile(item, path, overwrite, paint) {
  const file = item.file;
  if (file.size > UPLOAD_SIMPLE_LIMIT) {
    return uploadFileChunked(item, path, overwrite, paint);
  }
  return uploadFileSimple(item, path, overwrite, paint);
}

function uploadFileSimple(item, path, overwrite, paint) {
  const body = new FormData();
  body.append("path", path || "");
  body.append("file", item.file);
  if (overwrite) body.append("overwrite", "1");
  return xhrForm("/api/files/upload", body, (loaded, total) => {
    item.done = loaded;
    item.total = total || item.file.size || 1;
    item.label = `上传中 ${Math.min(100, Math.round((item.done / item.total) * 100))}%`;
    paint();
  });
}

async function uploadFileChunked(item, path, overwrite, paint) {
  const file = item.file;
  const init = await api("/api/files/upload/init", {
    method: "POST",
    body: { path: path || "", name: file.name, size: file.size, overwrite: !!overwrite },
  });
  const id = init.id;
  const chunkSize = init.chunkSize || (8 * 1024 * 1024);
  const chunks = init.chunks || Math.ceil(file.size / chunkSize) || 1;
  let uploaded = 0;
  const bump = (n) => {
    uploaded += n;
    item.done = Math.min(file.size, uploaded);
    item.total = file.size || 1;
    item.label = `分块上传 ${Math.min(100, Math.round((item.done / item.total) * 100))}%`;
    paint();
  };
  try {
    let next = 0;
    const workers = Array.from({ length: Math.min(UPLOAD_CHUNK_CONCURRENCY, chunks) }, async () => {
      while (next < chunks) {
        const index = next++;
        const start = index * chunkSize;
        const end = Math.min(file.size, start + chunkSize);
        const blob = file.slice(start, end);
        const body = new FormData();
        body.append("id", id);
        body.append("index", String(index));
        body.append("chunk", blob, file.name + ".part" + index);
        await xhrForm("/api/files/upload/chunk", body, (loaded, total) => {
          // approximate: count finished chunks via bump after each request
        });
        bump(end - start);
      }
    });
    await Promise.all(workers);
    await api("/api/files/upload/complete", { method: "POST", body: { id } });
  } catch (err) {
    try { await api("/api/files/upload/abort", { method: "POST", body: { id } }); } catch {}
    throw err;
  }
}

function xhrForm(url, formData, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", url);
    xhr.setRequestHeader("Authorization", "Bearer " + state.token);
    xhr.upload.onprogress = (event) => {
      if (onProgress && event.lengthComputable) onProgress(event.loaded, event.total);
    };
    xhr.onload = () => {
      let data = {};
      try { data = JSON.parse(xhr.responseText || "{}"); } catch {}
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(data);
        return;
      }
      const err = new Error(data.error || "上传失败");
      err.status = xhr.status;
      reject(err);
    };
    xhr.onerror = () => reject(new Error("网络错误"));
    xhr.send(formData);
  });
}

async function pageGateway() {
  let data;
  try {
    data = await api("/api/gateway");
  } catch (err) {
    $("#content").innerHTML = banner(err.message);
    return;
  }
  const status = data.status || {};
  const sites = data.sites || [];
  state.upstreams = data.upstreams || [];
  state.wwwDir = data.wwwDir || "/opt/litepanel/www";
  state.publishPorts = data.publishPorts || "";
  state.publishHint = data.publishHint || "";
  state.acmeEmail = (data.acme || {}).email || "";
  ensureCertificates();
  const pill = !status.installed
    ? `<span class="pill stop">${esc(status.name || "openresty")} 未安装</span>`
    : status.running
      ? `<span class="pill run">${esc(status.name)} 运行中</span>`
      : `<span class="pill bad">${esc(status.name || "openresty")} 未运行</span>`;
  const warn = status.error ? banner(status.error) : "";
  const runtime = status.installed
    ? `<button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="or-settings" title="OpenResty 设置" aria-label="OpenResty 设置"><i class="bi bi-gear"></i></button>`
    : `<button type="button" class="btn btn-sm btn-success btn-icon" id="or-install" title="安装 OpenResty" aria-label="安装 OpenResty"><i class="bi bi-download"></i></button>`;
  const gwHelp = status.installed
    ? "静态网站、反向代理和 TCP/UDP 转发都会先检查 OpenResty 配置，通过后才重载。右键或「更多」可编辑、启停、证书与删除。静态网站可用「网站更新」上传 zip，清空该站目录后解压替换。免费证书要求域名已解析到本机且公网可访问 80 端口。"
    : "尚未安装 OpenResty。安装会拉取官方镜像，按当前默认配置创建目录并启动容器。免费证书要求域名已解析到本机且公网可访问 80 端口。";
  state.gatewaySites = sites;
  $("#content").innerHTML = `
    <div class="toolbar filebar gw-bar">
      ${pill}
      ${pageHelp(gwHelp)}
      <span class="sub clip-line" title="${esc(data.confDir || "")}">${esc(data.confDir || "")}</span>
      <div class="gw-actions">
        ${runtime}
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="reload" title="重载" aria-label="重载"><i class="bi bi-arrow-clockwise"></i></button>
        <button type="button" class="btn btn-sm btn-gw static btn-icon" id="create-static" title="静态网站" aria-label="静态网站"><i class="bi bi-folder2"></i></button>
        <button type="button" class="btn btn-sm btn-gw proxy btn-icon" id="create-proxy" title="反向代理" aria-label="反向代理"><i class="bi bi-signpost-split"></i></button>
        <button type="button" class="btn btn-sm btn-gw stream btn-icon" id="create-stream" title="TCP/UDP" aria-label="TCP/UDP"><i class="bi bi-ethernet"></i></button>
      </div>
    </div>
    ${warn}
    <div class="table-wrap"><table class="table table-hover table-sm mb-0" id="gw-table"><thead><tr>
      <th>类型</th><th>名称</th><th>状态</th><th>监听</th><th>证书到期</th><th>目标</th><th>访问</th><th></th>
    </tr></thead><tbody>${sites.map((site) => `<tr class="ctx-row" data-gw="${esc(site.name)}">
      <td>${gatewayKindCell(site.kind)}</td>
      <td>${gatewayNameCell(site)}</td>
      <td>${site.enabled ? `<span class="pill run">启用</span>` : `<span class="pill pause">停用</span>`}</td>
      <td class="sub">${esc((site.listens || []).join("，") || "—")}</td>
      <td class="sub">${certExpireCell(site.certExpire)}</td>
      <td>${gatewayTarget(site)}</td>
      <td>${gatewayAccess(site)}</td>
      <td class="ops">
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-edit="${esc(site.name)}" title="编辑" aria-label="编辑"><i class="bi bi-pencil"></i></button>
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-toggle="${esc(site.name)}" data-on="${site.enabled ? "1" : "0"}" title="${site.enabled ? "停用" : "启用"}" aria-label="${site.enabled ? "停用" : "启用"}"><i class="bi ${site.enabled ? "bi-pause-circle" : "bi-play-circle"}"></i></button>
        ${moreMenu(gatewayMoreHTML(site))}
      </td>
    </tr>`).join("") || emptyCell(8, "还没有站点或转发", "bi-signpost-split")}</tbody></table></div>`;
  if ($("#or-install")) bindBusy($("#or-install"), () => installOpenResty());
  if ($("#or-settings")) bindBusy($("#or-settings"), () => openOpenRestySettings());
  $("#reload").onclick = async () => {
    try {
      await api("/api/gateway/reload", { method: "POST", body: {} });
      toast("已重载", "ok");
      pageGateway();
    } catch (err) { toast(err.output || err.message, "err"); }
  };
  bindBusy($("#create-static"), () => openGatewayCreate("static"));
  bindBusy($("#create-proxy"), () => openGatewayCreate("proxy"));
  bindBusy($("#create-stream"), () => openGatewayCreate("stream"));
  $("#gw-table").onclick = onGatewayClick;
  $("#gw-table").oncontextmenu = onGatewayContextMenu;
  hideCtxMenu();
}

function gatewayMoreHTML(site) {
  const name = esc(site.name);
  return `
    ${site.kind === "static" ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-site-update="${name}"><i class="bi bi-cloud-arrow-up"></i> 网站更新</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-page="notFound" data-site="${name}"><i class="bi bi-file-earmark-excel"></i> 编辑 404</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-page="error" data-site="${name}"><i class="bi bi-file-earmark-medical"></i> 编辑 50x</button>` : ""}
    ${site.kind === "static" && site.rootHost ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-files="${esc(site.rootHost)}"><i class="bi bi-folder2-open"></i> 文件</button>` : ""}
    ${(site.managed && (site.kind === "static" || site.kind === "proxy")) ? `<button type="button" class="btn btn-sm btn-outline-secondary" data-cert="${name}"><i class="bi bi-shield-lock"></i> 证书</button>` : ""}
    <button type="button" class="btn btn-sm btn-outline-secondary" data-view="${name}"><i class="bi bi-file-earmark-code"></i> 查看</button>
    <button type="button" class="btn btn-sm btn-outline-danger" data-del="${name}" data-managed="${site.managed ? "1" : "0"}" data-kind="${esc(site.kind || "")}"><i class="bi bi-trash"></i> 删除</button>`;
}

function gatewayMenuHTML(site) {
  const name = esc(site.name);
  const enabled = !!site.enabled;
  return `
    <button type="button" class="btn btn-sm btn-outline-secondary" data-edit="${name}"><i class="bi bi-pencil"></i> 编辑</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-toggle="${name}" data-on="${enabled ? "1" : "0"}"><i class="bi ${enabled ? "bi-pause-circle" : "bi-play-circle"}"></i> ${enabled ? "停用" : "启用"}</button>
    ${gatewayMoreHTML(site)}`;
}

function onGatewayContextMenu(event) {
  const rowEl = event.target.closest("tr.ctx-row");
  if (!rowEl || !rowEl.dataset.gw) return;
  const site = (state.gatewaySites || []).find((item) => item.name === rowEl.dataset.gw);
  if (!site) return;
  openCtxMenu(event, rowEl, gatewayMenuHTML(site), (btn) => onGatewayClick({ target: btn }));
}

async function installOpenResty() {
  return withBusyKey("openresty:install", async () => {
    try {
      const data = await api("/api/gateway/openresty/install", { method: "POST", body: {} });
      noteTask(data.task);
      openTaskPanel();
      toast("正在安装 OpenResty", "ok");
    } catch (err) { toast(err.message, "err"); }
  });
}

async function restartOpenResty() {
  return withBusyKey("openresty:restart", async () => {
    if (!await confirmBox("重启会短暂中断所有经 OpenResty 的访问，确认继续？")) return;
    try {
      await api("/api/gateway/openresty/restart", { method: "POST", body: {} });
      closeModal();
      toast("已重启", "ok");
      pageGateway();
    } catch (err) { toast(err.message, "err"); }
  });
}

async function openOpenRestySettings() {
  let data;
  try { data = await api("/api/gateway/openresty"); }
  catch (err) { toast(err.message, "err"); return; }
  const s = data.settings || {};
  const check = (on) => on ? "checked" : "";
  const installed = !!data.installed;
  const foot = [
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button>`,
    installed ? `<button type="button" class="btn btn-outline-secondary" id="or-restart-now"><i class="bi bi-arrow-repeat"></i> 重启容器</button>` : "",
    `<button type="button" class="btn btn-success" id="m-save"><i class="bi bi-check-lg"></i> 保存</button>`,
  ].join("");
  const pages = data.pages || {};
  openModal(modalTitle("bi-gear", "OpenResty 设置"), formShell([
    {
      id: "base",
      icon: "bi-box-seam",
      label: "容器",
      help: "加入统一网络 litepanel。80 / 443 固定发布到宿主机。反代用容器名，IP 变化不用改配置。改镜像、重启策略或端口会重建容器，站点文件不动。日常改站点用「重载」即可。额外端口可写单个或区间，例如 10000-20000、8443、53/udp；大区间重建更慢。",
      html: `<label class="wide">镜像<input id="or-image" value="${esc(s.image || "")}"></label>
        <label>重启策略<select id="or-restart">
          <option value="unless-stopped">除非手动停止</option>
          <option value="always">总是重启</option>
          <option value="on-failure">失败时重启</option>
          <option value="no">不自动重启</option>
        </select></label>
        <label class="wide">额外发布端口<textarea id="or-ports" class="code" spellcheck="false" placeholder="10000-20000">${esc(s.publishPorts || "")}</textarea></label>`,
    },
    {
      id: "pages",
      icon: "bi-file-earmark-richtext",
      label: "默认页",
      help: "未匹配到站点时（例如直接访问 IP）显示这些页面。保存 HTML 后立即生效，无需重建容器。目录：" + (data.htmlRoot || ""),
      html: `<div class="wide field-block">
          <div class="ops" style="justify-content:flex-start;flex-wrap:wrap;gap:8px">
            <button type="button" class="btn btn-sm btn-outline-secondary" id="or-edit-index" ${pages.index ? "" : "disabled"}><i class="bi bi-house"></i> 编辑首页</button>
            <button type="button" class="btn btn-sm btn-outline-secondary" id="or-edit-404" ${pages.notFound ? "" : "disabled"}><i class="bi bi-file-earmark-excel"></i> 编辑 404</button>
            <button type="button" class="btn btn-sm btn-outline-secondary" id="or-edit-50x" ${pages.error ? "" : "disabled"}><i class="bi bi-file-earmark-medical"></i> 编辑 50x</button>
          </div>
          <p class="hint">文件：index.html / 404.html / 50x.html</p>
        </div>`,
    },
    {
      id: "perf",
      icon: "bi-speedometer2",
      label: "性能",
      help: "这些项写入 OpenResty 主配置。工作进程可填 auto 或数字。",
      html: `<label>工作进程<input id="or-workers" value="${esc(s.workerProcesses || "auto")}"></label>
        <label>每进程连接数<input id="or-conn" inputmode="numeric" value="${esc(String(s.workerConnections || 5120))}"></label>
        <label>打开文件数<input id="or-nofile" inputmode="numeric" value="${esc(String(s.workerRlimitNofile || 51200))}"></label>
        <label>域名哈希桶<input id="or-bucket" inputmode="numeric" value="${esc(String(s.serverNamesHashBucket || 512))}"></label>`,
    },
    {
      id: "http",
      icon: "bi-globe2",
      label: "HTTP",
      help: "作用于 HTTP 站点全局。上传大小、缓冲和压缩会影响所有站点。",
      html: `<label>上传大小上限<input id="or-body" value="${esc(s.clientMaxBody || "50m")}"></label>
        <label>请求头缓冲<input id="or-header" value="${esc(s.clientHeaderBuffer || "32k")}"></label>
        <label>保持连接秒数<input id="or-timeout" inputmode="numeric" value="${esc(String(s.keepaliveTimeout || 60))}"></label>
        <label>保持连接请求数<input id="or-requests" inputmode="numeric" value="${esc(String(s.keepaliveRequests || 5000))}"></label>
        <label>压缩级别<input id="or-level" inputmode="numeric" value="${esc(String(s.gzipLevel || 5))}"></label>
        <label>最小压缩大小<input id="or-min" value="${esc(s.gzipMinLength || "1k")}"></label>`,
    },
    {
      id: "flags",
      icon: "bi-toggles2",
      label: "开关",
      help: "生产环境建议关闭版本号显示。sendfile / tcp_nopush / tcp_nodelay 影响静态文件吞吐；gzip 影响压缩流量。",
      html: `<div class="wide checks">
          <label class="check"><input type="checkbox" id="or-tokens" ${check(s.serverTokens)}>显示 OpenResty 版本号</label>
          <label class="check"><input type="checkbox" id="or-sendfile" ${check(s.sendfile)}>启用 sendfile</label>
          <label class="check"><input type="checkbox" id="or-nopush" ${check(s.tcpNoPush)}>启用 tcp_nopush</label>
          <label class="check"><input type="checkbox" id="or-nodelay" ${check(s.tcpNoDelay)}>启用 tcp_nodelay</label>
          <label class="check"><input type="checkbox" id="or-multi" ${check(s.multiAccept)}>一次接受多个连接</label>
          <label class="check"><input type="checkbox" id="or-gzip" ${check(s.gzip)}>启用 gzip 压缩</label>
        </div>`,
    },
  ], "or-form"), foot, true);
  $("#or-restart").value = s.restart || "unless-stopped";
  bindFormNav("or-form");
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-save"), () => saveOpenRestySettings());
  if ($("#or-restart-now")) bindBusy($("#or-restart-now"), () => restartOpenResty());
  if ($("#or-edit-index")) bindBusy($("#or-edit-index"), () => openOpenRestyPage("index"));
  if ($("#or-edit-404")) bindBusy($("#or-edit-404"), () => openOpenRestyPage("notFound"));
  if ($("#or-edit-50x")) bindBusy($("#or-edit-50x"), () => openOpenRestyPage("error"));
}

function numValue(id) {
  return Number($("#" + id).value);
}

async function saveOpenRestySettings() {
  const body = {
    image: $("#or-image").value.trim(),
    restart: $("#or-restart").value,
    networkMode: "litepanel",
    publishPorts: $("#or-ports") ? $("#or-ports").value : "",
    workerProcesses: $("#or-workers").value.trim(),
    workerConnections: numValue("or-conn"),
    workerRlimitNofile: numValue("or-nofile"),
    clientMaxBody: $("#or-body").value.trim(),
    clientHeaderBuffer: $("#or-header").value.trim(),
    keepaliveTimeout: numValue("or-timeout"),
    keepaliveRequests: numValue("or-requests"),
    serverNamesHashBucket: numValue("or-bucket"),
    serverTokens: $("#or-tokens").checked,
    sendfile: $("#or-sendfile").checked,
    tcpNoPush: $("#or-nopush").checked,
    tcpNoDelay: $("#or-nodelay").checked,
    multiAccept: $("#or-multi").checked,
    gzip: $("#or-gzip").checked,
    gzipLevel: numValue("or-level"),
    gzipMinLength: $("#or-min").value.trim(),
  };
  try {
    const data = await api("/api/gateway/openresty", { method: "PUT", body });
    closeModal();
    if (data.task) {
      noteTask(data.task);
      openTaskPanel();
      toast("正在应用设置", "ok");
      return;
    }
    toast("已保存", "ok");
    pageGateway();
  } catch (err) { toast(err.message, "err"); }
}

function certExpireCell(iso) {
  if (!iso) return "—";
  const end = new Date(iso).getTime();
  if (Number.isNaN(end)) return "—";
  const text = fmtTime(iso);
  if (end < Date.now()) return `<span class="pill bad">${esc(text)}</span>`;
  if (end - Date.now() < 30 * 24 * 60 * 60 * 1000) return `<span class="pill pause">${esc(text)}</span>`;
  return esc(text);
}

function certAlertsHTML(items) {
  if (!items || !items.length) return "";
  const lines = items.map((item) => {
    const when = item.expire ? fmtDay(item.expire) : "—";
    const tag = item.level === "expired" ? "已过期" : "即将到期";
    return `${esc(item.name || "站点")}（${tag} ${esc(when)}）`;
  });
  return `<div class="banner warn"><i class="bi bi-shield-exclamation"></i> 网关证书提醒：${lines.join("、")}。<a href="#/gateway">去网关处理</a></div>`;
}

function gatewayKind(kind) {
  return { static: "静态网站", proxy: "反向代理", stream: "TCP/UDP" }[kind] || "站点";
}

function gatewayKindCell(kind) {
  const item = {
    static: ["bi-folder2", "静态网站", "static"],
    proxy: ["bi-signpost-split", "反向代理", "proxy"],
    stream: ["bi-ethernet", "TCP/UDP", "stream"],
  }[kind] || ["bi-globe2", "站点", "proxy"];
  return `<span class="kind ${item[2]}"><i class="bi ${item[0]}"></i>${item[1]}</span>`;
}

function gatewaySiteURL(site) {
  const name = String(site.serverName || site.name || "").trim();
  if (!name || site.kind === "stream") return "";
  if (name.includes("*") || name.includes(" ")) return "";
  const scheme = site.https ? "https" : "http";
  return scheme + "://" + name;
}

function gatewayNameCell(site) {
  const label = site.serverName || site.name || "";
  const url = gatewaySiteURL(site);
  const proto = site.protocol ? `<div class="sub">${esc(site.protocol.toUpperCase())}</div>` : "";
  if (!url) {
    return `<span class="name">${esc(label)}</span>${proto}`;
  }
  return `<a class="name site-link" href="${esc(url)}" target="_blank" rel="noopener noreferrer" title="打开 ${esc(url)}">${esc(label)}</a>${proto}`;
}

function gatewayAccess(site) {
  const opt = site.options || {};
  if (site.kind === "stream") {
    const tags = [`<span class="pill">${esc((site.protocol || "tcp").toUpperCase())}</span>`];
    if (opt.bindLocal) tags.push(`<span class="pill pause">仅本机</span>`);
    if (opt.proxyProtocol) tags.push(`<span class="pill">PROXY</span>`);
    return tags.join(" ");
  }
  const tags = [site.https ? `<span class="pill run">HTTPS</span>` : `<span class="pill">HTTP</span>`];
  if (opt.authOn) tags.push(`<span class="pill">登录</span>`);
  if (opt.websocket) tags.push(`<span class="pill">长连接</span>`);
  if (opt.spa) tags.push(`<span class="pill">单页</span>`);
  return tags.join(" ");
}

function targetHost(raw) {
  const value = String(raw || "").trim();
  if (!value) return "";
  try {
    if (value.includes("://")) return new URL(value).hostname;
  } catch (err) { /* 保留下面的主机:端口拆分 */ }
  return value.split(":")[0].replace(/^\[|\]$/g, "");
}

function gatewayTarget(site) {
  const text = site.rootHost || site.target || site.proxyPass || "";
  if (!text) return "—";
  if (site.kind === "static" && site.rootHost) {
    return `<button type="button" class="jump" data-files="${esc(site.rootHost)}" title="打开网站目录"><i class="bi bi-folder2"></i><span>${esc(text)}</span></button>`;
  }
  const host = targetHost(text);
  const box = (state.upstreams || []).find((item) => item.name === host || (item.ips || []).includes(host));
  if (box) {
    return `<button type="button" class="jump" data-container="${esc(box.name)}" title="打开容器 ${esc(box.name)}"><i class="bi bi-box"></i><span>${esc(text)}</span></button>`;
  }
  return `<span class="sub">${esc(text)}</span>`;
}

function upstreamChoices() {
  const options = [`<option value="">手动填写</option>`];
  (state.upstreams || []).forEach((item) => {
    const ports = (item.ports || []).map((port) => port.split("/")[0]);
    const hostNet = !(item.ips || []).length;
    const value = hostNet ? "127.0.0.1" : item.name;
    const label = hostNet ? `${item.name}（宿主机网络，不能用容器名）` : item.name;
    options.push(`<option value="${esc(value)}" data-ports="${esc(ports.join(","))}">${esc(label)}</option>`);
  });
  return options.join("");
}

function formShell(pages, formId = "form-shell") {
  const nav = pages.map((page, i) => `<button type="button" class="${i === 0 ? "on" : ""}" data-tab="${esc(page.id)}"><i class="bi ${page.icon}"></i><span>${esc(page.label)}</span></button>`).join("");
  const body = pages.map((page, i) => {
    const help = page.help ? `<div class="form-page-help">${pageHelp(page.help)}</div>` : "";
    return `<div class="form-page${i === 0 ? " on" : ""}" data-page="${esc(page.id)}">${help}${page.html}</div>`;
  }).join("");
  return `<form id="${esc(formId)}" class="form form-shell"><nav class="form-nav">${nav}</nav><div class="form-main">${body}</div></form>`;
}

function lineFieldHTML(id, kind, label, hint) {
  return `<div class="wide field-block">
    <div class="field-label"><span class="label-text">${esc(label)}${pageHelp(hint)}</span></div>
    <div class="line-editor" id="${esc(id)}" data-kind="${esc(kind)}">
      <div class="line-editor-rows"></div>
      <div class="line-editor-actions">
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-act="add" title="添加" aria-label="添加"><i class="bi bi-plus-lg"></i></button>
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-act="text" title="文本模式" aria-label="文本模式"><i class="bi bi-textarea-t"></i></button>
      </div>
      <textarea class="line-editor-raw hidden code" spellcheck="false"></textarea>
    </div>
  </div>`;
}

function splitLines(text) {
  return String(text || "").replace(/\r\n/g, "\n").split("\n").map((line) => line.trim()).filter(Boolean);
}

function parsePortLine(line) {
  let raw = String(line || "").trim();
  let proto = "tcp";
  const slash = raw.lastIndexOf("/");
  if (slash >= 0) {
    proto = raw.slice(slash + 1).toLowerCase() || "tcp";
    raw = raw.slice(0, slash);
  }
  const parts = raw.split(":");
  let bind = "all", host = "", container = "";
  if (parts.length === 2) {
    host = parts[0];
    container = parts[1];
  } else if (parts.length === 3) {
    bind = parts[0] === "127.0.0.1" ? "local" : "all";
    if (parts[0] && parts[0] !== "0.0.0.0" && parts[0] !== "127.0.0.1") bind = parts[0];
    host = parts[1];
    container = parts[2];
  }
  return { bind, host, container, proto: proto === "udp" ? "udp" : "tcp" };
}

function formatPortLine(row) {
  const host = String(row.host || "").trim();
  const container = String(row.container || "").trim();
  if (!host || !container) return "";
  let line = host + ":" + container;
  if (row.bind === "local") line = "127.0.0.1:" + line;
  else if (row.bind && row.bind !== "all") line = row.bind + ":" + line;
  if (row.proto === "udp") line += "/udp";
  return line;
}

function parseMountLine(line) {
  const parts = String(line || "").trim().split(":");
  if (parts.length < 2) return { kind: "bind", source: "", target: "", mode: "rw" };
  let mode = "rw";
  let source = parts[0];
  let target = parts[1];
  if (parts.length >= 3 && (parts[parts.length - 1] === "ro" || parts[parts.length - 1] === "rw")) {
    mode = parts.pop();
    target = parts[parts.length - 1];
    source = parts.slice(0, -1).join(":");
  }
  const kind = source.startsWith("/") || source.startsWith(".") ? "bind" : "volume";
  return { kind, source, target, mode };
}

function formatMountLine(row) {
  const source = String(row.source || "").trim();
  const target = String(row.target || "").trim();
  if (!source || !target) return "";
  return source + ":" + target + (row.mode === "ro" ? ":ro" : "");
}

function parseEnvLine(line) {
  const raw = String(line || "");
  const i = raw.indexOf("=");
  if (i < 0) return { key: raw.trim(), value: "" };
  return { key: raw.slice(0, i).trim(), value: raw.slice(i + 1) };
}

function formatEnvLine(row) {
  const key = String(row.key || "").trim();
  if (!key) return "";
  return key + "=" + String(row.value ?? "");
}

function normalizePathMode(raw) {
  const v = String(raw || "").trim().toLowerCase();
  if (!v || v === "prefix") return "prefix";
  if (v === "exact" || v === "=" || v === "exact_match") return "exact";
  if (v === "regex" || v === "~") return "regex";
  if (v === "iregex" || v === "~*") return "iregex";
  return "";
}

function parsePathLine(line) {
  const fields = String(line || "").trim().split(/\s+/).filter(Boolean);
  let mode = "prefix";
  let rest = fields.slice();
  if (rest.length >= 3 && normalizePathMode(rest[0]) && !String(rest[0]).startsWith("/")) {
    mode = normalizePathMode(rest[0]);
    rest = rest.slice(1);
  }
  let strip = false;
  let upstreamParts = rest.slice(1);
  if (upstreamParts.length && String(upstreamParts[upstreamParts.length - 1]).toLowerCase() === "strip") {
    strip = true;
    upstreamParts = upstreamParts.slice(0, -1);
  }
  let upstream = upstreamParts.join(" ");
  if (mode === "prefix" && !strip && /:\/\/[^/\s]+\/$/.test(upstream)) strip = true;
  if (mode !== "prefix") strip = false;
  return { mode, path: rest[0] || "", upstream, strip };
}

function formatPathLine(row) {
  const mode = normalizePathMode(row.mode) || "prefix";
  const path = String(row.path || "").trim();
  let upstream = String(row.upstream || "").trim();
  if (!path || !upstream) return "";
  if (mode === "prefix" && row.strip) {
    if (!upstream.endsWith("/")) upstream += "/";
  } else if (/^https?:\/\/[^/]+\/$/i.test(upstream)) {
    upstream = upstream.replace(/\/$/, "");
  }
  if (mode === "prefix") return path + " " + upstream;
  return mode + " " + path + " " + upstream;
}

function lineEditorParsers(kind) {
  if (kind === "ports") return { parse: parsePortLine, format: formatPortLine };
  if (kind === "mounts") return { parse: parseMountLine, format: formatMountLine };
  if (kind === "env") return { parse: parseEnvLine, format: formatEnvLine };
  if (kind === "paths") return { parse: parsePathLine, format: formatPathLine };
  return { parse: (line) => ({ value: line }), format: (row) => row.value || "" };
}

function lineColsHTML(kind) {
  if (kind === "ports") {
    return `<div class="line-cols"><span class="w-sm">本机</span><span class="w-sm">容器</span><span class="w-sm">协议</span><span class="w-md">绑定</span><span class="w-del"></span></div>`;
  }
  if (kind === "mounts") {
    return `<div class="line-cols"><span class="w-lg">类型</span><span>源</span><span>容器路径</span><span class="w-sm">权限</span><span class="w-del"></span></div>`;
  }
  if (kind === "env") {
    return `<div class="line-cols"><span class="w-lg">变量名</span><span>值</span><span class="w-del"></span></div>`;
  }
  if (kind === "paths") {
    return `<div class="line-cols"><span class="w-md">模式</span><span class="w-lg">路径</span><span>上游</span><span class="w-sm">去前缀</span><span class="w-del"></span></div>`;
  }
  return "";
}

function lineRowHTML(kind, row) {
  row = row || {};
  if (kind === "ports") {
    const bindOpts = [
      `<option value="all"${row.bind === "all" || !row.bind ? " selected" : ""}>全部网卡</option>`,
      `<option value="local"${row.bind === "local" ? " selected" : ""}>仅本机</option>`,
    ];
    if (row.bind && row.bind !== "all" && row.bind !== "local") {
      bindOpts.push(`<option value="${esc(row.bind)}" selected>${esc(row.bind)}</option>`);
    }
    return `<div class="line-row" data-kind="ports">
      <div class="cell w-sm"><input data-k="host" inputmode="numeric" value="${esc(row.host || "")}" placeholder="8080" title="本机端口"></div>
      <div class="cell w-sm"><input data-k="container" inputmode="numeric" value="${esc(row.container || "")}" placeholder="80" title="容器端口"></div>
      <div class="cell w-sm"><select data-k="proto" title="协议"><option value="tcp"${row.proto !== "udp" ? " selected" : ""}>tcp</option><option value="udp"${row.proto === "udp" ? " selected" : ""}>udp</option></select></div>
      <div class="cell w-md"><select data-k="bind" title="绑定">${bindOpts.join("")}</select></div>
      <button type="button" class="btn btn-sm btn-outline-secondary line-del" data-act="del" title="删除"><i class="bi bi-x-lg"></i></button>
    </div>`;
  }
  if (kind === "mounts") {
    return `<div class="line-row" data-kind="mounts">
      <div class="cell w-lg"><select data-k="kind" title="类型"><option value="bind"${row.kind !== "volume" ? " selected" : ""}>本机目录</option><option value="volume"${row.kind === "volume" ? " selected" : ""}>数据卷</option></select></div>
      <div class="cell"><input data-k="source" value="${esc(row.source || "")}" placeholder="/opt/data 或 卷名" title="源"></div>
      <div class="cell"><input data-k="target" value="${esc(row.target || "")}" placeholder="/app" title="容器路径"></div>
      <div class="cell w-sm"><select data-k="mode" title="权限"><option value="rw"${row.mode !== "ro" ? " selected" : ""}>读写</option><option value="ro"${row.mode === "ro" ? " selected" : ""}>只读</option></select></div>
      <button type="button" class="btn btn-sm btn-outline-secondary line-del" data-act="del" title="删除"><i class="bi bi-x-lg"></i></button>
    </div>`;
  }
  if (kind === "env") {
    return `<div class="line-row" data-kind="env">
      <div class="cell w-lg"><input data-k="key" value="${esc(row.key || "")}" placeholder="TZ" title="变量名"></div>
      <div class="cell"><input data-k="value" type="text" value="${esc(row.value || "")}" placeholder="Asia/Shanghai" title="值"></div>
      <button type="button" class="btn btn-sm btn-outline-secondary line-del" data-act="del" title="删除"><i class="bi bi-x-lg"></i></button>
    </div>`;
  }
  if (kind === "paths") {
    const mode = normalizePathMode(row.mode) || "prefix";
    const stripDisabled = mode !== "prefix";
    return `<div class="line-row" data-kind="paths">
      <div class="cell w-md"><select data-k="mode" title="匹配模式">
        <option value="prefix"${mode === "prefix" ? " selected" : ""}>前缀</option>
        <option value="exact"${mode === "exact" ? " selected" : ""}>精确</option>
        <option value="regex"${mode === "regex" ? " selected" : ""}>正则</option>
        <option value="iregex"${mode === "iregex" ? " selected" : ""}>正则*</option>
      </select></div>
      <div class="cell w-lg"><input data-k="path" value="${esc(row.path || "")}" placeholder="${mode === "prefix" || mode === "exact" ? "/api/" : "^/api/"}" title="路径或正则"></div>
      <div class="cell"><input data-k="upstream" value="${esc(row.upstream || "")}" placeholder="http://web-api:8080" title="上游"></div>
      <div class="cell w-sm"><select data-k="strip" title="去掉路径前缀" ${stripDisabled ? "disabled" : ""}><option value=""${!row.strip || stripDisabled ? " selected" : ""}>否</option><option value="1"${row.strip && !stripDisabled ? " selected" : ""}>是</option></select></div>
      <button type="button" class="btn btn-sm btn-outline-secondary line-del" data-act="del" title="删除"><i class="bi bi-x-lg"></i></button>
    </div>`;
  }
  return "";
}

function lineEditorEmpty(kind) {
  if (kind === "ports") return { bind: "all", host: "", container: "", proto: "tcp" };
  if (kind === "mounts") return { kind: "bind", source: "", target: "", mode: "rw" };
  if (kind === "env") return { key: "", value: "" };
  if (kind === "paths") return { mode: "prefix", path: "", upstream: "", strip: true };
  return {};
}

function readLineRow(row) {
  const out = {};
  row.querySelectorAll("[data-k]").forEach((el) => {
    out[el.dataset.k] = el.value;
  });
  if (Object.prototype.hasOwnProperty.call(out, "strip")) {
    out.strip = out.strip === "1" || out.strip === true;
  }
  if (Object.prototype.hasOwnProperty.call(out, "mode")) {
    out.mode = normalizePathMode(out.mode) || "prefix";
    if (out.mode !== "prefix") out.strip = false;
  }
  return out;
}

function lineEditorSerialize(root) {
  const kind = root.dataset.kind;
  const { format } = lineEditorParsers(kind);
  const raw = root.querySelector(".line-editor-raw");
  if (raw && !raw.classList.contains("hidden")) return raw.value;
  return [...root.querySelectorAll(".line-row")].map((row) => format(readLineRow(row))).filter(Boolean).join("\n");
}

function lineEditorRender(root, text) {
  const kind = root.dataset.kind;
  const { parse } = lineEditorParsers(kind);
  const rows = root.querySelector(".line-editor-rows");
  const items = splitLines(text).map(parse);
  if (!items.length) {
    rows.innerHTML = `<div class="line-editor-empty">暂无条目，可点击添加</div>`;
  } else {
    rows.innerHTML = lineColsHTML(kind) + items.map((item) => lineRowHTML(kind, item)).join("");
  }
  const raw = root.querySelector(".line-editor-raw");
  if (raw) {
    raw.value = text || "";
    raw.classList.add("hidden");
  }
  rows.classList.remove("hidden");
  const textBtn = root.querySelector('[data-act="text"]');
  if (textBtn) textBtn.innerHTML = '<i class="bi bi-textarea-t"></i>';
}

function bindLineEditor(id, text) {
  const root = typeof id === "string" ? $("#" + id) : id;
  if (!root) return;
  lineEditorRender(root, text || "");
  if (root.dataset.bound === "1") return;
  root.dataset.bound = "1";
  root.addEventListener("click", (event) => {
    const btn = event.target.closest("[data-act]");
    if (!btn || !root.contains(btn)) return;
    const act = btn.dataset.act;
    const kind = root.dataset.kind;
    const rows = root.querySelector(".line-editor-rows");
    const raw = root.querySelector(".line-editor-raw");
    if (act === "del") {
      btn.closest(".line-row")?.remove();
      if (!rows.querySelector(".line-row")) {
        rows.innerHTML = `<div class="line-editor-empty">暂无条目，可点击添加</div>`;
      }
      return;
    }
    if (act === "add") {
      if (raw && !raw.classList.contains("hidden")) {
        raw.value = raw.value.replace(/\s*$/, "") + (raw.value.trim() ? "\n" : "");
        raw.focus();
        return;
      }
      const empty = rows.querySelector(".line-editor-empty");
      if (empty) {
        rows.innerHTML = lineColsHTML(kind) + lineRowHTML(kind, lineEditorEmpty(kind));
      } else {
        if (!rows.querySelector(".line-cols")) {
          rows.insertAdjacentHTML("afterbegin", lineColsHTML(kind));
        }
        rows.insertAdjacentHTML("beforeend", lineRowHTML(kind, lineEditorEmpty(kind)));
      }
      const last = rows.querySelector(".line-row:last-child input, .line-row:last-child select");
      last?.focus();
      return;
    }
    if (act === "text") {
      if (!raw) return;
      if (raw.classList.contains("hidden")) {
        raw.value = lineEditorSerialize(root);
        raw.classList.remove("hidden");
        rows.classList.add("hidden");
        btn.innerHTML = '<i class="bi bi-list-ul"></i>';
      } else {
        lineEditorRender(root, raw.value);
        rows.classList.remove("hidden");
        btn.innerHTML = '<i class="bi bi-textarea-t"></i>';
      }
    }
  });
  root.addEventListener("change", (event) => {
    const modeEl = event.target.closest('select[data-k="mode"]');
    if (!modeEl || root.dataset.kind !== "paths") return;
    const row = modeEl.closest(".line-row");
    if (!row) return;
    const mode = normalizePathMode(modeEl.value) || "prefix";
    const strip = row.querySelector('select[data-k="strip"]');
    const path = row.querySelector('input[data-k="path"]');
    if (strip) {
      strip.disabled = mode !== "prefix";
      if (mode !== "prefix") strip.value = "";
    }
    if (path) {
      path.placeholder = mode === "prefix" || mode === "exact" ? "/api/" : "^/api/";
      path.title = mode === "prefix" || mode === "exact" ? "路径" : "正则";
    }
  });
}

function lineEditorValue(id) {
  const root = $("#" + id);
  if (!root) return "";
  return lineEditorSerialize(root);
}

function bindFormNav(formId = "form-shell") {
  const root = $("#" + formId);
  if (!root) return;
  root.onsubmit = (event) => event.preventDefault();
  root.querySelectorAll(".form-nav button").forEach((btn) => {
    btn.onclick = () => {
      hideHelpFloat();
      root.querySelectorAll(".form-nav button").forEach((item) => item.classList.toggle("on", item === btn));
      root.querySelectorAll(".form-page").forEach((page) => page.classList.toggle("on", page.dataset.page === btn.dataset.tab));
    };
  });
}

function gwShell(pages) { return formShell(pages, "gw-form"); }
function bindGwNav() { bindFormNav("gw-form"); }

function gwText(id) {
  const el = $("#" + id);
  return el ? el.value.trim() : "";
}

function gwNum(id) {
  const el = $("#" + id);
  if (!el || el.value.trim() === "") return 0;
  const value = Number(el.value);
  return Number.isFinite(value) ? Math.trunc(value) : 0;
}

function gwOn(id) {
  const el = $("#" + id);
  return !!(el && el.checked);
}

function readGw() {
  return {
    aliases: gwText("gw-aliases"),
    bodySize: gwText("gw-body"),
    connectSec: gwNum("gw-connect"),
    sendSec: gwNum("gw-send"),
    readSec: gwNum("gw-read"),
    idleSec: gwNum("gw-idle"),
    websocket: gwOn("gw-ws"),
    paths: lineEditorValue("le-paths") || gwText("gw-paths"),
    reqHeaders: gwText("gw-req"),
    respHeaders: gwText("gw-resp"),
    authUser: gwText("gw-user"),
    authPass: gwText("gw-pass"),
    allow: gwText("gw-allow"),
    spa: gwOn("gw-spa"),
    autoIndex: gwOn("gw-auto"),
    expiresDays: gwNum("gw-expires"),
    index: gwText("gw-index"),
    bindLocal: gwOn("gw-local"),
    proxyProtocol: gwOn("gw-pp"),
    hsts: gwOn("gw-hsts"),
    extra: gwText("gw-extra"),
  };
}

function applyGw(opt) {
  opt = opt || {};
  const set = (id, val) => {
    const el = $("#" + id);
    if (!el || val == null || val === "") return;
    el.value = val;
  };
  const check = (id, val) => {
    const el = $("#" + id);
    if (!el || val == null) return;
    el.checked = !!val;
  };
  set("gw-aliases", opt.aliases);
  set("gw-body", opt.bodySize);
  set("gw-connect", opt.connectSec);
  set("gw-send", opt.sendSec);
  set("gw-read", opt.readSec);
  set("gw-idle", opt.idleSec);
  if ($("#le-paths")) bindLineEditor("le-paths", opt.paths || "");
  else set("gw-paths", opt.paths);
  set("gw-req", opt.reqHeaders);
  set("gw-resp", opt.respHeaders);
  set("gw-user", opt.authUser);
  set("gw-allow", opt.allow);
  set("gw-index", opt.index);
  set("gw-expires", opt.expiresDays);
  set("gw-extra", opt.extra);
  check("gw-ws", opt.websocket);
  check("gw-spa", opt.spa);
  check("gw-auto", opt.autoIndex);
  check("gw-local", opt.bindLocal);
  check("gw-pp", opt.proxyProtocol);
  check("gw-hsts", opt.hsts);
  const pass = $("#gw-pass");
  if (pass && opt.authOn) pass.placeholder = "留空则不修改密码";
}

function certOptionsHTML(selected) {
  const items = state.certificates || [];
  const opts = [`<option value="">选择已有证书…</option>`].concat(items.map((item) => {
    const expire = item.notAfter ? " · 到期 " + fmtDay(item.notAfter) : "";
    return `<option value="${esc(item.id)}"${selected === item.id ? " selected" : ""}>${esc(item.label || item.domain)}${esc(expire)}</option>`;
  }));
  return opts.join("");
}

function fmtDay(iso) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return String(iso || "");
  const p = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

function createHttps() {
  return `<div class="wide checks"><label class="check"><input id="gw-https" type="checkbox"> 开启 HTTPS</label>${pageHelp("可申请新证书、复用已申请过的证书，或粘贴 PEM。证书须覆盖本域名。")}</div>
    <div id="gw-https-box" class="wide hidden">
      <label>证书来源<select id="gw-cert-mode">
        <option value="acme" selected>申请 Let's Encrypt</option>
        <option value="existing">选用已有证书</option>
        <option value="paste">粘贴证书 PEM</option>
      </select></label>
      <label id="gw-email-label">邮箱<input id="gw-email" type="email" placeholder="you@example.com" value="${esc(state.acmeEmail || "")}"></label>
      <label id="gw-existing-label" class="wide hidden">已有证书<select id="gw-cert-source">${certOptionsHTML("")}</select></label>
      <div id="gw-certs" class="hidden">
        <label>证书 PEM<textarea id="gw-cert" class="code" spellcheck="false"></textarea></label>
        <label>私钥 PEM<textarea id="gw-key" class="code" spellcheck="false"></textarea></label>
      </div>
    </div>`;
}

function gwPages(kind, site) {
  const stream = kind === "stream";
  const proxy = kind === "proxy";
  const nameLabel = stream ? "名称" : "域名";
  const name = site
    ? `<label>${nameLabel}<input value="${esc(site.serverName || site.name)}" readonly></label>`
    : `<label>${nameLabel}<input id="gw-name" placeholder="${stream ? "mysql-tcp" : "app.example.com"}" required></label>`;
  const aliases = stream ? "" : `<label class="wide"><span class="label-text">域名别名${pageHelp("多个别名用空格分开，也可以写 *.example.com。")}</span><input id="gw-aliases" placeholder="www.example.com api.example.com"></label>`;
  const target = stream ? "172.18.0.2:3306" : "http://172.18.0.5:80";
  const upstream = `<label>容器<select id="gw-up">${upstreamChoices()}</select></label><label>上游地址<input id="gw-target" value="${site ? esc(site.proxyPass || "") : ""}" placeholder="${target}" required></label>`;
  const https = stream ? "" : (site ? httpsFields(site) : createHttps());
  let basic = `${name}${aliases}${upstream}${https}`;
  if (stream) {
    const udp = site && site.protocol === "udp";
    const portHint = state.publishHint
      || "须使用 OpenResty 已发布到宿主机的端口。请先在 OpenResty 设置里配置「额外发布端口」。";
    basic = `${name}
      <label>协议<select id="gw-proto"><option value="tcp" ${udp ? "" : "selected"}>TCP</option><option value="udp" ${udp ? "selected" : ""}>UDP</option></select></label>
      <label><span class="label-text">监听端口${pageHelp(portHint)}</span><input id="gw-listen" inputmode="numeric" value="${site ? esc(site.listen || "") : ""}" placeholder="13306" required></label>
      ${upstream}`;
  } else if (!proxy) {
    basic = `${name}${aliases}${staticRootField(site)}${https}`;
  }
  const access = `<label>登录用户<input id="gw-user" autocomplete="off" placeholder="留空表示不登录"></label>
    <label>登录密码<input id="gw-pass" type="password" autocomplete="new-password" placeholder="设置后访问需要登录"></label>
    <label class="wide">允许来源<textarea id="gw-allow" class="code" spellcheck="false" placeholder="10.0.0.0/8 192.168.1.10"></textarea></label>`;
  const accessHelp = "两项都留空时不启用登录。修改时密码留空则保持原密码。允许来源留空表示所有来源，可写 IP 或网段，用空格或换行分开。";
  const extra = `<label class="wide"><span class="label-text">附加配置（专家）${pageHelp("写入当前站点块，保存前会校验。禁止 include、location、proxy_pass、root、lua 等危险指令；可用 add_header、rewrite、return 等。")}</span><textarea id="gw-extra" class="code" spellcheck="false" placeholder="add_header X-Test ok;"></textarea></label>`;
  if (stream) {
    return [
      { id: "base", icon: "bi-sliders", label: "基本", html: basic },
      { id: "link", icon: "bi-ethernet", label: "连接", help: "只监听本机时，外网无法连入。PROXY 协议留给前面还有一层转发的情况。", html: `<div class="wide checks"><label class="check"><input id="gw-local" type="checkbox"> 只监听本机</label><label class="check"><input id="gw-pp" type="checkbox"> 接受 PROXY 协议</label></div><label>连接超时（秒）<input id="gw-connect" inputmode="numeric" min="1" max="86400" value="10"></label><label>空闲超时（秒）<input id="gw-idle" inputmode="numeric" min="1" max="86400" value="3600"></label>` },
      { id: "access", icon: "bi-shield-lock", label: "访问", help: "留空表示所有来源。TCP/UDP 不能使用登录密码，只能限制来源。", html: `<label class="wide">允许来源<textarea id="gw-allow" class="code" spellcheck="false" placeholder="10.0.0.0/8"></textarea></label>` },
      { id: "more", icon: "bi-code-slash", label: "高级", html: extra },
    ];
  }
  if (proxy) {
    return [
      { id: "base", icon: "bi-sliders", label: "基本", html: basic },
      { id: "forward", icon: "bi-signpost-split", label: "转发", help: "长连接会关闭缓冲。主路径 / 仍走基本页里的上游。路径模式默认「前缀」。", html: `<label>上传大小<input id="gw-body" value="50m" placeholder="50m"></label><label>读取超时（秒）<input id="gw-read" inputmode="numeric" min="1" max="86400" value="3600"></label><label>连接超时（秒）<input id="gw-connect" inputmode="numeric" min="1" max="86400" value="60"></label><label>发送超时（秒）<input id="gw-send" inputmode="numeric" min="1" max="86400" value="60"></label><div class="wide checks"><label class="check"><input id="gw-ws" type="checkbox"> 长连接（WebSocket / SSE）</label></div>${lineFieldHTML("le-paths", "paths", "路径转发", "模式：前缀(默认)/精确/正则。例如 /api/ → http://web-api:8080。去前缀仅前缀模式。最多 16 条，不能转发 /。")}` },
      { id: "access", icon: "bi-shield-lock", label: "访问", help: accessHelp, html: access },
      { id: "more", icon: "bi-code-slash", label: "高级", help: "缓存填 0 表示不单独缓存 js、css 和图片。HSTS 只在 HTTPS 下生效。", html: `<label class="wide">请求头<textarea id="gw-req" class="code" spellcheck="false" placeholder="X-App: litepanel"></textarea></label><label class="wide">响应头<textarea id="gw-resp" class="code" spellcheck="false" placeholder="X-Frame-Options: SAMEORIGIN"></textarea></label><label>静态资源缓存（天）<input id="gw-expires" inputmode="numeric" min="0" max="365" value="0"></label><div class="wide checks"><label class="check"><input id="gw-hsts" type="checkbox"> 开启 HSTS</label></div>${extra}` },
    ];
  }
  const spaOn = !site || !!(site.options && site.options.spa);
  return [
    { id: "base", icon: "bi-sliders", label: "基本", html: basic },
    { id: "site", icon: "bi-folder", label: "站点", help: "单页应用会把找不到的路径回退到 index.html，适合 Vue Router history 模式。新建默认开启。缓存填 0 表示不单独设置。", html: `<label class="wide">默认首页<input id="gw-index" value="index.html index.htm"></label><div class="wide checks"><label class="check"><input id="gw-spa" type="checkbox"${spaOn ? " checked" : ""}> 单页应用</label><label class="check"><input id="gw-auto" type="checkbox"> 允许列出目录</label></div><label>静态资源缓存（天）<input id="gw-expires" inputmode="numeric" min="0" max="365" value="7"></label>` },
    { id: "forward", icon: "bi-signpost-split", label: "转发", help: "静态文件走 /（SPA history）。接口按路径转发；模式默认「前缀」。超时、长连接和请求头只作用于路径转发，不影响静态文件。", html: `${lineFieldHTML("le-paths", "paths", "路径转发", "例：前缀 /prod-api/ → http://web-api:8080 并去前缀；精确 /health；正则 ^/api/v[0-9]+/。")}
      <label>上传大小<input id="gw-body" value="50m" placeholder="50m"></label>
      <label>读取超时（秒）<input id="gw-read" inputmode="numeric" min="1" max="86400" value="3600"></label>
      <label>连接超时（秒）<input id="gw-connect" inputmode="numeric" min="1" max="86400" value="60"></label>
      <label>发送超时（秒）<input id="gw-send" inputmode="numeric" min="1" max="86400" value="60"></label>
      <div class="wide checks"><label class="check"><input id="gw-ws" type="checkbox"> 长连接（WebSocket / SSE）</label></div>
      <label class="wide">请求头<textarea id="gw-req" class="code" spellcheck="false" placeholder="X-App: litepanel"></textarea></label>` },
    { id: "access", icon: "bi-shield-lock", label: "访问", help: accessHelp, html: access },
    { id: "more", icon: "bi-code-slash", label: "高级", help: "HSTS 只在 HTTPS 下生效。", html: `<label class="wide">响应头<textarea id="gw-resp" class="code" spellcheck="false" placeholder="X-Frame-Options: SAMEORIGIN"></textarea></label><div class="wide checks"><label class="check"><input id="gw-hsts" type="checkbox"> 开启 HSTS</label></div>${extra}` },
  ];
}

function defaultStaticRoot(name) {
  const base = String(state.wwwDir || "/opt/litepanel/www").replace(/[\\/]+$/, "");
  const n = String(name || "").trim() || "域名";
  return `${base}/sites/${n}/index`;
}

function staticRootField(site) {
  const value = site ? (site.rootHost || "") : "";
  const ph = defaultStaticRoot(site ? (site.serverName || site.name) : "");
  const www = state.wwwDir || "/opt/litepanel/www";
  return `<label class="wide"><span class="label-text">网站目录${pageHelp(`留空使用默认目录。可手写或点「选择」；目录必须在 ${www} 下（已挂载到 OpenResty）。`)}</span>
      <div class="path-pick">
        <input id="gw-root" value="${esc(value)}" placeholder="${esc(ph)}" spellcheck="false">
        <button type="button" class="btn btn-outline-secondary btn-icon" id="gw-root-pick" title="选择" aria-label="选择"><i class="bi bi-folder2-open"></i></button>
      </div>
    </label>
    <div id="gw-root-browser" class="path-browser hidden"></div>`;
}

function bindStaticRoot() {
  const input = $("#gw-root");
  const pick = $("#gw-root-pick");
  if (!input || !pick) return;
  const nameInput = $("#gw-name");
  if (nameInput && !input.value) {
    const syncPh = () => { input.placeholder = defaultStaticRoot(nameInput.value); };
    nameInput.addEventListener("input", syncPh);
    syncPh();
  }
  pick.onclick = () => {
    const start = input.value.trim() || state.wwwDir || "/opt/litepanel/www";
    paintStaticRootBrowser(start);
  };
}

function underWww(path) {
  const www = String(state.wwwDir || "/opt/litepanel/www").replace(/[\\/]+$/, "");
  const cur = String(path || "").replace(/[\\/]+$/, "");
  return cur === www || cur.startsWith(www + "/") || cur.startsWith(www + "\\");
}

async function paintStaticRootBrowser(path) {
  const box = $("#gw-root-browser");
  const input = $("#gw-root");
  if (!box || !input) return;
  const www = state.wwwDir || "/opt/litepanel/www";
  let cur = path || www;
  if (!underWww(cur)) cur = www;
  let data;
  try {
    data = await api("/api/files?path=" + encodeURIComponent(cur));
  } catch (err) {
    if (cur !== www) {
      return paintStaticRootBrowser(www);
    }
    toast(err.message, "err");
    return;
  }
  cur = data.path || cur;
  const parent = data.parent && underWww(data.parent) && data.parent !== cur ? data.parent : "";
  const dirs = (data.items || []).filter((item) => item.isDir);
  box.classList.remove("hidden");
  box.innerHTML = `
    <div class="path-browser-bar">
      <button type="button" class="btn btn-sm btn-outline-secondary" id="gw-rb-up" ${parent ? "" : "disabled"}><i class="bi bi-arrow-up"></i></button>
      <code class="path-browser-cur" title="${esc(cur)}">${esc(cur)}</code>
      <button type="button" class="btn btn-sm btn-success" id="gw-rb-use">使用此目录</button>
      <button type="button" class="btn btn-sm btn-outline-secondary" id="gw-rb-close">关闭</button>
    </div>
    <div class="path-browser-list">${dirs.map((item) => `
      <button type="button" class="path-browser-item" data-path="${esc(item.path)}"><i class="bi bi-folder2"></i><span>${esc(item.name)}</span></button>
    `).join("") || `<p class="hint">没有子目录</p>`}</div>`;
  if ($("#gw-rb-up")) bindBusy($("#gw-rb-up"), () => parent && paintStaticRootBrowser(parent));
  $("#gw-rb-use").onclick = () => {
    input.value = cur;
    box.classList.add("hidden");
    box.innerHTML = "";
  };
  $("#gw-rb-close").onclick = () => {
    box.classList.add("hidden");
    box.innerHTML = "";
  };
  box.querySelectorAll("[data-path]").forEach((btn) => {
    btn.onclick = () => paintStaticRootBrowser(btn.dataset.path);
  });
}

async function openGatewayCreate(kind) {
  await ensureCertificates();
  const stream = kind === "stream";
  const kindIcon = { static: "bi-folder2", proxy: "bi-signpost-split", stream: "bi-ethernet" }[kind] || "bi-globe2";
  openModal(modalTitle(kindIcon, gatewayKind(kind)), gwShell(gwPages(kind, null)), `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok"><i class="bi bi-check-lg"></i> 创建并重载</button>`, true);
  $("#m-cancel").onclick = closeModal;
  bindGwNav();
  if ($("#le-paths")) bindLineEditor("le-paths", "");
  bindStaticRoot();
  const syncHTTPS = () => {
    if (!$("#gw-https")) return;
    $("#gw-https-box").classList.toggle("hidden", !$("#gw-https").checked);
    syncHttpsCertMode();
  };
  if ($("#gw-https")) {
    $("#gw-https").onchange = syncHTTPS;
    if ($("#gw-cert-mode")) $("#gw-cert-mode").onchange = syncHttpsCertMode;
  }
  bindUpstream(stream);
  bindBusy($("#m-ok"), async () => {
    const httpsOn = $("#gw-https") ? $("#gw-https").checked : false;
    const body = {
      kind,
      serverName: $("#gw-name").value.trim(),
      upstream: $("#gw-target") ? $("#gw-target").value.trim() : "",
      listen: $("#gw-listen") ? $("#gw-listen").value.trim() : "",
      protocol: $("#gw-proto") ? $("#gw-proto").value : "",
      root: $("#gw-root") ? $("#gw-root").value.trim() : "",
      options: readGw(),
      ...httpsRequestFields(httpsOn, true),
    };
    try {
      const created = await api("/api/gateway/sites", { method: "POST", body });
      closeModal();
      pageGateway();
      if (created.task) {
        noteTask(created.task);
        openTaskPanel();
        toast("正在申请证书", "ok");
      } else {
        toast("已生效", "ok");
      }
    } catch (err) {
      toast(err.output || err.message, "err");
      pageGateway();
    }
  });
}

function httpsFields(site) {
  return `<div class="wide checks"><label class="check"><input id="gw-https" type="checkbox" ${site.https ? "checked" : ""}> 开启 HTTPS</label>${pageHelp("新开启 HTTPS 时可申请、选用已有或粘贴 PEM。已开启的站点不改证书来源则继续用当前证书。")}</div>
    <div id="gw-https-box" class="wide hidden">
      <label>证书来源<select id="gw-cert-mode">
        <option value="acme" selected>申请 Let's Encrypt</option>
        <option value="existing">选用已有证书</option>
        <option value="paste">粘贴证书 PEM</option>
      </select></label>
      <label id="gw-email-label">邮箱<input id="gw-email" type="email" placeholder="you@example.com" value="${esc(state.acmeEmail || "")}"></label>
      <label id="gw-existing-label" class="wide hidden">已有证书<select id="gw-cert-source">${certOptionsHTML("")}</select></label>
      <div id="gw-certs" class="hidden">
        <label>证书 PEM<textarea id="gw-cert" class="code" spellcheck="false"></textarea></label>
        <label>私钥 PEM<textarea id="gw-key" class="code" spellcheck="false"></textarea></label>
      </div>
    </div>`;
}

function syncHttpsCertMode() {
  if (!$("#gw-https-box") || $("#gw-https-box").classList.contains("hidden")) return;
  const mode = $("#gw-cert-mode") ? $("#gw-cert-mode").value : "acme";
  if ($("#gw-email-label")) $("#gw-email-label").classList.toggle("hidden", mode !== "acme");
  if ($("#gw-existing-label")) $("#gw-existing-label").classList.toggle("hidden", mode !== "existing");
  if ($("#gw-certs")) $("#gw-certs").classList.toggle("hidden", mode !== "paste");
}

function httpsRequestFields(httpsOn, turningOn) {
  const mode = $("#gw-cert-mode") ? $("#gw-cert-mode").value : "acme";
  const acme = !!(httpsOn && turningOn && mode === "acme");
  const body = {
    https: !!httpsOn,
    acme,
    email: $("#gw-email") ? $("#gw-email").value.trim() : "",
    cert: "",
    key: "",
    certSource: "",
  };
  if (httpsOn && mode === "paste") {
    body.cert = $("#gw-cert") ? $("#gw-cert").value : "";
    body.key = $("#gw-key") ? $("#gw-key").value : "";
  }
  if (httpsOn && mode === "existing") {
    body.certSource = $("#gw-cert-source") ? $("#gw-cert-source").value : "";
  }
  // Keep current cert when editing HTTPS already on and mode left as acme without reissue.
  if (httpsOn && !turningOn && mode === "acme") {
    body.acme = false;
  }
  return body;
}

function bindUpstream(stream) {
  if (!$("#gw-up")) return;
  $("#gw-up").onchange = () => {
    const opt = $("#gw-up").selectedOptions[0];
    const value = $("#gw-up").value;
    if (!value) return;
    const port = ((opt.dataset.ports || "").split(",").filter(Boolean)[0]) || "80";
    const host = value;
    $("#gw-target").value = stream ? `${host}:${port}` : `http://${host}:${port}`;
  };
}

function bindHttps(site) {
  if (!$("#gw-https")) return;
  const sync = () => {
    const extra = $("#gw-https").checked && !site.https;
    $("#gw-https-box").classList.toggle("hidden", !extra);
    syncHttpsCertMode();
  };
  $("#gw-https").onchange = sync;
  if ($("#gw-cert-mode")) $("#gw-cert-mode").onchange = syncHttpsCertMode;
  sync();
}

async function openGatewayEdit(site) {
  await ensureCertificates();
  const stream = site.kind === "stream";
  const proxy = site.kind === "proxy";
  const kindIcon = { static: "bi-folder2", proxy: "bi-signpost-split", stream: "bi-ethernet" }[site.kind] || "bi-globe2";
  const canEdit = site.managed ? (stream || proxy || site.kind === "static") : (proxy && !!site.proxyPass);
  if (!canEdit) {
    openModal(modalTitle("bi-pencil", "编辑", "这个站点包含自定义配置，只能查看。"), `<p class="hint">当前站点不可用表单编辑</p>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`);
    $("#m-cancel").onclick = closeModal;
    return;
  }
  if (!site.managed) {
    openModal(modalTitle(kindIcon, "编辑" + gatewayKind(site.kind), "只会替换上游地址，其余已有配置保持不变。"), `<form id="gw-form" class="form"><label>域名<input value="${esc(site.serverName || site.name)}" readonly></label><label>容器<select id="gw-up">${upstreamChoices()}</select></label><label>上游地址<input id="gw-target" value="${esc(site.proxyPass || "")}" required></label></form>`,
      `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok"><i class="bi bi-check-lg"></i> 保存并重载</button>`, true);
    $("#m-cancel").onclick = closeModal;
    const plain = $("#gw-form");
    if (plain) plain.onsubmit = (event) => event.preventDefault();
    bindUpstream(false);
  } else {
    openModal(modalTitle(kindIcon, "编辑" + gatewayKind(site.kind)), gwShell(gwPages(site.kind, site)),
      `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok"><i class="bi bi-check-lg"></i> 保存并重载</button>`, true);
    $("#m-cancel").onclick = closeModal;
    bindGwNav();
    applyGw(site.options);
    bindUpstream(stream);
    bindHttps(site);
    bindStaticRoot();
  }
  bindBusy($("#m-ok"), async () => {
    const httpsOn = $("#gw-https") ? $("#gw-https").checked : false;
    const turningOn = httpsOn && !site.https;
    const body = {
      mode: "form",
      upstream: $("#gw-target") ? $("#gw-target").value.trim() : "",
      listen: $("#gw-listen") ? $("#gw-listen").value.trim() : "",
      protocol: $("#gw-proto") ? $("#gw-proto").value : "",
      root: $("#gw-root") ? $("#gw-root").value.trim() : "",
      ...httpsRequestFields(httpsOn, turningOn),
    };
    if (site.managed) body.options = readGw();
    try {
      const saved = await api("/api/gateway/sites/" + encodeURIComponent(site.name), { method: "PUT", body });
      closeModal();
      pageGateway();
      if (saved.task) {
        noteTask(saved.task);
        openTaskPanel();
        toast("正在申请证书", "ok");
      } else {
        toast("配置已重载", "ok");
      }
    } catch (err) { toast(err.output || err.message, "err"); }
  });
}

async function ensureCertificates() {
  try {
    const data = await api("/api/gateway/certificates");
    state.certificates = data.certificates || [];
    if (data.email) state.acmeEmail = data.email;
  } catch (_) {
    state.certificates = state.certificates || [];
  }
}

async function openCertificate(name) {
  await ensureCertificates();
  let site = null;
  try { site = await api("/api/gateway/sites/" + encodeURIComponent(name)); } catch (_) {}
  const expireHelp = site && site.certExpire
    ? `当前证书到期：${fmtDay(site.certExpire)}。可选用已有证书、重新向 Let's Encrypt 申请，或手动续签。申请/续签进度在任务中心查看。`
    : "当前站点还没有证书，或尚未启用 HTTPS。可选用已有证书、重新申请或手动续签，进度在任务中心查看。";
  openModal(modalTitle("bi-shield-lock", "证书 · " + (site && site.serverName ? site.serverName : name), expireHelp), `<form class="form">
    <label class="wide">选用已有证书<select id="gw-cert-source">${certOptionsHTML("")}</select></label>
    <label>邮箱（重新申请时）<input id="gw-email" type="email" value="${esc(state.acmeEmail || "")}" placeholder="you@example.com"></label>
  </form>`, `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>
    <button type="button" class="btn btn-outline-secondary btn-icon" id="m-renew" title="续签" aria-label="续签"><i class="bi bi-arrow-repeat"></i></button>
    <button type="button" class="btn btn-outline-secondary btn-icon" id="m-reissue" title="重新申请" aria-label="重新申请"><i class="bi bi-cloud-download"></i></button>
    <button type="button" class="btn btn-success btn-icon" id="m-use" title="使用所选" aria-label="使用所选"><i class="bi bi-check-lg"></i></button>`, true);
  $("#m-cancel").onclick = closeModal;
  const runTask = async (action, okMsg) => {
    const started = await api("/api/gateway/sites/" + encodeURIComponent(name) + "/certificate", {
      method: "POST",
      body: { action, email: $("#gw-email").value.trim(), source: $("#gw-cert-source").value },
    });
    closeModal();
    if (started.task) {
      noteTask(started.task);
      openTaskPanel();
      toast(okMsg, "ok");
    } else {
      toast(okMsg, "ok");
      pageGateway();
    }
  };
  bindBusy($("#m-use"), async () => {
    try {
      await runTask("use", "已启用所选证书");
    } catch (err) { toast(err.output || err.message, "err"); }
  });
  bindBusy($("#m-reissue"), async () => {
    try {
      await runTask("obtain", "正在重新申请证书");
    } catch (err) { toast(err.output || err.message, "err"); }
  });
  bindBusy($("#m-renew"), async () => {
    try {
      await runTask("renew", "正在续签证书");
    } catch (err) { toast(err.output || err.message, "err"); }
  });
}

function openSiteUpdate(name) {
  openUploadDialog({
    title: "网站更新",
    icon: "bi-cloud-arrow-up",
    hint: "请把 index.html 放在压缩包根目录。目录结构会原样保留。上传完成后才会清空网站目录并解压；压缩包无效时不会改动现有文件。",
    dropHint: "拖拽 zip 到此处，或点击选择",
    dropSub: "只能上传一个 .zip 文件",
    accept: ".zip,application/zip",
    multiple: false,
    startLabel: "上传并更新",
    closeOnSuccess: true,
    successToast: "网站文件已更新",
    beforeStart: () => confirmBox(`将清空 ${name} 的网站目录，再用 zip 里的文件替换。确认继续？`),
    filter(file) {
      if (!String(file.name || "").toLowerCase().endsWith(".zip")) return "请上传 zip 压缩文件";
      return "";
    },
    async uploadOne(item, ctx) {
      const body = new FormData();
      body.append("file", item.file);
      await xhrForm("/api/gateway/sites/" + encodeURIComponent(name) + "/content", body, (loaded, total) => {
        item.done = loaded;
        item.total = total || item.file.size || 1;
        const pct = Math.min(100, Math.round((item.done / item.total) * 100));
        item.label = pct >= 100 ? "正在替换网站文件" : `上传中 ${pct}%`;
        ctx.paint();
      });
    },
  });
}

async function openGatewaySitePage(siteName, pageKey) {
  return withBusyKey(`gateway:page:${siteName}:${pageKey}`, async () => {
    try {
      const data = await api("/api/gateway/sites/" + encodeURIComponent(siteName) + "/pages", { method: "POST", body: {} });
      const path = data.pages && data.pages[pageKey];
      if (!path) return toast("页面路径不可用", "err");
      if (data.reloadError) toast("页面已准备，但重载失败：" + data.reloadError, "err");
      await editRemoteFile(path);
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

async function openOpenRestyPage(pageKey) {
  return withBusyKey(`openresty:page:${pageKey}`, async () => {
    try {
      const data = await api("/api/gateway/openresty");
      const path = data.pages && data.pages[pageKey];
      if (!path) return toast("页面路径不可用", "err");
      await editRemoteFile(path);
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

async function onGatewayClick(event) {
  const update = event.target.closest("[data-site-update]");
  if (update) {
    openSiteUpdate(update.dataset.siteUpdate);
    return;
  }
  const pageBtn = event.target.closest("[data-page][data-site]");
  if (pageBtn && pageBtn.dataset.page !== "index") {
    return openGatewaySitePage(pageBtn.dataset.site, pageBtn.dataset.page);
  }
  const cert = event.target.closest("[data-cert]");
  if (cert) {
    openCertificate(cert.dataset.cert);
    return;
  }
  const files = event.target.closest("[data-files]");
  if (files) {
    state.filePath = files.dataset.files;
    location.hash = "#/files";
    return;
  }
  const box = event.target.closest("[data-container]");
  if (box) {
    state.revealContainer = box.dataset.container;
    if (location.hash === "#/containers") pageContainers(false);
    else location.hash = "#/containers";
    return;
  }
  const view = event.target.closest("[data-view]");
  const edit = event.target.closest("[data-edit]");
  const toggle = event.target.closest("[data-toggle]");
  const del = event.target.closest("[data-del]");
  const btn = view || edit || toggle || del;
  if (!btn) return;
  const name = btn.dataset.view || btn.dataset.edit || btn.dataset.toggle || btn.dataset.del;
  if (!name) return;
  return runBusy(btn, async () => withBusyKey(`gateway:${name}:${view ? "view" : edit ? "edit" : toggle ? "toggle" : "del"}`, async () => {
    if (view || edit) {
      let site;
      try { site = await api("/api/gateway/sites/" + encodeURIComponent(name)); }
      catch (err) { toast(err.message, "err"); return; }
      if (view) {
        openModal(modalTitle("bi-file-earmark-code", "查看配置"), `<textarea id="gw-raw" class="code" spellcheck="false" readonly>${esc(site.content || "")}</textarea>`,
          `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`, "xwide");
        $("#m-cancel").onclick = closeModal;
        return;
      }
      openGatewayEdit(site);
      return;
    }
    if (toggle) {
      const enable = toggle.dataset.on !== "1";
      const action = enable ? "enable" : "disable";
      try {
        await api(`/api/gateway/sites/${encodeURIComponent(name)}/${action}`, { method: "POST", body: {} });
        toast(enable ? "已启用" : "已停用", "ok");
        pageGateway();
      } catch (err) { toast(err.output || err.message, "err"); }
      return;
    }
    const dropText = del && del.dataset.kind === "static"
      ? `删除静态网站 ${name}？配置和网站文件都会去掉。`
      : (del && del.dataset.managed === "1" ? `删除 ${name}？OpenResty 会在检查通过后重载。` : `删除已有配置 ${name}？这会从当前 OpenResty 里移除它。`);
    if (del && await confirmBox(dropText)) {
      try {
        await api("/api/gateway/sites/" + encodeURIComponent(name), { method: "DELETE" });
        toast("已删除", "ok");
        pageGateway();
      } catch (err) { toast(err.output || err.message, "err"); }
    }
  }));
}

async function pageDatabases() {
  let data;
  try { data = await api("/api/databases"); }
  catch (err) { $("#content").innerHTML = banner(err.message); return; }
  state.db = data;
  const rows = data.items || [];
  const pending = rows.some((row) => !row.joined);
  $("#content").innerHTML = toolbar("搜索数据库", "创建数据库", `MySQL、MariaDB、PostgreSQL 和 Redis 使用统一网络 ${data.network || "litepanel"}。右键或「更多」可编辑、启停、接入与删除。同一网络里可用名称访问，例如 shop:3306。`) + `
    <div class="table-wrap"><table class="table table-hover table-sm mb-0" id="c-table"><thead><tr>
      <th>名称</th><th>类型</th><th>状态</th><th>本机端口</th><th>统一网络</th><th>内网地址</th><th></th>
    </tr></thead><tbody id="c-body"></tbody></table></div>`;
  $("#create").insertAdjacentHTML("beforebegin", `<button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="db-join" title="接入已有数据库" aria-label="接入已有数据库"><i class="bi bi-plugin"></i></button>`);
  $("#reload").onclick = () => pageDatabases();
  bindBusy($("#create"), () => openCreateDatabase());
  bindBusy($("#db-join"), () => joinDatabases());
  $("#q").oninput = paintDatabases;
  $("#c-table").onclick = onDatabaseClick;
  $("#c-table").oncontextmenu = onDatabaseContextMenu;
  hideCtxMenu();
  if (!pending) $("#db-join").disabled = rows.length === 0;
  paintDatabases();
}

function databaseMenuHTML(row) {
  const name = esc(row.name);
  const run = row.state === "running";
  return `
    <button type="button" class="btn btn-sm btn-outline-secondary" data-db="${name}" data-act="edit"><i class="bi bi-pencil"></i> 编辑</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-db="${name}" data-act="info"><i class="bi bi-info-circle"></i> 连接信息</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-db="${name}" data-act="${run ? "stop" : "start"}"><i class="bi ${run ? "bi-stop" : "bi-play"}"></i> ${run ? "停止" : "启动"}</button>
    ${databaseMoreHTML(row)}`;
}

function paintDatabases() {
  const rows = (state.db && state.db.items) || [];
  paintSimple(rows, 7, (row) => {
    const run = row.state === "running";
    return `<tr class="ctx-row" data-db="${esc(row.name)}">
      <td class="name">${esc(row.name)}</td>
      <td>${esc(row.title)}<div class="sub">${esc(row.image)}</div></td>
      <td><span class="pill ${run ? "run" : "bad"}">${esc(row.status || row.state || "未知")}</span></td>
      <td>${row.hostPort ? esc(String(row.hostPort)) : "—"}</td>
      <td><span class="pill ${row.joined ? "run" : "warn"}">${row.joined ? "已接入" : "未接入"}</span></td>
      <td>${esc(row.address || "—")}</td>
      <td class="ops">
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-db="${esc(row.name)}" data-act="edit" title="编辑" aria-label="编辑"><i class="bi bi-pencil"></i></button>
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-db="${esc(row.name)}" data-act="info" title="连接信息" aria-label="连接信息"><i class="bi bi-info-circle"></i></button>
        <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" data-db="${esc(row.name)}" data-act="${run ? "stop" : "start"}" title="${run ? "停止" : "启动"}" aria-label="${run ? "停止" : "启动"}"><i class="bi ${run ? "bi-stop" : "bi-play"}"></i></button>
        ${moreMenu(databaseMoreHTML(row))}
      </td>
    </tr>`;
  }, "还没有数据库", true);
}

function databaseMoreHTML(row) {
  const name = esc(row.name);
  return `
    ${row.joined ? "" : `<button type="button" class="btn btn-sm btn-outline-secondary" data-db="${name}" data-act="join"><i class="bi bi-plugin"></i> 接入</button>`}
    <button type="button" class="btn btn-sm btn-outline-secondary" data-db="${name}" data-act="restart"><i class="bi bi-arrow-repeat"></i> 重启</button>
    ${row.managed ? `<button type="button" class="btn btn-sm btn-outline-danger" data-db="${name}" data-act="delete"><i class="bi bi-trash"></i> 删除</button>` : ""}`;
}

function onDatabaseContextMenu(event) {
  const rowEl = event.target.closest("tr.ctx-row");
  if (!rowEl || !rowEl.dataset.db) return;
  const row = ((state.db && state.db.items) || []).find((item) => item.name === rowEl.dataset.db);
  if (!row) return;
  openCtxMenu(event, rowEl, databaseMenuHTML(row), (btn) => onDatabaseClick({ target: btn }));
}

async function joinDatabases() {
  if (!await confirmBox("把已有的 MySQL、MariaDB、PostgreSQL 和 Redis 接入统一网络？不会断开它们原来的网络。")) return;
  try {
    const data = await api("/api/databases/join", { method: "POST", body: {} });
    toast(data.joined ? `已接入 ${data.joined} 个数据库` : "这些数据库已经在统一网络中", "ok");
    pageDatabases();
  } catch (err) { toast(err.message, "err"); }
}

function openCreateDatabase() {
  const engines = (state.db && state.db.engines) || [];
  if (!engines.length) return toast("没有可用的数据库类型", "err");
  const options = engines.map((item) => `<option value="${esc(item.id)}">${esc(item.title)}</option>`).join("");
  openModal(modalTitle("bi-database", "创建数据库"), formShell([
    {
      id: "base",
      icon: "bi-sliders",
      label: "基本",
      help: "容器会加入统一网络 litepanel。本机没有镜像时会先拉取。数据保存在 /opt/litepanel/apps。",
      html: `<label>类型<select id="db-engine">${options}</select></label>
        <label>版本<select id="db-version"></select></label>
        <label>名称<input id="db-name" placeholder="例如 shop" required></label>
        <label>本机端口<input id="db-port" inputmode="numeric"></label>`,
    },
    {
      id: "access",
      icon: "bi-shield-lock",
      label: "访问",
      help: "密码至少 8 位，可用字母、数字、点、下划线和中横线。数据库名可留空。",
      html: `<label class="wide">密码<input id="db-pass" type="password" placeholder="至少 8 位，字母、数字、点、下划线或中横线" required></label>
        <label class="wide" id="db-schema-label">数据库名<input id="db-schema" placeholder="可留空"></label>`,
    },
  ], "db-form"), `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok"><i class="bi bi-plus-lg"></i> 创建</button>`, true);
  bindFormNav("db-form");
  const fill = () => {
    const engine = engines.find((item) => item.id === $("#db-engine").value) || engines[0];
    $("#db-version").innerHTML = engine.versions.map((item) => `<option value="${esc(item.id)}">${esc(item.id)} · ${esc(item.image)}</option>`).join("");
    $("#db-port").value = engine.port;
    $("#db-schema-label").classList.toggle("hidden", !engine.database);
  };
  $("#db-engine").onchange = fill;
  fill();
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), () => submitDatabase());
}

async function submitDatabase() {
  const btn = $("#m-ok");
  btn.disabled = true;
  try {
    const data = await api("/api/databases", {
      method: "POST",
      body: {
        engine: $("#db-engine").value,
        version: $("#db-version").value,
        name: $("#db-name").value.trim(),
        port: Number($("#db-port").value),
        password: $("#db-pass").value,
        database: $("#db-schema") && !$("#db-schema-label").classList.contains("hidden") ? $("#db-schema").value.trim() : "",
      },
    });
    closeModal();
    noteTask(data.task);
    openTaskPanel();
    toast("正在创建数据库", "ok");
  } catch (err) {
    toast(err.message, "err");
    btn.disabled = false;
  }
}

async function onDatabaseClick(event) {
  const btn = event.target.closest("[data-act]");
  if (!btn) return;
  return runBusy(btn, async () => {
    const name = btn.dataset.db;
    const act = btn.dataset.act;
    return withBusyKey(`database:${name}:${act}`, async () => {
      try {
        if (act === "info") return openDatabaseInfo(name);
        if (act === "edit") return openDatabaseEdit(name);
        if (act === "delete") return deleteDatabase(name);
        if (act === "join") {
          await api("/api/databases/" + encodeURIComponent(name) + "/join", { method: "POST", body: {} });
          toast("已接入统一网络", "ok");
          return pageDatabases();
        }
        await api(`/api/databases/${encodeURIComponent(name)}/${act}`, { method: "POST", body: {} });
        toast("操作已提交", "ok");
        pageDatabases();
      } catch (err) { toast(err.message, "err"); }
    });
  });
}

async function openDatabaseEdit(name) {
  let data;
  try { data = await api("/api/databases/" + encodeURIComponent(name)); }
  catch (err) { toast(err.message, "err"); return; }
  const engines = (state.db && state.db.engines) || [];
  const engine = engines.find((item) => item.id === data.engine);
  const versions = engine ? engine.versions : [];
  let options = versions.map((item) => `<option value="${esc(item.id)}">${esc(item.id)} · ${esc(item.image)}</option>`).join("");
  if (!data.version) options = `<option value="current">当前 · ${esc(data.image || "")}</option>` + options;
  const kind = data.engine || "";
  const cpu = data.cpuMillis ? (Number(data.cpuMillis) / 1000).toString() : "";
  const mysqlLike = kind === "mysql" || kind === "mariadb";
  const redis = kind === "redis";
  const pages = [
    {
      id: "base",
      icon: "bi-sliders",
      label: "基本",
      help: "保存会按这些参数重建容器，数据目录和已接入网络保持不变。密码留空表示不修改。",
      html: `<label>类型<input value="${esc(data.title || "")}" readonly></label>
        <label>名称<input value="${esc(data.name || name)}" readonly></label>
        <label>版本<select id="db-version">${options}</select></label>
        <label>数据库名<input value="${esc(data.database || "—")}" readonly></label>
        <label class="wide">密码<input id="db-pass" type="password" value="" placeholder="留空表示不修改"></label>`,
    },
    {
      id: "access",
      icon: "bi-ethernet",
      label: "访问",
      help: "统一网络内始终可用容器名访问。不发布时，宿主机和网关不能直接用本机端口连入。",
      html: `<label>本机发布<select id="db-publish">
          <option value="all">全部网卡（0.0.0.0）</option>
          <option value="local">仅本机（127.0.0.1）</option>
          <option value="off">不发布到宿主机</option>
        </select></label>
        <label id="db-port-label">本机端口<input id="db-port" inputmode="numeric" value="${esc(String(data.hostPort || data.port || ""))}"></label>`,
    },
    {
      id: "runtime",
      icon: "bi-cpu",
      label: "运行",
      help: "内存 / CPU 填 0 或不填表示不限制。",
      html: `<label>重启策略<select id="db-restart">
          <option value="unless-stopped">unless-stopped</option>
          <option value="always">always</option>
          <option value="on-failure">on-failure</option>
          <option value="no">no</option>
        </select></label>
        <label>内存上限（MB）<input id="db-mem" inputmode="numeric" value="${esc(String(data.memoryMB || ""))}" placeholder="0 表示不限制"></label>
        <label>CPU 上限（核）<input id="db-cpu" inputmode="decimal" value="${esc(cpu)}" placeholder="例如 0.5，空表示不限制"></label>`,
    },
  ];
  let tuning = `<label>时区<input id="db-tz" value="${esc(data.timezone || "Asia/Shanghai")}" placeholder="Asia/Shanghai"></label>
    <label>最大连接数<input id="db-maxconn" inputmode="numeric" value="${esc(String(data.maxConnections || ""))}" placeholder="0 表示默认"></label>`;
  if (mysqlLike) {
    tuning += `<label>字符集<select id="db-charset">
      <option value="utf8mb4">utf8mb4</option>
      <option value="utf8">utf8</option>
    </select></label>`;
  }
  if (redis) {
    tuning = `<label>时区<input id="db-tz" value="${esc(data.timezone || "Asia/Shanghai")}" placeholder="Asia/Shanghai"></label>
      <label>maxmemory<input id="db-maxmem" value="${esc(data.maxmemory || "")}" placeholder="例如 256mb"></label>
      <label>淘汰策略<select id="db-policy">
        <option value="">默认</option>
        <option value="noeviction">noeviction</option>
        <option value="allkeys-lru">allkeys-lru</option>
        <option value="volatile-lru">volatile-lru</option>
        <option value="allkeys-lfu">allkeys-lfu</option>
        <option value="volatile-ttl">volatile-ttl</option>
      </select></label>
      <div class="wide checks"><label class="check"><input id="db-aof" type="checkbox" ${data.appendonly ? "checked" : ""}>开启 AOF 持久化</label></div>`;
  }
  pages.push({
    id: "tune",
    icon: "bi-toggles2",
    label: "参数",
    help: redis
      ? "maxmemory 与淘汰策略影响 Redis 内存行为；AOF 可提高持久化可靠性。"
      : "时区、最大连接数等会写入数据库容器配置。",
    html: tuning,
  });
  openModal(modalTitle("bi-pencil", "编辑数据库"), formShell(pages, "db-edit"),
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button>
     <label class="check edit-start"><input type="checkbox" id="db-start" checked>保存后启动</label>
     <button type="button" class="btn btn-success" id="m-ok"><i class="bi bi-check-lg"></i> 保存</button>`, true);
  bindFormNav("db-edit");
  if (data.version) $("#db-version").value = data.version;
  $("#db-restart").value = data.restart || "unless-stopped";
  $("#db-publish").value = data.publishMode || (data.hostPort ? "all" : "off");
  if (mysqlLike && $("#db-charset")) $("#db-charset").value = data.charset === "utf8" ? "utf8" : "utf8mb4";
  if (redis && $("#db-policy") && data.maxmemoryPolicy) $("#db-policy").value = data.maxmemoryPolicy;
  const syncPublish = () => {
    const off = $("#db-publish").value === "off";
    $("#db-port-label").classList.toggle("hidden", off);
  };
  $("#db-publish").onchange = syncPublish;
  syncPublish();
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), () => submitDatabaseEdit(name, kind));
}

async function submitDatabaseEdit(name, kind) {
  const btn = $("#m-ok");
  btn.disabled = true;
  const cpuRaw = ($("#db-cpu")?.value || "").trim();
  const cpuMillis = cpuRaw === "" ? 0 : Math.round(Number(cpuRaw) * 1000);
  const memRaw = ($("#db-mem")?.value || "").trim();
  const body = {
    version: $("#db-version").value,
    port: Number($("#db-port")?.value || 0),
    publishMode: $("#db-publish").value,
    password: $("#db-pass").value,
    restart: $("#db-restart").value,
    memoryMB: memRaw === "" ? 0 : Number(memRaw),
    cpuMillis: Number.isFinite(cpuMillis) ? cpuMillis : 0,
    start: $("#db-start").checked,
    timezone: $("#db-tz") ? $("#db-tz").value.trim() : "",
    maxConnections: Number($("#db-maxconn")?.value || 0),
  };
  if (kind === "mysql" || kind === "mariadb") {
    body.charset = $("#db-charset") ? $("#db-charset").value : "utf8mb4";
  }
  if (kind === "redis") {
    body.maxmemory = $("#db-maxmem") ? $("#db-maxmem").value.trim() : "";
    body.maxmemoryPolicy = $("#db-policy") ? $("#db-policy").value : "";
    body.appendonly = $("#db-aof") ? $("#db-aof").checked : true;
  }
  try {
    const data = await api("/api/databases/" + encodeURIComponent(name), { method: "PUT", body });
    closeModal();
    noteTask(data.task);
    openTaskPanel();
    toast("正在保存数据库", "ok");
  } catch (err) {
    toast(err.message, "err");
    btn.disabled = false;
  }
}

async function openDatabaseInfo(name) {
  let data;
  try { data = await api("/api/databases/" + encodeURIComponent(name)); }
  catch (err) { toast(err.message, "err"); return; }
  const rows = [
    ["类型", data.title], ["镜像", data.image], ["统一网络", data.network],
    ["内网地址", data.address || "未接入"], ["本机地址", data.hostAddress || "—"],
    ["用户", data.user || "—"], ["数据库", data.database || "—"], ["密码", data.password || "未能读取"],
  ];
  openModal(modalTitle("bi-info-circle", "连接信息 · " + name, "同一网络中的容器使用内网地址。本机端口只供宿主机或网关访问。"), `<dl class="detail">${rows.map(([k, v]) => `<div><dt>${esc(k)}</dt><dd>${esc(v)}</dd></div>`).join("")}</dl>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">关闭</button>`);
  $("#m-cancel").onclick = closeModal;
}

function deleteDatabase(name) {
  openModal("删除数据库", `<p>删除容器 ${esc(name)}。数据目录默认保留。</p>
    <label class="check"><input type="checkbox" id="db-drop">同时删除数据目录</label>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-outline-danger" id="m-ok">删除</button>`);
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    const drop = $("#db-drop").checked ? "?data=1" : "";
    try {
      await api("/api/databases/" + encodeURIComponent(name) + drop, { method: "DELETE" });
      closeModal();
      toast("已删除", "ok");
      pageDatabases();
    } catch (err) { toast(err.message, "err"); }
  });
}

function backupIncludes(m) {
  const inc = (m && m.includes) || {};
  const parts = [];
  if (inc.gateway || inc.openresty) parts.push("网关");
  if ((inc.databases || []).length) parts.push(`数据库 ${inc.databases.length}`);
  if ((inc.containers || []).length) parts.push(`容器 ${inc.containers.length}`);
  if ((inc.networks || []).length) parts.push(`网络 ${inc.networks.length}`);
  if ((inc.compose || []).length) parts.push(`Compose ${inc.compose.length}`);
  if ((inc.volumes || []).length) parts.push(`命名卷 ${inc.volumes.length}`);
  if (inc.acme) parts.push("证书");
  return parts.join(" · ") || "—";
}

async function pageBackup() {
  let data = { items: [], dir: "" };
  try { data = await api("/api/backups"); }
  catch (err) { $("#content").innerHTML = banner(err.message); return; }
  const items = data.items || [];
  state.rows = items;
  $("#content").innerHTML = `<div class="toolbar">
    ${pageHelp(`备份可包含网关、数据库（Redis 仅配置）、独立容器与 bind、网络、Compose，以及勾选的命名卷数据。右键可下载、恢复或删除。不包含面板账号与 JWT、镜像层。目录：${data.dir || ""}`)}
    <span class="spacer"></span>
    <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="reload" title="刷新" aria-label="刷新"><i class="bi bi-arrow-clockwise"></i></button>
    <button type="button" class="btn btn-sm btn-outline-secondary btn-icon" id="upload-backup" title="上传备份" aria-label="上传备份"><i class="bi bi-upload"></i></button>
    <button type="button" class="btn btn-sm btn-success btn-icon" id="create-backup" title="创建备份" aria-label="创建备份"><i class="bi bi-plus-lg"></i></button>
  </div>
  <div class="table-wrap"><table class="table table-hover table-sm mb-0" id="backup-table"><thead><tr>
    <th>备份</th><th>时间</th><th>大小</th><th>内容</th><th></th>
  </tr></thead><tbody id="backup-body">${
    items.length ? items.map((row) => `<tr class="ctx-row" data-id="${esc(row.id)}">
      <td><strong>${esc(row.id)}</strong><div class="sub">v${esc((row.manifest && row.manifest.panelVersion) || "—")}</div></td>
      <td>${esc(fmtTime(row.createdAt))}</td>
      <td>${esc(fmtBytes(row.sizeBytes))}</td>
      <td class="sub">${esc(backupIncludes(row.manifest))}</td>
      <td class="ops">${moreMenu(backupMenuHTML(row.id))}</td>
    </tr>`).join("") : emptyCell(5, "还没有备份", "bi-archive")
  }</tbody></table></div>`;
  $("#reload").onclick = pageBackup;
  bindBusy($("#create-backup"), () => openCreateBackup());
  bindBusy($("#upload-backup"), () => openBackupUploadModal());
  $("#backup-body").onclick = onBackupClick;
  $("#backup-table").oncontextmenu = onBackupContextMenu;
  hideCtxMenu();
}

function backupMenuHTML(id) {
  const eid = esc(id);
  return `
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="down" data-id="${eid}"><i class="bi bi-download"></i> 下载</button>
    <button type="button" class="btn btn-sm btn-outline-secondary" data-act="restore" data-id="${eid}"><i class="bi bi-arrow-counterclockwise"></i> 恢复</button>
    <button type="button" class="btn btn-sm btn-outline-danger" data-act="del" data-id="${eid}"><i class="bi bi-trash"></i> 删除</button>`;
}

function onBackupContextMenu(event) {
  const rowEl = event.target.closest("tr.ctx-row");
  if (!rowEl || !rowEl.dataset.id) return;
  openCtxMenu(event, rowEl, backupMenuHTML(rowEl.dataset.id), (btn) => onBackupClick({ target: btn }));
}

async function onBackupClick(event) {
  const btn = event.target.closest("button[data-act]");
  if (!btn) return;
  const id = btn.dataset.id;
  const act = btn.dataset.act;
  return runBusy(btn, () => {
    if (act === "down") return downloadBackup(id);
    if (act === "del") return deleteBackup(id);
    if (act === "restore") return restoreBackup(id);
  });
}

function openCreateBackup() {
  openModal(modalTitle("bi-archive", "创建备份", "备份在后台进行。命名卷按挂载点打包，体积可能较大。"), `<div class="form">
    <div class="alert alert-warning py-2 mb-0" id="bk-warn" role="alert">勾选数据库后，MySQL 等容器会先停止再启动，已有连接会中断。请确认这段时间不影响业务后再开始。Redis 只备份配置，不会停止。</div>
    <label class="check" id="bk-ack-row"><input type="checkbox" id="bk-ack">我已确认当前可以短暂中断数据库，不影响业务</label>
    <label class="check"><input type="checkbox" id="bk-gw" checked>网关 / 站点 / OpenResty / 证书</label>
    <label class="check"><input type="checkbox" id="bk-db" checked>数据库（含 Redis 配置，不含 Redis 数据）</label>
    <label class="check"><input type="checkbox" id="bk-ct" checked>独立容器与本地挂载</label>
    <label class="check"><input type="checkbox" id="bk-vol" checked>命名卷数据</label>
    <label class="check"><input type="checkbox" id="bk-net" checked>自定义网络</label>
    <label class="check"><input type="checkbox" id="bk-cp" checked>Compose 项目</label>
  </div>`,
    `<button type="button" class="btn btn-outline-secondary" id="m-cancel">取消</button><button type="button" class="btn btn-success" id="m-ok">开始备份</button>`);
  const syncBackupWarn = () => {
    const db = $("#bk-db").checked;
    $("#bk-warn").classList.toggle("hidden", !db);
    $("#bk-ack-row").classList.toggle("hidden", !db);
    if (!db) $("#bk-ack").checked = false;
    $("#m-ok").disabled = db && !$("#bk-ack").checked;
  };
  $("#bk-db").addEventListener("change", syncBackupWarn);
  $("#bk-ack").addEventListener("change", syncBackupWarn);
  syncBackupWarn();
  $("#m-cancel").onclick = closeModal;
  bindBusy($("#m-ok"), async () => {
    if ($("#bk-db").checked && !$("#bk-ack").checked) {
      toast("请先确认当前可以短暂中断数据库", "err");
      return;
    }
    try {
      const data = await api("/api/backups", {
        method: "POST",
        body: {
          gateway: $("#bk-gw").checked,
          databases: $("#bk-db").checked,
          containers: $("#bk-ct").checked,
          volumes: $("#bk-vol").checked,
          networks: $("#bk-net").checked,
          compose: $("#bk-cp").checked,
        },
      });
      closeModal();
      noteTask(data.task);
      openTaskPanel();
      toast("正在创建备份", "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

async function downloadBackup(id) {
  return withBusyKey(`backup:down:${id}`, async () => {
    try {
      const data = await api("/api/backups/" + encodeURIComponent(id) + "/download", { method: "POST" });
      const link = document.createElement("a");
      link.href = data.url;
      document.body.appendChild(link);
      link.click();
      link.remove();
      toast("已开始下载 " + (data.name || id), "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

async function deleteBackup(id) {
  return withBusyKey(`backup:del:${id}`, async () => {
    if (!await confirmBox(`删除备份 ${id}？`)) return;
    try {
      await api("/api/backups/" + encodeURIComponent(id), { method: "DELETE" });
      toast("已删除", "ok");
      pageBackup();
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

async function restoreBackup(id) {
  return withBusyKey(`backup:restore:${id}`, async () => {
    if (!await confirmBox(`用备份 ${id} 恢复到本机？同名容器、站点与数据目录会被替换。不含 Redis 数据、镜像层与面板登录凭据。请确认当前环境可覆盖。`)) return;
    try {
      const data = await api("/api/backups/" + encodeURIComponent(id) + "/restore", { method: "POST" });
      noteTask(data.task);
      openTaskPanel();
      toast("正在恢复备份", "ok");
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

const routes = {
  overview: pageOverview,
  containers: pageContainers,
  images: pageImages,
  networks: pageNetworks,
  volumes: pageVolumes,
  compose: pageCompose,
  databases: pageDatabases,
  files: pageFiles,
  gateway: pageGateway,
  backup: pageBackup,
};

function route() {
  if (state.procOpen) closeModal();
  disposeComposeEditor();
  const page = (location.hash || "#/overview").replace("#/", "") || "overview";
  state.page = routes[page] ? page : "overview";
  $("#title").innerHTML = pageTitle(state.page);
  document.title = titles[state.page] + " · " + panelName();
  document.querySelectorAll("#nav button").forEach((btn) => btn.classList.toggle("active", btn.dataset.page === state.page));
  clearInterval(state.timer);
  state.containersFp = "";
  $("#content").innerHTML = `<p class="hint">加载中…</p>`;
  routes[state.page](false);
  if (state.page === "overview") arm(pageOverview, 10000);
  if (state.page === "containers") arm(pageContainers, 10000);
}

$("#login-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const data = new FormData(event.target);
  $("#login-error").textContent = "";
  try {
    const res = await api("/api/login", {
      method: "POST",
      body: { username: data.get("username"), password: data.get("password") },
    });
    state.token = res.token;
    state.user = res.username;
    localStorage.setItem("panel_token", res.token);
    localStorage.setItem("panel_user", res.username);
    showApp();
    if (!location.hash) location.hash = "#/overview";
    route();
    watchDocker();
  } catch (err) {
    $("#login-error").textContent = err.message;
  }
});

$("#logout").onclick = () => { closeSettingsPanel(); clearSession(); showLogin(); };
bindBusy($("#pwd-btn"), () => openPassword());
bindBusy($("#panel-name-btn"), () => openPanelName());
$("#settings-btn").onclick = (event) => {
  event.stopPropagation();
  toggleSettingsPanel();
};
$("#modal-x").onclick = closeModal;
document.addEventListener("visibilitychange", () => {
  if (!pageVisible() || !state.token) return;
  if (state.page === "overview") pageOverview(true);
  if (state.page === "containers") pageContainers(true);
  if (state.procOpen) loadProcesses();
});
document.addEventListener("keydown", (event) => {
  if (event.key !== "Escape") return;
  if ($("#ctx-menu")) { hideCtxMenu(); return; }
  if (!$("#modal").classList.contains("hidden")) { closeModal(); return; }
  closeSettingsPanel();
  closeTaskPanel();
});
$("#tasks-btn").onclick = () => {
  closeSettingsPanel();
  $("#task-panel").classList.toggle("hidden");
  if (!$("#task-panel").classList.contains("hidden")) renderTasks();
};
document.addEventListener("click", (event) => {
  if (!event.target.closest("#ctx-menu")) hideCtxMenu();
  // 菜单本体是 fixed，不在 details 内部命中区域外；点菜单项时不要误关
  const onMoreMenu = event.target.closest(".more-menu");
  document.querySelectorAll("details.more[open]").forEach((item) => {
    if (item.contains(event.target)) return;
    if (onMoreMenu && item.querySelector(".more-menu") === onMoreMenu) return;
    item.removeAttribute("open");
  });
  if (!event.target.closest(".settings-anchor")) closeSettingsPanel();
  if (event.target.closest(".task-anchor")) return;
  closeTaskPanel();
});
function placeMore(el) {
  const menu = el.querySelector(".more-menu");
  const summary = el.querySelector("summary");
  if (!menu || !summary) return;
  const box = summary.getBoundingClientRect();
  const width = Math.max(menu.offsetWidth, 132);
  let left = box.right - width;
  if (left < 8) left = 8;
  if (left + width > window.innerWidth - 8) left = window.innerWidth - 8 - width;
  let top = box.bottom + 4;
  const height = menu.offsetHeight || 160;
  if (top + height > window.innerHeight - 8) top = Math.max(8, box.top - height - 4);
  menu.style.left = `${left}px`;
  menu.style.top = `${top}px`;
}

document.addEventListener("toggle", (event) => {
  const el = event.target;
  if (!el.classList || !el.classList.contains("more") || !el.open) return;
  document.querySelectorAll("details.more[open]").forEach((item) => {
    if (item !== el) item.removeAttribute("open");
  });
  // 等 summary 点击完成后再定位，避免刚打开就被后续布局/滚动打乱
  requestAnimationFrame(() => {
    if (el.open) placeMore(el);
  });
}, true);
document.addEventListener("scroll", (event) => {
  if (event.target && event.target.closest && event.target.closest(".more-menu, #ctx-menu")) return;
  hideCtxMenu();
  // 列表滚动时只重新定位，避免滚轮轻微滑动就关掉更多菜单
  const open = [...document.querySelectorAll("details.more[open]")];
  if (!open.length) return;
  open.forEach((item) => {
    const summary = item.querySelector("summary");
    if (!summary) {
      item.removeAttribute("open");
      return;
    }
    const box = summary.getBoundingClientRect();
    if (box.bottom < 0 || box.top > window.innerHeight) {
      item.removeAttribute("open");
      return;
    }
    placeMore(item);
  });
}, true);
$("#nav").onclick = (event) => {
  const btn = event.target.closest("[data-page]");
  if (!btn) return;
  location.hash = "#/" + btn.dataset.page;
};
window.addEventListener("hashchange", () => { if (state.token) route(); });

fetch("/api/health").then((res) => res.json()).then((data) => {
  if (data.version) setPanelVersionText(data.version);
  if (data.name) applyPanelName(data.name);
  paintPanelUpdate(state.panelUpdate || null);
}).catch(() => {
  paintPanelUpdate(state.panelUpdate || null);
});

(async function boot() {
  if (!state.token) { showLogin(); return; }
  try {
    const me = await api("/api/me");
    state.user = me.username;
    if (me.name) applyPanelName(me.name);
    showApp();
    route();
    watchDocker();
    if (me.mustChangePassword) {
      toast("当前仍是初始密码，请尽快修改", "err");
    }
  } catch {
    showLogin();
  }
})();

bindHelpTips();
