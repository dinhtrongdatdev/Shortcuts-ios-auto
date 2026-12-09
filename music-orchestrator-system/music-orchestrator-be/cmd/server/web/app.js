// Music Orchestrator dashboard: two pages chosen from the top bar's menu,
// #devices (Thiết bị, Phân bổ máy, Cần xử lý, Nhóm album, Nhật ký) and
// #proxies (SOCKS5 proxies and the phones on each); Cài đặt folds out of the
// top bar. Refreshed every 5 seconds. Actions that change what phones do ask
// first. Plain JS, no build step.

// ---------- State ----------

let cachedDevices = [];
let cachedCatalog = [];
let cachedGroups = [];
let cachedTelemetry = [];
let cachedProxies = [];
let cachedAlloc = null;
let cachedListens = null;
let defaultPollSec = 6;
let shortageMode = "share";
let alertEnabled = false;
// ProxyPanel: the saved keys (id, name: one per account, never the key
// itself), whether there is any, and the "Tự đổi IP" switch.
let ppKeys = [];
let ppKeySet = false;
let proxyRotateOff = false;
let ppDefaultUser = "";
let ppDefaultPassSet = false;

let devFilter = "all";
let drawerId = null;
// The group the album list and add dialogs are open for.
let selectedGroupId = "";
// Per group: the % typed but not saved yet, and its album list as edited
// but not saved yet.
const shareDraft = {};
const linkDraft = {};
// The % filled in for a group that has none saved yet.
const DEFAULT_SHARES = { apple_music: 50, amazon_music: 30, spotify: 10, youtube: 10 };
let addMode = "append";
let logKindFilter = "all";
let logPage = 1;
const LOG_PAGE_SIZE = 30;
// How long the iPhone shows the ping: models.IdentifyDurationSec.
const IDENTIFY_SEC = 60;

// The music platforms, in the server's order (models.AllPlatforms).
const PLATFORMS = [
  { id: "apple_music", label: "Apple Music", short: "Apple", color: "var(--apple)" },
  { id: "spotify", label: "Spotify", short: "Spotify", color: "var(--spotify)" },
  { id: "amazon_music", label: "Amazon Music", short: "Amazon", color: "var(--amazon)" },
  { id: "youtube", label: "YouTube Music", short: "YouTube", color: "var(--youtube)" },
];

// Small platform icons (simple shapes, not the brands' logos), drawn in
// currentColor inside the 12px box of a platform button.
const PICON = (body) => `<svg width="10" height="10" viewBox="0 0 16 16" aria-hidden="true">${body}</svg>`;
const PLATFORM_ICON = {
  apple_music: PICON(`<path d="M6.3 11.4V4.2l6-1.4v7.2" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/><circle cx="4.6" cy="11.5" r="1.8" fill="currentColor"/><circle cx="10.6" cy="10.1" r="1.8" fill="currentColor"/>`),
  spotify: PICON(`<path d="M3.2 5.9c3.1-1 6.6-.8 9.6.8M3.9 8.4c2.7-.8 5.4-.6 7.9.7M4.6 10.9c2.1-.6 4.2-.4 6.1.6" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/>`),
  amazon_music: PICON(`<circle cx="7.4" cy="6.2" r="2.3" fill="none" stroke="currentColor" stroke-width="1.5"/><path d="M9.7 3.9v4.6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/><path d="M2.8 10.4c3.2 2.1 7.2 2.1 10.4 0" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/><path d="M11.4 9.6l1.9.7-.5 1.9" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/>`),
  youtube: PICON(`<path d="M5.8 4.2v7.6l6.4-3.8z" fill="currentColor" stroke="currentColor" stroke-width="1" stroke-linejoin="round"/>`),
};

const ICON = {
  pencil: `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 20h4L19 9l-4-4L4 16z"/></svg>`,
  trash: `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3"/></svg>`,
  close: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg>`,
  more: `<svg width="18" height="18" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="5" cy="12" r="1.8"/><circle cx="12" cy="12" r="1.8"/><circle cx="19" cy="12" r="1.8"/></svg>`,
  pin: `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 21s-7-6.5-7-12a7 7 0 0 1 14 0c0 5.5-7 12-7 12z"/><circle cx="12" cy="9" r="2.5"/></svg>`,
  disc: `<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="3"/></svg>`,
};

// ---------- Small helpers ----------

function escapeHtml(str) {
  return String(str ?? "").replace(/[&<>"']/g, m => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;"
  }[m]));
}

let toastTimer = null;
// ms: how long to show it; longer for errors that explain what to do.
function showToast(msg, ms = 3200) {
  const el = document.getElementById("toast");
  el.innerText = msg;
  el.style.display = "block";
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.style.display = "none"; }, ms);
}

async function apiFetch(url, options = {}) {
  const res = await fetch(url, {
    headers: { "Content-Type": "application/json", ...(options.headers || {}) },
    ...options
  });
  if (res.status === 401) {
    window.location.href = "/admin/login";
    throw new Error("Unauthorized");
  }
  return res;
}

// Calls the API and returns [ok, data]; a failure shows its error.
async function api(url, method = "GET", body, failText = "Không thực hiện được") {
  const res = await apiFetch(url, { method, body: body === undefined ? undefined : JSON.stringify(body) });
  let data = {};
  try { data = await res.json(); } catch (e) { data = {}; }
  if (!res.ok) showToast("Lỗi: " + (data.error || failText), 6000);
  return [res.ok, data];
}

// Replaces an element's HTML only when it changed, so a list does not
// flicker or lose the element being clicked on every refresh.
function setHtml(el, html) {
  if (typeof el === "string") el = document.getElementById(el);
  if (!el || el._html === html) return;
  el.innerHTML = html;
  el._html = html;
}

// Go encodes an unset time.Time as year 1.
function secondsAgo(ts) {
  if (!ts || String(ts).startsWith("0001-")) return null;
  const t = new Date(ts).getTime();
  if (isNaN(t)) return null;
  return Math.max(0, Math.round((Date.now() - t) / 1000));
}

function secondsUntil(ts) {
  if (secondsAgo(ts) === null) return null;
  return Math.round((new Date(ts).getTime() - Date.now()) / 1000);
}

function fmtDur(sec) {
  if (sec < 60) return `${sec} giây`;
  if (sec < 3600) return `${Math.floor(sec / 60)} phút`;
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60);
  return m ? `${h} giờ ${m} phút` : `${h} giờ`;
}

function fmtAgo(sec) {
  return sec < 5 ? "vừa xong" : `${fmtDur(sec)} trước`;
}

