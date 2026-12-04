let cachedTelemetry = [];
let defaultPollSec = 6;

// Same rule as the server: no poll for this long means Shortcuts stopped.
function shortcutStaleSec() {
  return Math.max(45, 2 * defaultPollSec + 20);
}

function showToast(msg) {
  const el = document.getElementById("toast");
  el.innerText = msg;
  el.style.display = "block";
  setTimeout(() => { el.style.display = "none"; }, 3000);
}

function switchTab(tabName, btnEl) {
  document.querySelectorAll(".tab-pane").forEach(p => p.classList.remove("active"));
  document.querySelectorAll(".tab-btn").forEach(b => b.classList.remove("active"));
  document.getElementById("tab-" + tabName).classList.add("active");
  if (btnEl) btnEl.classList.add("active");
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

async function refreshAll() {
  try {
    await Promise.all([loadSettings(), loadDevices(), loadCatalog(), loadTelemetry()]);
  } catch (e) {
    console.error(e);
  }
}

async function loadSettings() {
  const res = await apiFetch("/api/v1/admin/settings");
  if (!res.ok) return;
  const data = await res.json();
  document.getElementById("defaultPassAlert").style.display = data.admin.must_change_pass ? "flex" : "none";
  document.getElementById("deviceTokenDisplay").value = data.settings.device_api_token;
  defaultPollSec = data.settings.default_poll_sec || 6;
  // Don't overwrite the form while the admin is editing it.
  if (!document.getElementById("settingsForm").contains(document.activeElement)) {
    document.getElementById("quietStart").value = data.settings.quiet_start_hour;
    document.getElementById("quietEnd").value = data.settings.quiet_end_hour;
    document.getElementById("defaultPoll").value = data.settings.default_poll_sec;
    document.getElementById("voiceControlSleep").checked = !!data.settings.voice_control_sleep;
    document.getElementById("randomAlbumOrder").checked = !!data.settings.random_album_order;
    document.getElementById("autoStartDevices").checked = !!data.settings.auto_start_devices;
    document.getElementById("alertEnabled").checked = !!data.settings.alert_enabled;
    document.getElementById("alertWebhookUrl").value = data.settings.alert_webhook_url || "";
    document.getElementById("alertOfflineAfter").value = data.settings.alert_offline_after_sec || 90;
    document.getElementById("alertOnRecovery").checked = !!data.settings.alert_on_recovery;
    document.getElementById("alertWebhookSecret").value = data.settings.alert_webhook_secret || "";
    document.getElementById("alertZaloGroupId").value = data.settings.alert_zalo_group_id || "";
  }
}

async function loadDevices() {
  const res = await apiFetch("/api/v1/admin/devices");
  if (!res.ok) return;
  const devices = await res.json();

  document.getElementById("statTotalDev").innerText = devices.length;
  document.getElementById("statOnlineDev").innerText = devices.filter(d => d.online).length;
  document.getElementById("statRunningDev").innerText = devices.filter(d => d.worker_running).length;

  const tbody = document.getElementById("deviceTableBody");
  if (devices.length === 0) {
    tbody.innerHTML = `<tr><td colspan="5" style="color:var(--muted); text-align:center;">Chưa có thiết bị nào kết nối. Hãy mở App Swift trên iPhone và nhập Backend URL + Device API Token.</td></tr>`;
    return;
  }

  tbody.innerHTML = devices.map(d => `
    <tr>
      <td>
        <strong>${escapeHtml(d.name || d.id)}</strong><br>
        <small style="color:var(--muted)">ID: ${escapeHtml(d.id)} • ${escapeHtml(d.os_version || "iOS")}</small>
      </td>
      <td><span class="badge ${d.online ? 'online' : 'offline'}">${d.online ? 'ONLINE' : 'OFFLINE'}</span>${offlineForHtml(d)}${duplicateIdHtml(d)}</td>
      <td>
        <span>${escapeHtml(d.current_state || "Idle")}</span><br>
        <small style="color:var(--primary)">${escapeHtml(d.current_title || "-")}</small>
        ${shortcutStatusHtml(d)}
      </td>
      <td class="actions">
        <button class="btn success sm" onclick="deviceWorker('${d.id}', 'start')" ${!d.online ? 'disabled' : ''}>Start Auto</button>
        <button class="btn danger sm" onclick="deviceWorker('${d.id}', 'stop')">Stop</button>
      </td>
      <td class="actions">
        <button class="btn secondary sm" onclick="sendDeviceCmd('${d.id}', 'play_pause')" ${!d.online ? 'disabled' : ''}>Play/Pause</button>
        <button class="btn secondary sm" onclick="sendDeviceCmd('${d.id}', 'next')" ${!d.online ? 'disabled' : ''}>Next</button>
        <button class="btn danger sm" onclick="deleteDevice('${d.id}')">Xóa</button>
      </td>
    </tr>
  `).join("");
}

async function loadCatalog() {
  const res = await apiFetch("/api/v1/admin/catalog");
  if (!res.ok) return;
  const items = await res.json();
  document.getElementById("statCatalogCount").innerText = items.length;

  const tbody = document.getElementById("catalogTableBody");
  tbody.innerHTML = items.map((it, idx) => `
    <tr>
      <td>${idx + 1}</td>
      <td><span class="badge platform">${escapeHtml(it.platform)}</span></td>
      <td>
        <strong>${escapeHtml(it.title)}</strong><br>
        <small style="color:var(--muted); word-break:break-all;">${escapeHtml(it.album_url)}</small>
      </td>
      <td>${ruleSummaryHtml(it.rule)}</td>
      <td><button class="btn danger sm" onclick="deleteCatalogItem('${it.id}')">Xóa</button></td>
    </tr>
  `).join("");
}

// --- Shared random preset (tab 2) ---

const PRESET_FIELDS = ["pMinListen", "pMaxListen", "pMinTracks", "pMaxTracks", "pMinSwitch", "pMaxSwitch", "pFullProb", "pVoice"];
const PRESET_DEFAULTS = { pMinListen: 45, pMaxListen: 80, pMinTracks: 4, pMaxTracks: 6, pMinSwitch: 8, pMaxSwitch: 25, pFullProb: 15, pVoice: "auto" };
const PRESET_STORAGE_KEY = "mo_rule_preset";

function restorePreset() {
  let saved = {};
  try { saved = JSON.parse(localStorage.getItem(PRESET_STORAGE_KEY) || "{}"); } catch (e) { saved = {}; }
  PRESET_FIELDS.forEach(id => {
    document.getElementById(id).value = saved[id] !== undefined ? saved[id] : PRESET_DEFAULTS[id];
  });
}

function savePreset() {
  const values = {};
  PRESET_FIELDS.forEach(id => { values[id] = document.getElementById(id).value; });
  localStorage.setItem(PRESET_STORAGE_KEY, JSON.stringify(values));
}

function resetPreset() {
  localStorage.removeItem(PRESET_STORAGE_KEY);
  restorePreset();
  showToast("Đã đưa Preset về mặc định");
}

// Reads the preset panel as the API's RulePreset, or returns null (after a
// toast) when a range is invalid.
function readPreset() {
  const num = id => parseInt(document.getElementById(id).value, 10);
  const ranges = [
    ["Thời gian nghe ngắn", "pMinListen", "pMaxListen"],
    ["Số bài mỗi album", "pMinTracks", "pMaxTracks"],
    ["Nghỉ chuyển album", "pMinSwitch", "pMaxSwitch"],
  ];
  for (const [label, lo, hi] of ranges) {
    if (isNaN(num(lo)) || isNaN(num(hi)) || num(lo) < 1 || num(hi) < 1) {
      showToast(`Preset: ${label} phải là số từ 1 trở lên`);
      return null;
    }
    if (num(lo) > num(hi)) {
      showToast(`Preset: ${label}, giá trị đầu lớn hơn giá trị sau`);
      return null;
    }
  }
  const prob = num("pFullProb");
  if (isNaN(prob) || prob < 0 || prob > 100) {
    showToast("Preset: Xác suất nghe trọn phải từ 0 đến 100%");
    return null;
  }
  const preset = {
    min_listen_sec: num("pMinListen"), max_listen_sec: num("pMaxListen"),
    min_tracks: num("pMinTracks"), max_tracks: num("pMaxTracks"),
    switch_delay_min_sec: num("pMinSwitch"), switch_delay_max_sec: num("pMaxSwitch"),
    full_listen_prob: prob / 100,
  };
  const voice = document.getElementById("pVoice").value;
  if (voice !== "auto") preset.assistive_play = voice === "on";
  return preset;
}

function importResultText(data, verb) {
  const skipped = data.skipped ? ` (bỏ qua ${data.skipped} dòng không hợp lệ)` : "";
  return `${verb} ${data.imported} album${skipped}. Tổng: ${data.total}.`;
}

async function importCatalog() {
  const preset = readPreset();
  if (!preset) return;
  const raw = document.getElementById("catalogTextarea").value;
  if (!raw.trim()) return showToast("Hãy dán danh sách link trước");
  const res = await apiFetch("/api/v1/admin/catalog/import", {
    method: "POST",
    body: JSON.stringify({
      format: document.getElementById("importFormat").value,
      mode: document.getElementById("importMode").value,
      raw,
      preset
    })
  });
  const data = await res.json();
  if (res.ok) {
    showToast(importResultText(data, "Đã nhập"));
    loadCatalog();
  } else {
    showToast("Lỗi: " + (data.error || "Không thể nhập danh sách"));
  }
}

async function syncCatalogURL() {
  const url = document.getElementById("syncUrlInput").value.trim();
  if (!url) return showToast("Vui lòng nhập URL danh sách");
  const preset = readPreset();
  if (!preset) return;
  const res = await apiFetch("/api/v1/admin/catalog/sync-url", {
    method: "POST",
    body: JSON.stringify({
      url,
      format: document.getElementById("syncUrlFormat").value,
      mode: document.getElementById("syncUrlMode").value,
      preset
    })
  });
  const data = await res.json();
  if (res.ok) {
    showToast(importResultText(data, "Đã đồng bộ"));
    loadCatalog();
  } else {
    showToast("Lỗi đồng bộ: " + (data.error || "Thất bại"));
  }
}

async function deleteCatalogItem(id) {
  await apiFetch(`/api/v1/admin/catalog/${id}`, { method: "DELETE" });
  showToast("Đã xóa album khỏi hàng đợi");
  loadCatalog();
}

async function deviceWorker(id, action) {
  const res = await apiFetch(`/api/v1/admin/devices/${id}/${action}`, { method: "POST" });
  const data = await res.json();
  if (!res.ok) showToast("Lỗi: " + data.error);
  else showToast(`Đã gửi lệnh ${action.toUpperCase()} tới ${id}`);
  loadDevices();
}

async function sendDeviceCmd(id, action) {
  const res = await apiFetch(`/api/v1/admin/devices/${id}/command`, {
    method: "POST",
    body: JSON.stringify({ action })
  });
  if (res.ok) showToast(`Đã đẩy lệnh ${action} tới ${id}`);
}

async function deleteDevice(id) {
  if (!confirm(`Xóa thiết bị ${id} khỏi danh sách?`)) return;
  await apiFetch(`/api/v1/admin/devices/${id}`, { method: "DELETE" });
  loadDevices();
}

async function batchAction(action) {
  const res = await apiFetch("/api/v1/admin/devices/batch-action", {
    method: "POST",
    body: JSON.stringify({ action })
  });
  if (res.ok) {
    showToast(`Đã thực thi lệnh hàng loạt: ${action}`);
    loadDevices();
  }
}

async function loadTelemetry() {
  const res = await apiFetch("/api/v1/admin/telemetry");
  if (!res.ok) return;
  cachedTelemetry = await res.json();
  renderTelemetry();
}

const LOG_PAGE_SIZE = 20;
let logPage = 1;

function setLogPage(p) {
  logPage = p;
  renderTelemetry();
}

function renderTelemetry() {
  const kw = (document.getElementById("logFilterInput").value || "").toLowerCase();
  const filtered = cachedTelemetry.filter(l =>
    (l.device_id || "").toLowerCase().includes(kw) ||
    (l.platform || "").toLowerCase().includes(kw) ||
    (l.message || "").toLowerCase().includes(kw)
  );
  const pages = Math.max(1, Math.ceil(filtered.length / LOG_PAGE_SIZE));
  logPage = Math.min(Math.max(1, logPage), pages);
  const start = (logPage - 1) * LOG_PAGE_SIZE;
  const rows = filtered.slice(start, start + LOG_PAGE_SIZE);

  document.getElementById("telemetryTableBody").innerHTML = rows.length ? rows.map(l => `
    <tr>
      <td><small>${new Date(l.created_at).toLocaleString()}</small></td>
      <td><strong>${escapeHtml(l.device_id)}</strong></td>
      <td>${escapeHtml(l.platform || "-")}</td>
      <td>${escapeHtml(l.action)}</td>
      <td>${escapeHtml(l.message)}</td>
    </tr>
  `).join("") : `<tr><td colspan="5" style="text-align:center; color:var(--muted);">${kw ? "Không có dòng nào khớp bộ lọc." : "Chưa có nhật ký."}</td></tr>`;

  let pager = `<button class="btn secondary sm" ${logPage <= 1 ? "disabled" : ""} onclick="setLogPage(${logPage - 1})">‹ Trước</button>`;
  for (let p = 1; p <= pages; p++) {
    pager += `<button class="btn sm ${p === logPage ? "" : "secondary"}" onclick="setLogPage(${p})">${p}</button>`;
  }
  pager += `<button class="btn secondary sm" ${logPage >= pages ? "disabled" : ""} onclick="setLogPage(${logPage + 1})">Sau ›</button>`;
  const shown = rows.length ? `${start + 1}–${start + rows.length}` : "0";
  pager += `<span class="count">${shown} / ${filtered.length} dòng</span>`;
  document.getElementById("telemetryPager").innerHTML = pager;
}

document.getElementById("changePassForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const oldPassword = document.getElementById("oldPass").value;
  const newPassword = document.getElementById("newPass").value;
  const confirmPassword = document.getElementById("confirmPass").value;
  if (newPassword !== confirmPassword) {
    return showToast("Mật khẩu xác nhận không khớp!");
  }
  const res = await apiFetch("/api/v1/auth/change-password", {
    method: "POST",
    body: JSON.stringify({ old_password: oldPassword, new_password: newPassword })
  });
  const data = await res.json();
  if (res.ok) {
    showToast("Đổi mật khẩu thành công!");
    document.getElementById("changePassForm").reset();
    loadSettings();
  } else {
    showToast("Lỗi: " + data.error);
  }
});

