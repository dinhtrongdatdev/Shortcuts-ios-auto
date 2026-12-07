// Music Orchestrator dashboard: four tabs (Thiết bị, Album, Nhật ký, Cài
// đặt), refreshed every 5 seconds. Plain JS, no build step.

// ---------- State ----------

let cachedDevices = [];
let cachedCatalog = [];
let cachedGroups = [];
let cachedTelemetry = [];
let cachedAlloc = null;
let cachedListens = null;
let defaultPollSec = 6;
let shortageMode = "share";
let alertEnabled = false;

let devFilter = "all";
let drawerId = null;
const GROUP_STORAGE_KEY = "mo_selected_group";
let selectedGroupId = localStorage.getItem(GROUP_STORAGE_KEY) || "";
let sharesDirty = false;
let addMode = "append";
let logKindFilter = "all";
let logPage = 1;
const LOG_PAGE_SIZE = 20;
// How long the iPhone shows the ping: models.IdentifyDurationSec.
const IDENTIFY_SEC = 60;

// The music platforms, in the server's order (models.AllPlatforms).
const PLATFORMS = [
  { id: "apple_music", label: "Apple Music", short: "Apple", color: "var(--apple)" },
  { id: "spotify", label: "Spotify", short: "Spotify", color: "var(--spotify)" },
  { id: "amazon_music", label: "Amazon Music", short: "Amazon", color: "var(--amazon)" },
  { id: "youtube", label: "YouTube Music", short: "YouTube", color: "var(--youtube)" },
];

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

// ---------- Tabs ----------

const TABS = ["devices", "albums", "log", "settings"];

function goTab(name) {
  if (!TABS.includes(name)) name = "devices";
  document.querySelectorAll(".pane").forEach(p => p.classList.toggle("active", p.id === "tab-" + name));
  document.querySelectorAll("[data-tab]").forEach(b => {
    const on = b.dataset.tab === name;
    b.classList.toggle("active", on);
    if (on) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current");
  });
  if (location.hash !== "#" + name) history.replaceState(null, "", "#" + name);
  window.scrollTo(0, 0);
}

document.querySelectorAll("[data-tab]").forEach(b => b.addEventListener("click", () => goTab(b.dataset.tab)));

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
    ]);
    renderDevices();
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
  renderCatalog();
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
  document.getElementById("tListensInfo").title = "Bài đã nghe hết thời gian nghe, tính từ 0 giờ (giờ server)" + (parts.length ? ". " + parts.join(" · ") : "");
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
  document.querySelectorAll("[data-issues]").forEach(b => { b.hidden = issueCount === 0; b.innerText = issueCount; });

  // Cần xử lý
  document.getElementById("issuesBox").hidden = issueCount === 0;
  document.getElementById("issuesTitle").innerText = `Cần xử lý (${issueCount})`;
  setHtml("issuesList", issues.flatMap(({ d, list }) => list.map(x => `
    <div class="issue" data-id="${escapeHtml(d.id)}">
      <span class="dot" style="background:${x.sev === "bad" ? "var(--bad-dot)" : "var(--warn-dot)"}"></span>
      <strong>${escapeHtml(deviceLabel(d) || d.id)}</strong>
      <span class="txt">${escapeHtml(x.text)}</span>
      ${x.retry ? `<button class="btn sm primary" data-platform="${escapeHtml(x.retry)}" onclick="retryPlatform(this.closest('[data-id]').dataset.id, this.dataset.platform, this)" title="Đã đăng nhập lại trên iPhone: máy mở lại album của nền tảng này">Đã sửa</button>` : ""}
      <button class="btn sm" onclick="openDrawer(this.closest('[data-id]').dataset.id)">Mở máy</button>
    </div>`)).join(""));

  // Chips
  const match = {
    all: () => true,
    playing: d => kinds.get(d.id) === "playing",
    issue: d => deviceIssues(d).length > 0,
    lost: d => kinds.get(d.id) === "lost",
    off: d => kinds.get(d.id) === "off",
  };
  const chips = [["all", "Tất cả"], ["playing", "Đang phát"], ["issue", "Cần xử lý"], ["lost", "Mất kết nối"], ["off", "Đang tắt"]];
  setHtml("devChips", chips.map(([k, label]) => `<button class="chip${devFilter === k ? " on" : ""}" aria-pressed="${devFilter === k}" onclick="setDevFilter('${k}')">${label}<span class="n">${devs.filter(match[k]).length}</span></button>`).join(""));

  // Rows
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
    const k = KINDS[kinds.get(d.id)];
    const on = deviceOn(d);
    const a = deviceAlbum(d);
    const playingNow = on && d.online && a && d.current_tracks > 0;
    const now = playingNow
      ? `<i class="sq" style="background:${platformOf(a.item.platform).color}"></i><span class="ellip">${escapeHtml(a.item.title)}</span><small style="white-space:nowrap">Bài ${d.current_track_num}/${d.current_tracks}</small>`
      : `<span class="ellip muted">${escapeHtml(on ? (d.current_state || "") : "")}</span>`;
    const label = deviceLabel(d) || d.id;
    return `<div class="dev-row" data-id="${escapeHtml(d.id)}">
      <button class="dev-main" onclick="openDrawer(this.closest('[data-id]').dataset.id)" aria-label="Chi tiết ${escapeHtml(label)}">
        <span class="dev-name"><span class="dot" style="background:${k.dot}"></span><span><strong class="ellip">${escapeHtml(label)}</strong><small class="ellip">${escapeHtml(d.name && d.name !== label ? d.name : (d.os_version || ""))}</small></span></span>
        <span class="dev-now">${now}</span>
        <span class="dev-group ellip">${escapeHtml(playingNow ? a.group : "")}</span>
        <span class="badge ${k.cls}" style="justify-self:start">${k.label}</span>
      </button>
      ${switchHtml(on, (on ? "Tắt phát nhạc " : "Bật phát nhạc ") + label, "setDeviceEnabled(this.closest('[data-id]').dataset.id, this.getAttribute('aria-checked') !== 'true', this)")}
      <button class="icon-btn ghost more" aria-label="Chi tiết ${escapeHtml(label)}" title="Chi tiết" onclick="openDrawer(this.closest('[data-id]').dataset.id)">${ICON.more}</button>
    </div>`;
  }).join(""));
}