function hhmm(ts) {
  return new Date(ts).toLocaleTimeString("vi-VN", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
}

function platformOf(id) {
  return PLATFORMS.find(p => p.id === id) || { id, label: id || "?", short: id || "?", color: "var(--off-dot)" };
}

function platformLabel(id) { return platformOf(id).label; }

// Same rounding as PlaybackRule.TrackRange on the server.
function pctOf(total, pct) {
  return Math.max(1, Math.floor((total * pct + 50) / 100));
}

function rangeText(lo, hi) {
  return lo === hi ? `${lo}` : `${lo}–${hi}`;
}

// Same rule as the server: no poll for this long means Shortcuts stopped.
function shortcutStaleSec() {
  return Math.max(45, 2 * defaultPollSec + 20);
}

// The name shown for a phone: the one typed on the dashboard, else the
// iPhone's own name. Same rule as Device.Label on the server.
function deviceLabel(d) {
  return (d.display_name || (d.name || "").trim());
}

// "Máy 01 (ID abc…)" for toasts and confirms; the ID alone when unnamed.
function deviceNameOf(id) {
  const d = cachedDevices.find(x => x.id === id);
  const label = d ? deviceLabel(d) : "";
  return label ? `${label} (${id})` : id;
}

function shortName(id) {
  const d = cachedDevices.find(x => x.id === id);
  return (d && deviceLabel(d)) || id;
}

function switchHtml(on, label, onclick, small = false) {
  return `<button class="sw${small ? " sm" : ""}" role="switch" aria-checked="${on ? "true" : "false"}" aria-label="${escapeHtml(label)}" title="${escapeHtml(label)}" onclick="${onclick}"><span class="knob"></span></button>`;
}

// ---------- Pages ----------

// Two pages under the top bar's menu: #devices (everything about the
// phones) and #proxies (SOCKS5 proxy management).
const PAGES = { devices: "pageDevices", proxies: "pageProxies" };

function currentPage() {
  const name = location.hash.replace(/^#/, "");
  return PAGES[name] ? name : "devices";
}

function showPage() {
  const page = currentPage();
  for (const [name, id] of Object.entries(PAGES)) document.getElementById(id).hidden = name !== page;
  document.querySelectorAll(".nav a").forEach(a => {
    if (a.dataset.page === page) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  });
  if (page === "proxies") renderProxies();
}

window.addEventListener("hashchange", showPage);

// ---------- Proxies ----------

async function loadProxies() {
  const res = await apiFetch("/api/v1/admin/proxies");
  if (!res.ok) return;
  cachedProxies = await res.json();
  renderProxies();
}

function proxyStatusDot(status) {
  switch (status) {
    case "live": return "var(--ok-dot)";
    case "dead": return "var(--bad-dot)";
    default: return "var(--off-dot)";
  }
}

function proxyStatusLabel(status) {
  switch (status) {
    case "live": return "Live";
    case "dead": return "Dead";
    default: return "Chưa kiểm tra";
  }
}

function proxyById(id) {
  return id ? cachedProxies.find(p => p.id === id) : undefined;
}

function proxyUsers(p) {
  return (p && p.assigned_device_ids) || [];
}

// The VPN (proxy tunnel) of a phone as the dashboard shows it, or null for
// a phone without a proxy. ip is the address the internet sees through it.
function vpnInfo(d) {
  if (!d.proxy_id) return null;
  const p = proxyById(d.proxy_id);
  const st = d.tunnel_state || "disconnected";
  const kind = st === "connected" ? "ok" : st === "connecting" ? "warn" : "bad";
  const label = { connected: "VPN đã kết nối", connecting: "VPN đang kết nối", error: "VPN lỗi" }[st] || "VPN chưa kết nối";
  return {
    kind,
    cls: kind + "-text",
    label,
    proxyName: p ? p.name : d.proxy_id,
    ip: d.tunnel_exit_ip || (p && p.exit_ip) || d.proxy_exit_ip || "",
  };
}

function vpnTitle(d, vpn) {
  return `${vpn.label} · proxy ${vpn.proxyName}${vpn.ip ? " · IP ra ngoài " + vpn.ip : ""}${d.remote_ip ? " · IP mạng gốc " + d.remote_ip : ""}`;
}

function renderProxies() {
  const n = cachedProxies.length;
  document.getElementById("proxyCount").innerText = `(${n})`;
  document.getElementById("navProxyCount").innerText = n ? String(n) : "";
  const live = cachedProxies.filter(p => p.status === "live").length;
  const dead = cachedProxies.filter(p => p.status === "dead").length;
  const onVpn = cachedDevices.filter(d => d.proxy_id);
  const vpnOk = onVpn.filter(d => d.tunnel_state === "connected").length;
  setHtml("proxySummary", `
    <span class="stat ok"><b>${live}</b> live</span>
    <span class="stat${dead ? " warn" : ""}"><b>${dead}</b> dead</span>
    <span class="stat blue"><b>${onVpn.length}</b>/${cachedDevices.length} máy dùng VPN</span>
    <span class="stat${onVpn.length && vpnOk < onVpn.length ? " warn" : ""}"><b>${vpnOk}</b> VPN đã kết nối</span>`);

  const deviceMap = new Map(cachedDevices.map(d => [d.id, d]));
  setHtml("proxyList", proxyGroups().map(g => proxyGroupHead(g) + (g.proxies.length
    ? g.proxies.map(p => proxyRow(p, deviceMap)).join("")
    : `<div class="empty pg-empty">${g.key
      ? "Nhóm chưa có proxy đang chạy. Bấm <b>Nhập lại</b> sau khi mua hoặc bật proxy trên ProxyPanel."
      : "Chưa có proxy ngoài. Bấm <b>Thêm proxy</b> để dán proxy SOCKS5 của nơi khác."}</div>`)).join(""));
}

// The proxy list's groups: one per ProxyPanel key (its account), in the
// order the keys were added, then the proxies added by hand ("Proxy
// ngoài"), which always shows.
function proxyGroups() {
  const groups = ppKeys.map(k => ({ id: k.id, key: k, proxies: [] }));
  const byId = new Map(groups.map(g => [g.id, g]));
  const outside = { id: "", key: null, proxies: [] };
  for (const p of cachedProxies) {
    if (!p.proxypanel_id) {
      outside.proxies.push(p);
      continue;
    }
    let g = byId.get(p.panel_key_id || "");
    if (!g) {
      // Its key is not in the list (any more).
      g = { id: p.panel_key_id || "", key: null, lost: true, proxies: [] };
      byId.set(g.id, g);
      groups.push(g);
    }
    g.proxies.push(p);
  }
  groups.push(outside);
  return groups;
}

function proxyGroupLabel(g) {
  return g.key ? `ProxyPanel · ${g.key.name}` : g.lost ? "ProxyPanel · key đã xoá" : "Proxy ngoài";
}

function proxyGroupHead(g) {
  const phones = g.proxies.reduce((sum, p) => sum + proxyUsers(p).length, 0);
  const count = `<small class="muted">${g.proxies.length} proxy${phones ? ` · ${phones} máy đang dùng` : ""}</small>`;
  if (!g.key) {
    const title = g.lost
      ? `<span class="pg-kind bad-text">ProxyPanel</span><b>Key đã xoá</b>`
      : `<b>Proxy ngoài</b><small class="muted">thêm bằng tay, không đổi IP được</small>`;
    const acts = g.lost ? "" : `<span class="pg-acts"><button class="btn sm b-green" onclick="openProxyImport()"><i class="fas fa-plus" aria-hidden="true"></i>Thêm proxy</button></span>`;
    return `<div class="proxy-group"><span class="pg-title">${title}${count}</span>${acts}</div>`;
  }
  const id = escapeHtml(g.key.id);
  const name = escapeHtml(g.key.name);
  return `<div class="proxy-group" data-key="${id}">
    <span class="pg-title"><span class="pg-kind" style="color:#6D28D9">ProxyPanel</span><b>${name}</b>${count}</span>
    <span class="pg-acts">
      <button class="btn sm b-purple" data-key="${id}" onclick="importProxyPanel(this.dataset.key, this)" title="Lấy lại mọi proxy đang chạy của tài khoản này (kèm mật khẩu). Proxy đã có được cập nhật, giữ nguyên các máy đang dùng."><i class="fas fa-cloud-download-alt" aria-hidden="true"></i>Nhập lại</button>
      <button class="btn sm b-amber" data-key="${id}" onclick="openPanelKeyDialog(this.dataset.key)" title="Đổi tên nhóm hoặc thay API key"><i class="fas fa-pen" aria-hidden="true"></i>Sửa</button>
      <button class="btn sm danger" data-key="${id}" onclick="deletePanelKey(this.dataset.key)" title="Xoá key và các proxy của key" aria-label="Xoá key ${name}"><i class="fas fa-trash-alt" aria-hidden="true"></i></button>
    </span>
  </div>`;
}

function proxyRow(p, deviceMap) {
  const checked = secondsAgo(p.last_checked_at);
  const rotated = secondsAgo(p.last_rotated_at);
  const users = proxyUsers(p);
  const chips = users.slice(0, 6).map(id => {
    const d = deviceMap.get(id);
    const vpn = d ? vpnInfo(d) : null;
    const name = d ? (deviceLabel(d) || d.id) : id;
    return `<button class="dev-chip ${vpn ? vpn.kind : "bad"}" data-id="${escapeHtml(id)}" onclick="openDrawer(this.dataset.id)" title="${escapeHtml(name + (vpn ? " · " + vpn.label : ""))}">${escapeHtml(name)}</button>`;
  }).join("") + (users.length > 6 ? `<span class="muted small">+${users.length - 6} máy</span>` : "");
  return `<div class="proxy-row proxy-cols" data-proxy="${escapeHtml(p.id)}">
    <span class="dot" style="background:${proxyStatusDot(p.status)}" title="${proxyStatusLabel(p.status)}"></span>
    <span class="proxy-name">
      <span><b>${escapeHtml(p.name)}</b></span>
      ${p.place || p.username ? `<small class="muted">${escapeHtml([p.place, p.username].filter(Boolean).join(" · "))}</small>` : ""}
    </span>
    <span class="proxy-info">
      ${p.rotating ? `<span class="badge b-purple">Đang đổi IP…</span>` : `<span class="badge ${p.status === "live" ? "b-ok" : p.status === "dead" ? "b-bad" : "b-off"}"${p.last_error ? ` title="${escapeHtml(p.last_error)}"` : ""}>${proxyStatusLabel(p.status)}</span>`}
      ${p.exit_ip ? `<small class="muted" title="IP ra ngoài">${escapeHtml(p.exit_ip)}</small>` : ""}
      ${p.latency_ms > 0 ? `<small class="muted">${p.latency_ms}ms</small>` : ""}
    </span>
    <span class="proxy-devs">${users.length ? `<small class="muted" style="margin-right:2px">${users.length} máy</small>${chips}` : `<span class="muted small">Chưa gán máy nào</span>`}</span>
    <span class="proxy-check"><small class="muted">${checked === null ? "Chưa check" : "Check " + fmtAgo(checked)}</small>${rotated === null ? "" : `<small class="muted" title="Lần đổi IP gần nhất">Đổi IP ${fmtAgo(rotated)}</small>`}</span>
    <span class="proxy-acts">
      <button class="btn sm b-blue" data-proxy="${escapeHtml(p.id)}" onclick="openProxyAssign(this.dataset.proxy)" title="Chọn các iPhone dùng proxy này"><i class="fas fa-mobile-alt" aria-hidden="true"></i>Gán máy</button>
      ${p.proxypanel_id ? rotateButton(p) : ""}
      <button class="btn sm b-teal" data-proxy="${escapeHtml(p.id)}" onclick="checkProxy(this.dataset.proxy, this)" title="Kiểm tra kết nối"><i class="fas fa-sync-alt" aria-hidden="true"></i>Check</button>
      <button class="btn sm danger" data-proxy="${escapeHtml(p.id)}" onclick="deleteProxy(this.dataset.proxy)" title="Xoá proxy" aria-label="Xoá proxy ${escapeHtml(p.name)}"><i class="fas fa-trash-alt" aria-hidden="true"></i></button>
    </span>
  </div>`;
}

// ---------- Proxies: ProxyPanel ----------

// The Đổi IP button: off while the proxy rotates, and for 3 minutes after
// (one rotation per proxy every 3 minutes, as the macOS app), with the
// time left.
function rotateButton(p) {
  const wait = p.rotate_wait_sec || 0;
  const label = p.rotating ? "Đang đổi…" : wait > 0 ? `Chờ ${fmtCountdown(wait)}` : "Đổi IP";
  const title = wait > 0 && !p.rotating
    ? "Mỗi proxy đổi IP tối đa 1 lần / 3 phút (như app Mac)"
    : "Đổi IP ngay (30–90 giây). Mọi máy dùng proxy này cùng sang IP mới.";
  return `<button class="btn sm b-purple" data-proxy="${escapeHtml(p.id)}" onclick="rotateProxy(this.dataset.proxy, this)" title="${title}"${p.rotating || wait > 0 ? " disabled" : ""}><i class="fas fa-random" aria-hidden="true"></i>${label}</button>`;
}

function fmtCountdown(sec) {
  return `${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, "0")}`;
}

function renderProxyPanelBar() {
  const state = document.getElementById("ppKeyState");
  state.className = ppKeySet ? "ok-text" : "muted";
  state.innerText = ppKeySet ? `${ppKeys.length} key · mỗi key một nhóm bên dưới` : "Chưa có key";
  const sw = document.getElementById("ppRotateSwitch");
  sw.setAttribute("aria-checked", String(!proxyRotateOff));
  sw.title = !ppKeySet ? "Cần key ProxyPanel để đổi IP" : "";
  const user = document.getElementById("ppDefUser");
  if (document.activeElement !== user) user.value = ppDefaultUser;
  const pass = document.getElementById("ppDefPass");
  if (document.activeElement !== pass) {
    pass.placeholder = ppDefaultPassSet ? "•••••••• đã lưu (để trống: giữ nguyên)" : "Trống = anhyeuem1";
  }
  const passState = document.getElementById("ppDefPassState");
  passState.className = ppDefaultPassSet ? "ok-text" : "muted";
  passState.innerText = ppDefaultPassSet ? "· đã lưu" : "· anhyeuem1";
  document.getElementById("ppDefPassClear").hidden = !ppDefaultPassSet;
}

// Saves the login used when ProxyPanel gives none (the macOS app's User
// and Pass mặc định). An empty password box keeps the saved one.
async function saveProxyDefaults(btn) {
  const user = document.getElementById("ppDefUser").value.trim();
  const pass = document.getElementById("ppDefPass").value.trim();
  if (pass && (pass.length < 6 || pass.length > 128)) return showToast("Pass mặc định phải dài 6–128 ký tự");
  btn.disabled = true;
  try {
    const [ok, data] = await api("/api/v1/admin/settings", "PUT", { proxy_default_user: user, proxy_default_pass: pass }, "Không lưu được");
    if (!ok) return;
    document.getElementById("ppDefPass").value = "";
    document.activeElement.blur();
    fillSettings(data);
    showToast("Đã lưu User/Pass mặc định: dùng từ lần nhập hoặc đọc lại thông tin proxy kế tiếp");
  } finally {
    btn.disabled = false;
  }
}

async function clearProxyDefaultPass(btn) {
  btn.disabled = true;
  try {
    const [ok, data] = await api("/api/v1/admin/settings", "PUT", { proxy_default_pass_clear: true }, "Không lưu được");
    if (!ok) return;
    fillSettings(data);
    showToast("Pass mặc định trở về anhyeuem1");
  } finally {
    btn.disabled = false;
  }
}

// What an import from ProxyPanel did, for the toast.
function importSummary(data) {
  const parts = [`đã nhập ${data.added} proxy mới, cập nhật ${data.updated}`];
  if ((data.inactive || []).length) parts.push(`bỏ qua ${data.inactive.length} proxy chưa chạy hoặc hết hạn`);
  if ((data.password_set || []).length) parts.push(`đã đặt Pass mặc định lên ProxyPanel cho proxy chưa có mật khẩu: ${data.password_set.join(", ")}`);
  if ((data.password_failed || []).length) parts.push(`không đặt được Pass mặc định (máy vẫn dùng nó, đặt tay trong ProxyPanel): ${data.password_failed.join("; ")}`);
  if ((data.failed || []).length) parts.push(`lỗi ${data.failed.length}: ${data.failed.join("; ")}`);
  if ((data.gone || []).length) parts.push(`không còn trong tài khoản (xoá tay nếu không dùng): ${data.gone.join(", ")}`);
  return parts.join(". ") + ".";
}

// Imports every running proxy of one key's ProxyPanel account again.
async function importProxyPanel(keyId, btn) {
  const k = ppKeys.find(x => x.id === keyId);
  btn.disabled = true;
  showToast(`Đang lấy proxy của nhóm "${k ? k.name : ""}" từ ProxyPanel…`);
  try {
    const [ok, data] = await api("/api/v1/admin/proxypanel/import", "POST", { key_id: keyId }, "Không nhập được từ ProxyPanel");
    if (ok) showToast(`Nhóm "${data.key.name}": ${importSummary(data)}`, 9000);
  } finally {
    btn.disabled = false;
    loadSettings();
    loadProxies();
  }
}

// The key being edited in ppKeyDialog; "" while adding one.
let editingPanelKeyId = "";

function openPanelKeyDialog(id = "") {
  const k = ppKeys.find(x => x.id === id);
  editingPanelKeyId = k ? k.id : "";
  document.getElementById("ppKeyDialogTitle").innerText = k ? `Sửa key "${k.name}"` : "Thêm key ProxyPanel";
  const name = document.getElementById("ppKeyName");
  name.value = k ? k.name : "";
  const value = document.getElementById("ppKeyValue");
  value.value = "";
  value.placeholder = k ? "•••••••• đã lưu (để trống: giữ nguyên)" : "pt_live_… (mục API trong tài khoản ProxyPanel)";
  document.getElementById("ppKeyLabel").innerText = k ? "API key mới (khi ProxyPanel cấp key khác)" : "API key";
  document.getElementById("ppKeyHelp").innerText = k
    ? "Proxy của nhóm và các máy đang dùng giữ nguyên."
    : "Mỗi key là một tài khoản ProxyPanel. Proxy đang chạy của tài khoản được nhập vào nhóm này (kèm mật khẩu); proxy đã có trong danh sách được cập nhật, giữ nguyên các máy đang dùng.";
  document.getElementById("ppKeySubmit").innerHTML = k
    ? `<i class="fas fa-save" aria-hidden="true"></i>Lưu`
    : `<i class="fas fa-cloud-download-alt" aria-hidden="true"></i>Lưu và nhập proxy`;
  document.getElementById("ppKeyDialog").showModal();
  (k ? name : value).focus();
}

document.getElementById("ppKeyForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const id = editingPanelKeyId;
  const name = document.getElementById("ppKeyName").value.trim();
  const key = document.getElementById("ppKeyValue").value.trim();
  if (!id && !key) return showToast("Nhập API key ProxyPanel (tạo ở mục API trong tài khoản ProxyPanel)");
  const btn = document.getElementById("ppKeySubmit");
  btn.disabled = true;
  try {
    if (id) {
      const [ok, data] = await api(`/api/v1/admin/proxypanel/keys/${encodeURIComponent(id)}`, "PUT", { name, api_key: key }, "Không lưu được key");
      if (!ok) return;
      closeDialog("ppKeyDialog");
      showToast(key ? `Đã thay API key của nhóm "${data.key.name}"` : `Đã lưu tên nhóm "${data.key.name}"`);
    } else {
      showToast("Đang lấy proxy từ ProxyPanel…");
      const [ok, data] = await api("/api/v1/admin/proxypanel/import", "POST", { api_key: key, name }, "Không nhập được từ ProxyPanel");
      if (!ok) return;
      closeDialog("ppKeyDialog");
      showToast(`Nhóm "${data.key.name}": ${importSummary(data)}`, 9000);
    }
  } finally {
    btn.disabled = false;
    loadSettings();
    loadProxies();
  }
});

// Deletes a key and its proxies. The server refuses while phones use any
// of them; said here first.
async function deletePanelKey(id) {
  const k = ppKeys.find(x => x.id === id);
  if (!k) return;
  const mine = cachedProxies.filter(p => p.panel_key_id === id);
  const used = mine.filter(p => proxyUsers(p).length);
  if (used.length) {
    const phones = used.reduce((n, p) => n + proxyUsers(p).length, 0);
    return showToast(`Không xoá được: ${phones} máy đang dùng ${used.length} proxy của nhóm "${k.name}". Gỡ các máy đó khỏi proxy (nút Gán máy) rồi xoá lại.`, 7000);
  }
  if (!(await askConfirm({
    title: `Xoá key "${k.name}"?`,
    message: `Xoá luôn ${mine.length} proxy của nhóm này khỏi danh sách (trên ProxyPanel vẫn còn). Proxy ngoài và các key khác giữ nguyên.`,
    ok: "Xoá key",
    danger: true,
  }))) return;
  const [ok, data] = await api(`/api/v1/admin/proxypanel/keys/${encodeURIComponent(id)}`, "DELETE", undefined, "Không xoá được key");
  if (ok) showToast(`Đã xoá key "${k.name}" và ${data.removed} proxy`);
  loadSettings();
  loadProxies();
}

async function toggleProxyRotate() {
  const off = !proxyRotateOff;
  if (!off && !ppKeySet) showToast("Cần key ProxyPanel: bấm Thêm key ProxyPanel");
  const [ok, data] = await api("/api/v1/admin/settings", "PUT", { proxy_rotate_off: off }, "Không lưu được");
  if (!ok) return;
  document.activeElement.blur();
  fillSettings(data);
  showToast(off ? "Đã tắt tự đổi IP" : "Đã bật tự đổi IP: máy không mở lại album bằng IP đã phát album đó");
}

async function rotateProxy(id, btn) {
  const p = proxyById(id);
  if (!p) return;
  const n = proxyUsers(p).length;
  if (n && !(await askConfirm({
    title: `Đổi IP proxy ${p.name}?`,
    message: `${n} máy đang dùng proxy này cùng sang IP mới; mạng của chúng gián đoạn trong lúc đổi (30–90 giây).`,
    ok: "Đổi IP",
  }))) return;
  btn.disabled = true;
  // The server answers at once and rotates in the background: the row
  // shows "Đang đổi IP…" on each refresh until the new IP is in.
  const [ok] = await api(`/api/v1/admin/proxies/${encodeURIComponent(id)}/rotate`, "POST", undefined, "Không đổi được IP");
  if (ok) {
    p.rotating = true;
    p.rotate_wait_sec = 180;
    renderProxies();
    showToast(`Đang đổi IP proxy ${p.name} (30–90 giây). Kết quả ghi ở nhật ký.`, 6000);
  } else {
    btn.disabled = false;
  }
  loadProxies();
}

function openProxyImport() {
  document.getElementById("proxyImportRaw").value = "";
  document.getElementById("proxyImportDialog").showModal();
}

async function importProxies() {
  const raw = document.getElementById("proxyImportRaw").value.trim();
  if (!raw) return showToast("Nhập ít nhất 1 proxy");
  const [ok, data] = await api("/api/v1/admin/proxies", "POST", { raw }, "Không thêm được proxy");
  if (!ok) return;
  closeDialog("proxyImportDialog");
  showToast(`Đã thêm ${data.added} proxy mới${data.updated ? `, cập nhật ${data.updated}` : ""}. Tổng: ${data.total}`);
  loadProxies();
}

async function checkProxy(id, el) {
  if (el) el.disabled = true;
  try {
    const p = proxyById(id);
    const [ok, data] = await api(`/api/v1/admin/proxies/${encodeURIComponent(id)}/check`, "POST", undefined, "Không check được");
    if (ok) showToast(`${p ? p.name : id}: ${data.status}${data.exit_ip ? " · " + data.exit_ip : ""}${data.error ? " · " + data.error : ""}`);
  } finally {
    if (el) el.disabled = false;
    loadProxies();
  }
}

async function checkAllProxies(el) {
  if (el) el.disabled = true;
  showToast("Đang kiểm tra tất cả proxy…");
  try {
    const [ok, data] = await api("/api/v1/admin/proxies/check-all", "POST", undefined, "Không check được");
    if (ok) {
      const live = data.filter(r => r.status === "live").length;
      const dead = data.filter(r => r.status === "dead").length;
      showToast(`Đã check ${data.length} proxy: ${live} live, ${dead} dead`);
    }
  } finally {
    if (el) el.disabled = false;
    loadProxies();
  }
}

async function deleteProxy(id) {
  const p = proxyById(id);
  const name = p ? p.name : id;
  const n = proxyUsers(p).length;
  const message = n ? `Proxy đang dùng cho ${n} máy. Xoá sẽ gỡ proxy khỏi các máy đó: chúng ra mạng trực tiếp.` : "Proxy sẽ bị xoá vĩnh viễn.";
  if (!(await askConfirm({ title: `Xoá proxy ${name}?`, message, ok: "Xoá", danger: true }))) return;
  const [ok] = await api(`/api/v1/admin/proxies/${encodeURIComponent(id)}`, "DELETE", undefined, "Không xoá được");
  if (ok) showToast(`Đã xoá proxy ${name}`);
  loadProxies();
  loadDevices();
}

// One phone onto a proxy (or off it, with ""), from the phone's panel.
async function assignDeviceProxy(deviceId, proxyId) {
  const p = proxyById(proxyId);
  if (p && p.status !== "live" && p.status !== "dead") showToast(`Đang kiểm tra proxy ${p.name}…`);
  const [ok] = await api(`/api/v1/admin/devices/${encodeURIComponent(deviceId)}/proxy`, "PUT", { proxy_id: proxyId }, "Không gán được proxy");
  if (ok) showToast(proxyId ? "Đã gán proxy cho máy" : "Đã gỡ proxy khỏi máy");
  loadProxies();
  loadDevices();
}

// ---------- Proxies: choosing the phones of one proxy ----------

let assignProxyId = null;
// The phones ticked in the dialog: they will be the proxy's phones.
let assignPicked = new Set();

function openProxyAssign(id) {
  const p = proxyById(id);
  if (!p) return;
  assignProxyId = id;
  assignPicked = new Set(cachedDevices.filter(d => d.proxy_id === id).map(d => d.id));
  document.getElementById("assignTitle").innerText = `Gán máy cho proxy ${p.name}`;
  document.getElementById("assignSearch").value = "";
  renderAssignList();
  document.getElementById("proxyAssignDialog").showModal();
}

function assignShownDevices() {
  const kw = (document.getElementById("assignSearch").value || "").trim().toLowerCase();
  return [...cachedDevices]
    .filter(d => !kw || deviceLabel(d).toLowerCase().includes(kw) || (d.name || "").toLowerCase().includes(kw) || d.id.toLowerCase().includes(kw))
    .sort((a, b) => (deviceLabel(a) || a.id).localeCompare(deviceLabel(b) || b.id, "vi", { numeric: true }));
}

function renderAssignList() {
  const shown = assignShownDevices();
  // Not setHtml: the boxes ticked since the last render are not in the
  // HTML it remembers, so it could skip a render that must untick them.
  const list = document.getElementById("assignList");
  list._html = undefined;
  setHtml(list, shown.length === 0
    ? `<div class="empty">${cachedDevices.length ? "Không có máy nào khớp." : "Chưa có iPhone nào."}</div>`
    : shown.map(d => {
      let now = `<small>Chưa dùng proxy</small>`;
      if (d.proxy_id === assignProxyId) now = `<small class="ok-text">Đang dùng proxy này</small>`;
      else if (d.proxy_id) {
        const other = proxyById(d.proxy_id);
        now = `<small class="warn-text">Đang dùng ${escapeHtml(other ? other.name : d.proxy_id)}</small>`;
      }
      return `<label class="pick-row">
        <input type="checkbox" data-id="${escapeHtml(d.id)}" ${assignPicked.has(d.id) ? "checked" : ""} onchange="pickAssign(this)">
        <span class="dot" style="background:${d.online ? "var(--ok-dot)" : "var(--off-dot)"}" title="${d.online ? "Online" : "Mất kết nối"}"></span>
        <span class="who"><b class="ellip">${escapeHtml(deviceLabel(d) || d.id)}</b><small class="ellip">${escapeHtml(d.remote_ip ? "IP " + d.remote_ip : d.id)}</small></span>
        ${now}
      </label>`;
    }).join(""));
  updateAssignCount();
}

function updateAssignCount() {
  const before = new Set(cachedDevices.filter(d => d.proxy_id === assignProxyId).map(d => d.id));
  const adds = [...assignPicked].filter(id => !before.has(id)).length;
  const removes = [...before].filter(id => !assignPicked.has(id)).length;
  const changes = [adds ? `thêm ${adds}` : "", removes ? `gỡ ${removes}` : ""].filter(Boolean).join(", ");
  document.getElementById("assignCount").innerText = `Đã chọn ${assignPicked.size} máy${changes ? ` (${changes})` : ""}`;
}

function pickAssign(el) {
  if (el.checked) assignPicked.add(el.dataset.id);
  else assignPicked.delete(el.dataset.id);
  updateAssignCount();
}

// Ticks or unticks every phone the search shows.
function assignPickShown(on) {
  for (const d of assignShownDevices()) {
    if (on) assignPicked.add(d.id);
    else assignPicked.delete(d.id);
  }
  renderAssignList();
}

async function saveProxyAssign(btn) {
  const p = proxyById(assignProxyId);
  if (!p) return;
  btn.disabled = true;
  if (assignPicked.size && p.status !== "live" && p.status !== "dead") showToast(`Đang kiểm tra proxy ${p.name}…`);
  try {
    const [ok, data] = await api(`/api/v1/admin/proxies/${encodeURIComponent(p.id)}/devices`, "PUT", { device_ids: [...assignPicked] }, "Không gán được máy");
    if (!ok) return;
    closeDialog("proxyAssignDialog");
    const parts = [data.assigned ? `gán ${data.assigned} máy` : "", data.released ? `gỡ ${data.released} máy` : ""].filter(Boolean);
    showToast(parts.length ? `Proxy ${p.name}: đã ${parts.join(", ")}` : "Không có gì thay đổi");
  } finally {
    btn.disabled = false;
    loadProxies();
    loadDevices();
  }
}

// ---------- Settings panel ----------

function toggleSettings(open) {
  const el = document.getElementById("settingsPanel");
  el.hidden = open === undefined ? !el.hidden : !open;
  document.getElementById("settingsToggle").setAttribute("aria-expanded", String(!el.hidden));
}

function openSettings() { toggleSettings(true); }

// ---------- Dialogs ----------

function closeDialog(id) {
  const d = document.getElementById(id);
  if (d.open) d.close();
}

// A confirmation in the page's own style instead of the browser's confirm().
// Resolves true when the person agrees.
function askConfirm({ title, message, ok = "Đồng ý", danger = false }) {
  return new Promise(resolve => {
    const dlg = document.getElementById("confirmDialog");
    document.getElementById("confirmTitle").innerText = title;
    document.getElementById("confirmMsg").innerText = message || "";
    const yes = document.getElementById("confirmYes");
    const no = document.getElementById("confirmNo");
    yes.innerText = ok;
    yes.className = "btn " + (danger ? "danger-solid" : "primary");
    const done = (v) => {
      yes.onclick = null; no.onclick = null; dlg.onclose = null;
      if (dlg.open) dlg.close();
      resolve(v);
    };
    yes.onclick = () => done(true);
    no.onclick = () => done(false);
    dlg.onclose = () => done(false);
    dlg.showModal();
    no.focus();
  });
}

// ---------- Loading ----------

async function refreshAll() {
  try {
    await Promise.all([
      loadSettings(),
      loadGroups().then(loadCatalog),
      loadDevices(),
      loadTelemetry(),
      loadAllocation(),
      loadStats(),
      loadProxies(),
    ]);
    renderDevices();
    // Proxies name their phones: render again now that both lists are in.
    renderProxies();
  } catch (e) {
    console.error(e);
  }
}

async function loadSettings() {
  const res = await apiFetch("/api/v1/admin/settings");
  if (!res.ok) return;
  const data = await res.json();
  document.getElementById("passBanner").hidden = !data.admin.must_change_pass;
  fillSettings(data.settings);
}

async function loadDevices() {
  const res = await apiFetch("/api/v1/admin/devices");
  if (!res.ok) return;
  const devices = await res.json();
  // The server sends phones in no set order: sort by the shown name
  // ("Máy 2" before "Máy 10") so rows stay put between refreshes.
  devices.sort((a, b) => deviceLabel(a).localeCompare(deviceLabel(b), "vi", { numeric: true, sensitivity: "base" })
    || a.id.localeCompare(b.id));
  cachedDevices = devices;
  renderDevices();
  renderDrawer();
}

async function loadGroups() {
  const res = await apiFetch("/api/v1/admin/groups");
  if (!res.ok) return;
  cachedGroups = await res.json();
  if (!selectedGroup()) {
    const g = cachedGroups.find(x => x.enabled) || cachedGroups[0];
    selectedGroupId = g ? g.id : "";
  }
  renderGroups();
}

async function loadCatalog() {
  const res = await apiFetch("/api/v1/admin/catalog");
  if (!res.ok) return;
  cachedCatalog = await res.json();
  renderGroups();
  if (document.getElementById("rhythmDialog").open) renderRhythm(false);
}

async function loadTelemetry() {
  const res = await apiFetch("/api/v1/admin/telemetry");
  if (!res.ok) return;
  cachedTelemetry = await res.json();
  renderTelemetry();
}

async function loadAllocation() {
  const res = await apiFetch("/api/v1/admin/allocation");
  if (!res.ok) return;
  cachedAlloc = await res.json();
  renderAllocation();
}

async function loadStats() {
  const res = await apiFetch("/api/v1/admin/stats");
  if (!res.ok) return;
  cachedListens = (await res.json()).listens;
  const l = cachedListens || { total: 0, by_platform: {} };
  document.getElementById("tListens").innerText = (l.total || 0).toLocaleString("vi-VN");
  const parts = PLATFORMS.filter(p => (l.by_platform || {})[p.id]).map(p => `${p.short} ${l.by_platform[p.id].toLocaleString("vi-VN")}`);
  document.getElementById("tListensTile").title = "Bài đã nghe hết thời gian nghe, tính từ 0 giờ (giờ server)" + (parts.length ? ". " + parts.join(" · ") : "");
}

// The iPhone reports the new playback state a moment after it gets the
// command; look again then instead of waiting for the 5s refresh.
function refreshDevicesSoon() {
  setTimeout(loadDevices, 1500);
  setTimeout(loadDevices, 4000);
}

// ---------- Devices: state of a phone ----------

function deviceOn(d) {
  return !!(d.enabled || d.worker_running);
}

function shortcutStale(d) {
  if (!d.supports_ack) return false;
  const p = secondsAgo(d.last_shortcut_poll_at);
  return p === null || p > shortcutStaleSec();
}

// The phone's platforms paused for errors (server: models.PlatformIssue
// with level > 0), leaving out those turned off on the dashboard.
function pausedIssues(d) {
  const off = d.disabled_platforms || [];
  return (d.platform_issues || []).filter(i => i.level > 0 && !off.includes(i.platform));
}

// The iPhone said the platform's app is not installed (app 4.6+): no timer
// ends this pause, and "Đã sửa tài khoản" does not apply.
function waitsForApp(issue) {
  return issue.reason === "not_installed";
}

// A pause whose retry already started: waiting for the next album of it.
function retrying(issue) {
  if (waitsForApp(issue)) return false;
  const left = secondsUntil(issue.blocked_until);
  return left !== null && left <= 0;
}

const KINDS = {
  playing: { label: "Đang phát", cls: "b-ok", dot: "var(--ok-dot)" },
  running: { label: "Đang chạy", cls: "b-info", dot: "var(--primary)" },
  waiting: { label: "Đang chờ", cls: "b-info", dot: "var(--primary)" },
  paused: { label: "Nhạc dừng", cls: "b-warn", dot: "var(--warn-dot)" },
  shortcut: { label: "Shortcuts dừng", cls: "b-warn", dot: "var(--warn-dot)" },
  lost: { label: "Mất kết nối", cls: "b-bad", dot: "var(--bad-dot)" },
  off: { label: "Đang tắt", cls: "b-off", dot: "var(--off-dot)" },
};

function deviceKind(d) {
  if (!deviceOn(d)) return "off";
  if (!d.online) return "lost";
  if (shortcutStale(d)) return "shortcut";
  if (d.supports_playback && d.playback_state === "playing") return "playing";
  if (!d.worker_running || (d.current_state || "").startsWith("Chờ")) return "waiting";
  if (d.supports_playback && d.playback_state === "paused") return "paused";
  return "running";
}

// What needs someone for this phone, most urgent first.
function deviceIssues(d) {
  const out = [];
  if (!deviceOn(d)) return out;
  if (!d.online) {
    const sec = secondsAgo(d.offline_since);
    out.push({ text: sec === null ? "Mất kết nối" : `Mất kết nối ${fmtDur(sec)}`, sev: "bad" });
    return out;
  }
  if (shortcutStale(d)) {
    out.push({ text: secondsAgo(d.last_shortcut_poll_at) === null ? "Shortcuts chưa chạy" : `Shortcuts dừng từ ${hhmm(d.last_shortcut_poll_at)}`, sev: "warn" });
  }
  for (const i of pausedIssues(d)) {
    if (retrying(i)) continue;
    const p = platformLabel(i.platform);
    if (waitsForApp(i)) out.push({ text: `Chưa cài app ${p}`, sev: "warn" });
    else out.push({ text: `${p}: mở album mà không phát (có thể tài khoản bị thoát)${i.level > 1 ? `, lần ${i.level}` : ""}`, sev: "warn", retry: i.platform });
  }
  const dup = secondsAgo(d.duplicate_suspected_at);
  if (dup !== null && dup <= 600) out.push({ text: "Nghi 2 iPhone dùng chung Device ID", sev: "warn" });
  return out;
}

// The album a phone is on (or about to open) and its group's name.
function deviceAlbum(d) {
  const it = cachedCatalog[d.current_album_idx];
  if (!it) return null;
  const g = cachedGroups.find(x => x.id === it.group_id);
  return { item: it, group: g ? g.name : "" };
}

// ---------- Devices: rendering ----------

function renderDevices() {
  const devs = cachedDevices;
  const kinds = new Map(devs.map(d => [d.id, deviceKind(d)]));
  const issues = devs.map(d => ({ d, list: deviceIssues(d) })).filter(x => x.list.length);
  const issueCount = issues.reduce((n, x) => n + x.list.length, 0);

  document.getElementById("tOnline").innerText = devs.filter(d => d.online).length;
  document.getElementById("tTotal").innerText = devs.length;
  document.getElementById("tPlaying").innerText = devs.filter(d => kinds.get(d.id) === "playing").length;
  document.getElementById("tIssues").innerText = issueCount;
  document.getElementById("tIssuesTile").classList.toggle("warn", issueCount > 0);
  document.getElementById("devCount").innerText = `(${devs.length})`;

  // Cần xử lý
  document.getElementById("issuesTitle").innerText = `Cần xử lý (${issueCount})`;
  setHtml("issuesList", issueCount === 0
    ? `<div class="empty ok-text">Không có việc gì cần xử lý</div>`
    : issues.flatMap(({ d, list }) => list.map(x => `
    <div class="issue" data-id="${escapeHtml(d.id)}">
      <span class="dot" style="background:${x.sev === "bad" ? "var(--bad-dot)" : "var(--warn-dot)"}"></span>
      <strong>${escapeHtml(deviceLabel(d) || d.id)}</strong>
      <button class="btn sm b-blue" onclick="identifyDevice(this.closest('[data-id]').dataset.id, this)" ${d.online && d.supports_identify ? "" : "disabled"} title="${!d.online ? "Chỉ ping được máy đang online" : (!d.supports_identify ? "Cần app 4.5 trở lên" : "Hiện tên máy này trên chính iPhone đó")}"><i class="fas fa-map-marker-alt" aria-hidden="true"></i>Ping</button>
      <span class="txt">${escapeHtml(x.text)}</span>
      ${x.retry ? `<button class="btn sm primary" data-platform="${escapeHtml(x.retry)}" onclick="retryPlatform(this.closest('[data-id]').dataset.id, this.dataset.platform, this)" title="Đã đăng nhập lại trên iPhone: máy mở lại album của nền tảng này"><i class="fas fa-check" aria-hidden="true"></i>Đã sửa tài khoản</button>` : ""}
      <button class="btn sm b-gray" onclick="openDrawer(this.closest('[data-id]').dataset.id)"><i class="fas fa-eye" aria-hidden="true"></i>Xem máy</button>
    </div>`)).join(""));

  // Chips
  const match = {
    all: () => true,
    playing: d => kinds.get(d.id) === "playing",
    issue: d => deviceIssues(d).length > 0,
    lost: d => kinds.get(d.id) === "lost",
    off: d => kinds.get(d.id) === "off",
    vpn: d => !!d.proxy_id,
  };
  const chips = [["all", "Tất cả"], ["playing", "Đang phát"], ["issue", "Cần xử lý"], ["lost", "Mất kết nối"], ["off", "Đang tắt"], ["vpn", "Có VPN"]];
  setHtml("devChips", chips.map(([k, label]) => `<button class="chip${devFilter === k ? " on" : ""}" style="height:32px" aria-pressed="${devFilter === k}" onclick="setDevFilter('${k}')">${label}<span class="n">${devs.filter(match[k]).length}</span></button>`).join(""));

  // Rows: one phone a row, every action on it.
  const kw = (document.getElementById("devSearch").value || "").trim().toLowerCase();
  const shown = devs.filter(match[devFilter] || match.all).filter(d => !kw ||
    deviceLabel(d).toLowerCase().includes(kw) || (d.name || "").toLowerCase().includes(kw) || d.id.toLowerCase().includes(kw));
  if (devs.length === 0) {
    setHtml("devList", `<div class="empty">Chưa có iPhone nào kết nối. Mở app MusicBridge trên iPhone và bấm Kết nối.</div>`);
    return;
  }
  if (shown.length === 0) {
    setHtml("devList", `<div class="empty">Không có máy nào khớp.</div>`);
    return;
  }
  setHtml("devList", shown.map(d => {
    const kind = kinds.get(d.id);
    const k = KINDS[kind];
    const on = deviceOn(d);
    const a = deviceAlbum(d);
    const label = deviceLabel(d) || d.id;
    const playingNow = on && d.online && a && d.current_tracks > 0;
    const problem = deviceIssues(d)[0];
    let now;
    if (problem && (kind === "lost" || kind === "shortcut")) {
      now = `<span class="ellip ${problem.sev === "bad" ? "bad-text" : "warn-text"}" style="font-weight:600">${escapeHtml(problem.text)}</span>`;
    } else if (playingNow) {
      now = `<i class="sq" style="background:${platformOf(a.item.platform).color}"></i><span class="ellip" title="${escapeHtml(a.item.title)}${a.group ? " · " + escapeHtml(a.group) : ""}">${escapeHtml(a.item.title)}</span><small>Bài ${d.current_track_num}/${d.current_tracks}</small>`;
    } else {
      now = `<span class="badge ${k.cls}">${k.label}</span><span class="ellip muted">${escapeHtml(on ? (d.current_state || "") : "")}</span>`;
    }
    const off = d.disabled_platforms || [];
    const pills = PLATFORMS.map(p => {
      const pOn = !off.includes(p.id);
      const issue = (d.platform_issues || []).find(i => i.platform === p.id && i.level > 0);
      let state = "Đang hoạt động";
      if (!pOn) state = "Đang tắt";
      else if (issue && waitsForApp(issue)) state = "Chưa cài app";
      else if (issue && retrying(issue)) state = "Đang thử lại";
      else if (issue) state = "Lỗi tài khoản";
      const active = pOn && !issue;
      const title = `${p.label}: ${state.toLowerCase()}. Bấm để ${pOn ? "tắt" : "bật"}`;
      return `<button class="pill ${active ? "on" : "no"}" style="--pc:${p.color}" title="${escapeHtml(title)}" aria-pressed="${pOn}" data-p="${p.id}" onclick="setDevicePlatform(this.closest('[data-id]').dataset.id, this.dataset.p, this.getAttribute('aria-pressed') !== 'true', this)"><span class="pn"><span class="pi">${PLATFORM_ICON[p.id]}</span>${p.short}</span><span class="ps">${state}</span></button>`;
    }).join("");
    let conn;
    if (!d.online) conn = `<span class="bad-text">Mất kết nối</span>`;
    else if (shortcutStale(d)) conn = `<span class="warn-text">Online · Shortcuts dừng</span>`;
    else {
      const poll = secondsAgo(d.last_shortcut_poll_at);
      conn = `<span class="ok-text">Online</span><span class="muted">${poll === null ? "" : " · " + fmtAgo(poll)}</span>`;
    }
    // Under the connection: the phone's IP. With a VPN, the address the
    // internet sees through its proxy (the phone's own one is in the title).
    const vpn = vpnInfo(d);
    let ipLine = "";
    if (vpn) {
      // Connected: the IP the internet sees through the proxy. Otherwise the
      // VPN state, and the phone's own IP, which is what it still uses.
      const shown = d.tunnel_state === "connected" && vpn.ip ? "IP " + vpn.ip
        : vpn.label + (d.remote_ip ? " · IP " + d.remote_ip : "");
      ipLine = `<span class="conn-line ${vpn.cls}" title="${escapeHtml(vpnTitle(d, vpn))}"><i class="fas fa-shield-alt" aria-hidden="true"></i> ${escapeHtml(shown)}</span>`;
    } else if (d.remote_ip) {
      ipLine = `<span class="conn-line muted" title="IP của máy (mạng gốc), không dùng VPN">IP ${escapeHtml(d.remote_ip)}</span>`;
    }
    const vpnIcon = vpn ? `<i class="fas fa-shield-alt vpn-ico ${vpn.cls}" title="${escapeHtml(vpnTitle(d, vpn))}" aria-label="${escapeHtml(vpn.label)}"></i>` : "";
    const pingOk = d.online && d.supports_identify;
    const pingTitle = !d.online ? "Chỉ ping được máy đang online" : (!d.supports_identify ? "Cần app 4.5 trở lên" : "Hiện tên máy này trên chính iPhone đó");
    return `<div class="dev-row dev-cols" data-id="${escapeHtml(d.id)}">
      <span class="dot" style="background:${k.dot}" title="${k.label}"></span>
      <button class="dev-name" onclick="openDrawer(this.closest('[data-id]').dataset.id)" title="Chi tiết ${escapeHtml(label)}"><strong>${escapeHtml(label)}${vpnIcon}</strong><small>${escapeHtml(d.name && d.name !== label ? d.name : (d.os_version || ""))}</small></button>
      ${switchHtml(on, (on ? "Tắt phát nhạc " : "Bật phát nhạc ") + label, "setDeviceEnabled(this.closest('[data-id]').dataset.id, this.getAttribute('aria-checked') !== 'true', this)", true)}
      <span class="dev-now">${now}</span>
      <span class="plats">${pills}</span>
      <span class="conn"><span class="conn-line">${conn}</span>${ipLine}</span>
      <span class="acts">
        <button class="btn sm b-blue" onclick="identifyDevice(this.closest('[data-id]').dataset.id, this)" ${pingOk ? "" : "disabled"} title="${escapeHtml(pingTitle)}"><i class="fas fa-map-marker-alt" aria-hidden="true"></i>Ping</button>
        <button class="btn sm b-amber" onclick="openRenameDialog(this.closest('[data-id]').dataset.id)"><i class="fas fa-pen" aria-hidden="true"></i>Đổi tên</button>
        <button class="btn sm danger" onclick="deleteDevice(this.closest('[data-id]').dataset.id)"><i class="fas fa-trash-alt" aria-hidden="true"></i>Xoá</button>
      </span>
    </div>`;
  }).join(""));
}

function setDevFilter(k) {
  devFilter = k;
  renderDevices();
}

function showIssues() {
  if (currentPage() !== "devices") location.hash = "devices";
  // After the hash change has shown the page.
  setTimeout(() => document.getElementById("issuesBox").scrollIntoView({ behavior: "smooth", block: "center" }), 0);
}

// ---------- Devices: actions ----------

async function setDeviceEnabled(id, on, el) {
  if (!on && !(await askConfirm({ title: `Tắt ${shortName(id)}?`, message: "Máy dừng nhạc ngay và không tự phát lại cho tới khi bật.", ok: "Tắt máy", danger: true }))) return;
  if (on && !(await askConfirm({ title: `Bật ${shortName(id)}?`, message: "Máy bắt đầu phát album của các nhóm đang bật.", ok: "Bật máy" }))) return;
  if (el) el.disabled = true;
  try {
    const [ok, data] = await api(`/api/v1/admin/devices/${encodeURIComponent(id)}/${on ? "start" : "stop"}`, "POST", undefined, "Không đổi được trạng thái");
    if (ok) {
      showToast(on
        ? (data.waiting ? `Đã bật ${shortName(id)}: sẽ tự phát khi iPhone kết nối` : `Đã bật ${shortName(id)}`)
        : `Đã tắt ${shortName(id)}: dừng phát nhạc`);
    }
  } finally {
    await loadDevices();
    refreshDevicesSoon();
    loadTelemetry();
  }
}

// The batch actions: turn every phone On, every phone Off, or ping every
// online phone so each shows its own name.
async function batchAction(action) {
  const n = cachedDevices.length;
  if (n === 0) return showToast("Chưa có thiết bị nào");
  const online = cachedDevices.filter(d => d.online).length;
  if (action === "identify_all" && online === 0) return showToast("Không có máy nào online để ping");
  const q = {
    enable_all: { title: `Bật tất cả ${n} máy?`, message: "Máy đang phát giữ nguyên album. Máy offline tự phát khi kết nối.", ok: "Bật tất cả" },
    stop_all: { title: `Tắt tất cả ${n} máy?`, message: "Dừng nhạc trên mọi máy. Máy giữ trạng thái tắt cho tới khi bật lại.", ok: "Tắt tất cả", danger: true },
    identify_all: { title: `Ping ${online} máy?`, message: `Mỗi iPhone hiện tên của nó trong ${IDENTIFY_SEC} giây. Nhạc vẫn phát.`, ok: "Ping" },
  }[action];
  if (!(await askConfirm(q))) return;
  const [ok, data] = await api("/api/v1/admin/devices/batch-action", "POST", { action });
  if (!ok) return;
  let msg;
  if (action === "identify_all") {
    msg = data.sent ? `Đã ping ${data.sent} máy` : "Không ping được máy nào";
    if (data.old_app) msg += ` (${data.old_app} máy dùng app cũ, cần bản 4.5)`;
  } else if (action === "enable_all") {
    msg = `Đã bật: ${data.started} máy bắt đầu phát`;
    if (data.running) msg += `, ${data.running} máy đang phát giữ nguyên`;
    if (data.waiting) msg += `, ${data.waiting} máy offline sẽ tự phát khi kết nối`;
  } else {
    msg = `Đã tắt ${data.stopped} máy`;
    if (data.offline) msg += ` (${data.offline} máy offline sẽ dừng khi kết nối lại)`;
  }
  showToast(msg, 4500);
  loadDevices();
  refreshDevicesSoon();
  loadTelemetry();
}

async function retryPlatform(id, platform, el) {
  if (!(await askConfirm({ title: `${shortName(id)}: đã sửa ${platformLabel(platform)}?`, message: `Chỉ bấm khi đã đăng nhập lại ${platformLabel(platform)} trên iPhone. Máy mở lại album ${platformLabel(platform)} từ album kế tiếp.`, ok: "Đã sửa, phát lại" }))) return;
  if (el) el.disabled = true;
  const [ok] = await api(`/api/v1/admin/devices/${encodeURIComponent(id)}/platforms/${encodeURIComponent(platform)}/retry`, "POST", undefined, "Không ghi được");
  if (ok) showToast(`${shortName(id)}: mở lại album ${platformLabel(platform)} từ album kế tiếp`, 4000);
  await loadDevices();
  loadTelemetry();
}

async function setDevicePlatform(id, platform, on, el) {
  const d = cachedDevices.find(x => x.id === id);
  if (!d) return;
  const off = new Set(d.disabled_platforms || []);
  if (on) off.delete(platform); else off.add(platform);
  if (off.size >= PLATFORMS.length) return showToast("Phải bật ít nhất một nền tảng cho mỗi máy");
  const q = on
    ? { title: `Bật ${platformLabel(platform)} cho ${shortName(id)}?`, message: "Máy có thể phát album của nền tảng này từ album kế tiếp.", ok: "Bật" }
    : { title: `Tắt ${platformLabel(platform)} cho ${shortName(id)}?`, message: "Nếu máy đang phát nền tảng này, máy dừng và chuyển sang nền tảng khác.", ok: "Tắt", danger: true };
  if (!(await askConfirm(q))) return;
  if (el) el.disabled = true;
  const [ok] = await api(`/api/v1/admin/devices/${encodeURIComponent(id)}`, "PUT", { platforms: { [platform]: on } }, "Không lưu được nền tảng");
  if (ok) showToast(`${on ? "Đã bật" : "Đã tắt"} ${platformLabel(platform)} cho ${shortName(id)}`);
  await loadDevices();
  refreshDevicesSoon();
  loadTelemetry();
}

async function identifyDevice(id, el) {
  if (el) el.disabled = true;
  const [ok, data] = await api(`/api/v1/admin/devices/${encodeURIComponent(id)}/identify`, "POST", undefined, "Không ping được");
  if (ok) showToast(`Đã ping: iPhone hiện "${data.label}" trong ${data.duration_sec} giây`);
  await loadDevices();
  refreshDevicesSoon();
  loadTelemetry();
}

async function deleteDevice(id) {
  if (!(await askConfirm({ title: `Xoá ${shortName(id)}?`, message: "Máy biến mất khỏi danh sách, tên hiển thị đã đặt cũng bị xoá. Máy hiện lại khi app kết nối.", ok: "Xoá máy", danger: true }))) return;
  await apiFetch(`/api/v1/admin/devices/${encodeURIComponent(id)}`, { method: "DELETE" });
  closeDrawer();
  showToast("Đã xoá máy");
  loadDevices();
}

// ---------- Device drawer ----------

function openDrawer(id) {
  drawerId = id;
  document.getElementById("drawer").hidden = false;
  document.getElementById("drawerBackdrop").hidden = false;
  document.getElementById("drawerBody")._html = null;
  renderDrawer();
  const close = document.querySelector("#drawer .d-close");
  if (close) close.focus();
}

function closeDrawer() {
  drawerId = null;
  document.getElementById("drawer").hidden = true;
  document.getElementById("drawerBackdrop").hidden = true;
}

document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && drawerId && !document.querySelector("dialog[open]")) closeDrawer();
});

