/* QClip — 可交互原型（纯前端，假数据）
   目标：把 PRD 里定义的画面、状态、交互跑到能点，用来验收设计而不是实现。 */

(function () {
  "use strict";

  const H = 3600e3, D = 24 * H, now = Date.now();
  const $ = (id) => document.getElementById(id);
  const isNarrow = () => window.innerWidth < 1080;

  // ---------------- 假数据 ----------------

  const state = {
    authed: false,
    view: "timeline",
    invite: false,
    adminTab: "overview",
    query: "",
    selectedId: null,
    settings: { ttl: 168, isOwner: true, handle: "default" },
    members: [
      { handle: "default", isOwner: true, items: 8, ttl: 168 },
      { handle: "alice", isOwner: false, items: 3, ttl: 168 },
      { handle: "bob", isOwner: false, items: 0, ttl: 72 },
    ],
    devices: [
      { id: "d1", name: "MacBook Pro", platform: "macos", last: now - 4 * 60e3, current: true },
      { id: "d2", name: "iPhone 16", platform: "ios", last: now - 2 * H, current: false },
      { id: "d3", name: "claude-code", platform: "cli", last: now - 26 * H, current: false },
    ],
    items: [
      {
        id: "i1", kind: "link", source: "微信", at: now - 12 * 60e3, size: 68,
        title: "OpenViking：面向 Agent 的上下文数据库",
        content: "https://github.com/volcengine/OpenViking\n\n面向 AI Agent 的开源上下文数据库。用文件系统组织资源、记忆和技能，供 Agent 浏览、检索和按需读取。",
        ttl: 7 * D, left: 6.9 * D,
      },
      {
        id: "i2", kind: "text", source: "微信", at: now - 1.2 * H, size: 136,
        title: "一句摘抄：工具的价值不在于功能多，而在于它出现的时机刚好",
        content: "工具的价值不在于功能多，而在于它出现的时机刚好。",
        ttl: 7 * D, left: 6.8 * D,
      },
      {
        id: "i3", kind: "file", source: "Finder", at: now - 2.4 * H, size: 312 * 1024,
        title: "竞品调研报告.md",
        content: "（Markdown 文件，312 KB）\n\n# 竞品调研\n\n## 结论\n1. 通用剪贴板工具解决传输，不解决交接……",
        ttl: 7 * D, left: 3.1 * D,
      },
      {
        id: "i4", kind: "note", source: "Drafts", at: now - 23 * H, size: 160,
        title: "调研思路：先看 viking:// 的目录结构，再看 session 记忆怎么表达",
        content: "先把 OpenViking 的上下文分层读一遍，重点看 viking:// 的目录结构设计；\n再看它的 session 记忆是怎么表达的。",
        ttl: 7 * D, left: 2.4 * D,
      },
      {
        id: "i5", kind: "link", source: "Safari", at: now - 30 * H, size: 52,
        title: "一个值得反复看的技术分享",
        content: "https://example.com/talk\n\n（已标记保留，不会过期）",
        eternal: true,
      },
      {
        id: "i6", kind: "image", source: "截图", at: now - 34 * H, size: 820 * 1024,
        title: "截图 2026-12-03 10.24.png",
        content: "（图片 820 KB）\n\n这是从手机上截的一张架构图，用来对比两版方案。",
        ttl: 7 * D, left: 19 * H,
      },
      {
        id: "i7", kind: "text", source: "飞书", at: now - 52 * H, size: 210,
        title: "会议纪要片段：先把入口做对，再谈能力",
        content: "先把入口做对，再谈能力。入口错了，能力再强也没人用。",
        ttl: 7 * D, left: 9 * H,
      },
      {
        id: "i8", kind: "text", source: "Safari", at: now - 6 * D, size: 48,
        title: "上周看过的一段话（快到期了）",
        content: "已经是第六天了，再过几个小时就会自动消失。",
        ttl: 7 * D, left: 6 * H,
      },
    ],
    shared: [
      { id: "s1", type: "thread", title: "OpenViking 调研", from: "alice", live: true, count: 4, at: now - 2 * D },
      { id: "s2", type: "item", title: "架构对比截图.png", from: "bob", live: false, count: 1, at: now - 5 * D },
    ],
    audit: [
      { action: "read", actor: "agent", who: "claude-code", target: "i1", ts: now - 6 * 60e3 },
      { action: "read_content", actor: "human", who: "default", target: "i3", ts: now - 40 * 60e3 },
      { action: "share", actor: "human", who: "default", target: "thread", ts: now - 2 * D },
      { action: "revoke", actor: "human", who: "default", target: "grant", ts: now - 3 * D },
      { action: "login", actor: "human", who: "default", target: "127.0.0.1", ts: now - 4 * D },
      { action: "search", actor: "agent", who: "claude-code", target: "OpenViking", ts: now - 4 * D },
      { action: "device_revoke", actor: "human", who: "default", target: "iPhone 15", ts: now - 6 * D },
      { action: "promote", actor: "human", who: "default", target: "i5", ts: now - 6 * D },
    ],
  };

  // ---------------- 工具 ----------------

  const pad2 = (n) => String(n).padStart(2, "0");
  function clock(ms) { const d = new Date(ms); return pad2(d.getHours()) + ":" + pad2(d.getMinutes()); }
  function dayLabel(ms) {
    const d = new Date(ms), n = new Date();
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
  function relTime(ms) {
    const diff = now - ms;
    if (diff < H) return Math.max(1, Math.round(diff / 60e3)) + " 分钟前";
    if (diff < D) return Math.round(diff / H) + " 小时前";
    return Math.round(diff / D) + " 天前";
  }
  function expiry(item) {
    if (item.eternal) return { text: "永久保留", cls: "accent", ratio: 1, color: "var(--accent)" };
    const ratio = Math.max(0, Math.min(1, item.left / item.ttl));
    let text, cls, color;
    if (item.left < 24 * H) {
      const h = Math.max(1, Math.round(item.left / H));
      text = h + " 小时后遗忘"; cls = "decay"; color = "var(--decay)";
    } else {
      text = Math.round(item.left / D) + " 天后遗忘"; cls = "";
      color = ratio > 0.5 ? "var(--accent)" : "var(--amber)";
    }
    return { text, cls, ratio, color };
  }
  function show(el) { el.classList.remove("hidden"); }
  function hide(el) { el.classList.add("hidden"); }

  // ---------------- Toast ----------------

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
    toastTimer = setTimeout(() => box.classList.remove("show"), ms || (actionLabel ? 5000 : 2200));
  }

  // ---------------- 弹层 ----------------

  function openDialog(html, onMount) {
    $("dialog").innerHTML = html;
    $("overlay").classList.remove("hidden");
    onMount && onMount($("dialog"));
  }
  function closeDialog() { $("overlay").classList.add("hidden"); $("dialog").innerHTML = ""; }

  // ---------------- 渲染：外壳 ----------------

  function render() {
    if (state.invite) {
      hide($("app"));
      hide($("login"));
      show($("invite"));
      return;
    }
    if (!state.authed) {
      hide($("app"));
      hide($("invite"));
      show($("login"));
      return;
    }
    hide($("invite"));
    hide($("login"));
    show($("app"));
    $("whoami").textContent = state.settings.handle;
    $("avatar").textContent = state.settings.handle[0].toUpperCase();

    const expiring = state.items.filter((i) => !i.eternal && i.left < 24 * H).length;
    $("railExpiring").textContent = expiring ? "即将遗忘 " + expiring + " 条" : "暂无即将遗忘";
    $("railFoot").style.color = expiring ? "var(--decay)" : "var(--ink-3)";

    document.querySelectorAll("#rail button").forEach((b) => {
      b.classList.toggle("on", b.dataset.view === state.view);
    });

    if (state.view === "timeline") renderTimeline();
    if (state.view === "shared") renderShared();
    if (state.view === "admin") renderAdmin();
    if (state.view === "audit") renderAudit();
    renderInspector();
  }

  // ---------------- 渲染：时间线 ----------------

  function visibleItems() {
    const q = state.query.trim().toLowerCase();
    if (!q) return state.items.slice();
    return state.items.filter((i) =>
      i.title.toLowerCase().includes(q) || i.source.toLowerCase().includes(q) || (i.content || "").toLowerCase().includes(q));
  }

  function rowHTML(item) {
    const e = expiry(item);
    const sel = state.selectedId === item.id ? " sel" : "";
    return `
      <div class="row${sel}" data-id="${item.id}">
        <div>
          <div class="title">${esc(item.title)}</div>
          <div class="meta">
            <span class="kind ${item.kind}"></span>
            <span>${esc(item.source)}</span><span>·</span><span>${clock(item.at)}</span>
            <span>·</span><span>${size(item.size)}</span>
          </div>
          <div class="meter"><i style="width:${Math.round(e.ratio * 100)}%;background:${e.color}"></i></div>
        </div>
        <div class="right"><span class="tag ${e.cls}">${e.text}</span></div>
      </div>`;
  }

  function esc(s) {
    return String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
  }

  function renderTimeline() {
    const items = visibleItems();
    const expiring = items.filter((i) => !i.eternal && i.left < 24 * H);
    const rest = items.filter((i) => !expiring.includes(i));

    if (!items.length) {
      $("main").innerHTML = stateBlock("🗂", "还没有内容", "手机上分享，或电脑上按 ⌥⌘V 存入，就会出现在这里。", null);
      return;
    }

    let html = `
      <div class="view-head">
        <h2>时间线</h2>
        <span class="sub">共 ${items.length} 条${expiring.length ? " · " + expiring.length + " 条即将遗忘" : ""}</span>
      </div>`;

    if (expiring.length) {
      html += `<div class="section-head warn"><span class="t">即将遗忘</span><span class="n">${expiring.length}</span></div>`;
      html += expiring.map(rowHTML).join("");
    }

    let last = null;
    for (const item of rest) {
      const d = dayLabel(item.at);
      if (d !== last) {
        const n = rest.filter((i) => dayLabel(i.at) === d).length;
        html += `<div class="section-head"><span class="t">${d}</span><span class="n">${n}</span></div>`;
        last = d;
      }
      html += rowHTML(item);
    }
    $("main").innerHTML = html;
  }

  // ---------------- 渲染：检查器 ----------------

  function currentItem() {
    return state.items.find((i) => i.id === state.selectedId) || null;
  }

  function renderInspector() {
    const box = $("inspector");
    if (state.view === "admin" || state.view === "audit") { box.innerHTML = ""; return; }

    if (state.view === "shared") {
      const s = state.shared.find((x) => x.id === state.selectedId);
      box.innerHTML = s ? `
        <div class="insp-kicker">共享给我 · 只读</div>
        <div class="insp-title">${esc(s.title)}</div>
        <div class="insp-grid">
          <div class="k">来自</div><div class="v">${esc(s.from)}</div>
          <div class="k">方式</div><div class="v">${s.live ? "实时视图" : "快照"}</div>
          <div class="k">条目</div><div class="v num">${s.count}</div>
        </div>
        <div class="preview">这是 ${esc(s.from)} 共享给你的${s.type === "thread" ? "一组材料" : "一条内容"}。
你可以查看，但不能修改或再次转发。</div>
        <div class="actions"><button class="btn" data-act="copy-shared">复制内容</button></div>
      ` : `<div class="insp-empty">从左边选一条共享内容<br>查看详情</div>`;
      return;
    }

    const item = currentItem();
    if (!item) {
      box.innerHTML = `<div class="insp-empty">从左边选一条内容<br>这里会显示它的全文与操作</div>`;
      return;
    }
    const e = expiry(item);
    box.innerHTML = `
      <div class="insp-kicker">${item.kind.toUpperCase()} · ${esc(item.source)}</div>
      <div class="insp-title">${esc(item.title)}</div>
      <div class="insp-grid">
        <div class="k">捕获</div><div class="v">${relTime(item.at)}（${clock(item.at)}）</div>
        <div class="k">大小</div><div class="v num">${size(item.size)}</div>
        <div class="k">到期</div><div class="v" style="color:${e.cls === "decay" ? "var(--decay)" : "var(--ink-2)"}">${e.text}</div>
      </div>
      <div class="preview">${esc(item.content || "（无预览）")}</div>
      <div class="actions">
        <button class="btn primary" data-act="copy">复制</button>
        <button class="btn" data-act="pin">${item.eternal ? "已保留" : "保留"}</button>
        <button class="btn" data-act="share">分享</button>
        <button class="btn danger" data-act="delete">删除</button>
      </div>`;
  }

  // ---------------- 渲染：共享给我 ----------------

  function renderShared() {
    if (!state.shared.length) {
      $("main").innerHTML = stateBlock("🤝", "还没有人共享内容给你", "别人把一组材料只读共享给你时，会出现在这里。", null);
      return;
    }
    let html = `<div class="view-head"><h2>共享给我</h2><span class="sub">${state.shared.length} 项 · 只读</span></div>`;
    for (const s of state.shared) {
      const sel = state.selectedId === s.id ? " sel" : "";
      html += `
        <div class="row${sel}" data-id="${s.id}" data-shared="1">
          <div>
            <div class="title">${esc(s.title)}</div>
            <div class="meta">
              <span class="kind ${s.type === "thread" ? "note" : "link"}"></span>
              <span>来自 ${esc(s.from)}</span><span>·</span><span>${s.count} 条</span><span>·</span><span>${relTime(s.at)}</span>
            </div>
          </div>
          <div class="right"><span class="tag ${s.live ? "ok" : ""}">${s.live ? "实时" : "快照"}</span></div>
        </div>`;
    }
    $("main").innerHTML = html;
  }

  // ---------------- 渲染：管理 ----------------

  const ADMIN_TABS = [
    ["overview", "概览"], ["devices", "设备"], ["members", "成员"],
    ["retention", "保留策略"], ["storage", "存储"],
  ];

  function renderAdmin() {
    const tabs = ADMIN_TABS.filter(([k]) =>
      (k !== "members" && k !== "storage") || state.settings.isOwner);
    let html = `<div class="view-head"><h2>管理</h2><span class="sub">${esc(state.settings.handle)}${state.settings.isOwner ? " · owner" : ""}</span></div>
      <div class="subnav">${tabs.map(([k, label]) =>
        `<button data-tab="${k}" class="${state.adminTab === k ? "on" : ""}">${label}</button>`).join("")}</div>`;

    if (state.adminTab === "overview") html += adminOverview();
    if (state.adminTab === "devices") html += adminDevices();
    if (state.adminTab === "members") html += adminMembers();
    if (state.adminTab === "retention") html += adminRetention();
    if (state.adminTab === "storage") html += adminStorage();
    $("main").innerHTML = html;
  }

  function stat(k, v, unit) {
    return `<div class="stat"><div class="k">${k}</div><div class="v">${v}${unit ? `<small>${unit}</small>` : ""}</div></div>`;
  }

  function adminOverview() {
    const bytes = state.items.reduce((a, i) => a + i.size, 0);
    return `<div class="stat-grid">
      ${stat("条目", state.items.length)}
      ${stat("永久保留", state.items.filter((i) => i.eternal).length)}
      ${stat("存储", (bytes / 1024).toFixed(0), "KB")}
      ${stat("成员", state.members.length)}
      ${stat("我分享的", 2)}
      ${stat("共享给我", state.shared.length)}
      ${stat("设备", state.devices.length)}
      ${stat("最后捕获", "12", "分钟前")}
    </div>`;
  }

  function adminDevices() {
    return `<div class="panel">
      <div class="ph"><span class="t">设备与令牌</span><span class="spacer"></span>
        <button class="btn primary" data-act="new-token">新建令牌</button></div>
      ${state.devices.map((d) => `
        <div class="pr">
          <div class="grow"><div class="t">${esc(d.name)}${d.current ? ' <span class="tag accent">当前设备</span>' : ""}</div>
          <div class="s">${esc(d.platform)} · ${relTime(d.last)}使用</div></div>
          ${d.current ? "" : `<button class="btn danger" data-act="revoke-device" data-dev="${d.id}">撤销</button>`}
        </div>`).join("")}
    </div>`;
  }

  function adminMembers() {
    return `<div class="panel">
      <div class="ph"><span class="t">成员</span><span class="spacer"></span>
        <button class="btn primary" data-act="invite-member">邀请成员</button></div>
      ${state.members.map((m) => `
        <div class="pr">
          <div class="grow"><div class="t">${esc(m.handle)}${m.isOwner ? ' <span class="tag">owner</span>' : ""}</div>
          <div class="s">${m.items} 条内容 · 保留 ${Math.round(m.ttl / 24)} 天</div></div>
        </div>`).join("")}
      <div class="pr">
        <div class="grow"><div class="t">待接受的邀请 <span class="tag">未使用</span></div>
        <div class="s">有效期至 12-11 · 链接一次性</div></div>
        <button class="btn danger" data-act="revoke-invite">撤销</button>
      </div>
    </div>
    <p class="setting-line"><span class="s">成员之间默认完全不可见，只有显式共享才可见。</span></p>`;
  }

  function adminRetention() {
    const opts = [[24, "1 天"], [72, "3 天"], [168, "7 天"], [336, "14 天"], [720, "30 天"]];
    return `<div class="panel">
      <div class="setting-line">
        <div class="grow">
          <div class="t">新内容的保留时长</div>
          <div class="s">到期自动删除；标记「保留」的永久不删。<br>只影响之后新增的内容，不会改写已有条目的到期时间。</div>
        </div>
        <select class="picker" id="ttlPicker">
          ${opts.map(([h, l]) => `<option value="${h}" ${state.settings.ttl === h ? "selected" : ""}>${l}</option>`).join("")}
        </select>
      </div>
      <div class="pr" style="border-top:1px solid var(--rule)">
        <div class="grow"><div class="s">当前生效：${Math.round(state.settings.ttl / 24)} 天。已存在的 ${state.items.length} 条内容不受影响。</div></div>
        <button class="btn primary" data-act="save-ttl">保存</button>
      </div>
    </div>`;
  }

  function adminStorage() {
    return `
      <div class="panel">
        <div class="ph"><span class="t">对象存储</span><span class="spacer"></span>
          <span class="tag">当前：本地磁盘</span></div>
        <div class="setting-line">
          <div class="grow"><div class="t">把附件存到哪里</div>
          <div class="s">不配置时存本地；配置 S3 兼容存储后，新上传的附件直接进云端。<br>切换只影响之后的上传，已有对象仍从原位置读取。</div></div>
        </div>
        <div class="form-grid">
          <label>类型</label>
          <select class="picker"><option>本地磁盘</option><option selected>S3 兼容（R2 / OSS / MinIO）</option></select>
          <label>Endpoint</label><input type="text" value="s3.us-east-1.amazonaws.com">
          <label>Bucket</label><input type="text" value="ctx-blobs">
          <label>Access Key</label><input type="password" placeholder="已保存（留空不修改）">
          <label>Secret Key</label><input type="password" placeholder="已保存（留空不修改）">
          <label>选项</label>
          <div class="checkline"><label><input type="checkbox" checked> 使用 HTTPS</label>
            <label><input type="checkbox"> Path-style</label></div>
        </div>
        <div class="form-actions">
          <button class="btn" data-act="test-storage">测试连接</button>
          <button class="btn primary" data-act="save-storage">保存并切换</button>
          <button class="btn danger" data-act="reset-storage">回退本地</button>
          <span class="status">未测试</span>
        </div>
      </div>`;
  }

  // ---------------- 渲染：审计 ----------------

  let auditFilter = "all";

  function renderAudit() {
    const rows = state.audit.filter((a) => auditFilter === "all" || a.actor === auditFilter);
    $("main").innerHTML = `
      <div class="view-head"><h2>审计</h2><span class="sub">谁读过你的内容</span>
        <span class="spacer"></span>
        <div class="seg" style="width:220px;margin:0">
          <button data-audit="all" class="${auditFilter === "all" ? "on" : ""}">全部</button>
          <button data-audit="human" class="${auditFilter === "human" ? "on" : ""}">人</button>
          <button data-audit="agent" class="${auditFilter === "agent" ? "on" : ""}">agent</button>
        </div>
      </div>
      <div class="panel">
        <div class="audit-row head"><span>动作</span><span>操作者</span><span>目标</span><span class="time">时间</span></div>
        ${rows.length ? rows.map((a) => `
          <div class="audit-row">
            <span class="action">${esc(a.action)}</span>
            <span class="actor"><span class="kind ${a.actor === "agent" ? "text" : "file"}"></span>${esc(a.who)}</span>
            <span style="color:var(--ink-3)">${esc(a.target)}</span>
            <span class="time">${relTime(a.ts)}</span>
          </div>`).join("") : `<div class="empty">没有符合条件的事件</div>`}
      </div>`;
  }

  function stateBlock(ico, title, desc, actionLabel) {
    return `<div class="state"><div class="ico">${ico}</div><div class="t">${title}</div>
      <div class="d">${desc}</div>
      ${actionLabel ? `<button class="btn" data-act="retry">${actionLabel}</button>` : ""}</div>`;
  }

  // ---------------- 事件 ----------------

  $("loginForm").addEventListener("submit", (e) => {
    e.preventDefault();
    const pw = $("password").value;
    const btn = $("loginBtn");
    $("loginError").textContent = "";
    if (pw.length < 8) {
      $("loginError").textContent = "原型环境：请输入至少 8 位密码（任意内容即可）";
      return;
    }
    btn.disabled = true;
    btn.textContent = "登录中…";
    setTimeout(() => {
      btn.disabled = false;
      btn.textContent = "登录";
      state.authed = true;
      state.settings.handle = $("handle").value.trim() || "default";
      $("password").value = "";
      state.selectedId = state.items[0].id;
      render();
    }, 420);
  });

  document.getElementById("inviteForm").addEventListener("submit", (e) => {
    e.preventDefault();
    state.invite = false;
    state.authed = true;
    state.settings.handle = document.getElementById("inviteHandle").value.trim() || "member";
    state.selectedId = state.items[0].id;
    render();
  });

  $("logoutBtn").addEventListener("click", () => {
    state.authed = false;
    state.selectedId = null;
    render();
  });

  $("rail").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-view]");
    if (!btn) return;
    state.view = btn.dataset.view;
    state.selectedId = null;
    state.query = "";
    $("search").value = "";
    render();
  });

  $("search").addEventListener("input", (e) => {
    state.query = e.target.value;
    if (state.view === "timeline") renderTimeline();
  });

  document.addEventListener("click", (e) => {
    // 行选择
    const row = e.target.closest(".row");
    if (row) {
      state.selectedId = row.dataset.id;
      if (row.dataset.shared) { render(); return; }
      if (isNarrow()) { openDetailSheet(); return; }
      render();
      return;
    }

    // 管理子页
    const tab = e.target.closest("[data-tab]");
    if (tab) { state.adminTab = tab.dataset.tab; renderAdmin(); return; }

    // 审计过滤
    const af = e.target.closest("[data-audit]");
    if (af) { auditFilter = af.dataset.audit; renderAudit(); return; }

    // 动作
    const act = e.target.closest("[data-act]");
    if (act) { handleAction(act, e); return; }

    // 点击遮罩关闭
    if (e.target.id === "overlay") closeDialog();
  });

  function handleAction(el, e) {
    e.stopPropagation();
    const item = currentItem();
    switch (el.dataset.act) {
      case "copy":
        if (item) { copyText(item.content || item.title); toast("已复制到剪贴板"); }
        break;
      case "copy-shared":
        toast("已复制共享内容");
        break;
      case "pin":
        if (item && !item.eternal) {
          item.eternal = true; delete item.left;
          toast("已保留，不再过期");
          render();
        }
        break;
      case "delete":
        if (item) {
          const idx = state.items.findIndex((i) => i.id === item.id);
          state.items.splice(idx, 1);
          state.selectedId = state.items[0] ? state.items[0].id : null;
          render();
          toast("已删除", "撤销", () => {
            state.items.splice(idx, 0, item);
            state.selectedId = item.id;
            render();
          }, 5000);
        }
        break;
      case "share":
        if (item) openShareDialog(item);
        break;
      case "test-storage": toast("连接正常"); break;
      case "save-storage": toast("已保存配置（原型不真的连桶）"); break;
      case "reset-storage": toast("已回退本地存储"); break;
      case "new-token": openTokenDialog(); break;
      case "invite-member": openInviteDialog(); break;
      case "revoke-invite": toast("邀请已撤销，链接立刻失效"); break;
      case "save-ttl": {
        const sel = $("ttlPicker");
        if (sel) { state.settings.ttl = Number(sel.value); toast("保留时长已更新为 " + sel.options[sel.selectedIndex].textContent); }
        break;
      }
      case "revoke-device": {
        const id = el.dataset.dev;
        state.devices = state.devices.filter((d) => d.id !== id);
        renderAdmin();
        toast("令牌已撤销，立刻失效");
        break;
      }
      case "retry": render(); break;
    }
  }

  function copyText(text) {
    if (navigator.clipboard) navigator.clipboard.writeText(text).catch(() => {});
  }

  // ---------------- 弹层内容 ----------------

  function openShareDialog(item) {
    const opts = state.members.filter((m) => m.handle !== state.settings.handle);
    openDialog(`
      <h3>分享「${esc(item.title.slice(0, 18))}」</h3>
      <div class="desc">对方只能查看，不能修改，也不能再次转发。撤销后立刻失效。</div>
      <div class="field"><label>共享给</label>
        <select class="picker" style="width:100%" id="shareTo">
          ${opts.map((m) => `<option value="${m.handle}">${m.handle}</option>`).join("")}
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
      </div>
    `, () => {
      document.querySelectorAll("#shareMode button").forEach((b) => b.onclick = () => {
        document.querySelectorAll("#shareMode button").forEach((x) => x.classList.remove("on"));
        b.classList.add("on");
      });
      document.querySelectorAll("#shareExpiry button").forEach((b) => b.onclick = () => {
        document.querySelectorAll("#shareExpiry button").forEach((x) => x.classList.remove("on"));
        b.classList.add("on");
      });
      $("shareConfirm").onclick = () => {
        const to = $("shareTo").value;
        closeDialog();
        toast("已共享给 " + to);
      };
      document.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
    });
  }

  function openTokenDialog() {
    openDialog(`
      <h3>新建令牌</h3>
      <div class="desc">给 CLI、Mac App 或 agent 使用。明文只显示这一次，之后不可找回。</div>
      <div class="field" id="tokenStep1">
        <label>设备名称</label>
        <input id="tokenName" placeholder="例如 iphone、cursor" value="cursor">
      </div>
      <div id="tokenStep2" class="hidden">
        <div class="token-box" id="tokenValue"></div>
        <div class="warnline">关闭后无法再次查看这串令牌。</div>
      </div>
      <div class="foot">
        <button class="btn" data-close>取消</button>
        <button class="btn primary" id="tokenMake">生成</button>
      </div>
    `, () => {
      document.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
      $("tokenMake").onclick = () => {
        const name = $("tokenName").value.trim() || "device";
        const token = "ctx_" + Math.random().toString(36).slice(2, 12) + Math.random().toString(36).slice(2, 10);
        $("tokenValue").textContent = token;
        state.devices.unshift({ id: "d" + Date.now(), name, platform: "cli", last: Date.now(), current: false });
        if (state.view === "admin") renderAdmin();
        hide($("tokenStep1"));
        show($("tokenStep2"));
        $("tokenMake").textContent = "复制并关闭";
        $("tokenMake").onclick = () => { copyText(token); closeDialog(); toast("令牌已创建，请妥善保存"); };
      };
    });
  }

  // 邀请制：owner 只生成链接，密码由被邀请人自己设。
  function openInviteDialog() {
    const link = location.origin + "/invite/7Kd2mQx9pLr4vBz1";
    openDialog(`
      <h3>邀请成员</h3>
      <div class="desc">把链接发给对方，让他自己设置账号和密码。链接 7 天内有效、只能用一次，你也不会知道对方密码。</div>
      <div class="token-box">${link}</div>
      <div class="warnline">链接泄露就撤销：成员列表里点「撤销」立刻失效。</div>
      <div class="foot">
        <button class="btn" data-close>关闭</button>
        <button class="btn primary" id="copyInvite">复制链接</button>
      </div>
    `, () => {
      document.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
      $("copyInvite").onclick = () => { copyText(link); closeDialog(); toast("邀请链接已复制"); };
    });
  }

  function openDetailSheet() {
    const item = currentItem();
    if (!item) return;
    const e = expiry(item);
    openDialog(`
      <div class="insp-kicker">${item.kind.toUpperCase()} · ${esc(item.source)}</div>
      <h3 style="margin-top:6px">${esc(item.title)}</h3>
      <div class="desc">${clock(item.at)} · ${size(item.size)} · <span style="color:${e.cls === "decay" ? "var(--decay)" : "inherit"}">${e.text}</span></div>
      <div class="preview" style="max-height:180px">${esc(item.content || "")}</div>
      <div class="actions">
        <button class="btn primary" data-act="copy">复制</button>
        <button class="btn" data-act="pin">保留</button>
        <button class="btn" data-act="share">分享</button>
      </div>
      <div class="foot"><button class="btn" data-close>关闭</button></div>
    `, () => {
      document.querySelectorAll("[data-close]").forEach((b) => b.onclick = closeDialog);
    });
  }

  // ---------------- 键盘 ----------------

  document.addEventListener("keydown", (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      $("search").focus();
      return;
    }
    if (e.key === "Escape") {
      if (!$("overlay").classList.contains("hidden")) { closeDialog(); return; }
      state.selectedId = null;
      renderInspector();
      return;
    }
    if (!state.authed || state.view !== "timeline") return;
    if (e.target.tagName === "INPUT") return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const items = visibleItems();
      if (!items.length) return;
      const idx = items.findIndex((i) => i.id === state.selectedId);
      const next = e.key === "ArrowDown" ? Math.min(items.length - 1, idx + 1) : Math.max(0, idx - 1);
      state.selectedId = items[next < 0 ? 0 : next].id;
      render();
    }
    if (e.key === "Enter" && state.selectedId) {
      const item = currentItem();
      if (item) { copyText(item.content || item.title); toast("已复制到剪贴板"); }
    }
  });

  // 启动：默认未登录，展示登录页（这正是之前版本没做对的地方）。
  // 评审时可以用 #app / #shared / #admin / #audit 直接跳到对应画面。
  const hash = (location.hash || "").replace("#", "");
  if (hash === "invite") {
    state.invite = true;
    render();
    return;
  }
  const [route, sub] = hash.split("/");
  if (["app", "shared", "admin", "audit"].includes(route)) {
    state.authed = true;
    state.selectedId = state.items[0].id;
    if (route === "shared") state.view = "shared";
    if (route === "audit") state.view = "audit";
    if (route === "admin") {
      state.view = "admin";
      if (["overview", "devices", "members", "retention"].includes(sub)) state.adminTab = sub;
    }
  }
  render();
})();