function setDevFilter(k) {
  devFilter = k;
  renderDevices();
}

function showIssues() {
  const box = document.getElementById("issuesBox");
  if (!box.hidden) { box.scrollIntoView({ behavior: "smooth", block: "start" }); return; }
  setDevFilter("issue");
}

// ---------- Devices: actions ----------

async function setDeviceEnabled(id, on, el) {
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
      else st = `<span class="badge b-warn" title="${escapeHtml(issue.message || "")}">Lỗi tài khoản</span><button class="btn sm primary" data-platform="${p.id}" onclick="retryPlatform(drawerId, this.dataset.platform, this)" title="Đã đăng nhập lại trên iPhone">Đã sửa</button>`;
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
        <button class="icon-btn sm ghost" onclick="openRenameDialog(drawerId)" aria-label="Đổi tên" title="Đổi tên">${ICON.pencil}</button></div>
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
      </div></div>
      ${notes.length ? `<div class="d-box warn-text small">${notes.map(escapeHtml).join("<br>")}</div>` : ""}
      <div class="row">
        <button class="btn" onclick="identifyDevice(drawerId, this)" ${pingOk ? "" : "disabled"} title="${escapeHtml(pingTitle)}">${ICON.pin}Ping máy này</button>
        <button class="btn" onclick="showDeviceLog(drawerId)">Xem nhật ký</button>
        <span class="grow"></span>
        <button class="btn danger" onclick="deleteDevice(drawerId)">Xoá máy</button>
      </div>
    </div>`);
}

function showDeviceLog(id) {
  const d = cachedDevices.find(x => x.id === id);
  closeDrawer();
  goTab("log");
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

function toggleAllocDetail() {
  const el = document.getElementById("allocDetail");
  el.hidden = !el.hidden;
  const btn = document.getElementById("allocToggle");
  btn.innerText = el.hidden ? "Chi tiết" : "Thu gọn";
  btn.setAttribute("aria-expanded", String(!el.hidden));
}

// Phones may sit one off their target while they rotate.
function offTarget(playing, target) {
  return Math.abs(playing - target) > 1;
}

function renderAllocation() {
  const a = cachedAlloc;
  if (!a) return;
  const groups = a.groups || [];
  if (groups.length === 0) {
    setHtml("allocBars", `<div class="empty" style="padding:4px 16px">Chưa có nhóm nào bật có album: máy chờ. Bật nhóm ở mục Album.</div>`);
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
  bars += `<div class="muted small" style="padding:0 16px">${escapeHtml(extra.join(" · "))}</div>`;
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

function groupSegs(g) {
  const shares = g.shares || {};
  const src = Object.values(shares).some(v => v > 0) ? shares : (g.platform_counts || {});
  const total = PLATFORMS.reduce((n, p) => n + (src[p.id] || 0), 0);
  if (!total) return "";
  return PLATFORMS.filter(p => src[p.id] > 0).map(p => `<span style="width:${(100 * src[p.id] / total).toFixed(1)}%; background:${p.color}"></span>`).join("");
}

function renderGroups() {
  setHtml("groupList", cachedGroups.length === 0
    ? `<div class="card empty">Chưa có nhóm. Bấm Nhóm mới.</div>`
    : cachedGroups.map(g => {
      const sub = g.enabled
        ? (g.album_count ? `${g.album_count} album · ${g.phone_share}% máy` : "Chưa có album")
        : `${g.album_count} album · đang tắt`;
      return `<div class="g-card${g.id === selectedGroupId ? " sel" : ""}" data-id="${escapeHtml(g.id)}">
        <div class="row" style="flex-wrap:nowrap">
          <button class="g-pick" onclick="selectGroup(this.closest('[data-id]').dataset.id)" aria-pressed="${g.id === selectedGroupId}"><strong class="ellip">${escapeHtml(g.name)}</strong><small>${escapeHtml(sub)}</small></button>
          ${switchHtml(g.enabled, (g.enabled ? "Tắt nhóm " : "Bật nhóm ") + g.name, "setGroupEnabled(this.closest('[data-id]').dataset.id, this.getAttribute('aria-checked') !== 'true', this)", true)}
        </div>
        <div class="bar thin">${groupSegs(g)}</div>
      </div>`;
    }).join(""));

  const g = selectedGroup();
  document.getElementById("gName").innerText = g ? g.name : "Chưa có nhóm";
  document.getElementById("gSub").innerText = g ? (g.enabled ? "Đang bật" : "Đang tắt") : "";
  if (g && !sharesDirty) fillSharesForm(g);
  updateShareTotal();
}

function selectGroup(id) {
  selectedGroupId = id;
  localStorage.setItem(GROUP_STORAGE_KEY, id);
  sharesDirty = false;
  renderGroups();
  renderCatalog();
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
    if (!(await askConfirm({ title: `Tắt nhóm "${g.name}"?`, message: msg, ok: "Tắt nhóm", danger: true }))) return renderGroups();
  }
  if (el) el.disabled = true;
  const [ok, data] = await api(`/api/v1/admin/groups/${encodeURIComponent(id)}`, "PUT", { enabled: on }, "Không bật/tắt được nhóm");
  if (ok) showToast(on ? `Đã bật "${g.name}": nhóm nhận khoảng ${data.phone_share}% số máy` : `Đã tắt "${g.name}"`, 4000);
  await loadGroups();
  renderCatalog();
  loadAllocation();
  loadTelemetry();
  refreshDevicesSoon();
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
  showToast(id ? `Đã đổi tên thành "${data.name}"` : `Đã tạo nhóm "${data.name}" (đang bật). Bấm Thêm album để thêm album.`, 4500);
  await loadGroups();
  selectGroup(data.id);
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
  if (selectedGroupId === id) selectedGroupId = "";
  await loadGroups();
  await loadCatalog();
  loadAllocation();
  loadTelemetry();
}

// ---------- Shares per platform (in one group) ----------

function shareInput(p) { return document.getElementById("share_" + p); }

function fillSharesForm(g) {
  const shares = g.shares || {};
  PLATFORMS.forEach(p => {
    shareInput(p.id).value = shares[p.id] || 0;
    const n = (g.platform_counts || {})[p.id] || 0;
    const note = document.getElementById("shareAlbums_" + p.id);
    note.innerText = n ? `${n} album` : "chưa có album";
    note.className = "small " + (n ? "muted" : "warn-text");
  });
  sharesDirty = false;
}

function readShareValues() {
  const out = {};
  PLATFORMS.forEach(p => { out[p.id] = Math.max(0, Math.min(100, parseInt(shareInput(p.id).value, 10) || 0)); });
  return out;
}

function sharesEdited() {
  sharesDirty = true;
  updateShareTotal();
}

function stepShare(p, delta) {
  const el = shareInput(p);
  el.value = Math.max(0, Math.min(100, (parseInt(el.value, 10) || 0) + delta));
  sharesEdited();
}

function updateShareTotal() {
  const g = selectedGroup();
  const v = readShareValues();
  const total = Object.values(v).reduce((a, b) => a + b, 0);
  const el = document.getElementById("shareTotal");
  el.innerText = total === 0 ? "Theo số album" : `Tổng ${total}%`;
  el.className = total === 0 || total === 100 ? "ok-text" : "bad-text";
  el.style.fontWeight = "700";
  const src = total > 0 ? v : ((g && g.platform_counts) || {});
  const sum = PLATFORMS.reduce((n, p) => n + (src[p.id] || 0), 0);
  setHtml("shareBar", sum ? PLATFORMS.filter(p => src[p.id] > 0).map(p => `<span style="width:${(100 * src[p.id] / sum).toFixed(1)}%; background:${p.color}"></span>`).join("") : "");
  const warn = [];
  if (g) PLATFORMS.forEach(p => {
    if (v[p.id] > 0 && !((g.platform_counts || {})[p.id])) warn.push(`${p.label} có % nhưng nhóm chưa có album ${p.short}.`);
  });
  if (total !== 0 && total !== 100) warn.unshift(`Tổng phải bằng 100 (đang là ${total}).`);
  document.getElementById("sharesWarn").innerText = warn.join(" ");
  document.getElementById("saveSharesBtn").disabled = !g || !sharesDirty || (total !== 0 && total !== 100);
}

// Shares the % still missing equally among the boxes at 0 (platforms the
// group has albums of first).
function fillShareRemainder() {
  const g = selectedGroup();
  const v = readShareValues();
  const total = Object.values(v).reduce((a, b) => a + b, 0);
  const left = 100 - total;
  if (left <= 0) return showToast(left === 0 ? "Tổng đã đủ 100%" : `Tổng đang vượt 100% (${total}%)`);
  const empty = PLATFORMS.map(p => p.id).filter(id => v[id] === 0);
  let targets = empty.filter(id => g && (g.platform_counts || {})[id]);
  if (targets.length === 0) targets = empty;
  if (targets.length === 0) return showToast("Không còn ô 0% để chia");
  const each = Math.floor(left / targets.length);
  targets.forEach((id, i) => { shareInput(id).value = each + (i < left - each * targets.length ? 1 : 0); });
  sharesEdited();
}

function clearShares() {
  PLATFORMS.forEach(p => { shareInput(p.id).value = 0; });
  sharesEdited();
}

async function saveShares() {
  const g = selectedGroup();
  if (!g) return;
  const v = readShareValues();
  const total = Object.values(v).reduce((a, b) => a + b, 0);
  if (total !== 0 && total !== 100) return showToast(`Tổng % phải bằng 100 (đang là ${total})`);
  const shares = {};
  PLATFORMS.forEach(p => { if (v[p.id] > 0) shares[p.id] = v[p.id]; });
  const [ok] = await api(`/api/v1/admin/groups/${encodeURIComponent(g.id)}`, "PUT", { shares }, "Không lưu được");
  if (!ok) return;
  sharesDirty = false;
  showToast(total === 0 ? `"${g.name}": chia theo số album` : `Đã lưu % cho "${g.name}". Máy áp dụng từ album kế tiếp.`);
  await loadGroups();
  loadAllocation();
  loadTelemetry();
}

// ---------- Albums of the group ----------

function shortRule(r, total) {
  let tracks;
  let warn = false;
  if (r.tracks_pct_max > 0) {
    tracks = `${rangeText(r.tracks_pct_min, r.tracks_pct_max)}% bài`;
    if (total > 0) tracks += ` (${rangeText(pctOf(total, r.tracks_pct_min), pctOf(total, r.tracks_pct_max))})`;
    else warn = true;
  } else {
    tracks = `${rangeText(r.min_tracks, r.max_tracks)} bài`;
  }
  return { text: `${tracks} · ${rangeText(r.min_listen_sec, r.max_listen_sec)}s`, warn };
}

function fullRule(r) {
  const full = Math.round((r.full_listen_prob ?? 0) * 100);
  const pause = Math.round((r.pause_probability ?? 0) * 100);
  return `Nghe ${r.min_listen_sec}–${r.max_listen_sec}s/bài · nghe trọn ${full}% (${r.full_listen_min_sec}–${r.full_listen_max_sec}s) · tạm dừng ${pause}% · nghỉ ${r.switch_delay_min_sec}–${r.switch_delay_max_sec}s`;
}

function renderCatalog() {
  document.getElementById("tListens"); // keeps tile order stable
  const g = selectedGroup();
  const all = g ? cachedCatalog.filter(it => it.group_id === g.id) : [];
  const kw = (document.getElementById("albumSearch").value || "").trim().toLowerCase();
  const items = all.filter(it => !kw || (it.title || "").toLowerCase().includes(kw) || (it.album_url || "").toLowerCase().includes(kw));
  document.getElementById("albumsTitle").innerText = g ? `Album (${all.length})` : "Album";
  if (!g) { setHtml("albumList", `<div class="empty">Tạo một nhóm trước.</div>`); return; }
  if (all.length === 0) { setHtml("albumList", `<div class="empty">Nhóm chưa có album. Bấm Thêm album.</div>`); return; }
  if (items.length === 0) { setHtml("albumList", `<div class="empty">Không có album nào khớp.</div>`); return; }
  setHtml("albumList", items.map(it => {
    const p = platformOf(it.platform);
    const r = shortRule(it.rule, it.total_tracks || 0);
    return `<div class="album-row" data-id="${escapeHtml(it.id)}">
      <i class="sq" style="width:12px; height:12px; background:${p.color}"></i>
      <span style="min-width:0; display:flex; flex-direction:column"><strong class="ellip" title="${escapeHtml(it.title)}">${escapeHtml(it.title)}</strong><small class="muted ellip" title="${escapeHtml(it.album_url)}">${escapeHtml(p.label)} · ${escapeHtml(it.album_url)}</small></span>
      <span class="rule small${r.warn ? " warn-text" : ""}" title="${escapeHtml(fullRule(it.rule))}${r.warn ? ". Chưa biết tổng số bài: bấm Sửa để nhập" : ""}">${escapeHtml(r.text)}${r.warn ? " ⚠" : ""}</span>
      <span class="row" style="flex-wrap:nowrap; justify-content:flex-end">
        <button class="icon-btn sm ghost" onclick="openRuleDialog(this.closest('[data-id]').dataset.id)" aria-label="Sửa nhịp phát ${escapeHtml(it.title)}" title="Sửa nhịp phát">${ICON.pencil}</button>
        <button class="icon-btn sm ghost" style="color:var(--bad)" onclick="deleteCatalogItem(this.closest('[data-id]').dataset.id)" aria-label="Xoá ${escapeHtml(it.title)}" title="Xoá album">${ICON.trash}</button>
      </span>
    </div>`;
  }).join(""));
}

async function deleteCatalogItem(id) {
  const it = cachedCatalog.find(x => x.id === id);
  if (!(await askConfirm({ title: "Xoá album?", message: it ? it.title : "", ok: "Xoá", danger: true }))) return;
  await apiFetch(`/api/v1/admin/catalog/${encodeURIComponent(id)}`, { method: "DELETE" });
  showToast("Đã xoá album");
  await loadGroups();
  loadCatalog();
}

// ---------- Edit one album's rule ----------

let editingItemId = null;

function setVal(id, v) { document.getElementById(id).value = v; }
function numVal(id) { return parseInt(document.getElementById(id).value, 10); }

function openRuleDialog(id) {
  const it = cachedCatalog.find(x => x.id === id);
  if (!it) return showToast("Album này không còn trong danh sách");
  editingItemId = id;
  const r = it.rule;
  const pct = r.tracks_pct_max > 0;
  document.getElementById("ruleAlbumTitle").innerText = `${it.title} · ${platformLabel(it.platform)}`;
  setVal("eMinListen", r.min_listen_sec); setVal("eMaxListen", r.max_listen_sec);
  setVal("eTracksUnit", pct ? "pct" : "count");
  setVal("eMinTracks", pct ? r.tracks_pct_min : r.min_tracks);
  setVal("eMaxTracks", pct ? r.tracks_pct_max : r.max_tracks);
  setVal("eTotalTracks", it.total_tracks || 0);
  setVal("eMinSwitch", r.switch_delay_min_sec); setVal("eMaxSwitch", r.switch_delay_max_sec);
  setVal("eFullProb", Math.round((r.full_listen_prob ?? 0) * 100));
  setVal("eMinFull", r.full_listen_min_sec); setVal("eMaxFull", r.full_listen_max_sec);
  setVal("ePauseProb", Math.round((r.pause_probability ?? 0) * 100));
  setVal("eMinPause", r.pause_min_sec); setVal("eMaxPause", r.pause_max_sec);
  document.getElementById("eApplyAll").checked = false;
  const inGroup = cachedCatalog.filter(x => x.group_id === it.group_id).length;
  document.getElementById("eApplyAllLabel").innerText = `Áp dụng cho cả ${inGroup} album trong nhóm (tổng số bài giữ riêng)`;
  document.getElementById("eTotalHint").innerText = it.platform === "apple_music"
    ? "Apple Music: server tự lấy. Để 0 để lấy lại."
    : "0 = chưa biết. Cần nhập nếu dùng số bài theo %.";
  updateTracksPreview();
  document.getElementById("ruleDialog").showModal();
}

function closeRuleDialog() {
  closeDialog("ruleDialog");
  editingItemId = null;
}

// Shows what the track setting means for this album.
function updateTracksPreview() {
  const el = document.getElementById("eTracksPreview");
  const lo = numVal("eMinTracks"), hi = numVal("eMaxTracks"), total = numVal("eTotalTracks") || 0;
  if (isNaN(lo) || isNaN(hi)) { el.innerText = ""; return; }
  if (document.getElementById("eTracksUnit").value === "pct") {
    el.className = "small " + (total > 0 ? "muted" : "warn-text");
    el.innerText = total > 0 ? `= ${pctOf(total, lo)}–${pctOf(total, hi)} trên ${total} bài` : "Chưa biết tổng số bài: phát 4–6 bài tới khi có tổng.";
  } else {
    el.className = "small muted";
    el.innerText = total > 0 && hi > total ? `Album chỉ có ${total} bài: phát tối đa ${total}.` : "";
  }
}

["eMinTracks", "eMaxTracks", "eTotalTracks", "eTracksUnit"].forEach(id => {
  document.getElementById(id).addEventListener("input", updateTracksPreview);
});

// Switching between "bài" and "%" puts sensible numbers in the two boxes
// (4–6 tracks would otherwise turn into 4–6 %).
document.getElementById("eTracksUnit").addEventListener("change", () => {
  const it = cachedCatalog.find(x => x.id === editingItemId);
  const r = it ? it.rule : {};
  if (document.getElementById("eTracksUnit").value === "pct") {
    setVal("eMinTracks", r.tracks_pct_max > 0 ? r.tracks_pct_min : 100);
    setVal("eMaxTracks", r.tracks_pct_max > 0 ? r.tracks_pct_max : 100);
  } else {
    setVal("eMinTracks", r.min_tracks || 4);
    setVal("eMaxTracks", r.max_tracks || 6);
  }
  updateTracksPreview();
});

// Reads the dialog as the API's rule, or returns null (after a toast) when
// a value is invalid. The server checks again.
function readRuleDialog() {
  const it = cachedCatalog.find(x => x.id === editingItemId);
  const pct = document.getElementById("eTracksUnit").value === "pct";
  const ranges = [
    ["Nghe mỗi bài", "eMinListen", "eMaxListen", 0],
    [pct ? "Số bài mỗi album (%)" : "Số bài mỗi album", "eMinTracks", "eMaxTracks", pct ? 100 : 1000],
    ["Nghỉ giữa album", "eMinSwitch", "eMaxSwitch", 0],
    ["Thời gian nghe trọn", "eMinFull", "eMaxFull", 0],
    ["Thời gian tạm dừng", "eMinPause", "eMaxPause", 0],
  ];
  for (const [label, lo, hi, maxAllowed] of ranges) {
    const a = numVal(lo), b = numVal(hi);
    if (isNaN(a) || isNaN(b) || a < 1 || b < 1) { showToast(`${label}: phải là số từ 1 trở lên`); return null; }
    if (a > b) { showToast(`${label}: số đầu lớn hơn số sau`); return null; }
    if (maxAllowed && b > maxAllowed) { showToast(`${label}: không quá ${maxAllowed}`); return null; }
  }
  for (const [label, id] of [["Nghe trọn bài", "eFullProb"], ["Tạm dừng giữa bài", "ePauseProb"]]) {
    const v = numVal(id);
    if (isNaN(v) || v < 0 || v > 100) { showToast(`${label}: từ 0 đến 100%`); return null; }
  }
  const total = numVal("eTotalTracks");
  if (isNaN(total) || total < 0 || total > 1000) { showToast("Tổng số bài: từ 0 đến 1000"); return null; }

  // Start from the stored rule so fields not on the form are kept.
  const rule = { ...(it ? it.rule : {}) };
  rule.min_listen_sec = numVal("eMinListen"); rule.max_listen_sec = numVal("eMaxListen");
  if (pct) {
    rule.tracks_pct_min = numVal("eMinTracks"); rule.tracks_pct_max = numVal("eMaxTracks");
  } else {
    rule.tracks_pct_min = 0; rule.tracks_pct_max = 0;
    rule.min_tracks = numVal("eMinTracks"); rule.max_tracks = numVal("eMaxTracks");
  }
  rule.switch_delay_min_sec = numVal("eMinSwitch"); rule.switch_delay_max_sec = numVal("eMaxSwitch");
  rule.full_listen_prob = numVal("eFullProb") / 100;
  rule.full_listen_min_sec = numVal("eMinFull"); rule.full_listen_max_sec = numVal("eMaxFull");
  rule.pause_probability = numVal("ePauseProb") / 100;
  rule.pause_min_sec = numVal("eMinPause"); rule.pause_max_sec = numVal("eMaxPause");
  return { rule, total_tracks: total, apply_all: document.getElementById("eApplyAll").checked };
}

document.getElementById("ruleForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const body = readRuleDialog();
  if (!body) return;
  const editing = cachedCatalog.find(x => x.id === editingItemId);
  const inGroup = editing ? cachedCatalog.filter(x => x.group_id === editing.group_id).length : 0;
  if (body.apply_all && !(await askConfirm({ title: `Áp dụng cho cả ${inGroup} album?`, message: "Nhịp phát của mọi album trong nhóm bị thay bằng nhịp này.", ok: "Áp dụng" }))) return;
  const [ok, data] = await api(`/api/v1/admin/catalog/${encodeURIComponent(editingItemId)}`, "PUT", body, "Không lưu được");
  if (!ok) return;
  closeRuleDialog();
  showToast(data.updated > 1 ? `Đã lưu cho ${data.updated} album` : "Đã lưu nhịp phát");
  loadCatalog();
});

// ---------- Add albums ----------

const PRESET_FIELDS = ["pMinListen", "pMaxListen", "pMinTracks", "pMaxTracks", "pTracksUnit", "pMinSwitch", "pMaxSwitch", "pFullProb"];
const PRESET_DEFAULTS = { pMinListen: 45, pMaxListen: 80, pMinTracks: 4, pMaxTracks: 6, pTracksUnit: "count", pMinSwitch: 8, pMaxSwitch: 25, pFullProb: 15 };
const PRESET_STORAGE_KEY = "mo_rule_preset";

function restorePreset() {
  let saved = {};
  try { saved = JSON.parse(localStorage.getItem(PRESET_STORAGE_KEY) || "{}"); } catch (e) { saved = {}; }
  PRESET_FIELDS.forEach(id => {
    document.getElementById(id).value = saved[id] !== undefined ? saved[id] : PRESET_DEFAULTS[id];
  });
  updateRhythmSummary();
}

function savePreset() {
  const values = {};
  PRESET_FIELDS.forEach(id => { values[id] = document.getElementById(id).value; });
  localStorage.setItem(PRESET_STORAGE_KEY, JSON.stringify(values));
  updateRhythmSummary();
}

function resetPreset() {
  localStorage.removeItem(PRESET_STORAGE_KEY);
  restorePreset();
  showToast("Đã về nhịp phát mặc định");
}

function updateRhythmSummary() {
  const v = id => document.getElementById(id).value;
  const unit = v("pTracksUnit") === "pct" ? "% bài" : " bài";
  document.getElementById("rhythmSummary").innerText =
    `${rangeText(v("pMinListen"), v("pMaxListen"))} giây/bài · ${rangeText(v("pMinTracks"), v("pMaxTracks"))}${unit} · nghỉ ${rangeText(v("pMinSwitch"), v("pMaxSwitch"))} giây · ${v("pFullProb")}% nghe trọn`;
}

function toggleRhythm() {
  const el = document.getElementById("rhythmFields");
  el.hidden = !el.hidden;
  document.getElementById("rhythmBtn").innerText = el.hidden ? "Đổi" : "Thu gọn";
  document.getElementById("rhythmToggle").setAttribute("aria-expanded", String(!el.hidden));
}

document.getElementById("pTracksUnit").addEventListener("change", () => {
  const pct = document.getElementById("pTracksUnit").value === "pct";
  setVal("pMinTracks", pct ? 100 : PRESET_DEFAULTS.pMinTracks);
  setVal("pMaxTracks", pct ? 100 : PRESET_DEFAULTS.pMaxTracks);
  savePreset();
});

// Reads the rhythm as the API's RulePreset, or returns null (after a toast)
// when a range is invalid.
function readPreset() {
  const num = id => parseInt(document.getElementById(id).value, 10);
  const pct = document.getElementById("pTracksUnit").value === "pct";
  const ranges = [
    ["Nghe mỗi bài", "pMinListen", "pMaxListen"],
    [pct ? "Số bài mỗi album (%)" : "Số bài mỗi album", "pMinTracks", "pMaxTracks"],
    ["Nghỉ giữa album", "pMinSwitch", "pMaxSwitch"],
  ];
  for (const [label, lo, hi] of ranges) {
    if (isNaN(num(lo)) || isNaN(num(hi)) || num(lo) < 1 || num(hi) < 1) { showToast(`Nhịp phát: ${label} phải từ 1 trở lên`); return null; }
    if (num(lo) > num(hi)) { showToast(`Nhịp phát: ${label}, số đầu lớn hơn số sau`); return null; }
  }
  if (pct && num("pMaxTracks") > 100) { showToast("Nhịp phát: số bài theo % không quá 100"); return null; }
  const prob = num("pFullProb");
  if (isNaN(prob) || prob < 0 || prob > 100) { showToast("Nhịp phát: nghe trọn từ 0 đến 100%"); return null; }
  const preset = {
    min_listen_sec: num("pMinListen"), max_listen_sec: num("pMaxListen"),
    switch_delay_min_sec: num("pMinSwitch"), switch_delay_max_sec: num("pMaxSwitch"),
    full_listen_prob: prob / 100,
  };
  if (pct) { preset.tracks_pct_min = num("pMinTracks"); preset.tracks_pct_max = num("pMaxTracks"); }
  else { preset.min_tracks = num("pMinTracks"); preset.max_tracks = num("pMaxTracks"); }
  return preset;
}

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

// What the pasted lines hold: albums per platform, repeats, lines skipped.
function parseLinks() {
  const g = selectedGroup();
  const seen = new Set(addMode === "append" && g ? cachedCatalog.filter(x => x.group_id === g.id).map(x => albumKey(x.album_url)) : []);
  const counts = {};
  let skipped = 0, dup = 0, total = 0;
  document.getElementById("catalogTextarea").value.split(/\r?\n/).forEach(line => {
    line = line.trim();
    if (!line || line.startsWith("#")) return;
    let link = line, plat = "";
    if (line.includes("|")) {
      const cols = line.split("|").map(s => s.trim());
      link = cols[1] || "";
      plat = cols[0] || "";
    }
    const p = PLATFORMS.some(x => x.id === plat) ? plat : detectPlatform(link);
    if (!p) { skipped++; return; }
    const key = albumKey(link);
    if (seen.has(key)) { dup++; return; }
    seen.add(key);
    counts[p] = (counts[p] || 0) + 1;
    total++;
  });
  return { counts, skipped, dup, total };
}

function renderDetect() {
  const r = parseLinks();
  const parts = PLATFORMS.filter(p => r.counts[p.id]).map(p => `<span><i class="sq" style="background:${p.color}"></i>${r.counts[p.id]} ${p.short}</span>`);
  if (r.dup) parts.push(`<span>${r.dup} đã có</span>`);
  if (r.skipped) parts.push(`<span>${r.skipped} dòng bỏ qua</span>`);
  setHtml("addDetect", parts.join(""));
  const btn = document.getElementById("addSubmit");
  btn.disabled = r.total === 0;
  btn.innerText = addMode === "replace" ? `Thay bằng ${r.total} album` : `Thêm ${r.total} album`;
  btn.className = "btn " + (addMode === "replace" ? "danger-solid" : "primary");
  const g = selectedGroup();
  const warn = document.getElementById("addReplaceWarn");
  const existing = g ? cachedCatalog.filter(x => x.group_id === g.id).length : 0;
  warn.hidden = addMode !== "replace" || existing === 0;
  warn.innerText = `${existing} album hiện có của nhóm sẽ bị xoá.`;
}

function setAddMode(mode) {
  addMode = mode;
  document.querySelectorAll("#addModeSeg button").forEach(b => b.classList.toggle("on", b.dataset.mode === mode));
  renderDetect();
}

function openAddDialog() {
  const g = selectedGroup();
  if (!g) return showToast("Tạo một nhóm trước");
  document.getElementById("addGroupName").innerText = g.name;
  setAddMode("append");
  document.getElementById("addDialog").showModal();
  document.getElementById("catalogTextarea").focus();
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

async function importCatalog() {
  const preset = readPreset();
  if (!preset) {
    if (document.getElementById("rhythmFields").hidden) toggleRhythm();
    return;
  }
  const raw = document.getElementById("catalogTextarea").value;
  if (!raw.trim()) return showToast("Dán link album trước");
  const g = selectedGroup();
  const btn = document.getElementById("addSubmit");
  btn.disabled = true;
  const [ok, data] = await api("/api/v1/admin/catalog/import", "POST", {
    format: "txt", mode: addMode, group_id: g ? g.id : "", raw, preset
  }, "Không thêm được album");
  btn.disabled = false;
  if (!ok) return;
  closeDialog("addDialog");
  document.getElementById("catalogTextarea").value = "";
  setHtml("addDetect", "");
  showToast(importResultText(data), 4500);
  await loadGroups();
  loadCatalog();
  loadAllocation();
}

// ---------- Log ----------

const LOG_KINDS = {
  warn: { label: "Cảnh báo", mark: "!", fg: "var(--warn)", bg: "var(--warn-soft)" },
  play: { label: "Phát nhạc", mark: "♪", fg: "var(--ok)", bg: "var(--ok-soft)" },
  net: { label: "Kết nối", mark: "↔", fg: "var(--primary)", bg: "var(--primary-soft)" },
  cfg: { label: "Thay đổi", mark: "✎", fg: "var(--off)", bg: "var(--off-soft)" },
};
const NET_ACTIONS = new Set(["WS_CONNECTED", "WS_DISCONNECTED", "WORKER_STOPPED_OFFLINE", "RESUMED_ON_CONNECT", "STOP_DELIVERED", "AUTO_STARTED", "SHORTCUT_RESUMED"]);
const CFG_PREFIXES = ["GROUP_", "SHARES_", "SHORTAGE_", "PLATFORMS_CHANGED", "PLATFORM_RETRY_MANUAL", "IDENTIFY", "STOP_ALL", "TRACK_TOTALS", "ALERT_"];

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
  setHtml("logChips", chips.map(([k, label]) => `<button class="chip${logKindFilter === k ? " on" : ""}" aria-pressed="${logKindFilter === k}" onclick="setLogKind('${k}')">${label}</button>`).join(""));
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
    return `<div class="log-row">
      <span class="log-mark" style="color:${kind.fg}; background:${kind.bg}" title="${escapeHtml(kind.label + " · " + (l.action || ""))}">${kind.mark}</span>
      <span class="log-time">${escapeHtml(logTime(l.created_at))}</span>
      <strong class="log-dev ellip" title="${escapeHtml(l.device_id || "")}">${escapeHtml(dev)}</strong>
      <span class="log-msg">${escapeHtml(l.message || l.action)}</span>
    </div>`;
  }).join("") : `<div class="empty">${kw || logKindFilter !== "all" ? "Không có dòng nào khớp." : "Chưa có nhật ký."}</div>`);
  setHtml("logPager", `
    <button class="icon-btn" aria-label="Trang trước" ${logPage <= 1 ? "disabled" : ""} onclick="setLogPage(${logPage - 1})">‹</button>
    <span style="color:var(--text2)">Trang ${logPage} / ${pages}</span>
    <button class="icon-btn" aria-label="Trang sau" ${logPage >= pages ? "disabled" : ""} onclick="setLogPage(${logPage + 1})">›</button>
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
}

async function saveShortageMode(mode) {
  if (mode === shortageMode) return;
  const [ok, data] = await api("/api/v1/admin/settings", "PUT", { shortage_mode: mode }, "Không lưu được");
  if (!ok) return;
  fillSettings(data);
  showToast(mode === "wait" ? "Khi thiếu máy: giữ đúng %, máy dư chờ" : "Khi thiếu máy: chia sang chỗ khác");
  loadAllocation();
  loadTelemetry();
}

async function savePoll(sec) {
  if (sec === defaultPollSec) return;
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

restorePreset();
PRESET_FIELDS.forEach(id => document.getElementById(id).addEventListener("change", savePreset));
goTab((location.hash || "").slice(1));
setInterval(refreshAll, 5000);
refreshAll();