function identifyNote(d) {
  const sec = secondsAgo(d.identify_at);
  if (sec === null || sec > 600 || !d.identify_state) return "";
  const at = hhmm(d.identify_at);
  switch (d.identify_state) {
    case "sent": return sec <= 20 ? "Đã gửi ping, chờ iPhone hiện…" : `Ping lúc ${at}: iPhone không báo đã hiện`;
    case "shown": return sec <= IDENTIFY_SEC ? `iPhone đang hiện tên (còn ${IDENTIFY_SEC - sec}s)` : `Đã hiện lúc ${at}, chưa ai bấm Đã thấy`;
    case "seen": return `Đã có người bấm Đã thấy lúc ${at}`;
    case "expired": return `Hết ${IDENTIFY_SEC} giây lúc ${at}, chưa ai bấm Đã thấy`;
  }
  return "";
}

function renderDrawer() {
  if (!drawerId) return;
  const d = cachedDevices.find(x => x.id === drawerId);
  const body = document.getElementById("drawerBody");
  if (!d) { closeDrawer(); return; }
  const label = deviceLabel(d) || d.id;
  const on = deviceOn(d);
  const a = deviceAlbum(d);
  const off = d.disabled_platforms || [];

  let note = on ? "Tự phát, tự thử lại khi lỗi" : "Đang tắt: không phát nhạc";
  if (d.stopped_by_user) note = "Đã tắt: không tự phát lại cho tới khi bật" + (d.stop_undelivered ? ". Lệnh dừng gửi khi iPhone kết nối lại" : "");
  else if (d.enabled && !d.online) note = "Đang bật: sẽ tự phát khi iPhone kết nối";

  let now;
  if (on && a && d.current_tracks > 0) {
    const p = platformOf(a.item.platform);
    const pct = Math.round(100 * Math.min(d.current_track_num, d.current_tracks) / d.current_tracks);
    now = `<div class="row" style="flex-wrap:nowrap; gap:12px">
      <span style="width:44px; height:44px; border-radius:10px; background:var(--off-soft); color:${p.color}; display:flex; align-items:center; justify-content:center">${ICON.disc}</span>
      <div style="flex:1; min-width:0"><div style="font-weight:600" class="ellip">${escapeHtml(a.item.title)}</div>
      <div class="muted small">${escapeHtml(p.label)}${a.group ? " · " + escapeHtml(a.group) : ""} · Bài ${d.current_track_num}/${d.current_tracks}</div>
      <div class="bar thin" style="margin-top:8px"><span style="width:${pct}%; background:${p.color}"></span></div></div></div>`;
  } else {
    now = `<div class="muted">${escapeHtml(on ? (d.current_state || "Chưa phát") : "Không phát")}</div>`;
  }

  const plats = PLATFORMS.map(p => {
    const pOn = !off.includes(p.id);
    const issue = (d.platform_issues || []).find(i => i.platform === p.id && i.level > 0);
    let st = "";
    if (pOn && issue) {
      if (waitsForApp(issue)) st = `<span class="badge b-warn" title="${escapeHtml(issue.message || "")}">Chưa cài app</span>`;
      else if (retrying(issue)) st = `<span class="badge b-info" title="Chờ album kế tiếp của nền tảng này">Đang thử lại</span>`;
      else st = `<span class="badge b-warn" title="${escapeHtml(issue.message || "")}">Lỗi tài khoản</span><button class="btn sm primary" data-platform="${p.id}" onclick="retryPlatform(drawerId, this.dataset.platform, this)" title="Đã đăng nhập lại trên iPhone"><i class="fas fa-check" aria-hidden="true"></i>Đã sửa</button>`;
    }
    return `<div class="plat-row"><i class="sq" style="background:${p.color}"></i><span class="grow" style="font-weight:500">${p.label}</span>${st}
      ${switchHtml(pOn, (pOn ? "Tắt " : "Bật ") + p.label, `setDevicePlatform(drawerId, '${p.id}', this.getAttribute('aria-checked') !== 'true', this)`, true)}</div>`;
  }).join("");

  const offSec = secondsAgo(d.offline_since);
  const server = d.online ? `<b class="ok-text">Online</b>` : `<b class="bad-text">Mất kết nối${offSec === null ? "" : " · " + fmtDur(offSec)}</b>`;
  let sc;
  const poll = secondsAgo(d.last_shortcut_poll_at);
  if (!d.supports_ack) sc = `<b class="warn-text">App cũ</b>`;
  else if (poll === null) sc = `<b class="bad-text">Chưa chạy</b>`;
  else if (poll > shortcutStaleSec()) sc = `<b class="bad-text">Dừng · ${fmtAgo(poll)}</b>`;
  else sc = `<b class="ok-text">Chạy · ${fmtAgo(poll)}</b>`;
  let music = "<b>—</b>";
  if (d.online) {
    if (!d.supports_playback) music = `<b class="muted">Không rõ (app cũ)</b>`;
    else if (d.playback_state === "playing") music = `<b class="ok-text">Đang phát</b>`;
    else if (d.playback_state === "paused") music = `<b class="warn-text">Đang dừng</b>`;
    else music = `<b class="muted">Chờ báo</b>`;
  }
  const ack = secondsAgo(d.last_ack_at);
  const lastCmd = ack === null ? "<b>—</b>" : `<b>${escapeHtml((d.last_ack_action || "").replace(/^ACK_/, "").toLowerCase())} · ${hhmm(d.last_ack_at)}</b>`;
  const notes = [];
  const idn = identifyNote(d);
  if (idn) notes.push(idn);
  const dup = secondsAgo(d.duplicate_suspected_at);
  if (dup !== null && dup <= 600) notes.push("Nghi 2 iPhone dùng chung Device ID này: đổi ID trên một máy");

  const pingOk = d.online && d.supports_identify;
  const pingTitle = !d.online ? "Chỉ ping được máy đang online" : (!d.supports_identify ? `Cần app 4.5 trở lên (máy đang dùng ${d.client_version || "bản cũ"})` : "Hiện tên máy này trên chính iPhone đó");

  setHtml(body, `
    <div class="d-head">
      <div style="flex:1; min-width:0">
        <div class="row" style="flex-wrap:nowrap"><h2 style="font-size:20px" class="ellip">${escapeHtml(label)}</h2>
        <button class="icon-btn sm b-amber" onclick="openRenameDialog(drawerId)" aria-label="Đổi tên" title="Đổi tên"><i class="fas fa-pen" aria-hidden="true"></i></button></div>
        <div class="muted" style="margin-top:2px">${escapeHtml(d.name || "chưa báo tên")} · ${escapeHtml(d.os_version || "iOS")} · app ${escapeHtml(d.client_version || "cũ")}</div>
        <div class="muted small">ID ${escapeHtml(d.id)}</div>
      </div>
      <button class="icon-btn ghost d-close" onclick="closeDrawer()" aria-label="Đóng">${ICON.close}</button>
    </div>
    <div class="d-body">
      <div class="d-box row" style="flex-wrap:nowrap">
        <div class="grow"><div style="font-weight:600; font-size:15px">Phát nhạc</div><div class="muted small">${escapeHtml(note)}</div></div>
        ${switchHtml(on, on ? "Tắt phát nhạc" : "Bật phát nhạc", "setDeviceEnabled(drawerId, this.getAttribute('aria-checked') !== 'true', this)")}
      </div>
      <div><div class="d-label">Đang phát</div>${now}</div>
      <div><div class="d-label">Nền tảng</div><div class="card">${plats}</div></div>
      <div><div class="d-label">Kết nối</div><div class="kv">
        <div><small>Máy chủ</small>${server}</div>
        <div><small>Shortcuts</small>${sc}</div>
        <div><small>Nhạc</small>${music}</div>
        <div><small>Lệnh gần nhất</small>${lastCmd}</div>
        <div><small>IP máy (mạng gốc)</small><b>${escapeHtml(d.remote_ip || "—")}</b></div>
      </div></div>
      <div><div class="row" style="margin-bottom:8px"><div class="d-label grow" style="margin:0">VPN proxy</div><a class="small" href="#proxies" onclick="closeDrawer()">Quản lý proxy <i class="fas fa-arrow-right" aria-hidden="true"></i></a></div><div class="kv">
        ${(() => {
          const sel = `<select onchange="assignDeviceProxy(drawerId, this.value)" style="width:100%" aria-label="Proxy của máy này">
            <option value="">Không dùng proxy</option>
            ${proxyGroups().filter(g => g.proxies.length).map(g => `<optgroup label="${escapeHtml(proxyGroupLabel(g))}">${g.proxies.map(p => {
              const n = proxyUsers(p).filter(id => id !== d.id).length;
              const st = p.status === "live" ? "✓" : p.status === "dead" ? "✗" : "?";
              return `<option value="${escapeHtml(p.id)}"${d.proxy_id === p.id ? " selected" : ""}${p.status === "dead" && d.proxy_id !== p.id ? " disabled" : ""}>${escapeHtml(p.name)} ${st}${n ? ` · ${n} máy khác` : ""}</option>`;
            }).join("")}</optgroup>`).join("")}
          </select>`;
          const vpn = vpnInfo(d);
          let html = `<div style="grid-column:1 / -1"><small>Proxy</small>${sel}</div>`;
          if (vpn) {
            html += `<div><small>VPN trên máy</small><b class="${vpn.cls}">${escapeHtml(vpn.label.replace(/^VPN /, ""))}</b></div>`;
            html += `<div><small>IP ra ngoài</small><b>${escapeHtml(vpn.ip || "—")}</b></div>`;
          }
          return html;
        })()}
      </div></div>
      ${notes.length ? `<div class="d-box warn-text small">${notes.map(escapeHtml).join("<br>")}</div>` : ""}
      <div class="row">
        <button class="btn b-blue" onclick="identifyDevice(drawerId, this)" ${pingOk ? "" : "disabled"} title="${escapeHtml(pingTitle)}"><i class="fas fa-map-marker-alt" aria-hidden="true"></i>Ping máy này</button>
        <button class="btn b-gray" onclick="showDeviceLog(drawerId)"><i class="fas fa-list" aria-hidden="true"></i>Xem nhật ký</button>
        <span class="grow"></span>
        <button class="btn danger" onclick="deleteDevice(drawerId)"><i class="fas fa-trash-alt" aria-hidden="true"></i>Xoá máy</button>
      </div>
    </div>`);
}