document.getElementById("settingsForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const res = await apiFetch("/api/v1/admin/settings", {
    method: "PUT",
    body: JSON.stringify({
      quiet_start_hour: parseInt(document.getElementById("quietStart").value, 10),
      quiet_end_hour: parseInt(document.getElementById("quietEnd").value, 10),
      default_poll_sec: parseInt(document.getElementById("defaultPoll").value, 10),
      voice_control_sleep: document.getElementById("voiceControlSleep").checked,
      random_album_order: document.getElementById("randomAlbumOrder").checked,
      auto_start_devices: document.getElementById("autoStartDevices").checked,
      alert_enabled: document.getElementById("alertEnabled").checked,
      alert_webhook_url: document.getElementById("alertWebhookUrl").value.trim(),
      alert_offline_after_sec: parseInt(document.getElementById("alertOfflineAfter").value, 10) || 90,
      alert_on_recovery: document.getElementById("alertOnRecovery").checked,
      alert_webhook_secret: document.getElementById("alertWebhookSecret").value.trim(),
      alert_zalo_group_id: document.getElementById("alertZaloGroupId").value.trim()
    })
  });
  const data = await res.json();
  if (res.ok) {
    showToast("Đã lưu cấu hình hệ thống!");
    // Leave the form so loadSettings refreshes it with the saved values.
    document.activeElement.blur();
    loadSettings();
  } else {
    showToast("Lỗi: " + (data.error || "Không lưu được cấu hình"));
  }
});

