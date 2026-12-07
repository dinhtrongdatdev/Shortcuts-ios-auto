let cachedTelemetry = [];
let cachedDevices = [];
let defaultPollSec = 6;

// Same rule as the server: no poll for this long means Shortcuts stopped.
function shortcutStaleSec() {
  return Math.max(45, 2 * defaultPollSec + 20);
}

let toastTimer = null;

// ms: how long to show it; longer for errors that explain what to do.
function showToast(msg, ms = 3000) {
  const el = document.getElementById("toast");
  el.innerText = msg;
  el.style.display = "block";
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.style.display = "none"; }, ms);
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
    await Promise.all([loadSettings(), loadDevices(), loadGroups().then(loadCatalog), loadTelemetry(), loadAllocation()]);
  } catch (e) {
    console.error(e);
  }
}

async function loadSettings() {
  const res = await apiFetch("/api/v1/admin/settings");
  if (!res.ok) return;
  const data = await res.json();
  document.getElementById("defaultPassAlert").style.display = data.admin.must_change_pass ? "flex" : "none";
  defaultPollSec = data.settings.default_poll_sec || 6;
  // Don't overwrite the form while the admin is editing it.
  if (!document.getElementById("settingsForm").contains(document.activeElement)) {
    document.getElementById("defaultPoll").value = data.settings.default_poll_sec;
    document.getElementById("alertEnabled").checked = !!data.settings.alert_enabled;
    document.getElementById("alertOfflineAfter").value = data.settings.alert_offline_after_sec || 90;
    document.getElementById("alertOnRecovery").checked = !!data.settings.alert_on_recovery;
    document.getElementById("telegramChatId").value = data.settings.telegram_chat_id || "";
    // The saved bot token is never sent back: the box stays empty and an
    // empty box keeps it.
    const token = document.getElementById("telegramBotToken");
    token.value = "";
    token.placeholder = data.settings.telegram_bot_token_set ? "•••••••• đã lưu (để trống để giữ nguyên)" : "123456789:AAH...";
    document.getElementById("telegramTokenHint").innerText = data.settings.telegram_bot_token_set
      ? "Đã lưu một bot token. Chỉ nhập khi muốn đổi sang bot khác."
      : "";
  }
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
  renderPlatformIssues();

  document.getElementById("statTotalDev").innerText = devices.length;
  document.getElementById("statOnlineDev").innerText = devices.filter(d => d.online).length;
  document.getElementById("statRunningDev").innerText = devices.filter(d => d.worker_running).length;

  const tbody = document.getElementById("deviceTableBody");
  if (devices.length === 0) {
    tbody.innerHTML = `<tr><td colspan="5" style="color:var(--muted); text-align:center;">Chưa có thiết bị nào kết nối. Hãy mở app MusicBridge trên iPhone và bấm Kết nối.</td></tr>`;
    return;
  }

  tbody.innerHTML = devices.map(d => `
    <tr>
      <td>
        <div class="dev-name">
          <strong>${escapeHtml(deviceLabel(d) || d.id)}</strong>
          <button class="icon-btn" data-id="${escapeHtml(d.id)}" onclick="openRenameDialog(this.dataset.id)" title="Đổi tên hiển thị">✏️</button>
        </div>
        <small class="sub" style="color:var(--muted)">📱 Tên iPhone: <span style="color:var(--text)">${d.name ? escapeHtml(d.name) : "chưa báo tên"}</span></small>
        <small class="sub" style="color:var(--muted)">ID: ${escapeHtml(d.id)} • ${escapeHtml(d.os_version || "iOS")}</small>
      </td>
      <td><span class="badge ${d.online ? 'online' : 'offline'}">${d.online ? 'ONLINE' : 'OFFLINE'}</span>${playbackHtml(d)}${offlineForHtml(d)}${duplicateIdHtml(d)}${identifyHtml(d)}</td>
      <td>
        <span>${escapeHtml(d.current_state || "Idle")}</span><br>
        <small style="color:var(--primary)">${escapeHtml(d.current_title || "-")}</small>
        ${switchNoteHtml(d)}
        ${shortcutStatusHtml(d)}
      </td>
      <td>${platformSwitchesHtml(d)}</td>
      <td><div class="actions" style="align-items:center; justify-content:space-between;">
        ${deviceSwitchHtml(d)}
        <span class="actions">
          ${identifyButtonHtml(d)}
          <button class="btn danger sm" data-id="${escapeHtml(d.id)}" onclick="deleteDevice(this.dataset.id)">Xóa</button>
        </span>
      </div></td>
    </tr>
  `).join("");
}

// The name shown for a phone: the one typed on the dashboard, else the
// iPhone's own name. Same rule as Device.Label on the server.
function deviceLabel(d) {
  return (d.display_name || (d.name || "").trim());
}

// --- Rename a phone (display name on the dashboard only) ---

let renamingDeviceId = null;