function showDeviceLog(id) {
  const d = cachedDevices.find(x => x.id === id);
  closeDrawer();
  document.getElementById("logSec").scrollIntoView({ behavior: "smooth", block: "start" });
  document.getElementById("logSearch").value = d ? (deviceLabel(d) || d.id) : id;
  logKindFilter = "all";
  logPage = 1;
  renderTelemetry();
}

// ---------- Rename a phone ----------

let renamingDeviceId = null;

function openRenameDialog(id) {
  const d = cachedDevices.find(x => x.id === id);
  if (!d) return showToast("Máy này không còn trong danh sách");
  renamingDeviceId = id;
  document.getElementById("renameIphoneName").innerText = d.name || "chưa báo tên";
  document.getElementById("renameDeviceId").innerText = d.id;
  const input = document.getElementById("renameInput");
  input.value = d.display_name || "";
  input.placeholder = d.name || "VD: Máy 01";
  document.getElementById("renameDialog").showModal();
  input.focus();
  input.select();
}

function closeRenameDialog() {
  closeDialog("renameDialog");
  renamingDeviceId = null;
}

// Drops the typed name and saves: the phone shows its iPhone name again.
function useIphoneName() {
  document.getElementById("renameInput").value = "";
  document.getElementById("renameForm").requestSubmit();
}

