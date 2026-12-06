/* QClip — 真实前端
 *
 * 设计来自 docs/prd.md 与 prototype/：三栏（导航 / 列表 / 检查器）、
 * 时间线分组与剩余寿命、登录与邀请分离、管理四页、审计。
 * 这一层只做展示与请求编排，权限与业务规则都在服务端。
 */
(function () {
  "use strict";

  const $ = (id) => document.getElementById(id);
  const CSRF = { "X-Ctx-Csrf": "1" };
  const H = 3600e3, D = 24 * H;

  // ---------------- 主题 ----------------
  //
  // theme.js 已经在样式表之前把保存的主题挂到 <html data-theme> 上；
  // 这里负责同步两个下拉框、logo、favicon 和 meta theme-color。
  const THEME_KEY = "qclip.theme";
  const THEMES = ["q", "minimal", "dark"];
  const THEME_COLORS = { q: "#7c6bff", minimal: "#f7f7f5", dark: "#14121b" };

  function logoForTheme(theme) {
    return theme === "minimal" ? "/logo-minimal.svg" : "/logo.svg";
  }

  // 行内小图标用同一套 Lucide sprite，避免 emoji 在不同系统上长得不一样。
  function lucideIcon(name, className) {
    return `<svg class="${className}" viewBox="0 0 24 24" aria-hidden="true"><use href="#i-${name}"/></svg>`;
  }

  function kindIcon(kind) {
    const allowed = ["text", "link", "file", "image", "note"];
    const key = allowed.includes(kind) ? kind : "text";
    return lucideIcon("kind-" + key, "kind-ico");
  }

  function currentTheme() {
    const theme = document.documentElement.getAttribute("data-theme");
    return THEMES.includes(theme) ? theme : "q";
  }

  function applyTheme(theme, persist = true) {
    if (!THEMES.includes(theme)) theme = "q";
    document.documentElement.setAttribute("data-theme", theme);
    if (persist) {
      try { localStorage.setItem(THEME_KEY, theme); } catch (e) { /* 忽略 */ }
    }
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute("content", THEME_COLORS[theme]);
    const logo = logoForTheme(theme);
    for (const id of ["favicon", "appleIcon"]) {
      const el = document.getElementById(id);
      if (el) el.setAttribute("href", logo);
    }
    document.querySelectorAll("img[data-logo]").forEach((img) => {
      if (img.getAttribute("src") !== logo) img.setAttribute("src", logo);
    });
    document.querySelectorAll("#themeSelect, #themeSelectFloating").forEach((sel) => {
      sel.value = theme;
    });
  }

  function initTheme() {
    applyTheme(currentTheme(), false);
    document.querySelectorAll("#themeSelect, #themeSelectFloating").forEach((sel) => {
      sel.addEventListener("change", () => applyTheme(sel.value));
    });
  }

  const state = {
    authed: false,
    view: "timeline",
    adminTab: "overview",
    query: "",
    items: [],
    hits: null,          // 搜索命中的 hits（含 snippet）
    shared: [],
    selected: null,      // { kind: "item" | "shared", id }
    settings: null,
    stats: null,
    devices: [],
    members: [],
    invites: [],
    storage: null,
    audit: [],
    auditFilter: "all",
    shareTargets: [],
    agents: null,        // 接入 Agent 的目录与检测结果
    agentOS: detectOS(),
    agentBase: "",       // Agent 访问 QClip 的地址（可在页面上改）
    agentMode: (detectOS() === "darwin" && !isIPadLike()) ? "app" : "bridge", // app | bridge | direct
    deviceCode: null, // /device 登录页的设备码；null 表示不在设备登录流程
    loading: false,
    inviteToken: "",
  };

  // ---------------- 基础 ----------------

  async function api(path, opts = {}) {
    const res = await fetch(path, {
      ...opts,
      credentials: "same-origin",
      headers: {
        "Content-Type": "application/json",
        ...CSRF,
        ...(opts.headers || {}),
      },
    });
    if (res.status === 401) {
      showLogin("登录已失效，请重新登录。");
      throw new Error("需要登录");
    }
    if (!res.ok) {
      const data = await res.json().catch(() => ({}));
      throw new Error(data.error || "HTTP " + res.status);
    }
    return res;
  }

  async function apiJSON(path, opts) {
    const res = await api(path, opts);
    return res.status === 204 ? null : res.json();
  }

  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"]/g, (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
  }

  // textarea 是 RCDATA：只需要转义 & < >，引号原样保留成 JSON。
  function escText(s) {
    return String(s == null ? "" : s).replace(/[&<>]/g, (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;" }[c]));
  }

  const pad2 = (n) => String(n).padStart(2, "0");
  function clock(iso) {
    const d = new Date(iso);
    return pad2(d.getHours()) + ":" + pad2(d.getMinutes());
  }
  function dayLabel(iso) {
    const d = new Date(iso), n = new Date();
    const same = (a, b) => a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
    if (same(d, n)) return "今天";
    const y = new Date(n); y.setDate(n.getDate() - 1);
    if (same(d, y)) return "昨天";
    if (n - d < 7 * D) return "本周";
    return "更早";
  }
  function size(n) {
    if (n < 1024) return n + " B";
    if (n < 1024 * 1024) return (n / 1024).toFixed(0) + " KB";
    return (n / 1024 / 1024).toFixed(1) + " MB";
  }
  function relTime(iso) {
    const diff = Date.now() - new Date(iso).getTime();
    if (diff < H) return Math.max(1, Math.round(diff / 60e3)) + " 分钟前";
    if (diff < D) return Math.round(diff / H) + " 小时前";
    return Math.round(diff / D) + " 天前";
  }
  function expiry(item) {
    if (!item.expires_at) return { text: "永久", cls: "accent", ratio: 1, color: "var(--accent)" };
    const left = new Date(item.expires_at).getTime() - Date.now();
    if (left <= 0) return { text: "即将清理", cls: "decay", ratio: 0, color: "var(--decay)" };
    const ratio = Math.max(0.02, Math.min(1, left / (7 * D)));
    if (left < 24 * H) {
      return { text: Math.max(1, Math.round(left / H)) + " 小时后遗忘", cls: "decay", ratio, color: "var(--decay)" };
    }
    return {
      text: Math.round(left / D) + " 天后遗忘",
      cls: "",
      ratio,
      color: ratio > 0.5 ? "var(--accent)" : "var(--amber)",
    };
  }

  // ---------------- 预览类型 ----------------

  const VIDEO_EXT = /\.(mp4|m4v|mov|webm|ogv|avi|mkv)$/i;
  const AUDIO_EXT = /\.(mp3|m4a|aac|wav|flac|oga|opus|ogg|aiff?)$/i;
  const IMAGE_EXT = /\.(png|jpe?g|gif|webp|avif|heic|heif|svg|bmp|tiff?)$/i;

  function contentURL(item) {
    return "/v1/items/" + encodeURIComponent(item.id) + "/content";
  }

  /// 预览方式优先看 MIME：文件类条目（kind=file）也可能是视频/音频/图片。
  /// MIME 不可靠时（老的 octet-stream 数据）再按扩展名兜底。
  function previewKind(item) {
    const mime = String(item.mime || "").toLowerCase().split(";")[0].trim();
    if (mime.startsWith("image/")) return "image";
    if (mime.startsWith("video/")) return "video";
    if (mime.startsWith("audio/")) return "audio";
    if (item.kind === "image") return "image";

    const name = String(item.title || "");
    if (VIDEO_EXT.test(name)) return "video";
    if (AUDIO_EXT.test(name)) return "audio";
    if (IMAGE_EXT.test(name)) return "image";

    if (/^(text\/|application\/(json|xml|x-ndjson))/.test(mime)) return "text";
    if (item.kind === "text" || item.kind === "link" || item.kind === "note") return "text";
    return "file";
  }

  let toastTimer = null;
  function toast(text, actionLabel, action, ms) {
    const box = $("toast"), btn = $("toastAction");
    $("toastText").textContent = text;
    if (actionLabel) {
      btn.textContent = actionLabel;
      btn.classList.remove("hidden");
      btn.onclick = () => { action && action(); box.classList.remove("show"); };
    } else {
      btn.classList.add("hidden");
    }
    box.classList.add("show");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => box.classList.remove("show"), ms || (actionLabel ? 6000 : 2200));
  }

  // ---------------- 弹层 ----------------

  function openDialog(html, mount, opts) {
    $("dialog").innerHTML = html;
    $("dialog").classList.toggle("wide", !!(opts && opts.wide));
    $("overlay").classList.remove("hidden");
    mount && mount($("dialog"));
    enhancePasswordFields();
  }
  function closeDialog() {
    $("overlay").classList.add("hidden");
    $("dialog").innerHTML = "";
    $("dialog").classList.remove("wide");
  }

  // ---------------- 密码可见性 ----------------

  const EYE_OPEN = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M2 12s3.6-6.5 10-6.5S22 12 22 12s-3.6 6.5-10 6.5S2 12 2 12Z"/><circle cx="12" cy="12" r="2.6"/></svg>';
  const EYE_OFF = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 3l18 18"/><path d="M10.6 6.1A10.9 10.9 0 0 1 12 6c6.4 0 10 6 10 6a17 17 0 0 1-3.2 3.8"/><path d="M6.3 7.8A16.7 16.7 0 0 0 2 12s3.6 6 10 6a10.7 10.7 0 0 0 4.2-.8"/><path d="M9.9 9.9a3 3 0 0 0 4.2 4.2"/></svg>';

  // 给页面上每个密码框挂一个"小眼睛"。
  // 统一在这里做，新增表单就不用重复写开关逻辑。
  function enhancePasswordFields() {
    document.querySelectorAll('input[type="password"]').forEach((input) => {
      if (input.dataset.eye === "1") return;
      input.dataset.eye = "1";

      const wrap = document.createElement("span");
      wrap.className = "eye-wrap";
      input.parentNode.insertBefore(wrap, input);
      wrap.appendChild(input);

      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "eye-btn";
      btn.setAttribute("aria-label", "显示密码");
      btn.setAttribute("title", "显示密码");
      btn.innerHTML = EYE_OPEN;
      btn.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        const hidden = input.type === "password";
        input.type = hidden ? "text" : "password";
        btn.innerHTML = hidden ? EYE_OFF : EYE_OPEN;
        btn.classList.toggle("on", hidden);
        btn.setAttribute("aria-label", hidden ? "隐藏密码" : "显示密码");
        btn.setAttribute("title", hidden ? "隐藏密码" : "显示密码");
        input.focus();
      });
      wrap.appendChild(btn);
    });
  }

  // ---------------- 登录 / 邀请 ----------------

  function showSetup(note) {
    setVisible("login", false);
    setVisible("invite", false);
    setVisible("device", false);
    setVisible("app", false);
    setVisible("setup", true);
    const err = $("setupError");
    if (err) err.textContent = note || "";
    setTimeout(() => $("setupHandle").focus(), 60);
  }

  function setVisible(id, visible) {
    const el = $(id);
    if (!el) return;
    el.hidden = !visible;
    el.classList.toggle("hidden", !visible);
  }

  function normalizeDeviceCode(input) {
    return String(input || "").toUpperCase().replace(/[^A-Z0-9]/g, "").slice(0, 8);
  }

  function formatDeviceCode(code) {
    const c = normalizeDeviceCode(code);
    return c.length === 8 ? c.slice(0, 4) + "-" + c.slice(4) : c;
  }

  function showDeviceApproval() {
    state.authed = true;
    setVisible("login", false);
    setVisible("setup", false);
    setVisible("invite", false);
    setVisible("app", false);
    setVisible("device", true);

    const input = $("deviceCodeInput");
    const btn = $("deviceApproveBtn");
    input.disabled = false;
    input.value = formatDeviceCode(state.deviceCode || "");
    btn.disabled = false;
    btn.textContent = "批准接入";
    $("deviceError").textContent = "";
    $("deviceHint").textContent = "批准后回到 QClip.app；如果不是你发起的，直接关闭此页面。";
    btn.onclick = approveDevice;
    input.onkeydown = (e) => { if (e.key === "Enter") approveDevice(); };
    setTimeout(() => input.focus(), 60);
  }

  async function approveDevice() {
    const input = $("deviceCodeInput");
    const btn = $("deviceApproveBtn");
    const code = normalizeDeviceCode(input.value);
    if (code.length !== 8) {
      $("deviceError").textContent = "请输入 App 上显示的 8 位设备码";
      return;
    }
    btn.disabled = true;
    btn.textContent = "批准中…";
    $("deviceError").textContent = "";
    try {
      await apiJSON("/v1/device/approve", {
        method: "POST",
        body: JSON.stringify({ user_code: code }),
      });
      state.deviceCode = null;
      history.replaceState({}, "", "/");
      input.disabled = true;
      btn.disabled = false;
      btn.textContent = "进入时间线";
      btn.onclick = () => enterApp();
      $("deviceHint").textContent = "已批准。可以回到 QClip.app，它会自动完成登录。";
    } catch (err) {
      btn.disabled = false;
      btn.textContent = "批准接入";
      $("deviceError").textContent = err.message;
    }
  }

  function showLogin(message) {
    state.authed = false;
    state.inviteToken = "";
    state.selected = null;
    setVisible("app", false);
    setVisible("invite", false);
    setVisible("device", false);
    setVisible("setup", false);
    setVisible("login", true);
    setInspectorOpen(false);
    const err = $("loginError");
    if (err) err.textContent = message || "";
    setTimeout(() => $("password").focus(), 60);
  }

  function enterApp() {
    state.authed = true;
    localStorage.setItem("ctx.hadSession", "1");
    setVisible("login", false);
    setVisible("invite", false);
    setVisible("setup", false);
    setVisible("app", true);

    // 从 /device?code=... 进来时，登录/初始化完成后直接回到设备确认页。
    if (state.deviceCode !== null) {
      showDeviceApproval();
      return;
    }

    switchView("timeline");
    loadSettings();
  }

  async function boot() {
    const m = location.pathname.match(/^\/invite\/(.+)$/);
    if (m) return showInvite(decodeURIComponent(m[1]));

    if (location.pathname === "/device" || location.pathname === "/device/") {
      state.deviceCode = normalizeDeviceCode(new URLSearchParams(location.search).get("code") || "");
    }

    // 顺序很重要：**先确认会话**。已登录的用户不该因为一次初始化状态查询
    // （服务端重启、缓存、甚至数据被重置）被踢回"创建管理员"页面。
    try {
      const res = await fetch("/v1/auth/session", { credentials: "same-origin" });
      if (res.ok) return enterApp();
    } catch (e) { /* 没有会话，继续往下走 */ }

    // 没有会话时才需要判断：是初始化，还是普通登录。
    try {
      const st = await fetch("/v1/setup/status?t=" + Date.now(), {
        credentials: "same-origin",
        cache: "no-store",
      }).then((r) => r.json());
      if (st.needs_setup) {
        // HttpOnly cookie 在 JS 里读不到，所以用 localStorage 记录"这台设备登录过"。
        // 登录过却又被要求初始化 = 数据被重置了，必须明确告诉用户，而不是假装首次使用。
        const hadSession = localStorage.getItem("ctx.hadSession") === "1";
        return showSetup(hadSession
          ? "这台实例里当前没有任何账号（可能刚被重置过），请重新创建管理员。"
          : "");
      }
    } catch (e) { /* 忽略，按登录页处理 */ }

    showLogin(state.deviceCode !== null ? "登录后确认设备接入" : "");
  }

  $("setupForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const btn = $("setupBtn"), err = $("setupError");
    const handle = $("setupHandle").value.trim();
    const password = $("setupPassword").value;
    const confirm = $("setupConfirm").value;
    err.textContent = "";
    if (password !== confirm) { err.textContent = "两次输入的密码不一致"; return; }
    if (password.length < 8) { err.textContent = "密码至少 8 位"; return; }

    btn.disabled = true;
    btn.textContent = "创建中…";
    try {
      const res = await fetch("/v1/setup", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", ...CSRF },
        body: JSON.stringify({ handle, password }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) { err.textContent = data.error || "创建失败"; return; }
      enterApp();
    } catch (e2) {
      err.textContent = "连不上服务器：" + e2.message;
    } finally {
      btn.disabled = false;
      btn.textContent = "创建并进入";
    }
  });

  async function showInvite(token) {
    state.inviteToken = token;
    setVisible("login", false);
    setVisible("app", false);
    setVisible("device", false);
    setVisible("setup", false);
    setVisible("invite", true);
    $("inviteError").textContent = "";
    try {
      const res = await fetch("/v1/invite/" + encodeURIComponent(token));
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        $("inviteError").textContent = data.error || "邀请无效或已过期";
        $("inviteBtn").disabled = true;
        return;
      }
      $("inviterName").textContent = data.inviter;
      setTimeout(() => $("inviteHandle").focus(), 60);
    } catch (e) {
      $("inviteError").textContent = "连不上服务器：" + e.message;
    }
  }

  $("loginForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const btn = $("loginBtn"), err = $("loginError");
    const handle = $("handle").value.trim();
    const password = $("password").value;
    err.textContent = "";
    if (!handle || !password) { err.textContent = "账号和密码都要填"; return; }

    btn.disabled = true;
    btn.textContent = "登录中…";
    try {
      const res = await fetch("/v1/auth/login", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", ...CSRF },
        body: JSON.stringify({ handle, password }),
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        err.textContent = data.error || "登录失败";
        return;
      }
      $("password").value = "";
      localStorage.setItem("ctx.handle", handle);
      enterApp();
    } catch (e2) {
      err.textContent = "连不上服务器：" + e2.message;
    } finally {
      btn.disabled = false;
      btn.textContent = "登录";
    }
  });

  $("inviteForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const btn = $("inviteBtn"), err = $("inviteError");
    err.textContent = "";
    btn.disabled = true;
    btn.textContent = "创建中…";
    try {
      const res = await fetch("/v1/invite/" + encodeURIComponent(state.inviteToken), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", ...CSRF },
        body: JSON.stringify({
          handle: $("inviteHandle").value.trim(),
          password: $("invitePassword").value,
        }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) { err.textContent = data.error || "接受失败"; return; }
      enterApp();
    } catch (e2) {
      err.textContent = "连不上服务器：" + e2.message;
    } finally {
      btn.disabled = false;
      btn.textContent = "接受邀请并登录";
    }
  });

  $("logoutBtn").addEventListener("click", async () => {
    try {
      await fetch("/v1/auth/logout", { method: "POST", credentials: "same-origin", headers: CSRF });
    } catch (e) { /* 忽略 */ }
    // 主动退出：清掉标记，避免下次打开时误报"数据被重置"。
    localStorage.removeItem("ctx.hadSession");
    showLogin();
  });

  // ---------------- 视图切换 ----------------

  $("rail").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-view]");
    if (btn) switchView(btn.dataset.view);
  });

  function switchView(view) {
    state.view = view;
    state.selected = null;
    // 切到别的菜单时先把右侧检查器收起来；选中条目后会再次展开。
    setInspectorOpen(false);
    document.querySelectorAll("#rail button").forEach((b) =>
      b.classList.toggle("on", b.dataset.view === view));
    render();
    if (view === "timeline") loadTimeline();
    if (view === "shared") loadShared();
    if (view === "agents") loadAgents();
    if (view === "admin") loadAdmin();
    if (view === "audit") loadAudit();
  }

  $("search").addEventListener("input", (e) => {
    state.query = e.target.value.trim();
    clearTimeout(window.__searchTimer);
    window.__searchTimer = setTimeout(() => {
      if (state.view !== "timeline") switchView("timeline");
      else loadTimeline();
    }, 220);
  });

  // 接入页的访问地址：输入时先记在 state 里，避免重新渲染丢内容。
  document.addEventListener("input", (e) => {
    if (e.target && e.target.id === "agentBase") {
      state.agentBase = e.target.value.trim();
    }
  });

  // ---------------- 数据 ----------------

  async function loadSettings() {
    try {
      state.settings = await apiJSON("/v1/settings");
      $("whoami").textContent = state.settings.handle;
      $("avatar").textContent = (state.settings.handle || "?")[0].toUpperCase();
    } catch (e) { /* 忽略 */ }
  }

  async function loadTimeline() {
    state.loading = true;
    render();
    try {
      if (state.query) {
        const data = await apiJSON("/v1/search?q=" + encodeURIComponent(state.query) + "&limit=30");
        state.hits = data.hits || [];
        state.items = state.hits.map((h) => h.item);
      } else {
        const data = await apiJSON("/v1/items?limit=60");
        state.hits = null;
        state.items = data.items || [];
      }
    } catch (e) {
      state.items = [];
      toast("读取失败：" + e.message);
    } finally {
      state.loading = false;
      render();
    }
  }

  async function loadShared() {
    try {
      const data = await apiJSON("/v1/shared");
      state.shared = data.shared || [];
    } catch (e) {
      state.shared = [];
      toast("读取失败：" + e.message);
    }
    render();
  }

  async function loadAdmin() {
    try {
      const tasks = [
        apiJSON("/v1/stats").then((d) => { state.stats = d; }),
        apiJSON("/v1/settings").then((d) => { state.settings = d; }),
        apiJSON("/v1/devices").then((d) => { state.devices = d.devices || []; }),
      ];
      if (state.settings?.is_owner !== false) {
        tasks.push(apiJSON("/v1/tenants").then((d) => { state.members = d.members || []; }).catch(() => {}));
        tasks.push(apiJSON("/v1/invites").then((d) => { state.invites = d.invites || []; }).catch(() => {}));
        tasks.push(apiJSON("/v1/storage-config").then((d) => { state.storage = d; }).catch(() => {}));
      }
      await Promise.all(tasks);
    } catch (e) {
      toast("读取管理数据失败：" + e.message);
    }
    render();
  }

  async function loadAudit() {
    try {
      const data = await apiJSON("/v1/audit?limit=100");
      state.audit = data.events || [];
    } catch (e) {
      state.audit = [];
      toast("读取失败：" + e.message);
    }
    render();
  }

  // ---------------- 渲染 ----------------

  function render() {
    if (!state.authed) return;
    const expiring = state.items.filter((i) => i.expires_at && new Date(i.expires_at) - Date.now() < 24 * H).length;
    $("railExpiring").textContent = expiring ? "即将遗忘 " + expiring + " 条" : "暂无即将遗忘";
    $("railFoot").style.color = expiring ? "var(--decay)" : "var(--ink-3)";

    if (state.view === "timeline") renderTimeline();
    if (state.view === "shared") renderShared();
    if (state.view === "agents") renderAgents();
    if (state.view === "admin") renderAdmin();
    if (state.view === "audit") renderAudit();
    renderInspector();
    enhancePasswordFields();
  }

  function sectionHead(title, count, warn) {
    return `<div class="section-head${warn ? " warn" : ""}"><span class="t">${esc(title)}</span><span class="n">${count}</span></div>`;
  }

  function rowHTML(item, snippet) {
    const e = expiry(item);
    const sel = state.selected && state.selected.kind === "item" && state.selected.id === item.id ? " sel" : "";
    // 二进制内容（视频/音频/图片）被索引器当成文本时会产出乱码摘要，直接不显示。
    const sub = previewKind(item) === "text" ? (snippet || item.summary || "") : "";
    return `
      <div class="row${sel}" data-kind="item" data-id="${esc(item.id)}">
        <div>
          <div class="title">${esc(item.title || item.id)}</div>
          <div class="meta">
            <span class="kind ${esc(item.kind)}">${kindIcon(item.kind)}</span>
            <span>${esc(item.source_app || "—")}</span><span>·</span><span>${clock(item.captured_at)}</span>
            <span>·</span><span>${size(item.bytes)}</span>
          </div>
          ${sub ? `<div class="meta" style="color:var(--ink-3);margin-top:4px">${esc(sub).slice(0, 90)}</div>` : ""}
          <div class="meter"><i style="width:${Math.round(e.ratio * 100)}%;background:${e.color}"></i></div>
        </div>
        <div class="right"><span class="tag ${e.cls}">${e.text}</span></div>
        <button class="row-del" type="button" data-act="delete" data-id="${esc(item.id)}"
                title="删除这一条（可在提示条里撤销）" aria-label="删除这一条">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M4 7h16M10 11v6M14 11v6M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12M9 7V5a2 2 0 0 1 2-2h2a2 2 0 0 1 2 2v2"/>
          </svg>
        </button>
      </div>`;
  }

  function renderTimeline() {
    const main = $("main");
    if (state.loading && !state.items.length) {
      main.innerHTML = `<div class="view-head"><h2>时间线</h2></div>` +
        Array.from({ length: 6 }).map(() => '<div class="skeleton"></div>').join("");
      return;
    }
    if (!state.items.length) {
      main.innerHTML = `<div class="view-head"><h2>${state.query ? "搜索" : "时间线"}</h2></div>` +
        stateEmpty(state.query ? "没有找到这条小心事" : "口袋还是空的",
          state.query ? "换个关键词试试，或清空搜索。" : "手机分享、或电脑上按 ⌥⌘V 存入，Q 宝会替你收好。");
      return;
    }

    const items = state.items;
    const expiring = items.filter((i) => i.expires_at && new Date(i.expires_at) - Date.now() < 24 * H);
    const rest = items.filter((i) => !expiring.includes(i));

    let html = `<div class="view-head"><h2>${state.query ? "搜索" : "时间线"}</h2>
      <span class="sub">${state.query ? `${items.length} 条结果 · 「${esc(state.query)}」` : `共 ${items.length} 条`}</span></div>`;

    const snippetFor = (id) => {
      if (!state.hits) return "";
      const hit = state.hits.find((h) => h.item.id === id);
      return hit && hit.snippet ? hit.snippet : "";
    };

    if (expiring.length) {
      html += sectionHead("即将遗忘", expiring.length, true);
      html += expiring.map((i) => rowHTML(i, snippetFor(i.id))).join("");
    }

    let last = null;
    for (const item of rest) {
      const d = dayLabel(item.captured_at);
      if (d !== last) {
        const n = rest.filter((i) => dayLabel(i.captured_at) === d).length;
        html += sectionHead(d, n, false);
        last = d;
      }
      html += rowHTML(item, snippetFor(item.id));
    }

    // 搜索时的信息：BM25 分数说明命中的原因
    if (state.query && state.hits && state.hits.length) {
      html += `<div class="state" style="padding:18px 0 0;text-align:left;color:var(--ink-3);font-size:11.5px">
        BM25 排序 · 最高分 ${state.hits[0].score.toFixed(2)}</div>`;
    }
    main.innerHTML = html;
  }

  function renderShared() {
    const main = $("main");
    if (!state.shared.length) {
      main.innerHTML = `<div class="view-head"><h2>共享给我</h2></div>` +
        stateEmpty("还没有人分享给你", "别人把材料只读分享给你时，会出现在这里。Q 宝不会偷看。");
      return;
    }
    let html = `<div class="view-head"><h2>共享给我</h2><span class="sub">${state.shared.length} 项 · 只读</span></div>`;
    for (const s of state.shared) {
      const sel = state.selected && state.selected.kind === "shared" && state.selected.id === s.grant_id ? " sel" : "";
      html += `
        <div class="row${sel}" data-kind="shared" data-id="${esc(s.grant_id)}">
          <div>
            <div class="title">${esc(s.title || s.resource_id)}</div>
            <div class="meta">
              <span class="kind note">${kindIcon("note")}</span>
              <span>来自 ${esc(s.grantor_handle)}</span><span>·</span>
              <span>${s.item_count} 条</span><span>·</span><span>${relTime(s.created_at)}</span>
            </div>
          </div>
          <div class="right"><span class="tag ${s.live ? "ok" : ""}">${s.live ? "实时" : "快照"}</span></div>
        </div>`;
    }
    main.innerHTML = html;
  }

  // ---------------- 接入 Agent ----------------

  const AGENT_OS_LABEL = { darwin: "macOS", windows: "Windows", linux: "Linux" };

  function detectOS() {
    const p = String(
      (navigator.userAgentData && navigator.userAgentData.platform) ||
      navigator.platform || navigator.userAgent || "").toLowerCase();
    if (p.includes("mac")) return "darwin";
    if (p.includes("win")) return "windows";
    return "linux";
  }

  // iPad 的 navigator.platform 也是 MacIntel，但它跑不了 macOS App。
  function isIPadLike() {
    return /mac/i.test(String(navigator.platform || "")) && Number(navigator.maxTouchPoints || 0) > 1;
  }

  function agentInitials(name) {
    const parts = String(name || "?").trim().split(/\s+/);
    if (!/^[A-Za-z0-9]/.test(parts[0])) return parts[0].slice(0, 2).toUpperCase();
    const s = parts.length > 1 ? parts[0][0] + parts[1][0] : parts[0].slice(0, 2);
    return s.toUpperCase();
  }

  function mimeFor(lang) {
    return ({ json: "application/json", yaml: "text/yaml", toml: "text/plain", shell: "text/plain" })[lang] || "text/plain";
  }

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast("已复制");
    } catch (e) {
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.style.cssText = "position:fixed;left:-9999px;top:0";
      document.body.appendChild(ta);
      ta.select();
      try { document.execCommand("copy"); toast("已复制"); }
      catch (e2) { toast("复制失败，请手动选择"); }
      ta.remove();
    }
  }

  function downloadText(name, text, mime) {
    const blob = new Blob([text], { type: mime || "text/plain" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = name;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }

  async function loadAgents() {
    try {
      state.agents = await apiJSON("/v1/agent-targets?os=" + encodeURIComponent(state.agentOS));
      if (!state.agentBase) {
        const pub = state.agents.public_url || "";
        const loopback = /^https?:\/\/(127\.0\.0\.1|localhost)(:|\/|$)/i.test(pub);
        state.agentBase = loopback ? location.origin : pub;
      }
    } catch (e) {
      state.agents = { targets: [], os: state.agentOS, server_os: state.agentOS };
      if (!state.agentBase) state.agentBase = location.origin;
      toast("读取 Agent 列表失败：" + e.message);
    }
    render();
  }

  function renderAgents() {
    const main = $("main");
    const data = state.agents;
    const osLabel = AGENT_OS_LABEL[state.agentOS] || state.agentOS;

    const mode = state.agentMode;
    const app = mode === "app";
    const bridge = mode === "bridge";
    const direct = mode === "direct";

    const sub = app
      ? "QClip.app 本地 MCP · 127.0.0.1:8788"
      : bridge
        ? "本地 stdio 桥 · Agent 配置无 token"
        : "MCP · Streamable HTTP";
    const lede = app
      ? "Agent 只连 QClip.app 的本机 MCP：本地命中直接读 App 的加密缓存；未命中由 App 用自己已登录的凭据向服务器取，Agent 看不到 token。离线时退回缓存。需要 QClip.app 正在运行。"
      : bridge
        ? "Agent 配置里只有 <code>qclip mcp serve</code>，token 保存在本机配置中。"
        : "每个 Agent 会签发一枚<b>只读</b>令牌，随时可以在「管理 → 设备」撤销。";
    const modeHint = app
      ? "零配置：URL 固定为 http://127.0.0.1:8788/mcp；本地优先，未命中由 App 代取"
      : bridge
        ? "先在「配置本机」保存一次 token，之后所有 Agent 共用"
        : "每个 Agent 单独签发只读 token，配置里会包含 token";
    const baseBlock = app
      ? '<div class="agent-tip">服务器地址在 QClip.app 设置里配置；Agent 只连本机 127.0.0.1:8788，不接触 token。</div>'
      : `<div class="agent-base">
        <label for="agentBase">Agent 访问地址</label>
        <input id="agentBase" value="${esc(state.agentBase || location.origin)}" spellcheck="false" autocomplete="off">
        <span class="dim">Agent 所在机器能访问到的 QClip 地址（局域网 IP 或公网域名）</span>
      </div>`;

    let html = `<div class="view-head"><h2>接入 Agent</h2>
      <span class="sub">${sub}</span>
      <span class="spacer"></span>
      <button class="btn ghost" data-act="agent-refresh">刷新</button>
      <button class="btn ghost" data-act="agent-custom">自定义 JSON</button>
      ${bridge ? '<button class="btn primary" data-act="agent-bridge-login">配置本机</button>' : ""}</div>
      <p class="agent-lede">把 QClip 接进你的 Agent，它就能按 id 读取你复制过的内容。${lede}</p>
      <div class="agent-mode">
        <div class="seg">
          <button data-act="agent-mode" data-mode="app" class="${app ? "on" : ""}" ${(state.agentOS !== "darwin" || isIPadLike()) ? "disabled title=\"需要 macOS 版 QClip.app\"" : ""}>App 本地 MCP · 推荐</button>
          <button data-act="agent-mode" data-mode="bridge" class="${bridge ? "on" : ""}">CLI 桥</button>
          <button data-act="agent-mode" data-mode="direct" class="${direct ? "on" : ""}">直连 HTTP</button>
        </div>
        <span class="dim">${modeHint}</span>
      </div>
      <div class="agent-os">
        <span class="lbl">我的系统</span>
        <div class="seg">
          ${["darwin", "windows", "linux"].map((o) =>
            `<button data-act="agent-os" data-os="${o}" class="${state.agentOS === o ? "on" : ""}">${AGENT_OS_LABEL[o]}</button>`).join("")}
        </div>
      </div>
      ${baseBlock}`;

    if (!data) {
      html += '<div class="agent-grid">' + Array.from({ length: 4 }, () => '<div class="skeleton agent-skeleton"></div>').join("") + "</div>";
      main.innerHTML = html;
      return;
    }

    const detected = (data.targets || []).filter((t) => t.detected_on_server).map((t) => t.name);
    const serverLabel = AGENT_OS_LABEL[data.server_os] || data.server_os || "—";
    const note = app
      ? "App 本地 MCP 只在 127.0.0.1:8788 上监听，不需要 token；本地缓存最近 50 条，未命中由 App 回源，离线时退回缓存。"
      : detected.length
        ? `QClip 服务器（${serverLabel}）本机检测到：${detected.join("、")}。`
        : `QClip 服务器（${serverLabel}）本机没有检测到这些 CLI —— 通常是因为服务端跑在 Docker / VPS 上，而客户端其实在你的电脑上。`;
    const hint = app
      ? "如果 Agent 连不上，先确认 QClip.app 正在运行；MCP 服务没有启动时 127.0.0.1:8788 不会有响应。"
      : "网页无法读取你电脑上的文件，所以「一键接入」会生成命令或配置文件，由你复制/下载后执行。";

    html += `<div class="agent-note">
      <div><b>浏览器系统：</b>${esc(osLabel)}　<b>服务器：</b>${esc(serverLabel)}</div>
      <div>${esc(note)}</div>
      <div class="dim">${esc(hint)}</div>
    </div>`;
    html += `<div class="agent-grid">${(data.targets || []).map(agentCard).join("")}</div>`;
    main.innerHTML = html;
  }

  function agentCard(t) {
    const app = state.agentMode === "app";
    const bridge = state.agentMode === "bridge";
    const path = t.paths && t.paths[state.agentOS];
    const isCustom = t.id === "custom";
    const chips = [
      `<span class="tag accent">${bridge ? "stdio" : "HTTP"}</span>`,
      '<span class="tag ok">只读</span>',
      app ? '<span class="tag">本机</span>' : "",
      (!app && !bridge && t.connected) ? '<span class="tag ok">已接入</span>' : "",
      (!app && t.detected_on_server) ? '<span class="tag">服务器已检测</span>' : "",
    ].join("");
    let actions = "";
    if (isCustom) {
      actions = `<button class="btn primary" data-act="agent-custom">${bridge ? "生成 stdio JSON" : "生成 JSON"}</button>`;
    } else if (app) {
      actions = `<button class="btn primary" data-act="agent-app-add" data-id="${esc(t.id)}">添加到 Agent</button>`;
    } else if (bridge) {
      actions = `<button class="btn primary" data-act="agent-bridge-add" data-id="${esc(t.id)}">添加到 Agent</button>`;
    } else {
      actions = `<button class="btn primary" data-act="agent-connect" data-id="${esc(t.id)}">${t.connected ? "重新接入" : "一键接入"}</button>`;
      if (t.connected) actions += '<button class="btn ghost" data-act="agent-manage">管理令牌</button>';
    }
    return `<div class="agent-card${isCustom ? " custom" : ""}">
      <div class="agent-mark">${esc(agentInitials(t.name))}</div>
      <div class="t">${esc(t.name)}</div>
      <div class="s">${esc(t.summary)}</div>
      ${path ? `<div class="agent-path" title="${esc(path)}">${esc(path)}</div>` : '<div class="agent-path dim">任意 mcpServers 客户端</div>'}
      <div class="chips">${chips}</div>
      <div class="agent-actions">${actions}</div>
    </div>`;
  }

  async function openAgentConnect(id) {
    const t = (state.agents?.targets || []).find((x) => x.id === id);
    if (!t) return;
    openDialog(`<h3>正在签发只读令牌…</h3>
      <div class="desc">为 ${esc(t.name)} 生成接入配置</div>
      <div class="foot"><button class="btn" data-close>取消</button></div>`,
      (root) => root.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog));
    try {
      const data = await apiJSON(`/v1/agent-targets/${encodeURIComponent(id)}/connect`, {
        method: "POST",
        body: JSON.stringify({ os: state.agentOS, name: `${t.name} · web`, base_url: state.agentBase }),
      });
      state.agents = null;
      showAgentConnect(data);
      loadAgents();
    } catch (err) {
      closeDialog();
      toast("生成失败：" + err.message);
    }
  }

  async function openCustomAgent() {
    openDialog(`<h3>正在生成自定义 JSON…</h3>
      <div class="desc">签发一枚只读令牌</div>
      <div class="foot"><button class="btn" data-close>取消</button></div>`,
      (root) => root.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog));
    try {
      const data = await apiJSON("/v1/agent-targets/custom/connect", {
        method: "POST",
        body: JSON.stringify({ os: state.agentOS, name: "自定义 MCP", base_url: state.agentBase }),
      });
      state.agents = null;
      showCustomAgent(data);
      loadAgents();
    } catch (err) {
      closeDialog();
      toast("生成失败：" + err.message);
    }
  }

  async function openAgentBridge(id) {
    try {
      const data = await apiJSON(`/v1/agent-targets/${encodeURIComponent(id)}/bridge?os=${encodeURIComponent(state.agentOS)}`);
      showAgentConnect(data);
    } catch (err) {
      toast("读取配置失败：" + err.message);
    }
  }

  async function openCustomBridge() {
    try {
      const data = await apiJSON(`/v1/agent-targets/custom/bridge?os=${encodeURIComponent(state.agentOS)}`);
      showCustomAgent(data, "bridge");
    } catch (err) {
      toast("读取配置失败：" + err.message);
    }
  }
  async function openAgentApp(id) {
    try {
      const data = await apiJSON(`/v1/agent-targets/${encodeURIComponent(id)}/app?os=${encodeURIComponent(state.agentOS)}`);
      showAgentConnect(data);
    } catch (err) {
      toast("读取配置失败：" + err.message);
    }
  }

  async function openCustomApp() {
    try {
      const data = await apiJSON(`/v1/agent-targets/custom/app?os=${encodeURIComponent(state.agentOS)}`);
      showCustomAgent(data, "app");
    } catch (err) {
      toast("读取配置失败：" + err.message);
    }
  }

  async function openBridgeLogin() {
    openDialog(`<h3>正在生成登录命令…</h3>
      <div class="desc">为本机桥签发一枚只读令牌</div>
      <div class="foot"><button class="btn" data-close>取消</button></div>`,
      (root) => root.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog));
    try {
      const d = await apiJSON("/v1/agent-targets/bridge/login", {
        method: "POST",
        body: JSON.stringify({ os: state.agentOS, base_url: state.agentBase }),
      });
      const path = (d.paths || {})[state.agentOS] || "qclip 的用户配置目录";
      openDialog(`<h3>配置本机（一次性）</h3>
        <div class="desc">这一步只需做一次：把只读令牌保存到本机配置。之后所有 Agent 都通过 <code>qclip mcp serve</code> 使用它，Agent 配置里不再出现 token。</div>
        <div class="agent-step">
          <div class="t">方式一：在终端运行</div>
          <div class="s">会先验证连通性，再写入本机配置文件（0600）。</div>
          <div class="codeblock">
            <pre>${esc(d.command)}</pre>
            <button class="copy" id="bridgeCopy">复制</button>
          </div>
        </div>
        <div class="agent-step">
          <div class="t">方式二：保存配置文件</div>
          <div class="s">放到 <code>${esc(path)}</code>，并确保权限为 600。</div>
          <button class="btn" id="bridgeDownload">下载 config.json</button>
        </div>
        <div class="warnline">令牌只显示这一次；关闭后无法再次查看。丢失就重新生成，或到「管理 → 设备」撤销。</div>
        <div class="foot"><button class="btn" data-close>关闭</button></div>`, (root) => {
        root.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
        $("bridgeCopy").onclick = () => copyText(d.command);
        $("bridgeDownload").onclick = () => downloadText("config.json", d.config, "application/json");
      }, { wide: true });
    } catch (err) {
      closeDialog();
      toast("生成失败：" + err.message);
    }
  }

  function showAgentConnect(data) {
    const c = data.connection;
    const mode = c.mode || (c.token ? "direct" : "bridge");
    const isApp = mode === "app";
    const isBridge = mode === "bridge";
    const noToken = isApp || isBridge;
    const notes = (c.notes || []).map((n) => `<div class="agent-tip">${esc(n)}</div>`).join("");
    const desc = isApp
      ? `App 本地 MCP 配置：Agent 只连 <code>http://127.0.0.1:8788/mcp</code>，没有 token、没有路径。本地优先，未命中由 App 代取；需要 QClip.app 正在运行。`
      : isBridge
        ? `本地桥配置：Agent 只启动 <code>qclip mcp serve</code>，下面的片段里没有 token。如果还没配置本机，先点「配置本机」或在终端运行 <code>qclip mcp login</code>。`
        : `已签发只读令牌 <b>${esc(data.device?.name || "")}</b>。令牌只显示这一次，关闭后无法再查看。`;
    let html = `<h3>${noToken ? "添加到" : "接入"} ${esc(c.name)}</h3>
      <div class="desc">${desc}</div>
      <div class="agent-steps">`;
    c.steps.forEach((s, i) => {
      html += `<div class="agent-step">
        <div class="t">${esc(s.title)}</div>
        ${s.description ? `<div class="s">${esc(s.description)}</div>` : ""}
        <div class="codeblock">
          <pre>${esc(s.code)}</pre>
          <button class="copy" data-copy="${i}">复制</button>
        </div>
      </div>`;
    });
    html += "</div>";
    if (c.files && c.files.length) {
      html += `<div class="agent-files"><div class="t">需要保存的文件</div>`;
      c.files.forEach((f, i) => {
        html += `<div class="fileline">
          <span class="fname">${esc(f.path)}</span>
          <button class="btn ghost" data-file-copy="${i}">复制</button>
          <button class="btn ghost" data-file-dl="${i}">下载</button>
        </div>`;
      });
      html += "</div>";
    }
    html += `${notes}
      <div class="foot">
        <button class="btn" data-close>关闭</button>
        <button class="btn" data-copy-all>复制配置</button>
        <button class="btn primary" data-dl-all>下载配置</button>
      </div>`;

    openDialog(html, (root) => {
      root.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
      root.querySelectorAll("[data-copy]").forEach((b) => {
        b.onclick = () => copyText(c.steps[Number(b.dataset.copy)].code);
      });
      root.querySelectorAll("[data-file-copy]").forEach((b) => {
        b.onclick = () => copyText(c.files[Number(b.dataset.fileCopy)].content);
      });
      root.querySelectorAll("[data-file-dl]").forEach((b) => {
        const f = c.files[Number(b.dataset.fileDl)];
        b.onclick = () => downloadText(f.path.split("/").pop(), f.content, mimeFor(f.language));
      });
      root.querySelector("[data-copy-all]").onclick = () => copyText(c.snippet);
      root.querySelector("[data-dl-all]").onclick = () => {
        const name = c.target_id === "codex" ? "config.toml" : c.target_id === "dsh" ? "cordis.patch.yml" : "mcp.json";
        const lang = c.target_id === "codex" ? "toml" : c.target_id === "dsh" ? "yaml" : "json";
        downloadText(name, c.snippet, mimeFor(lang));
      };
    }, { wide: true });
  }

  function showCustomAgent(data, modeOverride) {
    const c = data.connection;
    const mode = modeOverride || c.mode || (c.token ? "direct" : "bridge");
    const isApp = mode === "app";
    const isBridge = mode === "bridge";
    const noToken = isApp || isBridge;
    const title = isApp ? "自定义 HTTP JSON" : isBridge ? "自定义 stdio JSON" : "自定义 JSON";
    const desc = isApp
      ? "App 本地 MCP 配置：Agent 只连 http://127.0.0.1:8788/mcp，没有 token。本地优先，未命中由 App 代取；需要 QClip.app 正在运行。"
      : isBridge
        ? "本地桥配置：Agent 只启动 qclip mcp serve，不需要 url 和 token。先确保已经「配置本机」。"
        : "已签发只读令牌。下面是标准 mcpServers 结构，可以按客户端要求修改后再复制。";
    openDialog(`<h3>${title}</h3>
      <div class="desc">${desc}</div>
      <textarea class="codearea" id="customJSON" spellcheck="false">${escText(c.snippet)}</textarea>
      ${noToken ? '<div class="agent-tip">配置里没有 token。</div>' : '<div class="warnline">令牌只显示这一次；关闭后无法再次查看。</div>'}
      <div class="foot">
        <button class="btn" data-close>关闭</button>
        <button class="btn" id="customDownload">下载 mcp.json</button>
        <button class="btn primary" id="customCopy">复制 JSON</button>
      </div>`, (root) => {
      root.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
      $("customCopy").onclick = () => copyText($("customJSON").value);
      $("customDownload").onclick = () => downloadText("mcp.json", $("customJSON").value, "application/json");
    }, { wide: true });
  }

  const ADMIN_TABS = [["overview", "概览"], ["devices", "设备"], ["members", "成员"], ["retention", "保留策略"], ["storage", "存储"]];
  function renderAdmin() {
    const owner = !!state.settings?.is_owner;
    const tabs = ADMIN_TABS.filter(([k]) => (k !== "members" && k !== "storage") || owner);
    let html = `<div class="view-head"><h2>管理</h2>
      <span class="sub">${esc(state.settings?.handle || "")}${owner ? " · owner" : ""}</span></div>
      <div class="subnav">${tabs.map(([k, l]) =>
        `<button data-tab="${k}" class="${state.adminTab === k ? "on" : ""}">${l}</button>`).join("")}</div>`;
    if (state.adminTab === "overview") html += adminOverview();
    if (state.adminTab === "devices") html += adminDevices();
    if (state.adminTab === "members") html += adminMembers();
    if (state.adminTab === "retention") html += adminRetention();
    if (state.adminTab === "storage") html += adminStorage();
    $("main").innerHTML = html;
  }

  function statCard(k, v, unit) {
    return `<div class="stat"><div class="k">${k}</div><div class="v">${v}${unit ? `<small>${unit}</small>` : ""}</div></div>`;
  }

  function adminOverview() {
    const s = state.stats?.stats || {};
    const bytes = s.bytes || 0;
    return `<div class="stat-grid">
      ${statCard("条目", s.items ?? "—")}
      ${statCard("永久保留", s.promoted ?? "—")}
      ${statCard("存储", size(bytes))}
      ${statCard("成员", (state.members.length || 1))}
      ${statCard("我分享的", s.grants_out ?? "—")}
      ${statCard("共享给我", s.shared_in ?? "—")}
      ${statCard("设备", s.devices ?? state.devices.length)}
      ${statCard("最后捕获", s.last_capture_at ? relTime(s.last_capture_at) : "—")}
    </div>
    <div class="panel">
      <div class="pr" style="border-bottom:0"><div class="grow">
        <div class="t">服务器</div>
        <div class="s">${esc(state.stats?.public_url || location.origin)} · v${esc(state.stats?.version || "—")}</div>
      </div></div>
    </div>`;
  }

  function adminDevices() {
    return `<div class="panel">
      <div class="ph"><span class="t">设备与令牌</span><span class="spacer"></span>
        <button class="btn primary" data-act="new-token">新建令牌</button></div>
      ${state.devices.length ? state.devices.map((d) => {
        const scopes = d.scopes || [];
        const readOnly = scopes.length > 0 && !scopes.includes("write:self");
        return `
        <div class="pr">
          <div class="grow">
            <div class="t">${esc(d.name)}${d.revoked_at ? ' <span class="tag">已撤销</span>' : ""}</div>
            <div class="s">${esc(d.platform)} · ${d.last_seen_at ? relTime(d.last_seen_at) + "使用" : "从未使用"}</div>
          </div>
          <span class="tag ${readOnly ? "accent" : ""}">${readOnly ? "只读" : "读写"}</span>
          ${d.revoked_at ? "" : `<button class="btn danger" data-act="revoke-device" data-id="${esc(d.id)}">撤销</button>`}
        </div>`;
      }).join("") : '<div class="empty">还没有设备</div>'}
    </div>`;
  }

  function adminMembers() {
    const pending = state.invites.filter((i) =>
      !i.accepted_at && !i.revoked_at && new Date(i.expires_at) > new Date());
    return `<div class="panel">
      <div class="ph"><span class="t">成员</span><span class="spacer"></span>
        <button class="btn primary" data-act="invite">邀请成员</button></div>
      ${state.members.map((m) => `
        <div class="pr">
          <div class="grow">
            <div class="t">${esc(m.handle)}${m.is_owner ? ' <span class="tag">owner</span>' : ""}</div>
            <div class="s">${m.items} 条内容 · 保留 ${Math.round(m.ttl_hours / 24)} 天</div>
          </div>
        </div>`).join("")}
    </div>
    ${pending.length ? `<div class="panel">
      <div class="ph"><span class="t">待接受的邀请</span></div>
      ${pending.map((i) => `
        <div class="pr">
          <div class="grow"><div class="t">一次性链接</div>
          <div class="s">有效期至 ${new Date(i.expires_at).toLocaleString("zh-CN")}</div></div>
          <button class="btn danger" data-act="revoke-invite" data-id="${esc(i.id)}">撤销</button>
        </div>`).join("")}
    </div>` : ""}`;
  }

  function adminRetention() {
    const ttl = state.settings?.ttl_hours || 168;
    const opts = [[24, "1 天"], [72, "3 天"], [168, "7 天"], [336, "14 天"], [720, "30 天"]];
    return `<div class="panel">
      <div class="setting-line">
        <div class="grow"><div class="t">新内容的保留时长</div>
        <div class="s">到期自动删除；标记「保留」的永久不删。<br>只影响之后新增的内容，不会改写已有条目的到期时间。</div></div>
        <select class="picker" id="ttlPicker">${opts.map(([h, l]) => `<option value="${h}" ${ttl === h ? "selected" : ""}>${l}</option>`).join("")}</select>
      </div>
      <div class="pr" style="border-top:1px solid var(--rule)">
        <div class="grow"><div class="s">当前生效：${(ttl / 24).toFixed(0)} 天</div></div>
        <button class="btn primary" data-act="save-ttl">保存</button>
      </div>
    </div>`;
  }

  function adminStorage() {
    const cfg = state.storage?.config || { provider: "local" };
    const active = state.storage?.active || "local";
    const isS3 = cfg.provider === "s3";
    return `<div class="panel">
      <div class="ph"><span class="t">对象存储</span><span class="spacer"></span>
        <span class="tag ${active.startsWith("s3") ? "ok" : ""}">当前：${esc(active)}</span></div>
      <div class="setting-line"><div class="grow">
        <div class="t">把附件存到哪里</div>
        <div class="s">不配置时存本地磁盘；配置 S3 兼容存储后，新上传的附件直接进云端。<br>
        切换只影响之后的上传，已有对象仍从原位置读取。</div></div></div>
      <div class="form-grid">
        <label>类型</label>
        <select class="picker" id="stProvider">
          <option value="local" ${isS3 ? "" : "selected"}>本地磁盘</option>
          <option value="s3" ${isS3 ? "selected" : ""}>S3 兼容（R2 / OSS / MinIO）</option>
        </select>
        <label>Endpoint</label><input type="text" id="stEndpoint" value="${esc(cfg.endpoint || "")}" placeholder="s3.us-east-1.amazonaws.com">
        <label>Region</label><input type="text" id="stRegion" value="${esc(cfg.region || "")}" placeholder="us-east-1 / auto">
        <label>Bucket</label><input type="text" id="stBucket" value="${esc(cfg.bucket || "")}" placeholder="ctx-blobs">
        <label>Access Key</label><input type="password" id="stAK" placeholder="${cfg.has_access_key ? "已保存（留空不修改）" : "AK"}">
        <label>Secret Key</label><input type="password" id="stSK" placeholder="${cfg.has_secret_key ? "已保存（留空不修改）" : "SK"}">
        <label>选项</label>
        <div class="checkline">
          <label><input type="checkbox" id="stSSL" ${cfg.use_ssl !== false ? "checked" : ""}> 使用 HTTPS</label>
          <label><input type="checkbox" id="stPath" ${cfg.path_style ? "checked" : ""}> Path-style</label>
        </div>
      </div>
      <div class="form-actions">
        <button class="btn" data-act="test-storage">测试连接</button>
        <button class="btn primary" data-act="save-storage">保存并切换</button>
        <button class="btn danger" data-act="reset-storage">回退本地</button>
        <span class="status" id="stStatus"></span>
      </div>
    </div>`;
  }

  function renderAudit() {
    const rows = state.audit.filter((a) => state.auditFilter === "all" || a.actor_type === state.auditFilter);
    $("main").innerHTML = `
      <div class="view-head"><h2>审计</h2><span class="sub">谁读过你的内容</span>
        <span class="spacer"></span>
        <div class="seg" style="width:220px;margin:0">
          ${[["all", "全部"], ["human", "人"], ["agent", "agent"]].map(([k, l]) =>
            `<button data-audit="${k}" class="${state.auditFilter === k ? "on" : ""}">${l}</button>`).join("")}
        </div>
      </div>
      <div class="panel">
        <div class="audit-row head"><span>动作</span><span>操作者</span><span>目标</span><span class="time">时间</span></div>
        ${rows.length ? rows.map((a) => `
          <div class="audit-row">
            <span class="action">${esc(a.action)}</span>
            <span class="actor"><span class="kind ${a.actor_type === "agent" ? "text" : "file"}">${kindIcon(a.actor_type === "agent" ? "text" : "file")}</span>${esc(a.actor_id).slice(0, 12)}</span>
            <span style="color:var(--ink-3)">${esc(a.target || "")}</span>
            <span class="time">${relTime(a.ts)}</span>
          </div>`).join("") : '<div class="empty">没有符合条件的事件</div>'}
      </div>`;
  }

  function stateEmpty(title, desc) {
    return `<div class="state">
      <img class="state-mascot" src="${logoForTheme(currentTheme())}" data-logo alt="" width="86" height="86">
      <div class="t">${esc(title)}</div>
      <div class="d">${esc(desc)}</div>
    </div>`;
  }

  // ---------------- 检查器 ----------------

  function currentItem() {
    if (!state.selected || state.selected.kind !== "item") return null;
    return state.items.find((i) => i.id === state.selected.id) || null;
  }

  const INSPECTOR_CLOSE = `<button class="insp-close" type="button" data-act="close-inspector" aria-label="关闭详情" title="关闭详情">×</button>`;
  let inspectorScrollKey = "";

  // 检查器只在选中条目时出现。
  // 宽屏：收起来后主区自动占满；窄屏：从右侧拉起整页抽屉。
  function setInspectorOpen(open) {
    const narrow = window.matchMedia("(max-width: 1080px)").matches;
    const box = $("inspector");
    const active = !!(narrow && open);
    box.classList.toggle("open", active);
    document.body.classList.toggle("insp-open", active);
    document.body.classList.toggle("insp-closed", !open);
    const key = state.view + ":" + (state.selected?.id || "");
    if (open && key !== inspectorScrollKey) box.scrollTop = 0;
    inspectorScrollKey = open ? key : "";
  }

  // 检查器里的预览内容。图片可点开大图；视频/音频就地播放，也能进大窗。
  function previewHTML(item, type) {
    const url = contentURL(item);
    if (type === "image") {
      return `<button class="preview-thumb" type="button" data-act="preview" aria-label="打开大图预览">
        <img class="preview-img" alt="${esc(item.title || "")}" src="${url}">
        <span class="preview-open">⤢ 点击查看大图</span>
      </button>`;
    }
    if (type === "video") {
      return `<div class="preview-media">
        <video controls playsinline preload="metadata" src="${url}"></video>
        <button class="preview-expand" type="button" data-act="preview">⤢ 大窗播放</button>
      </div>`;
    }
    if (type === "audio") {
      return `<div class="preview-audio">
        <div class="preview-audio-head">
          <span class="preview-audio-ico">${lucideIcon("music", "icon-17")}</span>
          <div class="preview-audio-copy">
            <div class="t">语音 / 音频</div>
            <div class="s">${esc(item.title || item.id)}</div>
          </div>
        </div>
        <audio controls preload="metadata" src="${url}"></audio>
        <button class="preview-more" type="button" data-act="preview">在大窗中播放 ↗</button>
      </div>`;
    }
    if (type === "text") {
      return `<div class="preview" id="preview">载入中…</div>
        <button class="preview-more" type="button" data-act="preview">查看全文 ↗</button>`;
    }
    return `<div class="preview-file">
      <span class="preview-file-ico">${lucideIcon("kind-file", "icon-20")}</span>
      <div class="preview-file-copy">
        <div class="t">${esc(item.title || item.id)}</div>
        <div class="s">${esc(item.mime || "未知类型")} · ${size(item.bytes)}</div>
      </div>
      <a class="btn" href="${url}" download>下载</a>
    </div>`;
  }

  function loadTextPreview(item) {
    const itemID = item.id;
    fetch(contentURL(item), { credentials: "same-origin" })
      .then((r) => (r.ok ? r.text() : Promise.reject(new Error("读取失败"))))
      .then((text) => {
        if (!state.selected || state.selected.id !== itemID) return;
        const el = $("preview");
        if (el) el.textContent = text.slice(0, 4000);
      })
      .catch(() => {
        if (!state.selected || state.selected.id !== itemID) return;
        const el = $("preview");
        if (el) el.textContent = "（无法预览）";
      });
  }

  function renderInspector() {
    const box = $("inspector");
    if (state.view === "admin" || state.view === "audit" || state.view === "agents") {
      box.innerHTML = "";
      setInspectorOpen(false);
      return;
    }

    if (state.view === "shared") {
      const s = state.shared.find((x) => x.grant_id === state.selected?.id);
      if (!s) {
        box.innerHTML = `<div class="insp-empty">从左边选一项共享内容<br>查看详情</div>`;
        setInspectorOpen(false);
        return;
      }
      box.innerHTML = INSPECTOR_CLOSE + `
        <div class="insp-kicker">共享给我 · 只读</div>
        <div class="insp-title">${esc(s.title || s.resource_id)}</div>
        <div class="insp-grid">
          <div class="k">来自</div><div class="v">${esc(s.grantor_handle)}</div>
          <div class="k">方式</div><div class="v">${s.live ? "实时视图" : "快照"}</div>
          <div class="k">条目</div><div class="v">${s.item_count}</div>
        </div>
        <div class="actions"><button class="btn primary" data-act="open-shared">打开内容</button></div>`;
      setInspectorOpen(true);
      return;
    }

    const item = currentItem();
    if (!item) {
      box.innerHTML = `<div class="insp-empty">从左边选一条内容<br>这里会显示它的全文与操作</div>`;
      setInspectorOpen(false);
      return;
    }
    const e = expiry(item);
    const type = previewKind(item);
    box.innerHTML = INSPECTOR_CLOSE + `
      <div class="insp-kicker">${esc(item.kind.toUpperCase())} · ${esc(item.source_app || "—")}</div>
      <div class="insp-title">${esc(item.title || item.id)}</div>
      <div class="insp-grid">
        <div class="k">捕获</div><div class="v">${relTime(item.captured_at)}</div>
        <div class="k">大小</div><div class="v">${size(item.bytes)}</div>
        <div class="k">到期</div><div class="v" style="color:${e.cls === "decay" ? "var(--decay)" : "var(--ink-2)"}">${e.text}</div>
      </div>
      ${previewHTML(item, type)}
      <div class="actions">
        <button class="btn primary" data-act="copy">复制</button>
        <button class="btn" data-act="pin" ${item.expires_at ? "" : "disabled"}>${item.expires_at ? "保留" : "已保留"}</button>
        <button class="btn" data-act="share">分享</button>
        <button class="btn danger" data-act="delete">删除</button>
      </div>`;

    // 长图缩略图铺满宽度、裁掉下半截；普通图片按完整比例显示。
    box.querySelectorAll("img.preview-img").forEach((img) => {
      const mark = () => {
        if (img.naturalHeight > img.naturalWidth * 1.3) {
          const thumb = img.closest(".preview-thumb");
          if (thumb) thumb.classList.add("is-tall");
        }
      };
      if (img.complete) mark();
      else img.addEventListener("load", mark, { once: true });
    });

    setInspectorOpen(true);
    if (type === "text") loadTextPreview(item);
  }

  // ---------------- 全屏预览：缩放 / 平移 / 播放 ----------------

  const viewer = {
    open: false,
    item: null,
    type: "image",
    scale: 1,
    panX: 0,
    panY: 0,
    fitScale: 1,
    natW: 0,
    natH: 0,
    canvas: null,
    img: null,
    pointers: new Map(),
    drag: null,
    pinch: null,
    lastDragMoved: false,
    lastTap: 0,
    lastTapX: 0,
    lastTapY: 0,
    lastTapHandled: 0,
  };

  function viewerStageBox() {
    const r = $("viewerStage").getBoundingClientRect();
    return { w: r.width, h: r.height, cx: r.left + r.width / 2, cy: r.top + r.height / 2 };
  }

  function clampViewerPan() {
    const box = viewerStageBox();
    const maxX = Math.max(0, (viewer.natW * viewer.scale - box.w) / 2);
    const maxY = Math.max(0, (viewer.natH * viewer.scale - box.h) / 2);
    viewer.panX = Math.max(-maxX, Math.min(maxX, viewer.panX));
    viewer.panY = Math.max(-maxY, Math.min(maxY, viewer.panY));
  }

  function applyViewerTransform() {
    if (viewer.canvas) {
      viewer.canvas.style.transform =
        `translate(-50%, -50%) translate(${viewer.panX}px, ${viewer.panY}px) scale(${viewer.scale})`;
    }
    $("zoomVal").textContent = Math.round(viewer.scale * 100) + "%";
    $("zoomOut").disabled = viewer.scale <= 0.0201;
    $("zoomIn").disabled = viewer.scale >= 7.999;
  }

  function fitViewerImage() {
    const box = viewerStageBox();
    if (!viewer.natW || !viewer.natH || !box.w || !box.h) return;
    viewer.fitScale = Math.min((box.w - 32) / viewer.natW, (box.h - 32) / viewer.natH, 1);
    if (!(viewer.fitScale > 0)) viewer.fitScale = 0.02;
    viewer.scale = viewer.fitScale;
    viewer.panX = 0;
    viewer.panY = 0;
    applyViewerTransform();
  }

  // 以页面坐标 (clientX, clientY) 为锚点缩放：指针下的那一点尽量不动。
  function zoomViewerAt(clientX, clientY, nextScale) {
    if (viewer.type !== "image") return;
    const s0 = viewer.scale;
    const s1 = Math.max(0.02, Math.min(8, nextScale));
    if (Math.abs(s1 - s0) < 1e-4) return;
    const box = viewerStageBox();
    const px = (clientX - box.cx - viewer.panX) / s0;
    const py = (clientY - box.cy - viewer.panY) / s0;
    viewer.scale = s1;
    viewer.panX = clientX - box.cx - px * s1;
    viewer.panY = clientY - box.cy - py * s1;
    clampViewerPan();
    applyViewerTransform();
  }

  function zoomViewerButton(action) {
    if (viewer.type !== "image") return;
    const box = viewerStageBox();
    if (action === "fit") { fitViewerImage(); return; }
    if (action === "actual") { zoomViewerAt(box.cx, box.cy, 1); return; }
    const factor = action === "in" ? 1.25 : 1 / 1.25;
    zoomViewerAt(box.cx, box.cy, viewer.scale * factor);
  }

  function setViewerVisible(open) {
    viewer.open = open;
    $("viewer").classList.toggle("hidden", !open);
    document.body.classList.toggle("viewer-open", open);
  }

  function pauseViewerMedia() {
    $("viewerStage").querySelectorAll("video, audio").forEach((el) => {
      try { el.pause(); } catch (e) { /* 忽略 */ }
      el.removeAttribute("src");
      try { el.load(); } catch (e) { /* 忽略 */ }
    });
  }

  function openViewer(item) {
    if (!item) return;
    const type = previewKind(item);
    const stage = $("viewerStage");

    // 同一时间只保留一个播放器：先停掉检查器里的，再清掉上一次的大窗内容。
    document.querySelectorAll("#inspector video, #inspector audio").forEach((el) => {
      try { el.pause(); } catch (e) { /* 忽略 */ }
    });
    pauseViewerMedia();
    stage.innerHTML = "";
    stage.className = "viewer-stage is-" + type;

    viewer.item = item;
    viewer.type = type;
    viewer.scale = 1;
    viewer.panX = 0;
    viewer.panY = 0;
    viewer.fitScale = 1;
    viewer.natW = 0;
    viewer.natH = 0;
    viewer.canvas = null;
    viewer.img = null;
    viewer.pointers.clear();
    viewer.drag = null;
    viewer.pinch = null;
    viewer.lastTap = 0;
    viewer.lastTapHandled = 0;

    $("viewerKind").textContent = String(item.kind || "item").toUpperCase() + " · " + (item.source_app || "—");
    $("viewerTitle").textContent = item.title || item.id;
    $("viewerOpen").href = contentURL(item);
    $("zoomGroup").classList.toggle("hidden", type !== "image");
    $("viewerHint").classList.toggle("hidden", type !== "image");
    $("zoomVal").textContent = "100%";
    $("zoomOut").disabled = false;
    $("zoomIn").disabled = false;

    setViewerVisible(true);

    if (type === "image") {
      const canvas = document.createElement("div");
      canvas.className = "viewer-canvas";
      const img = document.createElement("img");
      img.className = "viewer-img";
      img.alt = item.title || "";
      img.draggable = false;
      img.onload = () => {
        if (!viewer.open || viewer.item !== item) return;
        viewer.natW = img.naturalWidth;
        viewer.natH = img.naturalHeight;
        fitViewerImage();
      };
      img.onerror = () => {
        if (viewer.item !== item) return;
        stage.innerHTML = `<div class="viewer-file">
          <div class="viewer-file-ico">${lucideIcon("kind-image", "icon-28")}</div>
          <div class="viewer-file-title">这张图片无法在浏览器里显示</div>
          <div class="viewer-file-meta">${esc(item.mime || "未知类型")} · ${size(item.bytes)}</div>
          <a class="btn primary" href="${contentURL(item)}" target="_blank" rel="noopener">新标签打开</a>
        </div>`;
      };
      img.src = contentURL(item);
      canvas.appendChild(img);
      stage.appendChild(canvas);
      viewer.canvas = canvas;
      viewer.img = img;
    } else if (type === "video") {
      const video = document.createElement("video");
      video.className = "viewer-video";
      video.controls = true;
      video.playsInline = true;
      video.preload = "metadata";
      video.src = contentURL(item);
      stage.appendChild(video);
      const played = video.play();
      if (played && played.catch) played.catch(() => { /* 自动播放被拦截，交给用户点播放 */ });
    } else if (type === "audio") {
      stage.innerHTML = `<div class="viewer-audio">
        <div class="viewer-audio-ico">${lucideIcon("music", "icon-24")}</div>
        <div class="viewer-audio-title">${esc(item.title || item.id)}</div>
        <div class="viewer-audio-meta">${esc(item.mime || "音频")} · ${size(item.bytes)}</div>
        <audio controls autoplay preload="metadata" src="${contentURL(item)}"></audio>
      </div>`;
      const audio = stage.querySelector("audio");
      if (audio) {
        const played = audio.play();
        if (played && played.catch) played.catch(() => { /* 交给用户点播放 */ });
      }
    } else if (type === "text") {
      stage.innerHTML = `<pre class="viewer-text">载入中…</pre>`;
      fetch(contentURL(item), { credentials: "same-origin" })
        .then((r) => (r.ok ? r.text() : Promise.reject(new Error("读取失败"))))
        .then((text) => {
          if (!viewer.open || viewer.item !== item) return;
          const pre = stage.querySelector(".viewer-text");
          if (pre) pre.textContent = text.slice(0, 200000);
        })
        .catch(() => {
          const pre = stage.querySelector(".viewer-text");
          if (pre) pre.textContent = "（无法读取内容）";
        });
    } else {
      stage.innerHTML = `<div class="viewer-file">
        <div class="viewer-file-ico">${lucideIcon("kind-file", "icon-28")}</div>
        <div class="viewer-file-title">${esc(item.title || item.id)}</div>
        <div class="viewer-file-meta">${esc(item.mime || "未知类型")} · ${size(item.bytes)}</div>
        <a class="btn primary" href="${contentURL(item)}" download>下载原文件</a>
      </div>`;
    }

    $("viewerClose").focus({ preventScroll: true });
  }

  function closeViewer() {
    if (!viewer.open) return;
    pauseViewerMedia();
    const stage = $("viewerStage");
    stage.innerHTML = "";
    stage.className = "viewer-stage";
    viewer.item = null;
    viewer.canvas = null;
    viewer.img = null;
    viewer.pointers.clear();
    viewer.drag = null;
    viewer.pinch = null;
    setViewerVisible(false);
  }

  const viewerStage = $("viewerStage");
  const viewerPointers = () => Array.from(viewer.pointers.values());

  viewerStage.addEventListener("wheel", (e) => {
    if (!viewer.open || viewer.type !== "image") return;
    e.preventDefault();
    const raw = Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0015));
    const factor = Math.max(0.6, Math.min(1.7, raw));
    zoomViewerAt(e.clientX, e.clientY, viewer.scale * factor);
  }, { passive: false });

  viewerStage.addEventListener("pointerdown", (e) => {
    if (!viewer.open || viewer.type !== "image") return;
    if (e.pointerType === "mouse" && e.button !== 0) return;
    e.preventDefault();
    viewerStage.setPointerCapture(e.pointerId);
    viewer.pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    viewer.lastDragMoved = false;
    const pts = viewerPointers();
    if (pts.length === 1) {
      viewer.drag = { id: e.pointerId, x0: e.clientX, y0: e.clientY, panX0: viewer.panX, panY0: viewer.panY };
      viewerStage.classList.add("dragging");
    } else if (pts.length === 2) {
      const [a, b] = pts;
      const box = viewerStageBox();
      const mx = (a.x + b.x) / 2;
      const my = (a.y + b.y) / 2;
      viewer.pinch = {
        d0: Math.hypot(a.x - b.x, a.y - b.y) || 1,
        s0: viewer.scale,
        px: (mx - box.cx - viewer.panX) / viewer.scale,
        py: (my - box.cy - viewer.panY) / viewer.scale,
      };
      viewer.drag = null;
    }
  });

  viewerStage.addEventListener("pointermove", (e) => {
    if (!viewer.open || viewer.type !== "image" || !viewer.pointers.has(e.pointerId)) return;
    viewer.pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    const pts = viewerPointers();

    if (viewer.pinch && pts.length >= 2) {
      const [a, b] = pts;
      const box = viewerStageBox();
      const mx = (a.x + b.x) / 2;
      const my = (a.y + b.y) / 2;
      const d = Math.hypot(a.x - b.x, a.y - b.y) || 1;
      const s1 = Math.max(0.02, Math.min(8, viewer.pinch.s0 * (d / viewer.pinch.d0)));
      viewer.scale = s1;
      viewer.panX = mx - box.cx - viewer.pinch.px * s1;
      viewer.panY = my - box.cy - viewer.pinch.py * s1;
      clampViewerPan();
      applyViewerTransform();
      e.preventDefault();
      return;
    }

    if (viewer.drag && viewer.drag.id === e.pointerId) {
      const dx = e.clientX - viewer.drag.x0;
      const dy = e.clientY - viewer.drag.y0;
      if (Math.abs(dx) + Math.abs(dy) > 3) viewer.lastDragMoved = true;
      viewer.panX = viewer.drag.panX0 + dx;
      viewer.panY = viewer.drag.panY0 + dy;
      clampViewerPan();
      applyViewerTransform();
      e.preventDefault();
    }
  });

  function endViewerPointer(e) {
    if (!viewer.pointers.has(e.pointerId)) return;
    viewer.pointers.delete(e.pointerId);
    if (viewer.pointers.size < 2) viewer.pinch = null;
    if (viewer.pointers.size > 0) return;

    viewer.drag = null;
    viewerStage.classList.remove("dragging");

    // 触屏没有可靠的 dblclick，手动识别双击（双指缩放之外的场景）。
    if (e.pointerType !== "touch" || viewer.lastDragMoved) return;
    const now = Date.now();
    if (now - viewer.lastTap < 320 &&
        Math.hypot(e.clientX - viewer.lastTapX, e.clientY - viewer.lastTapY) < 44) {
      if (viewer.scale <= viewer.fitScale * 1.05) {
        zoomViewerAt(e.clientX, e.clientY, Math.max(1, viewer.fitScale * 2));
      } else {
        fitViewerImage();
      }
      viewer.lastTap = 0;
      viewer.lastTapHandled = now;
    } else {
      viewer.lastTap = now;
      viewer.lastTapX = e.clientX;
      viewer.lastTapY = e.clientY;
    }
  }

  viewerStage.addEventListener("pointerup", endViewerPointer);
  viewerStage.addEventListener("pointercancel", endViewerPointer);

  viewerStage.addEventListener("dblclick", (e) => {
    if (!viewer.open || viewer.type !== "image") return;
    if (Date.now() - viewer.lastTapHandled < 500) return;
    e.preventDefault();
    if (viewer.scale <= viewer.fitScale * 1.05) {
      zoomViewerAt(e.clientX, e.clientY, Math.max(1, viewer.fitScale * 2));
    } else {
      fitViewerImage();
    }
  });

  $("viewerClose").addEventListener("click", closeViewer);
  $("viewer").addEventListener("click", (e) => {
    const z = e.target.closest("[data-zoom]");
    if (z) zoomViewerButton(z.dataset.zoom);
  });

  window.addEventListener("resize", () => {
    if (!viewer.open || viewer.type !== "image") return;
    if (Math.abs(viewer.scale - viewer.fitScale) < 0.002) fitViewerImage();
    else { clampViewerPan(); applyViewerTransform(); }
  });

  // 桌面窄窗 / 手机横竖屏切换时，检查器从常驻列变成抽屉（或反过来）。
  window.addEventListener("resize", () => {
    if (!state.authed) return;
    if (state.view === "shared") {
      setInspectorOpen(!!state.shared.find((x) => x.grant_id === state.selected?.id));
    } else if (state.view === "timeline") {
      setInspectorOpen(!!currentItem());
    }
  });

  // ---------------- 交互 ----------------

  document.addEventListener("click", (e) => {
    // data-act 优先：行内也有删除按钮，不能被下面的"选中整行"截走。
    const act = e.target.closest("[data-act]");
    if (act) { handleAction(act, e); return; }

    const row = e.target.closest(".row");
    if (row) {
      state.selected = { kind: row.dataset.kind, id: row.dataset.id };
      render();
      return;
    }
    const tab = e.target.closest("[data-tab]");
    if (tab) { state.adminTab = tab.dataset.tab; renderAdmin(); return; }

    const af = e.target.closest("[data-audit]");
    if (af) { state.auditFilter = af.dataset.audit; renderAudit(); return; }

    if (e.target.id === "overlay") closeDialog();
  });

  async function handleAction(el, e) {
    e.stopPropagation();
    const act = el.dataset.act;
    const item = currentItem();

    switch (act) {
      case "close-inspector": {
        state.selected = null;
        render();
        break;
      }
      case "preview": {
        if (item) openViewer(item);
        break;
      }
      case "copy": {
        if (!item) return;
        try {
          const type = previewKind(item);
          if (type !== "text") {
            window.open(contentURL(item), "_blank");
            toast(type === "image" ? "图片已在新标签打开" : "已在新标签打开原文件");
            return;
          }
          const res = await fetch(contentURL(item), { credentials: "same-origin" });
          const text = await res.text();
          await navigator.clipboard.writeText(text);
          toast("已复制到剪贴板");
        } catch (err) { toast("复制失败：" + err.message); }
        break;
      }
      case "pin": {
        if (!item) return;
        try {
          await api("/v1/items/" + item.id + "/promote", { method: "POST" });
          toast("已保留，不再过期");
          loadTimeline();
        } catch (err) { toast(err.message); }
        break;
      }
      case "delete": {
        // 行尾的删除按钮自带 data-id，不依赖"先选中"；检查器里的删除仍然用
        // currentItem。两种入口都走同一条软删除 + 撤销逻辑。
        const target = el.dataset.id
          ? state.items.find((x) => x.id === el.dataset.id) || item
          : item;
        if (!target) return;
        try {
          await api("/v1/items/" + target.id, { method: "DELETE" });
          if (state.selected?.kind === "item" && state.selected.id === target.id) {
            state.selected = null;
          }
          await loadTimeline();
          toast("已删除", "撤销", async () => {
            try { await api("/v1/items/" + target.id + "/restore", { method: "POST" }); loadTimeline(); }
            catch (err) { toast(err.message); }
          }, 6000);
        } catch (err) { toast(err.message); }
        break;
      }
      case "share": {
        if (item) openShareDialog("item", item.id, item.title);
        break;
      }
      case "open-shared": {
        const s = state.shared.find((x) => x.grant_id === state.selected?.id);
        if (!s) return;
        if (s.resource_type === "thread") openThread(s.resource_id, s.title);
        else window.open("/v1/items/" + s.resource_id + "/content", "_blank");
        break;
      }
      case "new-token": openTokenDialog(); break;
      case "revoke-device": {
        try {
          await api("/v1/devices/" + el.dataset.id, { method: "DELETE" });
          toast("令牌已撤销");
          loadAdmin();
        } catch (err) { toast(err.message); }
        break;
      }
      case "invite": openInviteDialog(); break;
      case "revoke-invite": {
        try {
          await api("/v1/invites/" + el.dataset.id, { method: "DELETE" });
          toast("邀请已撤销");
          loadAdmin();
        } catch (err) { toast(err.message); }
        break;
      }
      case "save-ttl": {
        const sel = $("ttlPicker");
        if (!sel) return;
        try {
          await api("/v1/settings", { method: "PUT", body: JSON.stringify({ ttl_hours: Number(sel.value) }) });
          toast("保留时长已更新为 " + sel.options[sel.selectedIndex].textContent);
          loadAdmin();
        } catch (err) { toast(err.message); }
        break;
      }
      case "test-storage": await testStorage(); break;
      case "save-storage": await saveStorage(); break;
      case "agent-connect": await openAgentConnect(el.dataset.id); break;
      case "agent-bridge-add": await openAgentBridge(el.dataset.id); break;
      case "agent-app-add": await openAgentApp(el.dataset.id); break;
      case "agent-bridge-login": await openBridgeLogin(); break;
      case "agent-mode":
        if (el.dataset.mode === "app" && (state.agentOS !== "darwin" || isIPadLike())) break;
        state.agentMode = el.dataset.mode;
        renderAgents();
        break;
      case "agent-custom":
        if (state.agentMode === "app") await openCustomApp();
        else if (state.agentMode === "bridge") await openCustomBridge();
        else await openCustomAgent();
        break;
      case "agent-os":
        state.agentOS = el.dataset.os;
        if (state.agentOS !== "darwin" && state.agentMode === "app") state.agentMode = "bridge";
        state.agents = null;
        loadAgents();
        break;
      case "agent-refresh": state.agents = null; loadAgents(); break;
      case "agent-manage": state.adminTab = "devices"; switchView("admin"); break;
      case "reset-storage": {
        try {
          await api("/v1/storage-config", { method: "DELETE" });
          toast("已回退到本地存储");
          loadAdmin();
        } catch (err) { toast(err.message); }
        break;
      }
    }
  }

  // ---------------- 弹层 ----------------

  async function openShareDialog(resourceType, resourceId, title) {
    let targets = state.shareTargets;
    if (!targets.length) {
      try {
        const data = await apiJSON("/v1/share-targets");
        state.shareTargets = targets = data.handles || [];
      } catch (err) { toast(err.message); return; }
    }
    if (!targets.length) { toast("还没有其他成员可共享"); return; }

    openDialog(`
      <h3>分享「${esc(String(title || "").slice(0, 18))}」</h3>
      <div class="desc">对方只能查看，不能修改，也不能再次转发。撤销后立刻失效。</div>
      <div class="field"><label>共享给</label>
        <select class="picker" style="width:100%" id="shareTo">
          ${targets.map((h) => `<option value="${esc(h)}">${esc(h)}</option>`).join("")}
        </select>
      </div>
      <div class="field"><label>方式</label>
        <div class="seg" id="shareMode">
          <button class="on" data-mode="snapshot">快照（只含现在的条目）</button>
          <button data-mode="live">实时（含以后新增）</button>
        </div>
      </div>
      <div class="field"><label>有效期</label>
        <div class="seg" id="shareExpiry">
          <button class="on" data-exp="0">永久</button>
          <button data-exp="24">24 小时</button>
          <button data-exp="168">7 天</button>
        </div>
      </div>
      <div class="foot">
        <button class="btn" data-close>取消</button>
        <button class="btn primary" id="shareConfirm">确认共享</button>
      </div>`, () => {
      document.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
      document.querySelectorAll("#shareMode button").forEach((b) => b.onclick = () => {
        document.querySelectorAll("#shareMode button").forEach((x) => x.classList.remove("on"));
        b.classList.add("on");
      });
      document.querySelectorAll("#shareExpiry button").forEach((b) => b.onclick = () => {
        document.querySelectorAll("#shareExpiry button").forEach((x) => x.classList.remove("on"));
        b.classList.add("on");
      });
      $("shareConfirm").onclick = async () => {
        const live = document.querySelector("#shareMode .on").dataset.mode === "live";
        const hours = Number(document.querySelector("#shareExpiry .on").dataset.exp);
        try {
          await api("/v1/grants", {
            method: "POST",
            body: JSON.stringify({
              resource_type: resourceType,
              resource_id: resourceId,
              grantee_handle: $("shareTo").value,
              live,
              expires_in_hours: hours,
            }),
          });
          closeDialog();
          toast("已共享给 " + $("shareTo").value);
        } catch (err) { toast("共享失败：" + err.message); }
      };
    });
  }

  function openTokenDialog() {
    openDialog(`
      <h3>新建令牌</h3>
      <div class="desc">给 CLI、Mac App 或 agent 使用。明文只显示这一次，之后不可找回。</div>
      <div class="field" id="tokenStep1"><label>设备名称</label>
        <input id="tokenName" placeholder="例如 iphone、cursor" value="cursor"></div>
      <div id="tokenStep2" class="hidden">
        <div class="token-box" id="tokenValue"></div>
        <div class="warnline">关闭后无法再次查看这串令牌。</div>
      </div>
      <div class="foot">
        <button class="btn" data-close>取消</button>
        <button class="btn primary" id="tokenMake">生成</button>
      </div>`, () => {
      document.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
      $("tokenMake").onclick = async () => {
        const name = ($("tokenName").value.trim() || "device");
        try {
          const data = await apiJSON("/v1/devices", {
            method: "POST",
            body: JSON.stringify({ name, platform: "web" }),
          });
          $("tokenValue").textContent = data.token;
          $("tokenStep1").classList.add("hidden");
          $("tokenStep2").classList.remove("hidden");
          $("tokenMake").textContent = "复制并关闭";
          $("tokenMake").onclick = async () => {
            try { await navigator.clipboard.writeText(data.token); } catch (e) {}
            closeDialog();
            toast("令牌已创建");
            loadAdmin();
          };
        } catch (err) { toast("创建失败：" + err.message); }
      };
    });
  }

  async function openInviteDialog() {
    try {
      const data = await apiJSON("/v1/invites", {
        method: "POST",
        body: JSON.stringify({ note: "" }),
      });
      try { await navigator.clipboard.writeText(data.url); } catch (e) {}
      openDialog(`
        <h3>邀请成员</h3>
        <div class="desc">把链接发给对方，让他自己设置账号和密码。7 天内有效、只能用一次，你也不会知道对方密码。</div>
        <div class="token-box">${esc(data.url)}</div>
        <div class="warnline">链接泄露就撤销：成员页「待接受的邀请」里可以撤销。</div>
        <div class="foot">
          <button class="btn" data-close>关闭</button>
          <button class="btn primary" id="copyInvite">复制链接</button>
        </div>`, () => {
        document.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
        $("copyInvite").onclick = async () => {
          try { await navigator.clipboard.writeText(data.url); } catch (e) {}
          closeDialog();
          toast("邀请链接已复制");
          loadAdmin();
        };
      });
    } catch (err) { toast("创建邀请失败：" + err.message); }
  }

  async function openThread(id, title) {
    try {
      const data = await apiJSON("/v1/threads/" + id);
      const items = data.items || [];
      openDialog(`
        <h3>${esc(data.thread?.title || title || "线程")}</h3>
        <div class="desc">${items.length} 条内容 · 只读</div>
        ${items.map((it) => `
          <div class="rowline" style="margin-bottom:6px">
            <div class="grow"><div class="t">${esc(it.title || it.id)}</div>
            <div class="s" style="color:var(--ink-3);font-size:11.5px">${esc(it.kind)} · ${size(it.bytes)}</div></div>
            <a class="btn" href="/v1/items/${esc(it.id)}/content" target="_blank" rel="noopener">打开</a>
          </div>`).join("")}
        <div class="foot"><button class="btn" data-close>关闭</button></div>`, () => {
        document.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
      });
    } catch (err) { toast("读取失败：" + err.message); }
  }

  async function testStorage() {
    const status = $("stStatus");
    if (status) { status.textContent = "测试中…"; status.style.color = "var(--ink-3)"; }
    try {
      const data = await apiJSON("/v1/storage-config/test", {
        method: "POST",
        body: JSON.stringify(storagePayload()),
      });
      if (status) {
        status.textContent = data.ok ? "连接正常" : "连接失败：" + (data.error || "");
        status.style.color = data.ok ? "var(--ok)" : "var(--coral)";
      }
    } catch (err) {
      if (status) { status.textContent = "测试失败：" + err.message; status.style.color = "var(--coral)"; }
    }
  }

  function storagePayload() {
    return {
      provider: $("stProvider")?.value || "s3",
      endpoint: $("stEndpoint")?.value.trim() || "",
      region: $("stRegion")?.value.trim() || "",
      bucket: $("stBucket")?.value.trim() || "",
      access_key: $("stAK")?.value || "",
      secret_key: $("stSK")?.value || "",
      use_ssl: !!$("stSSL")?.checked,
      path_style: !!$("stPath")?.checked,
    };
  }

  async function saveStorage() {
    const status = $("stStatus");
    if (status) { status.textContent = "保存中…"; }
    try {
      const data = await apiJSON("/v1/storage-config", {
        method: "PUT",
        body: JSON.stringify(storagePayload()),
      });
      if (status) {
        status.textContent = data.ok
          ? "已切换到 " + data.active
          : "配置已保存，但当前仍在用 " + data.active + "：" + (data.error || "");
        status.style.color = data.ok ? "var(--ok)" : "var(--coral)";
      }
    } catch (err) {
      if (status) { status.textContent = "保存失败：" + err.message; status.style.color = "var(--coral)"; }
    }
  }

  // ---------------- 键盘 ----------------

  document.addEventListener("keydown", (e) => {
    // 大图预览优先接管键盘，避免和列表的上下选择、回车复制冲突。
    if (viewer.open) {
      if (e.key === "Escape") { e.preventDefault(); closeViewer(); return; }
      if (viewer.type === "image") {
        if (e.key === "+" || e.key === "=") { e.preventDefault(); zoomViewerButton("in"); return; }
        if (e.key === "-" || e.key === "_") { e.preventDefault(); zoomViewerButton("out"); return; }
        if (e.key === "0") { e.preventDefault(); zoomViewerButton("fit"); return; }
        if (e.key === "1") { e.preventDefault(); zoomViewerButton("actual"); return; }
      }
      return;
    }
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      $("search").focus();
      return;
    }
    if (e.key === "Escape") {
      if (!$("overlay").classList.contains("hidden")) { closeDialog(); return; }
      state.selected = null;
      renderInspector();
      return;
    }
    if (!state.authed || state.view !== "timeline") return;
    if (["INPUT", "TEXTAREA", "SELECT"].includes(e.target.tagName)) return;

    const items = state.items;
    if (!items.length) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const idx = items.findIndex((i) => i.id === state.selected?.id);
      const next = e.key === "ArrowDown"
        ? Math.min(items.length - 1, idx + 1)
        : Math.max(0, idx - 1);
      state.selected = { kind: "item", id: items[next < 0 ? 0 : next].id };
      render();
    }
    if (e.key === "Enter" || (e.metaKey && e.key.toLowerCase() === "c")) {
      const item = currentItem();
      if (!item) return;
      e.preventDefault();
      const type = previewKind(item);
      if (type !== "text") { openViewer(item); return; }
      fetch(contentURL(item), { credentials: "same-origin" })
        .then((r) => r.text())
        .then((text) => {
          navigator.clipboard.writeText(text);
          toast("已复制");
        })
        .catch(() => toast("复制失败"));
    }
  });

  function checkStylesheet() {
    const probe = document.createElement("div");
    probe.style.cssText = "position:fixed;left:-9999px;top:-9999px;";
    document.body.appendChild(probe);
    probe.className = "login-wrap";
    const applied = getComputedStyle(probe).display;
    probe.remove();
    return applied === "grid" || applied === "none";
  }

  if (!checkStylesheet()) {
    const bar = document.createElement("div");
    bar.style.cssText = "position:fixed;left:0;right:0;top:0;z-index:99999;background:#c0503a;color:#fff;" +
      "font:13px/1.6 -apple-system,sans-serif;padding:10px 14px;text-align:center";
    bar.textContent = "样式文件没有加载成功，请按 ⌘⇧R 强制刷新（服务端可能刚重启过）";
    document.body.appendChild(bar);
  }

  initTheme();
  enhancePasswordFields();
  boot();
})();