function openRenameDialog(id) {
  const d = cachedDevices.find(x => x.id === id);
  if (!d) return showToast("Thiết bị này không còn trong danh sách");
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
  document.getElementById("renameDialog").close();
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
  const res = await apiFetch(`/api/v1/admin/devices/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: JSON.stringify({ display_name: displayName })
  });
  const data = await res.json();
  if (!res.ok) return showToast("Lỗi: " + (data.error || "Không lưu được tên"));
  closeRenameDialog();
  showToast(data.display_name ? `Đã đổi tên hiển thị thành "${data.display_name}"` : "Đã bỏ tên hiển thị: dùng lại tên iPhone");
  await loadDevices();
  renderTelemetry();
});

// --- Identify ping: find which physical iPhone a row is ---

// How long the iPhone shows the ping: models.IdentifyDurationSec.
const IDENTIFY_SEC = 60;

// The 📍 Ping button: the iPhone (app v4.5+) shows this row's name full
// screen and as a notification until someone taps "Đã thấy" there.
function identifyButtonHtml(d) {
  let title = `Hiện tên máy này trên chính iPhone đó (${IDENTIFY_SEC} giây hoặc tới khi bấm Đã thấy) để biết đây là máy nào`;
  let disabled = "";
  if (!d.online) {
    title = "iPhone đang offline: chỉ ping được máy đang kết nối";
    disabled = "disabled";
  } else if (!d.supports_identify) {
    title = `App trên máy này là bản ${d.client_version || "cũ"}: cần bản 4.5 trở lên để ping`;
    disabled = "disabled";
  }
  return `<button class="btn secondary sm" data-id="${escapeHtml(d.id)}" onclick="identifyDevice(this)" title="${escapeHtml(title)}" ${disabled}>📍 Ping</button>`;
}

async function identifyDevice(btn) {
  const id = btn.dataset.id;
  btn.disabled = true;
  try {
    const res = await apiFetch(`/api/v1/admin/devices/${encodeURIComponent(id)}/identify`, { method: "POST" });
    const data = await res.json();
    if (!res.ok) return showToast("Lỗi: " + (data.error || "Không ping được"));
    showToast(`Đã ping ${deviceNameOf(id)}: iPhone hiện "${data.label}" trong ${data.duration_sec} giây`);
    loadDevices();
    refreshDevicesSoon();
    loadTelemetry();
  } finally {
    btn.disabled = false;
  }
}

// The last ping of a phone and what its iPhone answered, for 10 minutes.
function identifyHtml(d) {
  const sec = secondsAgo(d.identify_at);
  if (sec === null || sec > 600 || !d.identify_state) return "";
  const at = new Date(d.identify_at).toLocaleTimeString();
  switch (d.identify_state) {
    case "sent":
      // The phone answers within a second when it gets the ping.
      return sec <= 20
        ? `<span class="sub" style="color:var(--primary)">📍 Đã gửi ping, chờ iPhone hiện cảnh báo…</span>`
        : `<span class="sub warn-text">📍 Ping lúc ${at}: iPhone không báo đã hiện cảnh báo</span>`;
    case "shown":
      return sec <= IDENTIFY_SEC
        ? `<span class="sub" style="color:var(--primary)">📍 iPhone đang hiện cảnh báo (còn ${IDENTIFY_SEC - sec}s)</span>`
        : `<span class="sub warn-text">📍 Đã hiện cảnh báo lúc ${at}, chưa ai bấm Đã thấy</span>`;
    case "seen":
      return `<span class="sub ok-text">✅ Đã có người bấm Đã thấy trên iPhone lúc ${at}</span>`;
    case "expired":
      return `<span class="sub warn-text">⌛ Hết ${IDENTIFY_SEC} giây lúc ${at}, chưa ai bấm Đã thấy</span>`;
  }
  return "";
}

// Whether music is playing on the iPhone, as the app (v4.2+) reports it.
// Only meaningful while the phone is connected.
function playbackHtml(d) {
  if (!d.online) return "";
  if (!d.supports_playback) {
    return `<span class="sub" style="color:var(--muted)">Nhạc: không rõ đang phát hay dừng (app iOS cũ, cần cập nhật)</span>`;
  }
  const sec = secondsAgo(d.playback_state_at);
  const when = sec === null ? "" : ` <span style="color:var(--muted)">• ${fmtAgo(sec)}</span>`;
  if (d.playback_state === "playing") return `<span class="sub ok-text">▶ Đang phát nhạc${when}</span>`;
  if (d.playback_state === "paused") return `<span class="sub warn-text">⏸ Nhạc đang dừng${when}</span>`;
  return `<span class="sub" style="color:var(--muted)">Nhạc: chờ iPhone báo trạng thái…</span>`;
}

// The On/Off switch of a phone. On: the server plays on it and keeps
// retrying until music plays, also after drops and restarts. Off: playback
// ends and the music is paused.
function deviceSwitchHtml(d) {
  const on = !!(d.enabled || d.worker_running);
  const title = on
    ? "Đang bật: bấm để tắt (dừng phát nhạc)"
    : "Đang tắt: bấm để bật (tự phát nhạc, tự thử lại tới khi phát được)";
  return `<label class="switch" title="${title}">
      <input type="checkbox" data-id="${escapeHtml(d.id)}" ${on ? "checked" : ""} onchange="setDeviceEnabled(this)" />
      <span class="track"></span>
      <span class="switch-label">${on ? "Bật" : "Tắt"}</span>
    </label>`;
}

async function setDeviceEnabled(input) {
  const id = input.dataset.id;
  const on = input.checked;
  input.disabled = true;
  try {
    const res = await apiFetch(`/api/v1/admin/devices/${encodeURIComponent(id)}/${on ? "start" : "stop"}`, { method: "POST" });
    const data = await res.json();
    if (!res.ok) {
      showToast("Lỗi: " + (data.error || "Không đổi được trạng thái"));
    } else if (on) {
      showToast(data.waiting
        ? `Đã bật ${deviceNameOf(id)}: iPhone đang offline, sẽ tự phát khi kết nối`
        : `Đã bật ${deviceNameOf(id)}: đang phát nhạc, tự thử lại tới khi phát được`);
    } else {
      showToast(`Đã tắt ${deviceNameOf(id)}: dừng phát nhạc`);
    }
  } finally {
    await loadDevices();
    refreshDevicesSoon();
    loadTelemetry();
  }
}

// --- Platforms per phone ---

// The music platforms, in the server's order (models.AllPlatforms).
const PLATFORMS = [
  { id: "apple_music", label: "Apple Music" },
  { id: "spotify", label: "Spotify" },
  { id: "amazon_music", label: "Amazon Music" },
  { id: "youtube", label: "YouTube Music" },
];

// One switch per platform. Off: the server opens no album of that
// platform on this phone (its app is not installed, say).
function platformSwitchesHtml(d) {
  const off = d.disabled_platforms || [];
  const rows = PLATFORMS.map(p => {
    const on = !off.includes(p.id);
    const issue = on ? pausedIssues(d).find(i => i.platform === p.id) : null;
    let title = on
      ? `Đang bật: máy này phát album ${p.label}. Bấm để tắt nếu iPhone không cài app ${p.label}.`
      : `Đang tắt: máy này không mở album ${p.label}. Bấm để bật.`;
    if (issue) title = `Đang ngừng vì lỗi: ${issue.message}. ${retryText(issue)}. ` + title;
    const mark = !issue ? "" : (waitsForApp(issue) ? "⚠️ chưa cài app" : "⚠️ lỗi tài khoản");
    return `<label class="switch mini" title="${escapeHtml(title)}">
        <input type="checkbox" data-id="${escapeHtml(d.id)}" data-platform="${p.id}" ${on ? "checked" : ""} onchange="setDevicePlatform(this)" />
        <span class="track"></span>
        <span class="plat-name">${p.label}${mark ? ` <span class="plat-warn">${mark}</span>` : ""}</span>
      </label>`;
  }).join("");
  return `<div class="plat-list">${rows}</div>${platformNoteHtml(d)}`;
}

// --- Platforms failing on a phone (paused by the server) ---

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

// Paused for albums that did not play (most likely a logged-out account)
// until "Đã sửa tài khoản": blocked_until is the year 9999 (models.NoRetry).
function waitsForFix(issue) {
  return issue.reason === "silent" && issue.level > 0 && new Date(issue.blocked_until).getUTCFullYear() >= 9999;
}

function platformLabel(id) {
  const p = PLATFORMS.find(x => x.id === id);
  return p ? p.label : id;
}

// Seconds until ts (negative once passed), or null when unset.
function secondsUntil(ts) {
  const ago = secondsAgo(ts);
  if (ago === null) return null;
  return Math.round((new Date(ts).getTime() - Date.now()) / 1000);
}

// What ends the pause: the app installed, "Đã sửa tài khoản", or (pauses
// saved before 06/12/2026) a time; then "Đang thử lại" until an album of
// the platform plays (cleared) or fails (paused again).
function retryText(issue) {
  if (waitsForApp(issue)) return "Tự gỡ khi iPhone báo đã cài app";
  if (waitsForFix(issue)) return "Chờ bấm Đã sửa tài khoản";
  const left = secondsUntil(issue.blocked_until);
  if (left === null || left <= 0) return "Đang thử lại: chờ album kế tiếp của nền tảng này";
  const at = new Date(issue.blocked_until).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  const mins = Math.ceil(left / 60), h = Math.floor(mins / 60), m = mins % 60;
  const inText = h === 0 ? `${m} phút` : (m === 0 ? `${h} giờ` : `${h} giờ ${m} phút`);
  return `Tự thử lại lúc ${at} (còn ${inText})`;
}

// The card "iPhone cần kiểm tra tài khoản" at the top of tab 1: one row
// per phone with a platform paused for errors, one cell per platform
// showing its switch (Bật/Tắt) next to its error, so the two can be
// compared. Always shown, so it can be found while nothing is wrong.
function renderPlatformIssues() {
  const devs = cachedDevices.filter(d => pausedIssues(d).length > 0);
  devs.sort((a, b) => deviceLabel(a).localeCompare(deviceLabel(b), "vi", { numeric: true, sensitivity: "base" }));
  const title = document.getElementById("platformIssuesTitle");
  const card = document.getElementById("platformIssuesCard");
  card.classList.toggle("issue-card", devs.length > 0);
  title.innerText = devs.length > 0 ? `⚠️ iPhone cần kiểm tra tài khoản (${devs.length})` : "✅ iPhone cần kiểm tra tài khoản (0)";
  const body = document.getElementById("platformIssuesBody");
  if (devs.length === 0) {
    body.innerHTML = `<tr><td colspan="${PLATFORMS.length + 1}" style="color:var(--muted)">Không có iPhone nào cần kiểm tra: không nền tảng đang bật nào bị ngừng vì lỗi.</td></tr>`;
    return;
  }
  body.innerHTML = devs.map(d => `<tr>
      <td><strong>${escapeHtml(deviceLabel(d) || d.id)}</strong><small class="sub" style="color:var(--muted)">ID: ${escapeHtml(d.id)}${d.online ? "" : " • OFFLINE"}</small></td>
      ${PLATFORMS.map(p => `<td class="acct-cell">${accountCellHtml(d, p.id)}</td>`).join("")}
    </tr>`).join("");
}

// One platform of one phone in the card: its switch, then its error.
function accountCellHtml(d, platform) {
  const on = !(d.disabled_platforms || []).includes(platform);
  const sw = on ? `<span class="badge on">Bật</span>` : `<span class="badge off">Tắt</span>`;
  const issue = (d.platform_issues || []).find(i => i.platform === platform && i.level > 0);
  if (!issue) {
    return `${sw}<small class="sub" style="color:var(--muted)">${on ? "Không lỗi" : "Không mở album (đã tắt)"}</small>`;
  }
  const attrs = `data-id="${escapeHtml(d.id)}" data-platform="${escapeHtml(platform)}"`;
  const since = secondsAgo(issue.since);
  const sinceText = since === null ? "" : `từ ${fmtAgo(since)}`;
  const why = escapeHtml(issue.message || "");
  const offNote = on ? "" : `<small class="sub" style="color:var(--muted)">Công tắc đang tắt: bật lại ở cột Nền tảng thì máy mới mở album.</small>`;
  if (waitsForApp(issue)) {
    return `${sw} <strong class="warn-text" title="${why}">⚠️ Chưa cài app</strong>
      <small class="sub" style="color:var(--muted)">${sinceText}. Tự gỡ khi iPhone báo đã cài app.</small>${offNote}`;
  }
  const left = secondsUntil(issue.blocked_until);
  if (left !== null && left <= 0) {
    return `${sw} <strong title="${why}">⏳ Đang thử lại</strong>
      <small class="sub" style="color:var(--muted)">Chờ album kế tiếp của nền tảng này; phát được thì hết lỗi.</small>${offNote}`;
  }
  const level = issue.level > 1 ? `, lần ${issue.level}` : "";
  const timed = waitsForFix(issue) ? "" : `<small class="sub" style="color:var(--muted)">${escapeHtml(retryText(issue))}</small>`;
  return `${sw} <strong class="warn-text" title="${why}">⚠️ Lỗi tài khoản</strong>
    <small class="sub" style="color:var(--muted)" title="${why}">${sinceText}${level}. Mở album mà không phát.</small>${timed}${offNote}
    <div class="actions">
      <button class="btn success sm" ${attrs} onclick="retryPlatform(this)" title="Đã đăng nhập lại (hoặc sửa xong) trên iPhone: server mở lại album của nền tảng này cho máy; album thử phát được thì hết lỗi, không phát thì ngừng lại.">✓ Đã sửa tài khoản</button>
      ${on ? `<button class="btn danger sm" ${attrs} onclick="turnPlatformOff(this)" title="Tắt hẳn nền tảng này cho máy (như công tắc ở cột Nền tảng)">Tắt hẳn</button>` : ""}
    </div>`;
}

async function retryPlatform(btn) {
  const { id, platform } = btn.dataset;
  btn.disabled = true;
  try {
    const res = await apiFetch(`/api/v1/admin/devices/${encodeURIComponent(id)}/platforms/${encodeURIComponent(platform)}/retry`, { method: "POST" });
    const data = await res.json();
    if (!res.ok) return showToast("Lỗi: " + (data.error || "Không ghi được"));
    showToast(`Đã ghi ${platformLabel(platform)} của ${deviceNameOf(id)} là đã sửa: máy mở lại album ${platformLabel(platform)} từ album kế tiếp`, 4000);
    await loadDevices();
    loadTelemetry();
  } finally {
    btn.disabled = false;
  }
}

async function turnPlatformOff(btn) {
  const { id, platform } = btn.dataset;
  const d = cachedDevices.find(x => x.id === id);
  if (!d) return;
  const off = new Set(d.disabled_platforms || []);
  off.add(platform);
  if (off.size >= PLATFORMS.length) return showToast("Phải bật ít nhất một nền tảng cho mỗi máy");
  if (!confirm(`Tắt hẳn ${platformLabel(platform)} cho ${deviceNameOf(id)}? Máy không mở album ${platformLabel(platform)} nữa cho tới khi bật lại ở cột Nền tảng.`)) return;
  btn.disabled = true;
  try {
    const res = await apiFetch(`/api/v1/admin/devices/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify({ platforms: { [platform]: false } })
    });
    const data = await res.json();
    if (!res.ok) return showToast("Lỗi: " + (data.error || "Không tắt được nền tảng"));
    showToast(`Đã tắt ${platformLabel(platform)} cho ${deviceNameOf(id)}`);
    await loadDevices();
    loadTelemetry();
  } finally {
    btn.disabled = false;
  }
}