document.getElementById("renameForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const id = renamingDeviceId;
  const displayName = document.getElementById("renameInput").value.trim();
  const [ok, data] = await api(`/api/v1/admin/devices/${encodeURIComponent(id)}`, "PUT", { display_name: displayName }, "Không lưu được tên");
  if (!ok) return;
  closeRenameDialog();
  showToast(data.display_name ? `Đã đổi tên thành "${data.display_name}"` : "Dùng lại tên iPhone");
  await loadDevices();
  renderTelemetry();
});

// ---------- Allocation (tab 1) ----------

// Phones may sit one off their target while they rotate.
function offTarget(playing, target) {
  return Math.abs(playing - target) > 1;
}

function renderAllocation() {
  const a = cachedAlloc;
  if (!a) return;
  const groups = a.groups || [];
  if (groups.length === 0) {
    setHtml("allocBars", `<div class="empty" style="padding:4px 16px">Chưa có nhóm nào bật có album: máy chờ. Bật nhóm ở khối Nhóm album.</div>`);
    setHtml("allocBody", "");
    return;
  }
  let bars = groups.map(g => {
    const segs = (g.platforms || []).filter(p => p.target > 0)
      .map(p => `<span style="width:${(100 * p.target / Math.max(1, g.target)).toFixed(1)}%; background:${platformOf(p.platform).color}" title="${escapeHtml(platformLabel(p.platform))}: ${p.playing}/${p.target}"></span>`).join("");
    return `<div class="alloc-row"><span class="ellip" style="font-weight:600" title="${escapeHtml(g.name)}">${escapeHtml(g.name)}</span>
      <div class="bar">${segs}</div>
      <span class="nums${offTarget(g.playing, g.target) ? " warn-text" : ""}"><strong>${g.playing}</strong> / ${g.target} máy</span></div>`;
  }).join("");
  const extra = [];
  extra.push(`${a.phones} máy đang phát`);
  extra.push(a.shortage_mode === "wait" ? "thiếu máy: giữ đúng %" : "thiếu máy: chia sang chỗ khác");
  if (a.waiting) extra.push(`${a.waiting} máy chưa có chỗ`);
  bars += `<div class="muted small" style="padding:0 12px">${escapeHtml(extra.join(" · "))}</div>`;
  setHtml("allocBars", bars);

  const rows = [];
  groups.forEach(g => {
    rows.push(`<tr><td><strong>${escapeHtml(g.name)}</strong></td><td>${g.phone_share}% máy · ${g.albums} album</td><td><strong>${g.target}</strong></td>
      <td class="${offTarget(g.playing, g.target) ? "warn-text" : ""}"><strong>${g.playing}</strong></td><td></td></tr>`);
    (g.platforms || []).forEach(r => {
      const note = (g.shares_on && r.share > 0 && r.albums === 0) ? `<span class="warn-text">Nhóm chưa có album ${escapeHtml(platformLabel(r.platform))}</span>` : "";
      rows.push(`<tr><td style="padding-left:28px"><span class="row"><i class="sq" style="background:${platformOf(r.platform).color}"></i>${escapeHtml(platformLabel(r.platform))}</span></td>
        <td>${g.shares_on ? r.share + "%" : "theo album"} · ${r.albums} album</td><td>${r.target}</td>
        <td class="${offTarget(r.playing, r.target) ? "warn-text" : ""}">${r.playing}</td><td>${note}</td></tr>`);
    });
  });
  (a.platforms || []).forEach(r => {
    const why = [];
    if (r.account_issue) why.push(`${r.account_issue} lỗi tài khoản`);
    if (r.not_installed) why.push(`${r.not_installed} chưa cài app`);
    if (r.off) why.push(`${r.off} đã tắt`);
    rows.push(`<tr><td><span class="row"><i class="sq" style="background:${platformOf(r.platform).color}"></i><strong>Tổng ${escapeHtml(platformLabel(r.platform))}</strong></span></td>
      <td>${r.able}/${a.phones} máy phát được</td><td>${r.target}</td><td class="${offTarget(r.playing, r.target) ? "warn-text" : ""}">${r.playing}</td>
      <td>${why.length ? `<span class="warn-text">${escapeHtml(why.join(", "))}</span>` : ""}</td></tr>`);
  });
  setHtml("allocBody", rows.join(""));
}