// Two phones sharing one device ID keep replacing each other's connection;
// the server flags the ID (shown for 10 minutes after the last sign).
function duplicateIdHtml(d) {
  const sec = secondsAgo(d.duplicate_suspected_at);
  if (sec === null || sec > 600) return "";
  return `<span class="sub warn-text">Nghi 2 iPhone dùng chung Device ID này: đổi ID trên một máy</span>`;
}

// How long an offline device has been disconnected (from offline_since).
function offlineForHtml(d) {
  if (d.online) return "";
  const sec = secondsAgo(d.offline_since);
  return sec === null ? "" : `<span class="sub bad-text">Mất kết nối ${fmtAgo(sec)}</span>`;
}

// Sends a test message through the webhook in the form (saved or not), so
// the n8n → Zalo side can be checked before relying on it.
async function testAlert() {
  const webhook_url = document.getElementById("alertWebhookUrl").value.trim();
  if (!webhook_url) return showToast("Hãy nhập URL webhook n8n trước");
  const zalo_group_id = document.getElementById("alertZaloGroupId").value.trim();
  if (!zalo_group_id) return showToast("Hãy nhập ID nhóm Zalo trước");
  const res = await apiFetch("/api/v1/admin/alert/test", {
    method: "POST",
    body: JSON.stringify({
      webhook_url,
      secret: document.getElementById("alertWebhookSecret").value.trim(),
      zalo_group_id
    })
  });
  const data = await res.json();
  if (res.ok) showToast("Đã gửi tin nhắn thử. Kiểm tra nhóm Zalo.");
  else showToast("Lỗi: " + (data.error || "Không gửi được"));
}