// Warns when the group playing has nothing this phone may play.
function platformNoteHtml(d) {
  const off = d.disabled_platforms || [];
  const playing = activeCatalog();
  if (off.length === 0 || playing.length === 0) return "";
  if (playing.some(it => !off.includes(it.platform))) return "";
  return `<span class="sub warn-text">Nhóm đang phát không có album nào của nền tảng đang bật: máy này sẽ chờ.</span>`;
}

async function setDevicePlatform(input) {
  const id = input.dataset.id;
  const p = PLATFORMS.find(x => x.id === input.dataset.platform);
  const d = cachedDevices.find(x => x.id === id);
  if (!p || !d) return;
  const on = input.checked;
  const off = new Set(d.disabled_platforms || []);
  if (on) off.delete(p.id); else off.add(p.id);
  if (off.size >= PLATFORMS.length) {
    input.checked = true;
    return showToast("Phải bật ít nhất một nền tảng cho mỗi máy");
  }
  // Seen at once by the other switches of this row; the server applies
  // each switch on its own, so two quick clicks both count.
  d.disabled_platforms = [...off];
  input.disabled = true;
  try {
    const res = await apiFetch(`/api/v1/admin/devices/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify({ platforms: { [p.id]: on } })
    });
    const data = await res.json();
    if (!res.ok) {
      showToast("Lỗi: " + (data.error || "Không lưu được nền tảng"));
    } else if (on) {
      showToast(`Đã bật ${p.label} cho ${deviceNameOf(id)}`);
    } else if (d.worker_running && d.last_platform === p.id) {
      showToast(`Đã tắt ${p.label} cho ${deviceNameOf(id)}: dừng album đang phát và chuyển sang nền tảng khác`, 4500);
    } else {
      showToast(`Đã tắt ${p.label} cho ${deviceNameOf(id)}: không mở album ${p.label} trên máy này`, 4000);
    }
  } finally {
    await loadDevices();
    refreshDevicesSoon();
    loadTelemetry();
  }
}

// Every album of every group (each has group_id).
let cachedCatalog = [];

// The albums of the group playing.
function activeCatalog() {
  const g = activeGroup();
  return g ? cachedCatalog.filter(it => it.group_id === g.id) : cachedCatalog;
}

// The albums of the group shown on the catalog tab.
function selectedCatalog() {
  return selectedGroupId ? cachedCatalog.filter(it => it.group_id === selectedGroupId) : cachedCatalog;
}

async function loadCatalog() {
  const res = await apiFetch("/api/v1/admin/catalog");
  if (!res.ok) return;
  cachedCatalog = await res.json();
  renderCatalog();
}

function renderCatalog() {
  const items = selectedCatalog();
  document.getElementById("statCatalogCount").innerText = activeCatalog().length;
  const g = selectedGroup();
  document.getElementById("catalogTitle").innerText = g ? `Album của nhóm "${g.name}" (${items.length})` : "Album";
  document.getElementById("importTitle").innerText = g ? `Nhập Danh Sách Thủ Công vào nhóm "${g.name}"` : "Nhập Danh Sách Thủ Công";

  const tbody = document.getElementById("catalogTableBody");
  if (items.length === 0) {
    tbody.innerHTML = `<tr><td colspan="5" style="color:var(--muted)">Nhóm này chưa có album. Dán link vào ô Nhập Danh Sách Thủ Công phía trên.</td></tr>`;
    return;
  }
  tbody.innerHTML = items.map((it, idx) => `
    <tr>
      <td>${idx + 1}</td>
      <td><span class="badge platform">${escapeHtml(it.platform)}</span></td>
      <td>
        <strong>${escapeHtml(it.title)}</strong><br>
        <small style="color:var(--muted); word-break:break-all;">${escapeHtml(it.album_url)}</small>
      </td>
      <td>${ruleSummaryHtml(it.rule, it.total_tracks)}</td>
      <td><div class="actions">
        <button class="btn secondary sm" onclick="openRuleDialog('${it.id}')">Sửa</button>
        <button class="btn danger sm" onclick="deleteCatalogItem('${it.id}')">Xóa</button>
      </div></td>
    </tr>
  `).join("");
}

// --- Edit one album's rule ---

let editingItemId = null;

// Same rounding as PlaybackRule.TrackRange on the server.
function pctOf(total, pct) {
  return Math.max(1, Math.floor((total * pct + 50) / 100));
}

function setVal(id, v) { document.getElementById(id).value = v; }
function numVal(id) { return parseInt(document.getElementById(id).value, 10); }

function openRuleDialog(id) {
  const it = cachedCatalog.find(x => x.id === id);
  if (!it) return showToast("Album này không còn trong danh sách");
  editingItemId = id;
  const r = it.rule;
  const pct = r.tracks_pct_max > 0;
  document.getElementById("ruleAlbumTitle").innerText = `${it.title} • ${it.album_url}`;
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
  document.getElementById("eApplyAllLabel").firstChild.textContent = `Áp dụng quy tắc này cho tất cả ${inGroup} album trong nhóm`;
  document.getElementById("eTotalHint").innerText = it.platform === "apple_music"
    ? "Album Apple Music: server tự lấy từ Apple. Để 0 để lấy lại."
    : "Nền tảng này không tự lấy được: nhập tay nếu dùng số bài theo %.";
  updateTracksPreview();
  document.getElementById("ruleDialog").showModal();
}

function closeRuleDialog() {
  document.getElementById("ruleDialog").close();
  editingItemId = null;
}

// Shows what the track setting means for this album.
function updateTracksPreview() {
  const el = document.getElementById("eTracksPreview");
  const lo = numVal("eMinTracks"), hi = numVal("eMaxTracks"), total = numVal("eTotalTracks") || 0;
  if (isNaN(lo) || isNaN(hi)) { el.innerText = ""; return; }
  if (document.getElementById("eTracksUnit").value === "pct") {
    el.className = total > 0 ? "hint" : "hint warn-text";
    el.innerText = total > 0
      ? `= ${pctOf(total, lo)}–${pctOf(total, hi)} trên ${total} bài của album`
      : "Chưa biết tổng số bài: album sẽ phát 4–6 bài cho tới khi có tổng.";
  } else {
    el.className = "hint";
    el.innerText = total > 0 && hi > total ? `Album chỉ có ${total} bài: phát tối đa ${total} bài.` : "";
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

document.getElementById("pTracksUnit").addEventListener("change", () => {
  const pct = document.getElementById("pTracksUnit").value === "pct";
  setVal("pMinTracks", pct ? 100 : PRESET_DEFAULTS.pMinTracks);
  setVal("pMaxTracks", pct ? 100 : PRESET_DEFAULTS.pMaxTracks);
  savePreset();
});

// Reads the dialog as the API's rule, or returns null (after a toast) when
// a value is invalid. The server checks again.
function readRuleDialog() {
  const it = cachedCatalog.find(x => x.id === editingItemId);
  const pct = document.getElementById("eTracksUnit").value === "pct";
  const ranges = [
    ["Thời gian nghe ngắn", "eMinListen", "eMaxListen", 0],
    [pct ? "Số bài mỗi album (%)" : "Số bài mỗi album", "eMinTracks", "eMaxTracks", pct ? 100 : 1000],
    ["Nghỉ chuyển album", "eMinSwitch", "eMaxSwitch", 0],
    ["Thời gian nghe trọn", "eMinFull", "eMaxFull", 0],
    ["Thời gian tạm dừng", "eMinPause", "eMaxPause", 0],
  ];
  for (const [label, lo, hi, maxAllowed] of ranges) {
    const a = numVal(lo), b = numVal(hi);
    if (isNaN(a) || isNaN(b) || a < 1 || b < 1) { showToast(`${label}: phải là số từ 1 trở lên`); return null; }
    if (a > b) { showToast(`${label}: giá trị đầu lớn hơn giá trị sau`); return null; }
    if (maxAllowed && b > maxAllowed) { showToast(`${label}: không được quá ${maxAllowed}`); return null; }
  }
  for (const [label, id] of [["Xác suất nghe trọn", "eFullProb"], ["Xác suất tạm dừng", "ePauseProb"]]) {
    const v = numVal(id);
    if (isNaN(v) || v < 0 || v > 100) { showToast(`${label}: từ 0 đến 100%`); return null; }
  }
  const total = numVal("eTotalTracks");
  if (isNaN(total) || total < 0 || total > 1000) { showToast("Tổng số bài của album: từ 0 đến 1000"); return null; }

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
  const inGroup = editing ? cachedCatalog.filter(x => x.group_id === editing.group_id).length : cachedCatalog.length;
  if (body.apply_all && !confirm(`Ghi đè quy tắc phát của tất cả ${inGroup} album trong nhóm bằng quy tắc này?`)) return;
  const res = await apiFetch(`/api/v1/admin/catalog/${encodeURIComponent(editingItemId)}`, {
    method: "PUT",
    body: JSON.stringify(body)
  });
  const data = await res.json();
  if (!res.ok) return showToast("Lỗi: " + (data.error || "Không lưu được"));
  closeRuleDialog();
  showToast(data.updated > 1 ? `Đã lưu quy tắc cho ${data.updated} album` : "Đã lưu quy tắc phát của album");
  loadCatalog();
});

// --- Shared random preset (tab 2) ---

const PRESET_FIELDS = ["pMinListen", "pMaxListen", "pMinTracks", "pMaxTracks", "pTracksUnit", "pMinSwitch", "pMaxSwitch", "pFullProb"];
const PRESET_DEFAULTS = { pMinListen: 45, pMaxListen: 80, pMinTracks: 4, pMaxTracks: 6, pTracksUnit: "count", pMinSwitch: 8, pMaxSwitch: 25, pFullProb: 15 };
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
  const pct = document.getElementById("pTracksUnit").value === "pct";
  const ranges = [
    ["Thời gian nghe ngắn", "pMinListen", "pMaxListen"],
    [pct ? "Số bài mỗi album (%)" : "Số bài mỗi album", "pMinTracks", "pMaxTracks"],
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
  if (pct && num("pMaxTracks") > 100) {
    showToast("Preset: Số bài mỗi album (%) không được quá 100");
    return null;
  }
  const prob = num("pFullProb");
  if (isNaN(prob) || prob < 0 || prob > 100) {
    showToast("Preset: Xác suất nghe trọn phải từ 0 đến 100%");
    return null;
  }
  const preset = {
    min_listen_sec: num("pMinListen"), max_listen_sec: num("pMaxListen"),
    switch_delay_min_sec: num("pMinSwitch"), switch_delay_max_sec: num("pMaxSwitch"),
    full_listen_prob: prob / 100,
  };
  if (pct) {
    preset.tracks_pct_min = num("pMinTracks");
    preset.tracks_pct_max = num("pMaxTracks");
  } else {
    preset.min_tracks = num("pMinTracks");
    preset.max_tracks = num("pMaxTracks");
  }
  return preset;
}

function importResultText(data, verb) {
  const notes = [];
  if (data.duplicates) notes.push(`bỏ qua ${data.duplicates} album đã có`);
  if (data.skipped) notes.push(`bỏ qua ${data.skipped} dòng không hợp lệ`);
  const extra = notes.length ? ` (${notes.join(", ")})` : "";
  const total = data.group_total !== undefined ? `Nhóm có ${data.group_total} album` : `Tổng: ${data.total}`;
  if (!data.imported) return `Không có album mới${extra}. ${total}.`;
  return `${verb} ${data.imported} album${extra}. ${total}.`;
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
      group_id: selectedGroupId || "",
      raw,
      preset
    })
  });
  const data = await res.json();
  if (res.ok) {
    showToast(importResultText(data, "Đã nhập"));
    await loadGroups();
    loadCatalog();
  } else {
    showToast("Lỗi: " + (data.error || "Không thể nhập danh sách"));
  }
}

async function deleteCatalogItem(id) {
  await apiFetch(`/api/v1/admin/catalog/${encodeURIComponent(id)}`, { method: "DELETE" });
  showToast("Đã xóa album khỏi nhóm");
  await loadGroups();
  loadCatalog();
}

// --- Album groups ---

let cachedGroups = [];
const GROUP_STORAGE_KEY = "mo_selected_group";
// The group shown on the catalog tab (remembered by this browser).
let selectedGroupId = localStorage.getItem(GROUP_STORAGE_KEY) || "";
// The shares form has edits not saved yet: refreshes leave it alone.
let sharesDirty = false;

function activeGroup() {
  return cachedGroups.find(g => g.active) || null;
}

function selectedGroup() {
  return cachedGroups.find(g => g.id === selectedGroupId) || null;
}

async function loadGroups() {
  const res = await apiFetch("/api/v1/admin/groups");
  if (!res.ok) return;
  cachedGroups = await res.json();
  if (!selectedGroup()) {
    const g = activeGroup() || cachedGroups[0];
    selectedGroupId = g ? g.id : "";
  }
  renderGroups();
}

function renderGroups() {
  const sel = document.getElementById("groupSelect");
  const options = cachedGroups.map(g =>
    `<option value="${escapeHtml(g.id)}">${g.active ? "▶ " : ""}${escapeHtml(g.name)} (${g.album_count} album)</option>`
  ).join("");
  // Rebuilt only when it changed: rebuilding closes the list if it is open.
  if (sel.dataset.options !== options) {
    sel.innerHTML = options;
    sel.dataset.options = options;
  }
  sel.value = selectedGroupId;
  const g = selectedGroup();
  if (!g) return;
  document.getElementById("groupActiveBadge").innerHTML = g.active
    ? `<span class="badge on">▶ Đang phát</span>`
    : `<span class="badge off">Không phát</span>`;
  document.getElementById("activateGroupBtn").style.display = g.active ? "none" : "";
  const del = document.getElementById("deleteGroupBtn");
  del.disabled = g.active;
  del.title = g.active ? "Không xoá được nhóm đang phát: đặt nhóm khác làm nhóm đang phát trước" : "Xoá nhóm này cùng các album của nhóm";
  document.getElementById("sharesTitle").innerText = `Chia % số máy theo nền tảng — nhóm "${g.name}"`;
  if (!sharesDirty) fillSharesForm(g);
  updateShareTotal();
}

function selectGroup(id) {
  selectedGroupId = id;
  localStorage.setItem(GROUP_STORAGE_KEY, id);
  sharesDirty = false;
  renderGroups();
  renderCatalog();
}

// The group being renamed in the name dialog; "" while making a new one.
let namingGroupId = "";

function openGroupDialog(group) {
  namingGroupId = group ? group.id : "";
  document.getElementById("groupDialogTitle").innerText = group ? `Đổi tên nhóm "${group.name}"` : "Nhóm mới";
  const input = document.getElementById("groupNameInput");
  input.value = group ? group.name : "";
  document.getElementById("groupDialog").showModal();
  input.focus();
  input.select();
}

function closeGroupDialog() {
  document.getElementById("groupDialog").close();
}

function createGroup() {
  openGroupDialog(null);
}

function renameGroup() {
  const g = selectedGroup();
  if (g) openGroupDialog(g);
}

async function saveGroupName(e) {
  e.preventDefault();
  const name = document.getElementById("groupNameInput").value;
  const id = namingGroupId;
  const res = id
    ? await apiFetch(`/api/v1/admin/groups/${encodeURIComponent(id)}`, { method: "PUT", body: JSON.stringify({ name }) })
    : await apiFetch("/api/v1/admin/groups", { method: "POST", body: JSON.stringify({ name }) });
  const data = await res.json();
  if (!res.ok) return showToast("Lỗi: " + (data.error || "Không lưu được tên nhóm"), 4500);
  closeGroupDialog();
  if (id) {
    showToast(`Đã đổi tên nhóm thành "${data.name}"`);
  } else {
    showToast(`Đã tạo nhóm "${data.name}". Dán link album vào ô Nhập Danh Sách để thêm album cho nhóm.`, 4500);
  }
  await loadGroups();
  selectGroup(data.id);
  loadAllocation();
}

async function deleteGroup() {
  const g = selectedGroup();
  if (!g || g.active) return;
  if (!confirm(`Xoá nhóm "${g.name}" cùng ${g.album_count} album của nhóm? Không khôi phục được.`)) return;
  const res = await apiFetch(`/api/v1/admin/groups/${encodeURIComponent(g.id)}`, { method: "DELETE" });
  const data = await res.json();
  if (!res.ok) return showToast("Lỗi: " + (data.error || "Không xoá được nhóm"), 4500);
  showToast(`Đã xoá nhóm "${g.name}" và ${data.albums_removed} album`);
  selectedGroupId = "";
  await loadGroups();
  await loadCatalog();
  loadTelemetry();
}

async function activateGroup() {
  const g = selectedGroup();
  if (!g || g.active) return;
  if (g.album_count === 0 && !confirm(`Nhóm "${g.name}" chưa có album: mọi máy sẽ chờ tới khi nhóm có album. Vẫn đặt làm nhóm đang phát?`)) return;
  if (g.album_count > 0 && !confirm(`Đặt "${g.name}" làm nhóm đang phát? Mỗi iPhone phát hết album đang nghe rồi chuyển sang album của nhóm này.`)) return;
  const res = await apiFetch(`/api/v1/admin/groups/${encodeURIComponent(g.id)}/activate`, { method: "POST" });
  const data = await res.json();
  if (!res.ok) return showToast("Lỗi: " + (data.error || "Không đổi được nhóm đang phát"), 4500);
  showToast(`Nhóm đang phát: "${data.name}". Máy chuyển sang nhóm này từ album kế tiếp.`, 4500);
  await loadGroups();
  renderCatalog();
  loadAllocation();
  loadTelemetry();
}

// --- Shares per platform ---

function shareInput(p) {
  return document.getElementById("share_" + p);
}

function fillSharesForm(g) {
  const shares = g.shares || {};
  PLATFORMS.forEach(p => {
    shareInput(p.id).value = shares[p.id] ? shares[p.id] : "";
    const n = (g.platform_counts || {})[p.id] || 0;
    const note = document.getElementById("shareAlbums_" + p.id);
    note.innerText = n ? `${n} album trong nhóm` : "Nhóm chưa có album";
    note.className = "sub " + (n ? "" : "warn-text");
    note.style.color = n ? "var(--muted)" : "";
  });
  const mode = g.shortage_mode === "wait" ? "wait" : "share";
  document.querySelectorAll('input[name="shortageMode"]').forEach(r => { r.checked = r.value === mode; });
  sharesDirty = false;
}

function readShares() {
  const shares = {};
  for (const p of PLATFORMS) {
    const raw = shareInput(p.id).value.trim();
    if (raw === "") continue;
    const v = Number(raw);
    if (!Number.isInteger(v) || v < 0 || v > 100) {
      showToast(`% của ${p.label} phải là số nguyên từ 0 tới 100`);
      return null;
    }
    if (v > 0) shares[p.id] = v;
  }
  return shares;
}

function updateShareTotal() {
  let total = 0;
  PLATFORMS.forEach(p => { total += Number(shareInput(p.id).value) || 0; });
  const el = document.getElementById("shareTotal");
  el.innerText = total === 0 ? "0% (tắt)" : `${total}%`;
  el.className = "share-total " + (total === 100 || total === 0 ? "ok-text" : "bad-text");
  const g = selectedGroup();
  const warn = [];
  if (g) {
    PLATFORMS.forEach(p => {
      if ((Number(shareInput(p.id).value) || 0) > 0 && !((g.platform_counts || {})[p.id])) {
        warn.push(`${p.label} có % nhưng nhóm chưa có album ${p.label}: phần đó sẽ ${document.querySelector('input[name="shortageMode"]:checked').value === "wait" ? "để trống (máy chờ)" : "chia sang nền tảng khác"}.`);
      }
    });
  }
  document.getElementById("sharesWarn").innerText = warn.join(" ");
}

// Shares the % still missing equally among the empty boxes (platforms the
// group has albums of first).
function fillShareRemainder() {
  const g = selectedGroup();
  let total = 0;
  const empty = [];
  PLATFORMS.forEach(p => {
    const raw = shareInput(p.id).value.trim();
    if (raw === "" || Number(raw) === 0) empty.push(p.id); else total += Number(raw) || 0;
  });
  const left = 100 - total;
  if (left <= 0) return showToast(left === 0 ? "Tổng đã đủ 100%" : `Tổng đang vượt 100% (${total}%)`);
  let targets = empty.filter(id => g && (g.platform_counts || {})[id]);
  if (targets.length === 0) targets = empty;
  if (targets.length === 0) return showToast("Không còn ô trống để chia");
  const each = Math.floor(left / targets.length);
  targets.forEach((id, i) => { shareInput(id).value = each + (i < left - each * targets.length ? 1 : 0); });
  sharesDirty = true;
  updateShareTotal();
}

function clearShares() {
  PLATFORMS.forEach(p => { shareInput(p.id).value = ""; });
  sharesDirty = true;
  updateShareTotal();
}

async function saveShares(e) {
  e.preventDefault();
  const g = selectedGroup();
  if (!g) return;
  const shares = readShares();
  if (!shares) return;
  const total = Object.values(shares).reduce((a, b) => a + b, 0);
  if (total !== 0 && total !== 100) return showToast(`Tổng % phải bằng 100 (đang là ${total}), hoặc để trống hết để tắt chia %`, 4500);
  const mode = document.querySelector('input[name="shortageMode"]:checked').value;
  const res = await apiFetch(`/api/v1/admin/groups/${encodeURIComponent(g.id)}`, {
    method: "PUT",
    body: JSON.stringify({ shares, shortage_mode: mode })
  });
  const data = await res.json();
  if (!res.ok) return showToast("Lỗi: " + (data.error || "Không lưu được chia %"), 4500);
  sharesDirty = false;
  showToast(total === 0 ? `Đã tắt chia % cho nhóm "${g.name}"` : `Đã lưu chia % cho nhóm "${g.name}". Máy áp dụng từ album kế tiếp.`, 4000);
  await loadGroups();
  loadAllocation();
  loadTelemetry();
}

// --- Allocation of the running phones (tab 1) ---

async function loadAllocation() {
  const res = await apiFetch("/api/v1/admin/allocation");
  if (!res.ok) return;
  renderAllocation(await res.json());
}

function renderAllocation(a) {
  document.getElementById("allocationTitle").innerText = `Phân bổ nền tảng — nhóm đang phát "${a.group_name}"`;
  const mode = a.shortage_mode === "wait" ? "giữ đúng %, máy dư chờ" : "thiếu máy thì chia sang nền tảng khác";
  let sub = `${a.phones} máy đang phát`;
  sub += a.shares_on ? ` • chia % theo số máy (${mode})` : " • chưa chia %: mỗi máy chọn album ngẫu nhiên trong nhóm (đặt % ở tab 2)";
  if (a.waiting) sub += ` • ${a.waiting} máy chưa có album của nhóm (đang chờ suất phát, hoặc đang phát hết album của nhóm cũ)`;
  document.getElementById("allocationSub").innerText = sub;

  const rows = a.platforms || [];
  const body = document.getElementById("allocationBody");
  if (rows.length === 0) {
    body.innerHTML = `<tr><td colspan="6" style="color:var(--muted)">Nhóm đang phát chưa có album.</td></tr>`;
    return;
  }
  body.innerHTML = rows.map(r => {
    const notes = [];
    const why = [];
    if (r.account_issue) why.push(`${r.account_issue} máy lỗi tài khoản`);
    if (r.not_installed) why.push(`${r.not_installed} máy chưa cài app`);
    if (r.off) why.push(`${r.off} máy đã tắt nền tảng`);
    if (a.shares_on && r.share > 0 && r.albums === 0) notes.push(`<span class="warn-text">⚠️ Nhóm chưa có album ${platformLabel(r.platform)}</span>`);
    const wanted = Math.floor(r.share * a.phones / 100);
    if (a.shares_on && r.share > 0 && r.albums > 0 && r.target < wanted) {
      notes.push(`<span class="warn-text">⚠️ Thiếu ${wanted - r.target} máy: chỉ ${r.able} máy phát được${why.length ? " (" + why.join(", ") + ")" : ""}</span>`);
    } else if (why.length) {
      notes.push(`<span style="color:var(--muted)">${why.join(", ")}</span>`);
    }
    if (a.shares_on && r.playing !== r.target) {
      notes.push(`<span style="color:var(--muted)">Đang cân đối: máy đổi nền tảng ở album kế tiếp</span>`);
    }
    const ok = !a.shares_on || r.playing === r.target;
    return `<tr>
      <td><span class="badge platform">${escapeHtml(platformLabel(r.platform))}</span></td>
      <td>${a.shares_on ? r.share + "%" : "—"}</td>
      <td>${a.shares_on ? r.target : "—"}</td>
      <td class="${ok ? "" : "warn-text"}">${r.playing}</td>
      <td>${r.able}</td>
      <td>${notes.join("<br>")}</td>
    </tr>`;
  }).join("");
}

// "Máy 01 (ID abc…)" for toasts and confirms; the ID alone when unnamed.
function deviceNameOf(id) {
  const d = cachedDevices.find(x => x.id === id);
  const label = d ? deviceLabel(d) : "";
  return label ? `${label} (${id})` : id;
}

// The iPhone reports the new playback state a moment after it gets the
// command; look again then instead of waiting for the 5s refresh.
function refreshDevicesSoon() {
  setTimeout(loadDevices, 1500);
  setTimeout(loadDevices, 4000);
}

async function deleteDevice(id) {
  if (!confirm(`Xóa thiết bị ${deviceNameOf(id)} khỏi danh sách? Tên hiển thị đã đặt cũng bị xoá.`)) return;
  await apiFetch(`/api/v1/admin/devices/${id}`, { method: "DELETE" });
  loadDevices();
}

// The batch actions: turn every phone On, every phone Off, or ping every
// online phone so each shows its own name.
async function batchAction(action) {
  const n = cachedDevices.length;
  if (n === 0) return showToast("Chưa có thiết bị nào");
  const online = cachedDevices.filter(d => d.online).length;
  if (action === "identify_all" && online === 0) return showToast("Không có máy nào online để ping");
  const question = {
    enable_all: `Bật phát nhạc cho tất cả ${n} máy? Máy đang phát giữ nguyên album, máy offline sẽ tự phát khi kết nối.`,
    stop_all: `Dừng phát nhạc trên tất cả ${n} máy? Các máy giữ trạng thái tắt cho tới khi bật lại.`,
    identify_all: `Ping ${online} máy đang online? Mỗi iPhone hiện tên của chính nó trong ${IDENTIFY_SEC} giây. Nhạc vẫn phát bình thường.`
  }[action];
  if (!confirm(question)) return;
  const res = await apiFetch("/api/v1/admin/devices/batch-action", {
    method: "POST",
    body: JSON.stringify({ action })
  });
  const data = await res.json();
  if (!res.ok) return showToast("Lỗi: " + (data.error || "Không thực hiện được"));
  let msg;
  if (action === "identify_all") {
    msg = data.sent
      ? `Đã ping ${data.sent} máy: mỗi iPhone hiện tên của nó trong ${IDENTIFY_SEC} giây`
      : "Không ping được máy nào";
    if (data.old_app) msg += ` (${data.old_app} máy dùng app cũ, cần cài bản 4.5 trở lên)`;
  } else if (action === "enable_all") {
    msg = `Đã bật: ${data.started} máy bắt đầu phát`;
    if (data.running) msg += `, ${data.running} máy đang phát giữ nguyên`;
    if (data.waiting) msg += `, ${data.waiting} máy offline sẽ tự phát khi kết nối`;
  } else {
    msg = `Đã tắt ${data.stopped} máy`;
    if (data.offline) msg += ` (${data.offline} máy offline sẽ dừng nhạc khi kết nối lại)`;
  }
  showToast(msg);
  loadDevices();
  refreshDevicesSoon();
  loadTelemetry();
}

async function loadTelemetry() {
  const res = await apiFetch("/api/v1/admin/telemetry");
  if (!res.ok) return;
  cachedTelemetry = await res.json();
  renderTelemetry();
}

// A log line's phone: its shown name with the ID under it, or the ID alone
// (server lines, and phones deleted since).
function logDeviceHtml(id, names) {
  if (!id) return `<span style="color:var(--muted)">-</span>`;
  const label = names.get(id);
  if (!label) return `<strong>${escapeHtml(id)}</strong>`;
  return `<strong>${escapeHtml(label)}</strong><small class="sub" style="color:var(--muted)">${escapeHtml(id)}</small>`;
}

const LOG_PAGE_SIZE = 20;
let logPage = 1;

function setLogPage(p) {
  logPage = p;
  renderTelemetry();
}

function renderTelemetry() {
  const kw = (document.getElementById("logFilterInput").value || "").toLowerCase();
  const names = new Map(cachedDevices.map(d => [d.id, deviceLabel(d)]));
  const filtered = cachedTelemetry.filter(l =>
    (l.device_id || "").toLowerCase().includes(kw) ||
    (names.get(l.device_id) || "").toLowerCase().includes(kw) ||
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
      <td>${logDeviceHtml(l.device_id, names)}</td>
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
      default_poll_sec: parseInt(document.getElementById("defaultPoll").value, 10),
      alert_enabled: document.getElementById("alertEnabled").checked,
      alert_offline_after_sec: parseInt(document.getElementById("alertOfflineAfter").value, 10) || 90,
      alert_on_recovery: document.getElementById("alertOnRecovery").checked,
      telegram_bot_token: document.getElementById("telegramBotToken").value.trim(),
      telegram_chat_id: document.getElementById("telegramChatId").value.trim()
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

// Sends a test message through the Telegram bot, so the setup can be
// checked before relying on it. Test and chat lookup use what is typed in
// the form, saved or not; an empty box falls back to the saved value.
async function testAlert() {
  const res = await apiFetch("/api/v1/admin/alert/test", {
    method: "POST",
    body: JSON.stringify({
      telegram_bot_token: document.getElementById("telegramBotToken").value.trim(),
      telegram_chat_id: document.getElementById("telegramChatId").value.trim()
    })
  });
  const data = await res.json();
  if (res.ok) showToast("Đã gửi tin nhắn thử. Kiểm tra nhóm Telegram.");
  else showToast("Lỗi: " + (data.error || "Không gửi được"), 8000);
}

async function findTelegramChats() {
  const res = await apiFetch("/api/v1/admin/alert/telegram-chats", {
    method: "POST",
    body: JSON.stringify({ telegram_bot_token: document.getElementById("telegramBotToken").value.trim() })
  });
  const data = await res.json();
  const list = document.getElementById("telegramChatList");
  if (!res.ok) {
    list.style.display = "none";
    return showToast("Lỗi: " + (data.error || "Không tìm được chat"), 8000);
  }
  if (!data.chats.length) {
    list.style.display = "none";
    return showToast("Bot chưa thấy chat nào. Thêm bot vào nhóm, gửi một tin trong nhóm rồi bấm Tìm chat lại.", 8000);
  }
  const kinds = { group: "nhóm", supergroup: "nhóm", channel: "kênh", private: "chat riêng" };
  list.innerHTML = `<option value="">Chọn chat (${data.chats.length})…</option>` + data.chats.map(c =>
    `<option value="${escapeHtml(c.id)}">${escapeHtml(c.title || "(không tên)")} — ${kinds[c.type] || c.type} — ${escapeHtml(c.id)}</option>`
  ).join("");
  list.style.display = "block";
  if (data.chats.length === 1) {
    list.value = data.chats[0].id;
    pickTelegramChat(list);
  }
}

function pickTelegramChat(select) {
  if (!select.value) return;
  document.getElementById("telegramChatId").value = select.value;
  showToast("Đã chọn chat " + select.value + ". Bấm Lưu Cấu Hình Hệ Thống để lưu.");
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
// A phone stopped from the dashboard stays stopped (auto-start skips it)
// until Start is pressed.
// What the switch means for this phone right now, when it is not obvious
// from the state line.
function switchNoteHtml(d) {
  if (d.stopped_by_user) {
    const pending = d.stop_undelivered ? " Lệnh dừng nhạc sẽ gửi khi iPhone kết nối lại." : "";
    return `<span class="sub warn-text">Đã tắt: không tự phát lại cho tới khi bật.${pending}</span>`;
  }
  if (d.enabled && !d.online) {
    return `<span class="sub" style="color:var(--muted)">Đang bật: sẽ tự phát khi iPhone kết nối</span>`;
  }
  return "";
}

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

function rangeText(lo, hi) {
  return lo === hi ? `${lo}` : `${lo}–${hi}`;
}

function ruleSummaryHtml(r, total) {
  total = total || 0;
  let tracks;
  let warn = "";
  if (r.tracks_pct_max > 0) {
    tracks = `${rangeText(r.tracks_pct_min, r.tracks_pct_max)}% bài`;
    if (total > 0) {
      tracks += ` (${rangeText(pctOf(total, r.tracks_pct_min), pctOf(total, r.tracks_pct_max))}/${total})`;
    } else {
      warn = `<span class="sub warn-text">Chưa biết tổng số bài: đang phát ${rangeText(r.min_tracks, r.max_tracks)} bài. Bấm Sửa để nhập tổng.</span>`;
    }
  } else {
    tracks = `${rangeText(r.min_tracks, r.max_tracks)} bài`;
    if (total > 0) tracks += ` / ${total}`;
  }
  const full = Math.round((r.full_listen_prob ?? 0) * 100);
  const pause = Math.round((r.pause_probability ?? 0) * 100);
  return `${tracks} • ${r.min_listen_sec}–${r.max_listen_sec}s/bài${warn}
    <span class="sub" style="color:var(--muted)">Nghe trọn ${full}% (${r.full_listen_min_sec}–${r.full_listen_max_sec}s) • Tạm dừng ${pause}% (${r.pause_min_sec}–${r.pause_max_sec}s) • Nghỉ ${r.switch_delay_min_sec}–${r.switch_delay_max_sec}s</span>`;
}

function escapeHtml(str) {
  return String(str || "").replace(/[&<>"']/g, m => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;"
  }[m]));
}

restorePreset();
PRESET_FIELDS.forEach(id => document.getElementById(id).addEventListener("change", savePreset));
document.getElementById("sharesForm").addEventListener("submit", saveShares);
document.getElementById("groupForm").addEventListener("submit", saveGroupName);
document.getElementById("sharesForm").addEventListener("input", () => { sharesDirty = true; updateShareTotal(); });

setInterval(refreshAll, 5000);
refreshAll();