// ---------- Album groups ----------

function selectedGroup() {
  return cachedGroups.find(g => g.id === selectedGroupId) || null;
}

// The albums of the groups switched on: the albums phones play.
function activeCatalog() {
  const on = new Set(cachedGroups.filter(g => g.enabled).map(g => g.id));
  return cachedCatalog.filter(it => on.has(it.group_id));
}

function savedShares(g) {
  const out = {};
  PLATFORMS.forEach(p => { out[p.id] = (g.shares || {})[p.id] || 0; });
  return out;
}

function sharesSet(v) {
  return PLATFORMS.some(p => v[p.id] > 0);
}

// The % shown in a group's boxes: what is being typed, else what is saved,
// else the default for a group with none saved.
function shownShares(g) {
  if (shareDraft[g.id]) return shareDraft[g.id];
  const v = savedShares(g);
  return sharesSet(v) ? v : { ...DEFAULT_SHARES };
}

function sameShares(a, b) {
  return PLATFORMS.every(p => (a[p.id] || 0) === (b[p.id] || 0));
}

function sharesTotal(v) {
  return PLATFORMS.reduce((n, p) => n + (v[p.id] || 0), 0);
}

function segsHtml(src) {
  const total = PLATFORMS.reduce((n, p) => n + (src[p.id] || 0), 0);
  if (!total) return "";
  return PLATFORMS.filter(p => src[p.id] > 0).map(p => `<span style="width:${(100 * src[p.id] / total).toFixed(1)}%; background:${p.color}" title="${p.label} ${Math.round(100 * src[p.id] / total)}%"></span>`).join("");
}

// What a group's % boxes say under them, and whether Lưu % can save.
function shareStatus(g, v) {
  const total = sharesTotal(v);
  const saved = savedShares(g);
  const dirty = !sameShares(v, saved);
  const warn = [];
  PLATFORMS.forEach(p => {
    if (v[p.id] > 0 && !((g.platform_counts || {})[p.id])) warn.push(`chưa có album ${p.short}`);
  });
  let text, cls;
  if (total !== 0 && total !== 100) { text = `Tổng ${total}%: cần đúng 100% mới lưu được`; cls = "bad-text"; }
  else if (total === 0) { text = "Tổng 0%: chia theo số album từng nền tảng"; cls = "ok-text"; }
  else { text = "Tổng 100% ✓"; cls = "ok-text"; }
  if (dirty) text += sharesSet(saved) ? " · chưa lưu" : " · chưa lưu (đang chia theo số album)";
  if (warn.length) text += " · " + warn.join(", ");
  return { text, cls, canSave: dirty && (total === 0 || total === 100), dirty };
}

function renderGroups() {
  const list = document.getElementById("groupList");
  // Don't redraw while someone is typing a % or pasting links.
  if (list.contains(document.activeElement) && document.activeElement.matches("input, textarea")) return;
  setHtml(list, cachedGroups.length === 0
    ? `<div class="empty">Chưa có nhóm. Bấm Nhóm mới.</div>`
    : cachedGroups.map(g => {
      const v = shownShares(g);
      const st = shareStatus(g, v);
      const sub = g.enabled
        ? (g.album_count ? `${g.album_count} album · ${g.phone_share}% máy` : "Chưa có album")
        : `${g.album_count} album · đang tắt`;
      const boxes = PLATFORMS.map(p => {
        const n = (g.platform_counts || {})[p.id] || 0;
        return `<label class="share"><span class="lbl"><i class="sq" style="background:${p.color}"></i>${p.short}</span>
          <span class="box"><input type="number" min="0" max="100" step="1" value="${v[p.id] || 0}" data-p="${p.id}" aria-label="% ${p.label} của ${escapeHtml(g.name)}" oninput="shareTyped(this)"><span class="muted">%</span></span>
          <small class="${n ? "" : "warn-text"}">${n} album</small></label>`;
      }).join("");
      return `<div class="g-card${g.enabled ? " on" : ""}" data-id="${escapeHtml(g.id)}">
        <div class="row" style="flex-wrap:nowrap">
          <span class="g-title"><strong class="ellip">${escapeHtml(g.name)}</strong><small>${escapeHtml(sub)}</small></span>
          <button class="btn sm b-amber" onclick="renameGroup(this.closest('[data-id]').dataset.id)" title="Đổi tên nhóm ${escapeHtml(g.name)}"><i class="fas fa-pen" aria-hidden="true"></i>Đổi tên</button>
          <button class="btn sm danger" onclick="deleteGroup(this.closest('[data-id]').dataset.id)" title="Xoá nhóm ${escapeHtml(g.name)} và album của nhóm"><i class="fas fa-trash-alt" aria-hidden="true"></i>Xoá</button>
          ${switchHtml(g.enabled, (g.enabled ? "Tắt nhóm " : "Bật nhóm ") + g.name, "setGroupEnabled(this.closest('[data-id]').dataset.id, this.getAttribute('aria-checked') !== 'true', this)")}
        </div>
        <div class="bar" data-bar>${segsHtml(sharesSet(v) ? v : (g.platform_counts || {}))}</div>
        <div class="share-row">${boxes}</div>
        <div class="row"><span class="small grow ${st.cls}" data-status>${escapeHtml(st.text)}</span>
          <button class="btn sm primary" data-save onclick="saveShares(this.closest('[data-id]').dataset.id)" ${st.canSave ? "" : "disabled"}><i class="fas fa-save" aria-hidden="true"></i>Lưu %</button></div>
        <div class="row"><span class="small grow muted">Link album</span>
          <a class="btn sm b-blue" href="https://check-album.amz.pw" target="_blank" rel="noopener noreferrer" title="Mở check-album.amz.pw trong tab mới"><i class="fas fa-search" aria-hidden="true"></i>Quét album</a></div>
        <textarea class="g-links" rows="${linkRows(g.id)}" placeholder="Dán link album, mỗi dòng 1 link. Xoá dòng để bỏ album." aria-label="Link album của ${escapeHtml(g.name)}" oninput="linksTyped(this)" spellcheck="false" wrap="off">${escapeHtml(shownLinks(g.id))}</textarea>
        <div class="row"><span class="small grow" data-detect>${linksStatusHtml(g.id, shownLinks(g.id))}</span>
          <button class="btn sm b-gray" onclick="resetLinks(this.closest('[data-id]').dataset.id)" data-reset ${linkDraft[g.id] !== undefined ? "" : "hidden"}><i class="fas fa-undo" aria-hidden="true"></i>Bỏ sửa</button>
          <button class="btn sm b-purple" onclick="openRhythm(this.closest('[data-id]').dataset.id)" title="Nhịp phát của cả nhóm, hoặc theo từng nền tảng"><i class="fas fa-sliders-h" aria-hidden="true"></i>Nhịp phát</button>
          <button class="btn sm primary" data-savelinks onclick="saveLinks(this.closest('[data-id]').dataset.id, this)" ${linksDiff(g.id, shownLinks(g.id)).changed ? "" : "disabled"}><i class="fas fa-save" aria-hidden="true"></i>Lưu album</button></div>
      </div>`;
    }).join(""));
}

// The group list was changed by hand: the next render must redraw it.
function list_html_reset() { document.getElementById("groupList")._html = null; }

// Typing a %: keep it as a draft and update that card's bar and status.
function shareTyped(input) {
  const card = input.closest("[data-id]");
  const g = cachedGroups.find(x => x.id === card.dataset.id);
  if (!g) return;
  const v = {};
  card.querySelectorAll("input[data-p]").forEach(el => { v[el.dataset.p] = Math.max(0, Math.min(100, parseInt(el.value, 10) || 0)); });
  shareDraft[g.id] = v;
  const st = shareStatus(g, v);
  const status = card.querySelector("[data-status]");
  status.innerText = st.text;
  status.className = "small grow " + st.cls;
  card.querySelector("[data-save]").disabled = !st.canSave;
  card.querySelector("[data-bar]").innerHTML = segsHtml(sharesSet(v) ? v : (g.platform_counts || {}));
  list_html_reset();
}

// The group's albums as the box shows them: one link a line.
function groupLinks(id) {
  return cachedCatalog.filter(it => it.group_id === id).map(it => it.album_url).join("\n");
}

function shownLinks(id) {
  return linkDraft[id] !== undefined ? linkDraft[id] : groupLinks(id);
}

function linkRows(id) {
  const n = shownLinks(id).split("\n").length;
  return Math.max(3, Math.min(12, n + 1));
}

// What saving the box would do: links new to the group, and the group's
// albums whose link is no longer in the box.
function linksDiff(id, text) {
  const items = cachedCatalog.filter(it => it.group_id === id);
  const have = new Map(items.map(it => [albumKey(it.album_url), it]));
  const keep = new Set();
  const add = [];
  const counts = {};
  let skipped = 0, dup = 0;
  text.split(/\r?\n/).forEach(line => {
    line = line.trim();
    if (!line || line.startsWith("#")) return;
    let link = line, plat = "";
    if (line.includes("|")) {
      const cols = line.split("|").map(x => x.trim());
      link = cols[1] || "";
      plat = cols[0] || "";
    }
    const key = albumKey(link);
    if (have.has(key)) { keep.add(key); return; }
    const p = PLATFORMS.some(x => x.id === plat) ? plat : detectPlatform(link);
    if (!p) { skipped++; return; }
    if (add.some(a => a.key === key)) { dup++; return; }
    add.push({ key, line });
    counts[p] = (counts[p] || 0) + 1;
  });
  const remove = items.filter(it => !keep.has(albumKey(it.album_url)));
  return { add, remove, counts, skipped, dup, changed: add.length > 0 || remove.length > 0 };
}

function linksStatusHtml(id, text) {
  const d = linksDiff(id, text);
  const total = cachedCatalog.filter(it => it.group_id === id).length;
  if (!d.changed) {
    const extra = d.skipped ? ` · <span class="warn-text">${d.skipped} dòng không phải link album</span>` : "";
    return `<span class="muted">${total} album${extra}</span>`;
  }
  const parts = [];
  if (d.add.length) parts.push(`<span class="ok-text">+${d.add.length} album (${PLATFORMS.filter(p => d.counts[p.id]).map(p => `${d.counts[p.id]} ${p.short}`).join(", ")})</span>`);
  if (d.remove.length) parts.push(`<span class="bad-text">−${d.remove.length} album</span>`);
  if (d.skipped) parts.push(`<span class="warn-text">${d.skipped} dòng bỏ qua</span>`);
  if (d.dup) parts.push(`<span class="muted">${d.dup} dòng trùng</span>`);
  return `<b>Chưa lưu:</b> ${parts.join(" · ")}`;
}

function linksTyped(area) {
  const card = area.closest("[data-id]");
  const id = card.dataset.id;
  linkDraft[id] = area.value;
  card.querySelector("[data-detect]").innerHTML = linksStatusHtml(id, area.value);
  card.querySelector("[data-savelinks]").disabled = !linksDiff(id, area.value).changed;
  card.querySelector("[data-reset]").hidden = false;
  list_html_reset();
}

function resetLinks(id) {
  delete linkDraft[id];
  list_html_reset();
  renderGroups();
}

// How many running phones are on an album of group id now.
function phonesOnGroup(id) {
  return cachedDevices.filter(d => {
    if (!d.worker_running) return false;
    const it = cachedCatalog[d.current_album_idx];
    return it && it.group_id === id;
  }).length;
}

async function setGroupEnabled(id, on, el) {
  const g = cachedGroups.find(x => x.id === id);
  if (!g) return;
  if (!on) {
    const n = phonesOnGroup(id);
    const others = cachedGroups.some(x => x.enabled && x.id !== id);
    let msg = n ? `${n} máy đang phát album của nhóm này sẽ dừng ngay` + (others ? " và chuyển sang nhóm khác." : ".") : "Không máy nào phát album của nhóm này nữa.";
    if (!others) msg += " Không còn nhóm nào bật: mọi máy sẽ dừng nhạc và chờ.";
    if (!(await askConfirm({ title: `Tắt nhóm "${g.name}"?`, message: msg, ok: "Tắt nhóm", danger: true }))) return;
  } else if (!(await askConfirm({ title: `Bật nhóm "${g.name}"?`, message: `Nhóm nhận phần máy theo số album (${g.album_count} album). Máy chuyển sang dần sau mỗi album.`, ok: "Bật nhóm" }))) return;
  if (el) el.disabled = true;
  const [ok, data] = await api(`/api/v1/admin/groups/${encodeURIComponent(id)}`, "PUT", { enabled: on }, "Không bật/tắt được nhóm");
  if (ok) showToast(on ? `Đã bật "${g.name}": nhóm nhận khoảng ${data.phone_share}% số máy` : `Đã tắt "${g.name}"`, 4000);
  list_html_reset();
  await loadGroups();
  loadAllocation();
  loadTelemetry();
  refreshDevicesSoon();
}

async function saveShares(id) {
  const g = cachedGroups.find(x => x.id === id);
  if (!g) return;
  const v = shownShares(g);
  const total = sharesTotal(v);
  if (total !== 0 && total !== 100) return showToast(`Tổng % phải bằng 100 (đang là ${total})`);
  const parts = PLATFORMS.filter(p => v[p.id] > 0).map(p => `${p.short} ${v[p.id]}%`);
  if (!(await askConfirm({
    title: `Lưu % cho "${g.name}"?`,
    message: (total === 0 ? "Chia theo số album từng nền tảng." : parts.join(" · ") + ".") + " Máy áp dụng từ album kế tiếp.",
    ok: "Lưu %",
  }))) return;
  const shares = {};
  PLATFORMS.forEach(p => { if (v[p.id] > 0) shares[p.id] = v[p.id]; });
  const [ok] = await api(`/api/v1/admin/groups/${encodeURIComponent(g.id)}`, "PUT", { shares }, "Không lưu được");
  if (!ok) return;
  delete shareDraft[g.id];
  showToast(total === 0 ? `"${g.name}": chia theo số album` : `Đã lưu % cho "${g.name}"`);
  list_html_reset();
  await loadGroups();
  loadAllocation();
  loadTelemetry();
}