function copyDeviceToken() {
  const input = document.getElementById("deviceTokenDisplay");
  navigator.clipboard.writeText(input.value);
  showToast("Đã copy Device API Token!");
}

async function logout() {
  await fetch("/api/v1/auth/logout", { method: "POST" });
  window.location.href = "/admin/login";
}

// Go encodes an unset time.Time as year 1.
function secondsAgo(ts) {
  if (!ts || ts.startsWith("0001-")) return null;
  const t = new Date(ts).getTime();
  if (isNaN(t)) return null;
  return Math.max(0, Math.round((Date.now() - t) / 1000));
}

function fmtAgo(sec) {
  if (sec < 60) return `${sec}s trước`;
  if (sec < 3600) return `${Math.floor(sec / 60)} phút trước`;
  return `${Math.floor(sec / 3600)} giờ trước`;
}

// What the iPhone itself reports, as opposed to the server's own timers.
function shortcutStatusHtml(d) {
  if (!d.supports_ack) {
    return `<span class="sub warn-text">App iOS bản cũ: chưa có xác nhận từ Shortcuts</span>`;
  }
  const poll = secondsAgo(d.last_shortcut_poll_at);
  let pollHtml;
  if (poll === null) pollHtml = `<span class="bad-text">Shortcuts: chưa chạy</span>`;
  else if (poll <= shortcutStaleSec()) pollHtml = `<span class="ok-text">Shortcuts: đang chạy (poll ${fmtAgo(poll)})</span>`;
  else pollHtml = `<span class="bad-text">Shortcuts: đã dừng? (poll cuối ${fmtAgo(poll)})</span>`;
  const ack = secondsAgo(d.last_ack_at);
  const ackHtml = ack === null ? "" : ` • ACK ${escapeHtml(d.last_ack_action || "")} ${fmtAgo(ack)}`;
  return `<span class="sub">${pollHtml}<span style="color:var(--muted)">${ackHtml}</span></span>`;
}

function ruleSummaryHtml(r) {
  const tracks = r.min_tracks === r.max_tracks ? `${r.min_tracks}` : `${r.min_tracks}–${r.max_tracks}`;
  const full = Math.round((r.full_listen_prob ?? 0) * 100);
  const voice = r.assistive_play ? `bật ("${escapeHtml(r.assistive_phrase || "Tap Play")}")` : "tắt";
  return `${tracks} bài • ${r.min_listen_sec}–${r.max_listen_sec}s/bài
    <span class="sub" style="color:var(--muted)">Nghe trọn ${full}% (${r.full_listen_min_sec}–${r.full_listen_max_sec}s) • Nghỉ ${r.switch_delay_min_sec}–${r.switch_delay_max_sec}s • Voice: ${voice}</span>`;
}

function escapeHtml(str) {
  return String(str || "").replace(/[&<>"']/g, m => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;"
  }[m]));
}

restorePreset();
PRESET_FIELDS.forEach(id => document.getElementById(id).addEventListener("change", savePreset));

setInterval(refreshAll, 5000);
refreshAll();