// Saves a group's link box, after asking: adds the new links and removes
// the albums whose line was deleted.
async function saveLinks(id, btn) {
  const g = cachedGroups.find(x => x.id === id);
  if (!g) return;
  const d = linksDiff(id, shownLinks(id));
  if (!d.changed) return showToast(d.skipped ? "Không nhận ra link album nào mới" : "Không có thay đổi");
  const lines = [];
  if (d.add.length) lines.push(`Thêm ${d.add.length} album: ${PLATFORMS.filter(p => d.counts[p.id]).map(p => `${d.counts[p.id]} ${p.short}`).join(", ")}. Album mới dùng nhịp phát của nhóm cho nền tảng đó.`);
  if (d.remove.length) lines.push(`Xoá ${d.remove.length} album: ${d.remove.slice(0, 5).map(it => it.title).join(", ")}${d.remove.length > 5 ? "…" : ""}. Máy đang phát album bị xoá chuyển sang album khác. Không khôi phục được.`);
  if (d.skipped) lines.push(`${d.skipped} dòng không phải link album bị bỏ qua.`);
  const title = [d.add.length ? `thêm ${d.add.length}` : "", d.remove.length ? `xoá ${d.remove.length}` : ""].filter(Boolean).join(", ");
  if (!(await askConfirm({ title: `Lưu album "${g.name}": ${title}?`, message: lines.join("\n"), ok: "Lưu album", danger: d.remove.length > 0 }))) return;
  if (btn) btn.disabled = true;
  let added = 0, removed = 0, failed = 0;
  if (d.add.length) {
    const [ok, data] = await api("/api/v1/admin/catalog/import", "POST", { format: "txt", mode: "append", group_id: id, raw: d.add.map(a => a.line).join("\n") }, "Không thêm được album");
    if (ok) added = data.imported || 0; else failed += d.add.length;
  }
  for (const it of d.remove) {
    const res = await apiFetch(`/api/v1/admin/catalog/${encodeURIComponent(it.id)}`, { method: "DELETE" });
    if (res.ok) removed++; else failed++;
  }
  if (btn) btn.disabled = false;
  if (!failed) delete linkDraft[id];
  const msg = [added ? `thêm ${added}` : "", removed ? `xoá ${removed}` : ""].filter(Boolean).join(", ");
  showToast(failed ? `"${g.name}": ${msg || "không đổi"}; ${failed} album không lưu được` : `Đã lưu "${g.name}": ${msg} album`, 4500);
  list_html_reset();
  await loadGroups();
  await loadCatalog();
  loadAllocation();
  loadTelemetry();
}

// The group being renamed in the name dialog; "" while making a new one.
let namingGroupId = "";

function openGroupDialog(group) {
  namingGroupId = group ? group.id : "";
  document.getElementById("groupDialogTitle").innerText = group ? "Đổi tên nhóm" : "Nhóm mới";
  const input = document.getElementById("groupNameInput");
  input.value = group ? group.name : "";
  document.getElementById("groupDialog").showModal();
  input.focus();
  input.select();
}

function createGroup() { openGroupDialog(null); }

function renameGroup(id) {
  const g = cachedGroups.find(x => x.id === id);
  if (g) openGroupDialog(g);
}

document.getElementById("groupForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const name = document.getElementById("groupNameInput").value;
  const id = namingGroupId;
  const [ok, data] = id
    ? await api(`/api/v1/admin/groups/${encodeURIComponent(id)}`, "PUT", { name }, "Không lưu được tên nhóm")
    : await api("/api/v1/admin/groups", "POST", { name }, "Không tạo được nhóm");
  if (!ok) return;
  closeDialog("groupDialog");
  // A new group starts with the default split.
  if (!id) await api(`/api/v1/admin/groups/${encodeURIComponent(data.id)}`, "PUT", { shares: DEFAULT_SHARES }, "Không lưu được % mặc định");
  showToast(id ? `Đã đổi tên thành "${data.name}"` : `Đã tạo nhóm "${data.name}" (đang bật). Dán link album vào ô của nhóm rồi bấm Lưu album.`, 5000);
  list_html_reset();
  await loadGroups();
  loadAllocation();
});

async function deleteGroup(id) {
  const g = cachedGroups.find(x => x.id === id);
  if (!g) return;
  const n = phonesOnGroup(id);
  const msg = `Xoá luôn ${g.album_count} album của nhóm. Không khôi phục được.` + (n ? ` ${n} máy đang phát album của nhóm sẽ chuyển sang nhóm khác.` : "");
  if (!(await askConfirm({ title: `Xoá nhóm "${g.name}"?`, message: msg, ok: "Xoá nhóm", danger: true }))) return;
  const [ok, data] = await api(`/api/v1/admin/groups/${encodeURIComponent(id)}`, "DELETE", undefined, "Không xoá được nhóm");
  if (!ok) return;
  showToast(`Đã xoá nhóm "${g.name}" và ${data.albums_removed} album`);
  delete shareDraft[id];
  delete linkDraft[id];
  if (selectedGroupId === id) selectedGroupId = "";
  list_html_reset();
  await loadGroups();
  await loadCatalog();
  loadAllocation();
  loadTelemetry();
}

// ---------- Nhịp phát of a group ----------

// The rhythm is set for a whole group, or for one platform of it. Albums
// added later take the rhythm their group already uses for their platform
// (the server does it), so there is nothing to set per album.

let rhythmGroupId = "";
let rhythmMode = "group"; // "group" | "platform"
let rhythmPlatform = "";

// The rule most of these albums use, and how many different rules they use.
function commonRule(items) {
  const counts = new Map();
  let best = null, bestN = 0;
  items.forEach(it => {
    const k = JSON.stringify(it.rule);
    const n = (counts.get(k) || 0) + 1;
    counts.set(k, n);
    if (n > bestN) { best = it.rule; bestN = n; }
  });
  return { rule: best, kinds: counts.size };
}

function rhythmItems() {
  const all = cachedCatalog.filter(it => it.group_id === rhythmGroupId);
  return rhythmMode === "group" ? all : all.filter(it => it.platform === rhythmPlatform);
}

function openRhythm(id) {
  const g = cachedGroups.find(x => x.id === id);
  if (!g) return;
  rhythmGroupId = id;
  const all = cachedCatalog.filter(it => it.group_id === id);
  const plats = PLATFORMS.filter(p => all.some(it => it.platform === p.id));
  // Start on "Theo nền tảng" when the platforms already differ.
  const perPlatform = plats.length > 1 && new Set(plats.map(p => JSON.stringify(commonRule(all.filter(it => it.platform === p.id)).rule))).size > 1;
  rhythmMode = perPlatform ? "platform" : "group";
  rhythmPlatform = plats.length ? plats[0].id : "";
  renderRhythm();
  document.getElementById("rhythmDialog").showModal();
}

function setRhythmMode(mode) {
  rhythmMode = mode;
  renderRhythm();
}

function setRhythmPlatform(p) {
  rhythmPlatform = p;
  renderRhythm();
}

function rhythmText(r) {
  if (!r) return "mặc định";
  const tracks = r.tracks_pct_max > 0 ? `${rangeText(r.tracks_pct_min, r.tracks_pct_max)}% bài` : `${rangeText(r.min_tracks, r.max_tracks)} bài`;
  return `${tracks} · ${rangeText(r.min_listen_sec, r.max_listen_sec)} giây/bài · nghỉ ${rangeText(r.switch_delay_min_sec, r.switch_delay_max_sec)} giây`;
}

// refill: put the stored rhythm back in the boxes. The 5-second refresh
// passes false so it never overwrites what is being typed.
function renderRhythm(refill = true) {
  const g = cachedGroups.find(x => x.id === rhythmGroupId);
  if (!g) return;
  const all = cachedCatalog.filter(it => it.group_id === g.id);
  const plats = PLATFORMS.filter(p => all.some(it => it.platform === p.id));
  if (rhythmMode === "platform" && !plats.some(p => p.id === rhythmPlatform)) rhythmPlatform = plats.length ? plats[0].id : "";
  document.getElementById("rhythmTitle").innerText = `Nhịp phát: "${g.name}"`;
  document.querySelectorAll("#rhythmModeSeg button").forEach(b => {
    const on = b.dataset.mode === rhythmMode;
    b.classList.toggle("on", on);
    b.setAttribute("aria-pressed", String(on));
  });
  const tabs = document.getElementById("rhythmPlats");
  tabs.hidden = rhythmMode !== "platform";
  tabs.innerHTML = plats.map(p => `<button type="button" class="chip${p.id === rhythmPlatform ? " on" : ""}" style="height:34px" aria-pressed="${p.id === rhythmPlatform}" onclick="setRhythmPlatform('${p.id}')"><i class="sq" style="background:${p.color}; margin-right:6px"></i>${p.short}<span class="n">${all.filter(it => it.platform === p.id).length}</span></button>`).join("");

  // What each platform uses now, so the choice is easy to compare.
  document.getElementById("rhythmNow").innerHTML = plats.length
    ? plats.map(p => `<div class="row" style="gap:6px"><i class="sq" style="background:${p.color}"></i><strong style="min-width:64px">${p.short}</strong><span class="muted">${escapeHtml(rhythmText(commonRule(all.filter(it => it.platform === p.id)).rule))}</span></div>`).join("")
    : `<span class="muted">Nhóm chưa có album.</span>`;

  const items = rhythmItems();
  const { rule, kinds } = commonRule(items);
  const where = rhythmMode === "group" ? "cả nhóm" : platformLabel(rhythmPlatform);
  let note;
  if (!items.length) note = `<span class="warn-text">Chưa có album ${rhythmMode === "group" ? "trong nhóm" : platformLabel(rhythmPlatform)}: thêm album trước rồi đặt nhịp phát.</span>`;
  else if (kinds > 1) note = `<span class="warn-text">${items.length} album (${escapeHtml(where)}) đang dùng ${kinds} nhịp khác nhau; ô dưới là nhịp nhiều album dùng nhất. Lưu sẽ đặt chung một nhịp.</span>`;
  else note = `Áp dụng cho <b>${items.length} album</b> (${escapeHtml(where)}). Album thêm sau vào ${rhythmMode === "group" ? "nhóm" : "nền tảng này"} cũng dùng nhịp này.`;
  document.getElementById("rhythmNote").innerHTML = note;
  document.getElementById("rhythmSave").disabled = !items.length;
  if (refill) fillRuleForm(rule);
}

const RULE_DEFAULTS = {
  min_listen_sec: 45, max_listen_sec: 80, min_tracks: 4, max_tracks: 6, tracks_pct_min: 100, tracks_pct_max: 100,
  switch_delay_min_sec: 8, switch_delay_max_sec: 25, full_listen_prob: 0.15, full_listen_min_sec: 120, full_listen_max_sec: 240,
  pause_probability: 0.25, pause_min_sec: 3, pause_max_sec: 10,
};

function setVal(id, v) { document.getElementById(id).value = v; }
function numVal(id) { return parseInt(document.getElementById(id).value, 10); }

function fillRuleForm(r) {
  r = { ...RULE_DEFAULTS, ...(r || {}) };
  const pct = r.tracks_pct_max > 0;
  setVal("rMinListen", r.min_listen_sec); setVal("rMaxListen", r.max_listen_sec);
  setVal("rTracksUnit", pct ? "pct" : "count");
  setVal("rMinTracks", pct ? r.tracks_pct_min : r.min_tracks);
  setVal("rMaxTracks", pct ? r.tracks_pct_max : r.max_tracks);
  setVal("rMinSwitch", r.switch_delay_min_sec); setVal("rMaxSwitch", r.switch_delay_max_sec);
  setVal("rFullProb", Math.round((r.full_listen_prob ?? 0) * 100));
  setVal("rMinFull", r.full_listen_min_sec); setVal("rMaxFull", r.full_listen_max_sec);
  setVal("rPauseProb", Math.round((r.pause_probability ?? 0) * 100));
  setVal("rMinPause", r.pause_min_sec); setVal("rMaxPause", r.pause_max_sec);
}

// Switching between "bài" and "%" puts sensible numbers in the two boxes.
document.getElementById("rTracksUnit").addEventListener("change", () => {
  const pct = document.getElementById("rTracksUnit").value === "pct";
  setVal("rMinTracks", pct ? 100 : 4);
  setVal("rMaxTracks", pct ? 100 : 6);
});

// Reads the form as the API's rule, or returns null (after a toast) when a
// value is invalid. The server checks again.
function readRuleForm() {
  const pct = document.getElementById("rTracksUnit").value === "pct";
  const ranges = [
    ["Nghe mỗi bài", "rMinListen", "rMaxListen", 0],
    [pct ? "Số bài mỗi album (%)" : "Số bài mỗi album", "rMinTracks", "rMaxTracks", pct ? 100 : 1000],
    ["Nghỉ giữa album", "rMinSwitch", "rMaxSwitch", 0],
    ["Thời gian nghe trọn", "rMinFull", "rMaxFull", 0],
    ["Thời gian tạm dừng", "rMinPause", "rMaxPause", 0],
  ];
  for (const [label, lo, hi, maxAllowed] of ranges) {
    const a = numVal(lo), b = numVal(hi);
    if (isNaN(a) || isNaN(b) || a < 1 || b < 1) { showToast(`${label}: phải là số từ 1 trở lên`); return null; }
    if (a > b) { showToast(`${label}: số đầu lớn hơn số sau`); return null; }
    if (maxAllowed && b > maxAllowed) { showToast(`${label}: không quá ${maxAllowed}`); return null; }
  }
  for (const [label, id] of [["Nghe trọn bài", "rFullProb"], ["Tạm dừng giữa bài", "rPauseProb"]]) {
    const v = numVal(id);
    if (isNaN(v) || v < 0 || v > 100) { showToast(`${label}: từ 0 đến 100%`); return null; }
  }
  const base = commonRule(rhythmItems()).rule || {};
  const rule = { ...base };
  rule.min_listen_sec = numVal("rMinListen"); rule.max_listen_sec = numVal("rMaxListen");
  if (pct) {
    rule.tracks_pct_min = numVal("rMinTracks"); rule.tracks_pct_max = numVal("rMaxTracks");
    rule.min_tracks = rule.min_tracks || 4; rule.max_tracks = rule.max_tracks || 6;
  } else {
    rule.tracks_pct_min = 0; rule.tracks_pct_max = 0;
    rule.min_tracks = numVal("rMinTracks"); rule.max_tracks = numVal("rMaxTracks");
  }
  rule.switch_delay_min_sec = numVal("rMinSwitch"); rule.switch_delay_max_sec = numVal("rMaxSwitch");
  rule.full_listen_prob = numVal("rFullProb") / 100;
  rule.full_listen_min_sec = numVal("rMinFull"); rule.full_listen_max_sec = numVal("rMaxFull");
  rule.pause_probability = numVal("rPauseProb") / 100;
  rule.pause_min_sec = numVal("rMinPause"); rule.pause_max_sec = numVal("rMaxPause");
  return rule;
}

async function saveRhythm() {
  const g = cachedGroups.find(x => x.id === rhythmGroupId);
  if (!g) return;
  const rule = readRuleForm();
  if (!rule) return;
  const items = rhythmItems();
  const platform = rhythmMode === "group" ? "" : rhythmPlatform;
  const where = platform ? platformLabel(platform) : "cả nhóm";
  if (!(await askConfirm({
    title: `Lưu nhịp phát cho ${items.length} album (${where})?`,
    message: `${rhythmText(rule)}. Mỗi máy áp dụng từ album kế tiếp.` + (platform ? "" : " Nhịp riêng của từng nền tảng trong nhóm bị thay bằng nhịp này."),
    ok: "Lưu nhịp phát",
  }))) return;
  const [ok, data] = await api(`/api/v1/admin/groups/${encodeURIComponent(g.id)}/rules`, "PUT", { rule, platform }, "Không lưu được nhịp phát");
  if (!ok) return;
  showToast(`Đã lưu nhịp phát cho ${data.updated} album (${where})`);
  await loadCatalog();
  renderRhythm();
  loadTelemetry();
}

// ---------- Album links ----------

// The platform of an album link, as the server tells it
// (models.DetectPlatformFromURL); "" when the server would skip it.
function detectPlatform(link) {
  let u;
  try { u = new URL(link.trim()); } catch (e) { return ""; }
  if (u.protocol !== "http:" && u.protocol !== "https:") return "";
  const host = u.hostname.toLowerCase();
  if (host === "music.apple.com" || host === "itunes.apple.com") return "apple_music";
  if (host.split(".").includes("amazon")) return "amazon_music";
  if (host === "spotify.com" || host.endsWith(".spotify.com")) return "spotify";
  if (host === "youtu.be" || host === "youtube.com" || host.endsWith(".youtube.com")) return "youtube";
  return "";
}

// A link as the server compares it (models.AlbumKey, near enough).
function albumKey(link) {
  try {
    const u = new URL(link.trim());
    u.hash = "";
    ["si", "uo", "ls", "app", "context", "nd", "dlsi"].forEach(k => u.searchParams.delete(k));
    [...u.searchParams.keys()].filter(k => k.startsWith("utm_")).forEach(k => u.searchParams.delete(k));
    return (u.hostname.replace(/^www\./, "") + u.pathname.replace(/\/+$/, "") + (u.search || "")).toLowerCase();
  } catch (e) { return link.trim().toLowerCase(); }
}

function importResultText(data) {
  const notes = [];
  if (data.duplicates) notes.push(`${data.duplicates} đã có`);
  if (data.skipped) notes.push(`${data.skipped} dòng bỏ qua`);
  const extra = notes.length ? ` (${notes.join(", ")})` : "";
  const total = data.group_total !== undefined ? ` Nhóm có ${data.group_total} album.` : "";
  if (!data.imported) return `Không có album mới${extra}.${total}`;
  return `Đã thêm ${data.imported} album${extra}.${total}`;
}

// ---------- Log ----------

const LOG_KINDS = {
  warn: { label: "Cảnh báo", mark: "!", fg: "var(--warn)", bg: "var(--warn-soft)" },
  play: { label: "Phát nhạc", mark: "♪", fg: "var(--ok)", bg: "var(--ok-soft)" },
  net: { label: "Kết nối", mark: "↔", fg: "var(--primary)", bg: "var(--primary-soft)" },
  cfg: { label: "Thay đổi", mark: "✎", fg: "var(--off)", bg: "var(--off-soft)" },
};
const NET_ACTIONS = new Set(["WS_CONNECTED", "WS_DISCONNECTED", "WORKER_STOPPED_OFFLINE", "RESUMED_ON_CONNECT", "STOP_DELIVERED", "AUTO_STARTED", "SHORTCUT_RESUMED"]);
const CFG_PREFIXES = ["GROUP_", "SHARES_", "RULES_", "SHORTAGE_", "PLATFORMS_CHANGED", "PLATFORM_RETRY_MANUAL", "IDENTIFY", "STOP_ALL", "TRACK_TOTALS", "ALERT_"];

function logKind(l) {
  const st = (l.status || "").toUpperCase();
  if (st === "WARN" || st === "ERROR" || st === "FAIL") return "warn";
  if (NET_ACTIONS.has(l.action)) return "net";
  if (CFG_PREFIXES.some(p => (l.action || "").startsWith(p))) return "cfg";
  return "play";
}

function setLogKind(k) {
  logKindFilter = k;
  logPage = 1;
  renderTelemetry();
}

function setLogPage(p) {
  logPage = p;
  renderTelemetry();
}

function logTime(ts) {
  const d = new Date(ts);
  const today = new Date();
  const time = d.toLocaleTimeString("vi-VN", { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" });
  if (d.toDateString() === today.toDateString()) return time;
  return d.toLocaleDateString("vi-VN", { day: "2-digit", month: "2-digit" }) + " " + time.slice(0, 5);
}

function renderTelemetry() {
  const kw = (document.getElementById("logSearch").value || "").trim().toLowerCase();
  const names = new Map(cachedDevices.map(d => [d.id, deviceLabel(d)]));
  const byKind = cachedTelemetry.map(l => ({ l, k: logKind(l) }));
  const chips = [["all", "Tất cả"], ...Object.entries(LOG_KINDS).map(([k, v]) => [k, v.label])];
  setHtml("logChips", chips.map(([k, label]) => `<button style="height:32px" class="chip${logKindFilter === k ? " on" : ""}" aria-pressed="${logKindFilter === k}" onclick="setLogKind('${k}')">${label}</button>`).join(""));
  const filtered = byKind.filter(({ l, k }) => (logKindFilter === "all" || k === logKindFilter) && (!kw ||
    (l.device_id || "").toLowerCase().includes(kw) ||
    (names.get(l.device_id) || "").toLowerCase().includes(kw) ||
    (l.platform || "").toLowerCase().includes(kw) ||
    (l.action || "").toLowerCase().includes(kw) ||
    (l.message || "").toLowerCase().includes(kw)));
  const pages = Math.max(1, Math.ceil(filtered.length / LOG_PAGE_SIZE));
  logPage = Math.min(Math.max(1, logPage), pages);
  const start = (logPage - 1) * LOG_PAGE_SIZE;
  const rows = filtered.slice(start, start + LOG_PAGE_SIZE);
  setHtml("logList", rows.length ? rows.map(({ l, k }) => {
    const kind = LOG_KINDS[k];
    const dev = l.device_id ? (names.get(l.device_id) || l.device_id) : "—";
    return `<div class="log-row" style="border-left-color:${kind.fg}${k === "warn" ? "; background:var(--warn-soft)" : ""}">
      <span class="log-time">${escapeHtml(logTime(l.created_at))}</span>
      <span class="log-dev ellip" title="${escapeHtml(l.device_id || "")}">${escapeHtml(dev)}</span>
      <span class="log-kind" style="color:${kind.fg}" title="${escapeHtml(l.action || "")}">${kind.label}</span>
      <span class="log-msg">${escapeHtml(l.message || l.action)}</span>
    </div>`;
  }).join("") : `<div class="empty">${kw || logKindFilter !== "all" ? "Không có dòng nào khớp." : "Chưa có nhật ký."}</div>`);
  setHtml("logPager", `
    <button class="icon-btn b-gray" aria-label="Trang trước" ${logPage <= 1 ? "disabled" : ""} onclick="setLogPage(${logPage - 1})"><i class="fas fa-chevron-left" aria-hidden="true"></i></button>
    <span style="color:var(--text2)">Trang ${logPage} / ${pages}</span>
    <button class="icon-btn b-gray" aria-label="Trang sau" ${logPage >= pages ? "disabled" : ""} onclick="setLogPage(${logPage + 1})"><i class="fas fa-chevron-right" aria-hidden="true"></i></button>
    <span class="grow"></span><span class="muted small">${filtered.length} dòng · giữ 200 dòng mới nhất</span>`);
}

// ---------- Settings ----------

const POLL_CHOICES = [3, 6, 10, 20];

function fillSettings(s) {
  defaultPollSec = s.default_poll_sec || 6;
  shortageMode = s.shortage_mode === "wait" ? "wait" : "share";
  document.querySelectorAll(".choice[data-mode]").forEach(b => {
    b.classList.toggle("on", b.dataset.mode === shortageMode);
    b.setAttribute("aria-pressed", String(b.dataset.mode === shortageMode));
  });
  const choices = POLL_CHOICES.includes(defaultPollSec) ? POLL_CHOICES : [...POLL_CHOICES, defaultPollSec].sort((a, b) => a - b);
  setHtml("pollSeg", choices.map(v => `<button type="button" class="${v === defaultPollSec ? "on" : ""}" aria-pressed="${v === defaultPollSec}" onclick="savePoll(${v})">${v}s</button>`).join(""));
  alertEnabled = !!s.alert_enabled;
  document.getElementById("alertSwitch").setAttribute("aria-checked", String(alertEnabled));
  // Don't overwrite the Telegram fields while someone is typing in them.
  if (!document.getElementById("tgCard").contains(document.activeElement)) {
    document.getElementById("alertOfflineAfter").value = s.alert_offline_after_sec || 90;
    document.getElementById("alertOnRecovery").checked = !!s.alert_on_recovery;
    document.getElementById("telegramChatId").value = s.telegram_chat_id || "";
    // The saved bot token is never sent back: the box stays empty and an
    // empty box keeps it.
    const token = document.getElementById("telegramBotToken");
    token.value = "";
    token.placeholder = s.telegram_bot_token_set ? "•••••••• đã lưu (để trống: giữ nguyên)" : "123456789:AAH...";
  }
  const keys = s.proxypanel_keys || [];
  const keysChanged = JSON.stringify(keys) !== JSON.stringify(ppKeys);
  ppKeys = keys;
  ppKeySet = !!s.proxypanel_key_set;
  proxyRotateOff = !!s.proxy_rotate_off;
  ppDefaultUser = s.proxy_default_user || "";
  ppDefaultPassSet = !!s.proxy_default_pass_set;
  renderProxyPanelBar();
  // The proxy list is grouped by key.
  if (keysChanged) renderProxies();
}

async function saveShortageMode(mode) {
  if (mode === shortageMode) return;
  const q = mode === "wait"
    ? { title: "Khi thiếu máy: giữ đúng %?", message: "Chỗ thiếu để thiếu, máy dư dừng chờ tới khi có chỗ.", ok: "Giữ đúng %" }
    : { title: "Khi thiếu máy: chia sang chỗ khác?", message: "Máy dư phát nhóm và nền tảng còn chỗ.", ok: "Chia sang chỗ khác" };
  if (!(await askConfirm(q))) return;
  const [ok, data] = await api("/api/v1/admin/settings", "PUT", { shortage_mode: mode }, "Không lưu được");
  if (!ok) return;
  fillSettings(data);
  showToast(mode === "wait" ? "Khi thiếu máy: giữ đúng %, máy dư chờ" : "Khi thiếu máy: chia sang chỗ khác");
  loadAllocation();
  loadTelemetry();
}

async function savePoll(sec) {
  if (sec === defaultPollSec) return;
  if (!(await askConfirm({ title: `Phím tắt hỏi lệnh mỗi ${sec} giây?`, message: "Áp dụng cho mọi iPhone ở lần hỏi lệnh kế tiếp.", ok: "Đổi" }))) return;
  const [ok, data] = await api("/api/v1/admin/settings", "PUT", { default_poll_sec: sec }, "Không lưu được");
  if (!ok) return;
  fillSettings(data);
  showToast(`Phím tắt hỏi lệnh mỗi ${sec} giây`);
}

function alertFields() {
  return {
    alert_offline_after_sec: parseInt(document.getElementById("alertOfflineAfter").value, 10) || 90,
    alert_on_recovery: document.getElementById("alertOnRecovery").checked,
    telegram_bot_token: document.getElementById("telegramBotToken").value.trim(),
    telegram_chat_id: document.getElementById("telegramChatId").value.trim(),
  };
}

async function toggleAlert() {
  const on = !alertEnabled;
  const [ok, data] = await api("/api/v1/admin/settings", "PUT", { ...alertFields(), alert_enabled: on }, "Không lưu được");
  if (!ok) return;
  document.activeElement.blur();
  fillSettings(data);
  showToast(on ? "Đã bật cảnh báo Telegram" : "Đã tắt cảnh báo Telegram");
}

async function saveAlerts() {
  const [ok, data] = await api("/api/v1/admin/settings", "PUT", { ...alertFields(), alert_enabled: alertEnabled }, "Không lưu được");
  if (!ok) return;
  document.activeElement.blur();
  fillSettings(data);
  showToast("Đã lưu cảnh báo Telegram");
}

// Sends a test message through the Telegram bot. Test and chat lookup use
// what is typed, saved or not; an empty box falls back to the saved value.
async function testAlert() {
  const f = alertFields();
  const [ok] = await api("/api/v1/admin/alert/test", "POST", { telegram_bot_token: f.telegram_bot_token, telegram_chat_id: f.telegram_chat_id }, "Không gửi được");
  if (ok) showToast("Đã gửi tin thử. Kiểm tra nhóm Telegram.");
}

async function findTelegramChats() {
  const list = document.getElementById("telegramChatList");
  const [ok, data] = await api("/api/v1/admin/alert/telegram-chats", "POST", { telegram_bot_token: document.getElementById("telegramBotToken").value.trim() }, "Không tìm được nhóm");
  if (!ok) { list.hidden = true; return; }
  if (!data.chats.length) {
    list.hidden = true;
    return showToast("Bot chưa thấy nhóm nào. Thêm bot vào nhóm, gửi một tin trong nhóm rồi bấm Tìm lại.", 7000);
  }
  const kinds = { group: "nhóm", supergroup: "nhóm", channel: "kênh", private: "chat riêng" };
  list.innerHTML = `<option value="">Chọn nhóm (${data.chats.length})…</option>` + data.chats.map(c =>
    `<option value="${escapeHtml(c.id)}">${escapeHtml(c.title || "(không tên)")} — ${kinds[c.type] || c.type} — ${escapeHtml(c.id)}</option>`).join("");
  list.hidden = false;
  if (data.chats.length === 1) {
    list.value = data.chats[0].id;
    pickTelegramChat(list);
  }
}

function pickTelegramChat(select) {
  if (!select.value) return;
  document.getElementById("telegramChatId").value = select.value;
  showToast("Đã chọn nhóm " + select.value + ". Bấm Lưu.");
}

document.getElementById("changePassForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const oldPassword = document.getElementById("oldPass").value;
  const newPassword = document.getElementById("newPass").value;
  if (newPassword !== document.getElementById("confirmPass").value) return showToast("Hai mật khẩu mới không khớp");
  const [ok] = await api("/api/v1/auth/change-password", "POST", { old_password: oldPassword, new_password: newPassword }, "Không đổi được mật khẩu");
  if (!ok) return;
  showToast("Đã đổi mật khẩu");
  document.getElementById("changePassForm").reset();
  loadSettings();
});

async function logout() {
  await fetch("/api/v1/auth/logout", { method: "POST" });
  window.location.href = "/admin/login";
}

// ---------- Start ----------

showPage();
setInterval(refreshAll, 5000);
refreshAll();
