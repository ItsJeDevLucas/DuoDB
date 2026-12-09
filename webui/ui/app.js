"use strict";
/* DuoDB desktop client. Plain JavaScript, no build step. */

// ---------- icons ----------------------------------------------------------
const ICONS = {
  grid: '<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>',
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
  key: '<circle cx="8" cy="15" r="4"/><path d="m10.8 12.2 9.2-9.2M17 6l3 3M15 8l2 2"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  plug: '<path d="M9 2v6M15 2v6M6 8h12v4a6 6 0 0 1-12 0zM12 18v4"/>',
  copy: '<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1"/>',
  x: '<path d="M18 6 6 18M6 6l12 12"/>',
  trash: '<path d="M3 6h18M8 6V4h8v2M19 6l-1 14H6L5 6M10 11v6M14 11v6"/>',
  check: '<path d="m5 12 5 5L20 7"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>',
  sort: '<path d="M7 4v16M3 16l4 4 4-4M17 20V4M13 8l4-4 4 4"/>',
  play: '<path d="M7 4v16l13-8z"/>',
  table: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 10h18M9 10v10"/>',
  braces: '<path d="M8 3H7a2 2 0 0 0-2 2v5a2 2 0 0 1-2 2 2 2 0 0 1 2 2v5a2 2 0 0 0 2 2h1M16 3h1a2 2 0 0 1 2 2v5a2 2 0 0 0 2 2 2 2 0 0 0-2 2v5a2 2 0 0 1-2 2h-1"/>',
  upload: '<path d="M12 15V3M7 8l5-5 5 5M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4"/>',
  download: '<path d="M12 3v12M7 10l5 5 5-5M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4"/>',
  refresh: '<path d="M21 12a9 9 0 1 1-3-6.7L21 8M21 3v5h-5"/>',
  file: '<path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z"/><path d="M14 3v6h6"/>',
  db: '<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  hdd: '<rect x="3" y="13" width="18" height="7" rx="2"/><path d="M5 13 7.5 5h9L19 13M7 16.5h.01"/>',
  layers: '<path d="m12 3 9 5-9 5-9-5z"/><path d="m3 13 9 5 9-5"/>',
  wand: '<path d="M15 4V2M15 10V8M11 6h2M17 6h2M4 20 14 10"/>',
  alert: '<circle cx="12" cy="12" r="9"/><path d="M12 8v5M12 16h.01"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/>',
  loader: '<path d="M12 3a9 9 0 1 0 9 9"/>',
  gear: '<circle cx="12" cy="12" r="3"/><path d="M12 2v3M12 19v3M4.2 4.2l2.1 2.1M17.7 17.7l2.1 2.1M2 12h3M19 12h3M4.2 19.8l2.1-2.1M17.7 6.3l2.1-2.1"/>',
  star: '<path d="m12 3 2.8 5.8 6.2.9-4.5 4.4 1 6.2L12 17.4 6.5 20.3l1-6.2L3 9.7l6.2-.9z"/>',
  history: '<path d="M3 12a9 9 0 1 0 3-6.7L3 8M3 3v5h5M12 7v5l3 2"/>',
  import: '<path d="M4 4h6v6H4zM14 14h6v6h-6zM10 7h4a3 3 0 0 1 3 3v4M14 17h-4a3 3 0 0 1-3-3v-4"/><path d="m15 12 2 2 2-2M5 12l2-2 2 2"/>',
  logout: '<path d="M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3M10 17l5-5-5-5M15 12H3"/>',
  dup: '<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M4 16V5a1 1 0 0 1 1-1h11M14.5 11.5v6M11.5 14.5h6"/>',
};
const svg = (n, cls = "") => `<svg class="i ${cls}" viewBox="0 0 24 24">${ICONS[n] || ""}</svg>`;
function hydrateIcons(root = document) {
  root.querySelectorAll("i[data-icon]").forEach((i) => { i.outerHTML = svg(i.dataset.icon); });
}

// ---------- small helpers ------------------------------------------------
const $ = (id) => document.getElementById(id);
const enc = encodeURIComponent;
const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const fmtNum = (n) => Number(n).toLocaleString("en-US");
function fmtBytes(b) {
  const u = ["B", "KB", "MB", "GB", "TB"]; let i = 0;
  while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
  return (i ? b.toFixed(1) : b) + " " + u[i];
}
function fmtUptime(s) {
  const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
  if (d) return `${d}d ${h}h`; if (h) return `${h}h ${m}m`; if (m) return `${m}m`; return `${s}s`;
}
function h(html) { const t = document.createElement("template"); t.innerHTML = html.trim(); return t.content.firstElementChild; }

function toast(msg, kind = "ok") {
  const icon = kind === "err" ? "alert" : kind === "info" ? "loader" : "check";
  if (kind !== "info") document.querySelectorAll(".toast.info").forEach((x) => x.remove());
  const t = h(`<div class="toast ${kind}">${svg(icon)}<div>${esc(msg)}</div></div>`);
  $("toasts").append(t);
  setTimeout(() => t.remove(), kind === "err" ? 7000 : 2800);
}

// Promise-based modal: confirm (no input) or prompt (with input).
function modal({ title, text = "", input = null, placeholder = "", ok = "OK", danger = false, mustType = null, alt = null, altDanger = false }) {
  return new Promise((resolve) => {
    $("modalTitle").textContent = title;
    $("modalText").innerHTML = text;
    const inp = $("modalInput");
    inp.classList.toggle("hidden", input === null && !mustType);
    inp.value = input || "";
    inp.placeholder = mustType || placeholder;
    const okBtn = $("modalOk");
    okBtn.textContent = ok;
    okBtn.className = "btn " + (danger ? "danger" : "primary");
    const altBtn = $("modalAlt");
    altBtn.classList.toggle("hidden", !alt);
    altBtn.textContent = alt || "";
    altBtn.className = "btn " + (altDanger ? "danger" : "") + (alt ? "" : " hidden");
    const sync = () => { okBtn.disabled = mustType ? inp.value !== mustType : (input !== null && !inp.value.trim()); };
    inp.oninput = sync; sync();
    $("modal").classList.remove("hidden");
    setTimeout(() => (inp.classList.contains("hidden") ? okBtn : inp).focus(), 30);
    const done = (v) => { $("modal").classList.add("hidden"); $("modalForm").onsubmit = null; $("modalCancel").onclick = null; altBtn.onclick = null; resolve(v); };
    altBtn.onclick = () => done("alt");
    $("modalForm").onsubmit = (e) => { e.preventDefault(); if (!okBtn.disabled) done(input !== null ? inp.value.trim() : true); };
    $("modalCancel").onclick = () => done(null);
    modal.cancel = () => done(null);
  });
}

// ---------- big integers -----------------------------------------------------
// JavaScript numbers lose precision past 2^53, which would silently change
// values like Steam IDs (76561198000000001). We keep such integers as tagged
// strings while in the app and write them back as plain numbers.
const BIG = "\u0000big:";
const isBig = (v) => typeof v === "string" && v.startsWith(BIG);
const bigDigits = (v) => v.slice(BIG.length);
function parseJSON(text) {
  const safe = text.replace(/"(?:\\.|[^"\\])*"|-?\d{16,}(?![\d.eE])/g, (m) =>
    m[0] === '"' || Number.isSafeInteger(Number(m)) ? m : JSON.stringify(BIG + m));
  return JSON.parse(safe);
}
function toJSON(v, indent) {
  return JSON.stringify(v, null, indent).replace(/"\\u0000big:(-?\d+)"/g, "$1");
}

// ---------- API ------------------------------------------------------------
async function call(method, path, body) {
  const opts = { method, headers: { "X-DuoDB-GUI": "1" } };
  if (body !== undefined) { opts.headers["Content-Type"] = "application/json"; opts.body = toJSON(body); }
  let r;
  try { r = await fetch(path, opts); }
  catch { throw new Error("The DuoDB app lost its connection. Restart duodb-gui.exe."); }
  const text = await r.text();
  let data = null;
  try { data = text ? parseJSON(text) : null; } catch { data = { error: text }; }
  if (!r.ok) {
    const err = new Error((data && data.error) || r.statusText);
    err.status = r.status;
    throw err;
  }
  return data;
}
async function rawApi(method, path, body, contentType) {
  const opts = { method, headers: { "X-DuoDB-GUI": "1" } };
  if (body !== undefined) { opts.headers["Content-Type"] = contentType || "application/octet-stream"; opts.body = body; }
  const r = await fetch("server/v1" + path, opts);
  if (!r.ok) {
    let msg = r.statusText;
    try { msg = (await r.json()).error || msg; } catch { /* not JSON */ }
    throw new Error(msg);
  }
  return r;
}
const api = (method, path, body) => call(method, "server/v1" + path, body).catch((e) => {
  if (e.status === 502) setOnline(false);
  throw e;
});

// ---------- state -------------------------------------------------------------
const S = {
  host: "", version: "", stats: null,
  route: { type: "overview" },
  coll: { filter: "", sort: "", page: 0, size: 50, view: "table", tab: "docs", docs: [], total: 0, picked: new Set() },
  prefs: null, // filled from DEFAULTS + saved prefs
  web: false, // true in the server's web admin panel, false in duodb-gui.exe
  settingsPath: "",
  kv: { prefix: "", keys: [] },
  drawer: null, // {kind:"doc"|"kv", ...}
};

// ---------- connect ---------------------------------------------------------
// Every option, with its default. Saved per Windows user in %APPDATA%\DuoDB\gui.json.
const DEFAULTS = {
  theme: "system", density: "comfortable", fontSize: 14, editorFontSize: 13,
  pageSize: 50, defaultView: "table", maxColumns: 12, numberFormat: "plain", showDates: true,
  autoRefresh: 5, startPage: "overview", confirmDelete: true, indent: 2, sortKeys: false,
  lastRoute: null, history: {}, saved: {}, importLast: null, sqlText: "", sqlHistory: [],
};
async function loadPrefs() {
  S.prefs = structuredClone(DEFAULTS);
  try {
    const saved = S.web ? JSON.parse(localStorage.getItem("duodb.prefs") || "{}") : await call("GET", "api/prefs");
    Object.assign(S.prefs, saved);
  } catch { /* defaults */ }
  applyPrefs();
}
function applyPrefs() {
  applyTheme();
  const r = document.documentElement;
  r.dataset.density = S.prefs.density;
  r.style.setProperty("--fs", S.prefs.fontSize + "px");
  r.style.setProperty("--efs", S.prefs.editorFontSize + "px");
  scheduleRefresh();
}
// Pretty JSON for the editor, honouring indent and key sorting.
function pretty(v) {
  const sortDeep = (x) => (Array.isArray(x) ? x.map(sortDeep) : x && typeof x === "object" ? Object.fromEntries(Object.keys(x).sort().map((k) => [k, sortDeep(x[k])])) : x);
  return toJSON(S.prefs.sortKeys ? sortDeep(v) : v, S.prefs.indent);
}
let prefsTimer;
function savePrefs() {
  clearTimeout(prefsTimer);
  prefsTimer = setTimeout(() => {
    if (S.web) { try { localStorage.setItem("duodb.prefs", JSON.stringify(S.prefs)); } catch { /* storage full or blocked */ } }
    else call("PUT", "api/prefs", S.prefs).catch(() => {});
  }, 300);
}
function applyTheme() {
  const t = S.prefs.theme;
  if (t === "light" || t === "dark") document.documentElement.dataset.theme = t;
  else delete document.documentElement.dataset.theme;
}

async function boot() {
  hydrateIcons();
  let s = { host: "http://127.0.0.1:8090", hasToken: false, version: "" };
  try { s = await call("GET", "api/settings"); } catch (e) { toast(e.message, "err"); }
  S.web = s.mode === "web";
  S.canImport = s.import !== false;
  document.documentElement.classList.toggle("web", S.web);
  if (S.web) setupWebMode();
  await loadPrefs();
  $("appVersion").textContent = "v" + s.version;
  $("cHost").value = s.host;
  if (s.hasToken) $("cToken").placeholder = "Saved. Leave empty to keep it";
  S.settingsPath = s.path || "";
  if (!(await connect(s.host, undefined, true))) showConnect();
}

// The web admin panel runs inside the server: no address to pick, no saved
// connections, a login with the server's auth token and a log out button.
function setupWebMode() {
  document.title = "DuoDB admin";
  $("cHostLabel").classList.add("hidden");
  $("connectTitle").textContent = "Log in to DuoDB";
  $("cToken").placeholder = "server.http.auth_token from duodb.toml";
  $("cSubmit").textContent = "Log in";
  $("connectHint").textContent = "This is the admin panel of this DuoDB server. Log in with its auth token.";
  const b = $("changeConn");
  b.title = "Log out";
  b.innerHTML = svg("logout");
}
async function logout() {
  try { await call("POST", "api/logout"); } catch { /* already gone */ }
  location.reload();
}

async function renderProfilesOnConnect() {
  const box = $("cProfiles");
  if (S.web) { box.classList.add("hidden"); return; }
  try {
    const { profiles } = await call("GET", "api/profiles");
    box.replaceChildren();
    box.classList.toggle("hidden", !profiles.length);
    if (!profiles.length) return;
    box.append(h(`<div class="small muted">Saved connections</div>`));
    for (const p of profiles) {
      const b = h(`<button type="button" class="profile-btn"><b></b><span class="mono small"></span></button>`);
      b.children[0].textContent = p.name; b.children[1].textContent = p.host.replace(/^https?:\/\//, "");
      b.onclick = () => connectProfile(p.name);
      box.append(b);
    }
  } catch { box.classList.add("hidden"); }
}
async function connectProfile(name) {
  try {
    const r = await call("POST", "api/connect", { profile: name });
    await afterConnect(r);
    toast("Connected to " + name);
  } catch (e) { showConnect(e.message); }
}

function showConnect(msg) {
  renderProfilesOnConnect();
  $("app").classList.add("hidden");
  $("connectScreen").classList.remove("hidden");
  $("cError").classList.toggle("hidden", !msg);
  if (msg) $("cError").textContent = msg;
  setTimeout(() => $("cHost").focus(), 30);
}

async function afterConnect(r) {
  S.host = r.host; S.version = r.version;
  $("cToken").value = "";
  $("connectScreen").classList.add("hidden");
  $("app").classList.remove("hidden");
  $("connHost").textContent = S.web ? location.host : r.host.replace(/^https?:\/\//, "");
  $("importNav").classList.toggle("hidden", !S.canImport);
  setOnline(true);
  await refreshNav();
  const last = S.prefs.lastRoute;
  if (S.prefs.startPage === "last" && last && S.route.type === "overview") {
    const exists = last.type === "coll" ? S.stats.collections.some((c) => c.name === last.name)
      : last.type === "bucket" ? S.stats.buckets.some((b) => b.name === last.name) : last.type === "settings" || last.type === "import";
    if (exists) return go(last);
  }
  render();
}

async function connect(host, token, quiet) {
  const btn = $("cSubmit");
  btn.disabled = true; btn.innerHTML = svg("loader", "spin") + " Connecting…";
  try {
    const body = { host };
    if (token !== undefined && token !== "") body.token = token;
    const r = await call("POST", "api/connect", body);
    await afterConnect(r);
    return true;
  } catch (e) {
    if (!quiet) showConnect(e.message);
    return false;
  } finally {
    btn.disabled = false; btn.textContent = S.web ? "Log in" : "Connect";
  }
}
$("connectForm").addEventListener("submit", (e) => { e.preventDefault(); connect($("cHost").value, $("cToken").value); });
$("changeConn").addEventListener("click", () => (S.web ? logout() : showConnect()));

function setOnline(on) {
  $("connDot").className = "dot " + (on ? "on" : "off");
  $("connVer").textContent = on ? "Connected" : "Connection lost. Retrying…";
}

// ---------- sidebar ------------------------------------------------------------
async function refreshNav() {
  const r = await api("GET", "/stats");
  S.stats = r.stats; S.uptime = r.uptime_seconds; S.version = r.version;
  setOnline(true);
  const collNav = $("collNav"), bucketNav = $("bucketNav");
  collNav.replaceChildren(); bucketNav.replaceChildren();
  if (!S.stats.collections.length) collNav.append(h(`<div class="nav-empty">No collections yet</div>`));
  for (const c of S.stats.collections) {
    const a = h(`<a class="nav-item" href="#">${svg("folder")}<span class="name"></span><span class="count">${fmtNum(c.count)}</span></a>`);
    a.querySelector(".name").textContent = c.name;
    a.title = c.name;
    a.onclick = (e) => { e.preventDefault(); go({ type: "coll", name: c.name }); };
    a.dataset.key = "coll:" + c.name;
    collNav.append(a);
  }
  if (!S.stats.buckets.length) bucketNav.append(h(`<div class="nav-empty">No buckets yet</div>`));
  for (const b of S.stats.buckets) {
    const a = h(`<a class="nav-item" href="#">${svg("key")}<span class="name"></span><span class="count">${fmtNum(b.keys)}</span></a>`);
    a.querySelector(".name").textContent = b.name;
    a.title = b.name;
    a.onclick = (e) => { e.preventDefault(); go({ type: "bucket", name: b.name }); };
    a.dataset.key = "bucket:" + b.name;
    bucketNav.append(a);
  }
  markNav();
}
function markNav() {
  const key = ["overview", "settings", "import", "sql"].includes(S.route.type) ? S.route.type : S.route.type + ":" + S.route.name;
  document.querySelectorAll(".nav-item").forEach((a) => a.classList.toggle("active", (a.dataset.key || a.dataset.route) === key));
}
document.querySelector('[data-route="overview"]').addEventListener("click", (e) => { e.preventDefault(); go({ type: "overview" }); });
document.querySelector('[data-route="settings"]').addEventListener("click", (e) => { e.preventDefault(); go({ type: "settings" }); });
document.querySelector('[data-route="import"]').addEventListener("click", (e) => { e.preventDefault(); go({ type: "import" }); });
document.querySelector('[data-route="sql"]').addEventListener("click", (e) => { e.preventDefault(); go({ type: "sql" }); });

$("addColl").addEventListener("click", async () => {
  const name = await modal({ title: "New collection", text: "The collection is created when you save its first document.", input: "", placeholder: "e.g. players", ok: "Create" });
  if (!name) return;
  go({ type: "coll", name });
  openDocEditor(null);
});
$("addBucket").addEventListener("click", async () => {
  const name = await modal({ title: "New bucket", text: "The bucket is created when you save its first key.", input: "", placeholder: "e.g. sessions", ok: "Create" });
  if (!name) return;
  go({ type: "bucket", name });
  openKvEditor(null);
});

// ---------- routing ----------------------------------------------------------------
function go(route) {
  closeDrawer(true);
  const same = route.type === S.route.type && route.name === S.route.name;
  S.route = route;
  S.prefs.lastRoute = route; savePrefs();
  if (!same && route.type === "coll") Object.assign(S.coll, { filter: "", sort: "", page: 0, size: S.prefs.pageSize, view: S.prefs.defaultView, docs: [], total: 0, tab: "docs", picked: new Set() });
  if (!same && route.type === "bucket") Object.assign(S.kv, { prefix: "", keys: [] });
  render();
}

function setHeader(crumbs, actions = []) {
  $("crumbs").innerHTML = crumbs;
  const ta = $("topActions"); ta.replaceChildren(...actions);
}
function btn(label, icon, cls, onclick, title = "") {
  const b = h(`<button class="btn ${cls}" title="${esc(title)}">${icon ? svg(icon) : ""}${label}</button>`);
  b.onclick = onclick; return b;
}

function render() {
  markNav();
  const r = S.route;
  if (r.type === "overview") return renderOverview();
  if (r.type === "coll") return renderCollection();
  if (r.type === "bucket") return renderBucket();
  if (r.type === "settings") return renderSettings();
  if (r.type === "import") return renderImport();
  if (r.type === "sql") return renderSQL();
}

// ---------- overview -----------------------------------------------------------
function renderOverview() {
  const st = S.stats;
  setHeader(`<span>Overview</span>`, [
    btn("Refresh", "refresh", "ghost", async () => { await refreshNav(); renderOverview(); }, "Ctrl+R"),
    btn("Restore", "upload", "ghost", restoreBackup, "Load a DuoDB backup file"),
    btn("Backup", "download", "primary", downloadBackup, "Download every document and key as one file"),
  ]);
  const plural = (n, one, many) => `${fmtNum(n)} ${n === 1 ? one : many}`;
  const biggest = (arr, f) => arr.reduce((a, b) => (f(b) > f(a) ? b : a), arr[0]);
  const bc = st.collections.length ? biggest(st.collections, (c) => c.count) : null;
  const bb = st.buckets.length ? biggest(st.buckets, (b) => b.keys) : null;
  const v = $("view");
  v.innerHTML = `
    <div class="board">
      <div class="figs">
        <div class="fig-row"><div class="fig-num">${fmtNum(st.documents)}</div><div class="fig-lbl">Documents<small>in ${plural(st.collections.length, "collection", "collections")}${bc ? `, most in ${esc(bc.name)}` : ""}</small></div></div>
        <div class="fig-row"><div class="fig-num">${fmtNum(st.kv_keys)}</div><div class="fig-lbl">Key-value keys<small>in ${plural(st.buckets.length, "bucket", "buckets")}${bb ? `, most in ${esc(bb.name)}` : ""}</small></div></div>
      </div>
      <div class="facts">
        <div class="fact"><span>Server</span><b class="live">Running · v${esc(S.version)}</b></div>
        <div class="fact"><span>Address</span><b class="mono">${esc(S.host.replace(/^https?:\/\//, ""))}</b></div>
        <div class="fact"><span>Up for</span><b>${fmtUptime(S.uptime)}</b></div>
        <div class="fact"><span>Storage on disk</span><b>${st.in_memory ? "In memory only" : fmtBytes((st.data_bytes || 0) + st.log_bytes)}</b></div>
      </div>
    </div>
    <div class="cols2">
      <div class="section"><h2>Collections <small>documents</small></h2><div id="ovColl"></div></div>
      <div class="section"><h2>Buckets <small>keys</small></h2><div id="ovBuck"></div></div>
    </div>`;
  const rows = (el, items, count, route, emptyArgs) => {
    if (!items.length) { el.append(emptyState(...emptyArgs)); return; }
    const max = Math.max(1, ...items.map(count));
    const sorted = [...items].sort((a, b) => count(b) - count(a));
    sorted.forEach((it, i) => {
      const row = h(`<div class="bar-row${i === 0 && sorted.length > 1 ? " top" : ""}"><span class="name"></span><div class="bar"><span style="width:${(count(it) / max * 100).toFixed(1)}%"></span></div><span class="n">${fmtNum(count(it))}</span></div>`);
      row.querySelector(".name").textContent = it.name;
      row.onclick = () => go(route(it));
      el.append(row);
    });
  };
  rows($("ovColl"), st.collections, (c) => c.count, (c) => ({ type: "coll", name: c.name }),
    ["folder", "No collections yet", "A collection holds JSON documents, like players or vehicles.", btn("New collection", "plus", "primary", () => $("addColl").click())]);
  rows($("ovBuck"), st.buckets, (b) => b.keys, (b) => ({ type: "bucket", name: b.name }),
    ["key", "No buckets yet", "A bucket holds simple key-value pairs, with an optional expiry time.", btn("New bucket", "plus", "primary", () => $("addBucket").click())]);
}

function emptyState(icon, title, text, action) {
  const e = h(`<div class="empty"><div class="big-ico">${svg(icon)}</div><h4></h4><div class="small"></div></div>`);
  e.querySelector("h4").textContent = title;
  e.querySelector(".small").textContent = text;
  if (action) e.append(action);
  return e;
}

// ---------- collection -------------------------------------------------------------
function renderCollection() {
  const name = S.route.name, C = S.coll;
  setHeader(`<span class="muted">Collections</span><span class="sep">/</span><span></span><span class="tag" id="collCount"></span>`, [
    btn("Load JSON", "upload", "ghost", importDocs, "Import a JSON array or JSON lines file"),
    btn("Export JSON", "download", "ghost", () => exportDocs(), "Download all documents as JSON"),
    btn("Drop", "trash", "danger-ghost", dropCollection, "Delete this collection"),
    btn("New document", "plus", "primary", () => openDocEditor(null)),
  ]);
  $("crumbs").children[2].textContent = name;
  const v = $("view");
  v.innerHTML = `
    <div class="subtabs" id="subtabs"><button data-t="docs">Documents</button><button data-t="schema">Schema</button><button data-t="indexes">Indexes</button></div>
    <div id="collBody" style="display:flex;flex-direction:column;flex:1;min-height:0"></div>`;
  document.querySelectorAll("#subtabs button").forEach((b) => {
    b.classList.toggle("on", b.dataset.t === C.tab);
    b.onclick = () => { C.tab = b.dataset.t; renderCollection(); };
  });
  if (C.tab === "schema") return renderSchema();
  if (C.tab === "indexes") return renderIndexes();
  $("collBody").innerHTML = `
    <form class="querybar" id="qForm">
      <div class="field filter">${svg("search")}<input id="qFilter" spellcheck="false" autocomplete="off" placeholder='{"job.grade": {"$gte": 2}}'></div>
      <div class="field sort">${svg("sort")}<input id="qSort" spellcheck="false" autocomplete="off" placeholder="sort, e.g. -money.bank"></div>
      <button class="btn primary" type="submit">Run <kbd>Ctrl+Enter</kbd></button>
      <button class="btn ghost" type="button" id="qHistory" title="Recent and saved filters">${svg("history")}Queries</button>
      <button class="btn ghost" type="button" id="qSave" title="Save this filter">${svg("star")}Save</button>
      <div class="seg" id="viewSeg"><button type="button" data-v="table">Table</button><button type="button" data-v="json">JSON</button></div>
    </form>
    <div id="selbar"></div>
    <div class="card"><div id="results" class="table-wrap"></div><div class="pager" id="pager"></div></div>`;
  $("qFilter").value = C.filter; $("qSort").value = C.sort;
  $("qFilter").addEventListener("input", () => validateFilter());
  $("qForm").addEventListener("submit", (e) => { e.preventDefault(); C.page = 0; runQuery(true); });
  $("qHistory").onclick = (e) => showQueryMenu(e.currentTarget);
  $("qSave").onclick = saveQuery;
  document.querySelectorAll("#viewSeg button").forEach((b) => {
    b.classList.toggle("on", b.dataset.v === C.view);
    b.onclick = () => { C.view = b.dataset.v; document.querySelectorAll("#viewSeg button").forEach((x) => x.classList.toggle("on", x === b)); renderResults(); };
  });
  runQuery();
}

function validateFilter() {
  const inp = $("qFilter"); const t = inp.value.trim();
  if (!t) { inp.classList.remove("invalid"); inp.title = ""; return {}; }
  try {
    const f = parseJSON(t);
    if (typeof f !== "object" || f === null || Array.isArray(f)) throw new Error("must be a JSON object { … }");
    inp.classList.remove("invalid"); inp.title = ""; return f;
  } catch (e) { inp.classList.add("invalid"); inp.title = "Invalid filter: " + e.message; return null; }
}

function remember(coll, filter, sort) {
  if (!filter && !sort) return;
  const list = (S.prefs.history[coll] ||= []);
  const i = list.findIndex((q) => q.filter === filter && q.sort === sort);
  if (i >= 0) list.splice(i, 1);
  list.unshift({ filter, sort });
  list.length = Math.min(list.length, 15);
  savePrefs();
}

async function runQuery(fromUser) {
  const C = S.coll, name = S.route.name;
  const filter = validateFilter();
  if (filter === null) return toast("The filter is not valid JSON. Example: {\"name\": \"Lucas\"}", "err");
  C.filter = $("qFilter").value; C.sort = $("qSort").value.trim();
  if (fromUser) remember(name, C.filter.trim(), C.sort);
  $("results").innerHTML = `<div class="empty">${svg("loader", "spin")}</div>`;
  try {
    const r = await api("POST", `/collections/${enc(name)}/find`, { filter, sort: C.sort, limit: C.size, skip: C.page * C.size });
    if (S.route.type !== "coll" || S.route.name !== name) return;
    C.docs = r.docs; C.total = r.total;
    C.picked = new Set([...C.picked].filter((id) => r.docs.some((d) => d._id === id)));
    renderResults();
  } catch (e) {
    $("results").replaceChildren(emptyState("alert", "Query failed", e.message));
    toast(e.message, "err");
  }
}

const DATE_KEY = /(time|date|_at$|At$|seen|login|created|updated|expires)/i;
function asDate(key, v) {
  if (!S.prefs.showDates || typeof v !== "number" || !DATE_KEY.test(key)) return null;
  const ms = v > 1e12 && v < 4e12 ? v : v > 1e9 && v < 4e9 ? v * 1000 : 0;
  return ms ? new Date(ms) : null;
}
function fmtCellNum(v) {
  const f = S.prefs.numberFormat;
  if (f === "plain" || !Number.isSafeInteger(Math.trunc(v))) return String(v);
  return v.toLocaleString(f === "nl" ? "nl-NL" : "en-US", { maximumFractionDigits: 6 });
}
function cell(v, key = "") {
  if (v === undefined) return `<span class="v-none">–</span>`;
  if (v === null) return `<span class="v-null">null</span>`;
  if (typeof v === "boolean") return `<span class="chip ${v}">${v}</span>`;
  if (isBig(v)) return `<span class="v-num">${esc(bigDigits(v))}</span>`;
  const d = asDate(key, v);
  if (d) return `<span class="v-num">${esc(d.toLocaleString())}</span>`;
  if (typeof v === "number") return `<span class="v-num">${esc(fmtCellNum(v))}</span>`;
  if (Array.isArray(v)) return `<span class="chip">[${v.length}]</span>`;
  if (typeof v === "object") return `<span class="chip">{${Object.keys(v).length}}</span>`;
  return `<span class="v-str">${esc(v)}</span>`;
}

function highlight(obj) {
  const json = esc(toJSON(obj, S.prefs.indent));
  return json.replace(/(&quot;(?:\\.|[^&\\]|&(?!quot;))*?&quot;)(\s*:)?|\b(true|false)\b|\bnull\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g, (m, str, colon, bool) => {
    if (str) return colon ? `<span class="j-key">${str}</span>${colon}` : `<span class="j-str">${str}</span>`;
    if (bool) return `<span class="j-bool">${m}</span>`;
    if (m === "null") return `<span class="j-null">null</span>`;
    return `<span class="j-num">${m}</span>`;
  });
}

function sortBy(col) {
  const C = S.coll;
  C.sort = C.sort === col ? "-" + col : C.sort === "-" + col ? "" : col;
  $("qSort").value = C.sort;
  C.page = 0;
  runQuery(true);
}

function renderSelbar() {
  const C = S.coll, bar = $("selbar");
  if (!bar) return;
  if (!C.picked.size) { bar.replaceChildren(); return; }
  const n = C.picked.size;
  const el = h(`<div class="selbar"><span>${fmtNum(n)} selected</span><span class="spacer"></span></div>`);
  el.append(
    btn("Export selected", "", "", () => exportDocs([...C.picked])),
    btn(`Delete ${n}`, "", "warn", deletePicked),
    btn("Clear", "", "", () => { C.picked.clear(); renderResults(); }),
  );
  bar.replaceChildren(el);
}

async function deletePicked() {
  const C = S.coll, coll = S.route.name, ids = [...C.picked];
  const ok = await modal({ title: `Delete ${fmtNum(ids.length)} documents?`, text: `They will be permanently removed from <b>${esc(coll)}</b>.`, ok: "Delete", danger: true });
  if (!ok) return;
  let failed = 0;
  for (const id of ids) { try { await api("DELETE", `/collections/${enc(coll)}/docs/${enc(id)}`); } catch { failed++; } }
  C.picked.clear();
  toast(failed ? `Deleted ${ids.length - failed}, ${failed} failed` : `Deleted ${ids.length} documents`, failed ? "err" : "ok");
  await refreshNav(); runQuery();
}

function renderResults() {
  const C = S.coll, res = $("results");
  if (!res) return;
  $("collCount").textContent = fmtNum(C.total) + (C.total === 1 ? " document" : " documents");
  renderSelbar();
  if (!C.docs.length) {
    const filtered = C.filter.trim() !== "";
    res.replaceChildren(filtered
      ? emptyState("search", "No documents match", "Try a different filter, or open Queries to reuse an earlier one.")
      : emptyState("file", "This collection is empty", "Add a document or import a JSON file.", btn("New document", "plus", "primary", () => openDocEditor(null))));
  } else if (C.view === "json") {
    const list = h(`<div class="json-list"></div>`);
    for (const d of C.docs) {
      const c = h(`<div class="json-card"><pre class="json">${highlight(d)}</pre></div>`);
      c.onclick = () => openDocEditor(d);
      list.append(c);
    }
    res.replaceChildren(list);
  } else {
    const cols = [];
    for (const d of C.docs) for (const k of Object.keys(d)) if (k !== "_id" && !cols.includes(k)) cols.push(k);
    const shown = cols.slice(0, S.prefs.maxColumns);
    const arrow = (c) => (C.sort === c ? `<span class="arrow">↑</span>` : C.sort === "-" + c ? `<span class="arrow">↓</span>` : "");
    const allPicked = C.docs.every((d) => C.picked.has(d._id));
    const t = h(`<table><thead><tr><th class="chk"><input type="checkbox" id="pickAll" ${allPicked ? "checked" : ""} title="Select all on this page"></th><th class="sortable" data-c="_id">_id${arrow("_id")}</th>${shown.map((c) => `<th class="sortable" data-c="${esc(c)}">${esc(c)}${arrow(c)}</th>`).join("")}</tr></thead><tbody></tbody></table>`);
    t.querySelectorAll("th.sortable").forEach((th) => (th.onclick = () => sortBy(th.dataset.c)));
    t.querySelector("#pickAll").onchange = (e) => {
      for (const d of C.docs) e.target.checked ? C.picked.add(d._id) : C.picked.delete(d._id);
      renderResults();
    };
    const tb = t.querySelector("tbody");
    for (const d of C.docs) {
      const tr = h(`<tr><td class="chk"><input type="checkbox" ${C.picked.has(d._id) ? "checked" : ""}></td><td class="id"></td>${shown.map((c) => `<td title="${esc(typeof d[c] === "object" ? toJSON(d[c]) : isBig(d[c]) ? bigDigits(d[c]) : d[c] ?? "")}">${cell(d[c], c)}</td>`).join("")}</tr>`);
      tr.children[1].textContent = d._id;
      tr.dataset.id = d._id;
      const box = tr.querySelector("input");
      box.onclick = (e) => e.stopPropagation();
      box.onchange = () => { box.checked ? C.picked.add(d._id) : C.picked.delete(d._id); tr.classList.toggle("picked", box.checked); renderSelbar(); };
      tr.classList.toggle("picked", C.picked.has(d._id));
      tr.onclick = () => openDocEditor(d);
      if (S.drawer && S.drawer.id === d._id) tr.classList.add("sel");
      tb.append(tr);
    }
    res.replaceChildren(t);
  }
  renderPager();
}

function renderPager() {
  const C = S.coll, p = $("pager");
  const from = C.total ? C.page * C.size + 1 : 0, to = Math.min(C.total, (C.page + 1) * C.size);
  const pages = Math.max(1, Math.ceil(C.total / C.size));
  p.innerHTML = `<span>${fmtNum(from)}–${fmtNum(to)} of ${fmtNum(C.total)}</span>
    <div class="ctl"><span>Rows</span><select id="pgSize">${[25, 50, 100, 250, 500].map((n) => `<option ${n === C.size ? "selected" : ""}>${n}</option>`).join("")}</select>
    <button class="btn ghost" id="pgPrev" ${C.page === 0 ? "disabled" : ""}>‹ Prev</button>
    <span>Page ${C.page + 1} of ${pages}</span>
    <button class="btn ghost" id="pgNext" ${C.page + 1 >= pages ? "disabled" : ""}>Next ›</button></div>`;
  $("pgSize").onchange = (e) => { C.size = Number(e.target.value); C.page = 0; runQuery(); };
  $("pgPrev").onclick = () => { C.page--; runQuery(); };
  $("pgNext").onclick = () => { C.page++; runQuery(); };
}

// ---------- saved queries & history ---------------------------------------------------
async function saveQuery() {
  const coll = S.route.name;
  const filter = $("qFilter").value.trim(), sort = $("qSort").value.trim();
  if (!filter && !sort) return toast("Type a filter or sort first.", "err");
  if (validateFilter() === null) return toast("The filter is not valid JSON.", "err");
  const name = await modal({ title: "Save query", text: `Saved queries appear under Queries for <b>${esc(coll)}</b>.`, input: "", placeholder: "e.g. Rich police officers", ok: "Save" });
  if (!name) return;
  (S.prefs.saved[coll] ||= []).unshift({ name, filter, sort });
  savePrefs();
  toast("Saved " + name);
}

function showMenu(anchor, build) {
  const m = $("menu");
  m.replaceChildren();
  build(m);
  const r = anchor.getBoundingClientRect();
  m.classList.remove("hidden");
  m.style.top = r.bottom + 4 + "px";
  m.style.left = Math.min(r.left, innerWidth - m.offsetWidth - 12) + "px";
  setTimeout(() => document.addEventListener("click", hideMenu, { once: true }), 0);
}
function hideMenu() { $("menu").classList.add("hidden"); }

function showQueryMenu(anchor) {
  const coll = S.route.name;
  const use = (q) => { $("qFilter").value = q.filter; $("qSort").value = q.sort || ""; S.coll.page = 0; hideMenu(); runQuery(true); };
  showMenu(anchor, (m) => {
    const saved = S.prefs.saved[coll] || [], hist = S.prefs.history[coll] || [];
    m.append(h(`<h5>Saved</h5>`));
    if (!saved.length) m.append(h(`<div class="none">No saved queries yet. Use Save next to Run.</div>`));
    saved.forEach((q, i) => {
      const it = h(`<div class="menu-item">${svg("star")}<span class="nm"></span><span class="q"></span><button class="x" title="Remove">${svg("x")}</button></div>`);
      it.querySelector(".nm").textContent = q.name;
      it.querySelector(".q").textContent = q.filter + (q.sort ? "  sort " + q.sort : "");
      it.onclick = () => use(q);
      it.querySelector(".x").onclick = (e) => { e.stopPropagation(); saved.splice(i, 1); savePrefs(); it.remove(); };
      m.append(it);
    });
    m.append(h(`<h5>Recent</h5>`));
    if (!hist.length) m.append(h(`<div class="none">Queries you run show up here.</div>`));
    for (const q of hist) {
      const it = h(`<div class="menu-item">${svg("history")}<span class="q"></span></div>`);
      it.querySelector(".q").textContent = (q.filter || "{}") + (q.sort ? "  sort " + q.sort : "");
      it.onclick = () => use(q);
      m.append(it);
    }
  });
}

// ---------- schema ---------------------------------------------------------------------
async function renderSchema() {
  const name = S.route.name, body = $("collBody");
  body.innerHTML = `<div class="empty">${svg("loader", "spin")}</div>`;
  try {
    const sample = 1000;
    const r = await api("POST", `/collections/${enc(name)}/find`, { filter: {}, limit: sample });
    if (S.route.name !== name || S.coll.tab !== "schema") return;
    $("collCount").textContent = fmtNum(r.total) + (r.total === 1 ? " document" : " documents");
    if (!r.docs.length) { body.replaceChildren(emptyState("file", "Nothing to analyse yet", "The schema is worked out from the documents in this collection.")); return; }
    const fields = new Map();
    const typeOf = (v) => (isBig(v) ? "integer" : v === null ? "null" : Array.isArray(v) ? "array" : typeof v === "number" ? (Number.isInteger(v) ? "integer" : "number") : typeof v);
    const walk = (obj, prefix, seen) => {
      for (const [k, v] of Object.entries(obj)) {
        const path = prefix + k;
        if (!seen.has(path)) {
          seen.add(path);
          const f = fields.get(path) || { n: 0, types: new Map(), example: v };
          f.n++;
          const t = typeOf(v);
          f.types.set(t, (f.types.get(t) || 0) + 1);
          fields.set(path, f);
        }
        if (v && typeof v === "object" && !Array.isArray(v)) walk(v, path + ".", seen);
      }
    };
    for (const d of r.docs) walk(d, "", new Set());
    const n = r.docs.length;
    const rows = [...fields.entries()].sort((a, b) => a[0].localeCompare(b[0]));
    const note = r.total > n ? `Based on the first ${fmtNum(n)} of ${fmtNum(r.total)} documents.` : `Based on all ${fmtNum(n)} documents.`;
    const wrap = h(`<div class="table-wrap schema"><div class="note">${note} Click a field to filter on it.</div><table><thead><tr><th>Field</th><th>Types</th><th>Present in</th><th>Example</th></tr></thead><tbody></tbody></table></div>`);
    const tb = wrap.querySelector("tbody");
    for (const [path, f] of rows) {
      const pct = (f.n / n) * 100;
      const types = [...f.types.entries()].sort((a, b) => b[1] - a[1]).map(([t]) => `<span class="type">${t}</span>`).join("");
      const ex = typeof f.example === "object" && f.example !== null ? toJSON(f.example) : isBig(f.example) ? bigDigits(f.example) : String(f.example);
      const tr = h(`<tr><td class="path"></td><td><div class="types">${types}</div></td><td><div class="cov"><div class="bar"><span style="width:${pct.toFixed(1)}%"></span></div><span>${pct >= 99.95 ? "100" : pct.toFixed(pct < 10 ? 1 : 0)}%</span></div></td><td class="ex"></td></tr>`);
      tr.children[0].textContent = path;
      tr.children[3].textContent = ex.length > 60 ? ex.slice(0, 60) + "…" : ex;
      tr.children[3].title = ex;
      tr.onclick = () => {
        S.coll.tab = "docs";
        S.coll.filter = JSON.stringify({ [path]: { $exists: true } });
        renderCollection();
      };
      tb.append(tr);
    }
    body.replaceChildren(wrap);
  } catch (e) { body.replaceChildren(emptyState("alert", "Could not analyse", e.message)); }
}

async function renderIndexes() {
  const name = S.route.name, body = $("collBody");
  body.innerHTML = `<div class="empty">${svg("loader", "spin")}</div>`;
  try {
    const r = await api("GET", `/collections/${enc(name)}/indexes`);
    if (S.route.name !== name || S.coll.tab !== "indexes") return;
    const wrap = h(`<div class="table-wrap schema"><div class="note" style="display:flex;align-items:center;justify-content:space-between;gap:16px"><span>An index makes filters on its fields fast: only the matching documents are read. SQL keys (KEY, UNIQUE) show up here too; change those with SQL.</span><button class="btn primary" id="ixNew">${svg("plus")}New index</button></div><table><thead><tr><th>Name</th><th>Fields</th><th>Kind</th><th></th></tr></thead><tbody></tbody></table></div>`);
    const tb = wrap.querySelector("tbody");
    if (!r.indexes.length) tb.append(h(`<tr><td colspan="4" class="muted">No indexes yet. Filters on this collection read every document.</td></tr>`));
    for (const ix of r.indexes) {
      const kind = ix.source === "sql" ? "SQL key" : ix.unique ? "unique" : "index";
      const tr = h(`<tr><td class="path"></td><td><div class="types"></div></td><td><span class="type">${kind}</span></td><td style="text-align:right"></td></tr>`);
      tr.children[0].textContent = ix.source === "sql" ? ix.name.replace(/^(key|unique):/, "") : ix.name;
      for (const f of ix.fields) { const t = h(`<span class="type"></span>`); t.textContent = f; tr.children[1].querySelector(".types").append(t); }
      if (ix.source !== "sql") {
        tr.children[3].append(btn("Drop", "trash", "danger-ghost", async () => {
          if (!(await modal({ title: `Drop index ${ix.name}?`, text: "Filters keep working, they only get slower on big collections.", ok: "Drop", danger: true }))) return;
          try { await api("DELETE", `/collections/${enc(name)}/indexes/${enc(ix.name)}`); toast("Index dropped"); renderIndexes(); } catch (e) { toast(e.message, "err"); }
        }));
      }
      tb.append(tr);
    }
    body.replaceChildren(wrap);
    $("ixNew").onclick = async () => {
      const v = await modal({ title: "New index", text: "Field path, or several separated by commas for a compound index. Nested fields use dots, like <code>job.name</code>.", input: "", placeholder: "citizenid", ok: "Create index", alt: "Create unique index" });
      if (!v) return;
      let fields = v, unique = false;
      if (v === "alt") { unique = true; fields = $("modalInput").value.trim(); }
      const list = fields.split(",").map((f) => f.trim()).filter(Boolean);
      if (!list.length) return;
      try { await api("POST", `/collections/${enc(name)}/indexes`, { fields: list, unique }); toast("Index created"); renderIndexes(); } catch (e) { toast(e.message, "err"); }
    };
  } catch (e) { body.replaceChildren(emptyState("alert", "Could not load indexes", e.message)); }
}

// ---------- backup -----------------------------------------------------------------------
function download(name, blob) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = name;
  document.body.append(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
}

async function downloadBackup() {
  try {
    toast("Creating backup…", "info");
    const r = await rawApi("GET", "/backup");
    const blob = await r.blob();
    const d = new Date(), p = (n) => String(n).padStart(2, "0");
    const name = `duodb-backup-${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}.jsonl`;
    download(name, blob);
    toast(`Saved ${name} (${fmtBytes(blob.size)})`);
  } catch (e) { toast(e.message, "err"); }
}

function restoreBackup() {
  const f = $("restoreFile");
  f.value = "";
  f.onchange = async () => {
    const file = f.files[0]; if (!file) return;
    const choice = await modal({
      title: "Restore backup?",
      text: `<b>${esc(file.name)}</b> (${fmtBytes(file.size)}).<br><br><b>Merge</b> adds the backup and overwrites documents and keys with the same id.<br><b>Replace</b> deletes everything first, so the database matches the backup exactly.`,
      ok: "Merge", alt: "Replace everything", altDanger: true,
    });
    if (!choice) return;
    const mode = choice === "alt" ? "replace" : "merge";
    if (mode === "replace" && !(await modal({ title: "Delete everything first?", text: "All current documents and keys are removed before the backup is loaded. This can't be undone.", mustType: "replace", ok: "Replace", danger: true }))) return;
    try {
      toast("Restoring…", "info");
      const r = await rawApi("POST", `/restore?mode=${mode}`, file, "application/x-ndjson");
      const res = await r.json();
      toast(`Restored ${fmtNum(res.documents)} documents and ${fmtNum(res.keys)} keys`);
      await refreshNav(); render();
    } catch (e) { toast("Restore failed, nothing was changed: " + e.message, "err"); }
  };
  f.click();
}

async function dropCollection() {
  const name = S.route.name;
  const ok = await modal({ title: "Drop collection?", text: `This permanently deletes <b>${esc(name)}</b> and all ${fmtNum(S.coll.total)} documents in it. Type the collection name to confirm.`, mustType: name, ok: "Drop collection", danger: true });
  if (!ok) return;
  try {
    await api("DELETE", `/collections/${enc(name)}`);
    toast(`Dropped ${name}`);
    await refreshNav();
    go({ type: "overview" });
  } catch (e) { toast(e.message, "err"); }
}

async function exportDocs(ids) {
  const name = S.route.name;
  try {
    const filter = ids ? { _id: { $in: ids } } : {};
    const r = await api("POST", `/collections/${enc(name)}/find`, { filter, limit: 0 });
    download(`${name}.json`, new Blob([toJSON(r.docs, 2)], { type: "application/json" }));
    toast(`Exported ${fmtNum(r.docs.length)} documents to ${name}.json`);
  } catch (e) { toast(e.message, "err"); }
}

function importDocs() {
  const f = $("importFile");
  f.value = "";
  f.onchange = async () => {
    const file = f.files[0]; if (!file) return;
    const name = S.route.name;
    let docs;
    try {
      const text = await file.text();
      const t = text.trim();
      if (t.startsWith("[")) docs = parseJSON(t);
      else if (t.startsWith("{") && !t.includes("\n{")) docs = [parseJSON(t)];
      else docs = t.split(/\r?\n/).filter((l) => l.trim()).map((l, i) => { try { return parseJSON(l); } catch { throw new Error(`line ${i + 1} is not valid JSON`); } });
      if (!docs.every((d) => d && typeof d === "object" && !Array.isArray(d))) throw new Error("every item must be a JSON object");
    } catch (e) { return toast(`Could not read ${file.name}: ${e.message}`, "err"); }
    const ok = await modal({ title: `Import ${fmtNum(docs.length)} documents?`, text: `Into <b>${esc(name)}</b>. Documents whose <code>_id</code> already exists are skipped.`, ok: "Import" });
    if (!ok) return;
    let added = 0, skipped = 0, failed = 0;
    toast(`Importing ${fmtNum(docs.length)} documents…`, "info");
    for (const d of docs) {
      try { await api("POST", `/collections/${enc(name)}/docs`, d); added++; }
      catch (e) { if (e.status === 409) skipped++; else failed++; }
    }
    toast(`Imported ${fmtNum(added)}` + (skipped ? `, skipped ${fmtNum(skipped)} existing` : "") + (failed ? `, ${fmtNum(failed)} failed` : ""), failed ? "err" : "ok");
    await refreshNav(); runQuery();
  };
  f.click();
}

// ---------- bucket (key-value) ------------------------------------------------------
function renderBucket() {
  const name = S.route.name;
  setHeader(`<span class="muted">Key-Value</span><span class="sep">/</span><span></span><span class="tag" id="kvCount"></span>`, [
    btn("New key", "plus", "primary", () => openKvEditor(null)),
  ]);
  $("crumbs").children[2].textContent = name;
  $("view").innerHTML = `
    <form class="querybar" id="kvForm">
      <div class="field filter">${svg("search")}<input id="kvPrefix" spellcheck="false" autocomplete="off" placeholder="Key starts with…"></div>
      <button class="btn primary" type="submit">List</button>
    </form>
    <div class="card" style="flex:1"><div id="kvResults" class="table-wrap"></div></div>`;
  $("kvPrefix").value = S.kv.prefix;
  $("kvForm").addEventListener("submit", (e) => { e.preventDefault(); loadKeys(); });
  let timer; $("kvPrefix").addEventListener("input", () => { clearTimeout(timer); timer = setTimeout(loadKeys, 250); });
  loadKeys();
}

async function loadKeys() {
  const name = S.route.name;
  S.kv.prefix = $("kvPrefix").value;
  try {
    const { keys } = await api("GET", `/kv/${enc(name)}?prefix=${enc(S.kv.prefix)}`);
    if (S.route.type !== "bucket" || S.route.name !== name) return;
    S.kv.keys = keys;
    $("kvCount").textContent = fmtNum(keys.length) + (keys.length >= 10000 ? "+" : "") + (keys.length === 1 ? " key" : " keys");
    const res = $("kvResults");
    if (!keys.length) {
      res.replaceChildren(S.kv.prefix ? emptyState("search", "No keys match", "Try a different prefix.") : emptyState("key", "This bucket is empty", "Add a key to get started.", btn("New key", "plus", "primary", () => openKvEditor(null))));
      return;
    }
    const t = h(`<table><thead><tr><th>Key</th></tr></thead><tbody></tbody></table>`);
    const tb = t.querySelector("tbody");
    for (const k of keys) {
      const tr = h(`<tr><td class="id"></td></tr>`);
      tr.firstChild.textContent = k;
      tr.dataset.id = k;
      if (S.drawer && S.drawer.kind === "kv" && S.drawer.key === k) tr.classList.add("sel");
      tr.onclick = () => openKvEditor(k);
      tb.append(tr);
    }
    res.replaceChildren(t);
  } catch (e) { toast(e.message, "err"); }
}

// ---------- drawer: shared --------------------------------------------------------
function codeEditor(value) {
  const wrap = h(`<div class="code-editor"><div class="gutter"></div><textarea spellcheck="false" autocomplete="off"></textarea></div>`);
  const ta = wrap.querySelector("textarea"), gut = wrap.querySelector(".gutter");
  const lines = () => { gut.textContent = Array.from({ length: ta.value.split("\n").length }, (_, i) => i + 1).join("\n"); };
  ta.value = value; lines();
  ta.addEventListener("input", lines);
  ta.addEventListener("scroll", () => { gut.scrollTop = ta.scrollTop; });
  ta.addEventListener("keydown", (e) => {
    if (e.key === "Tab") {
      e.preventDefault();
      const s = ta.selectionStart;
      ta.setRangeText("  ", s, ta.selectionEnd, "end");
      ta.dispatchEvent(new Event("input"));
    }
  });
  return { wrap, ta };
}

function openDrawer(d) {
  S.drawer = d;
  $("drawer").classList.add("open");
  $("drawerBackdrop").classList.remove("hidden");
  document.querySelectorAll("tbody tr").forEach((tr) => tr.classList.toggle("sel", tr.dataset.id === (d.id ?? d.key)));
}

async function closeDrawer(force) {
  if (!S.drawer) return true;
  if (!force && S.drawer.dirty && S.drawer.dirty()) {
    const ok = await modal({ title: "Discard changes?", text: "You have unsaved changes.", ok: "Discard", danger: true });
    if (!ok) return false;
  }
  S.drawer = null;
  $("drawer").classList.remove("open");
  $("drawerBackdrop").classList.add("hidden");
  document.querySelectorAll("tbody tr.sel").forEach((tr) => tr.classList.remove("sel"));
  return true;
}
$("drawerClose").onclick = () => closeDrawer();
$("drawerBackdrop").onclick = () => closeDrawer();
$("copyId").onclick = () => {
  const t = $("drawerTitle").textContent;
  navigator.clipboard.writeText(t).then(() => toast("Copied " + t), () => toast("Could not copy", "err"));
};

// ---------- drawer: document ------------------------------------------------------
// Lua table literal, for pasting into FiveM scripts.
function toLua(v, ind = "") {
  const pad = ind + "    ";
  if (v === null || v === undefined) return "nil";
  if (typeof v === "boolean" || typeof v === "number") return String(v);
  if (isBig(v)) return bigDigits(v);
  if (typeof v === "string") return JSON.stringify(v).replace(/\\u([0-9a-f]{4})/gi, (m, h) => "\\u{" + h + "}");
  if (Array.isArray(v)) {
    if (!v.length) return "{}";
    return "{\n" + v.map((x) => pad + toLua(x, pad)).join(",\n") + "\n" + ind + "}";
  }
  const keys = Object.keys(v).filter((k) => v[k] !== null);
  if (!keys.length) return "{}";
  const key = (k) => (/^[A-Za-z_][A-Za-z0-9_]*$/.test(k) && !LUA_KW.has(k) ? k : "[" + JSON.stringify(k) + "]");
  return "{\n" + keys.map((k) => pad + key(k) + " = " + toLua(v[k], pad)).join(",\n") + "\n" + ind + "}";
}
const LUA_KW = new Set("and break do else elseif end false for function goto if in local nil not or repeat return then true until while".split(" "));

function copyText(text, what) {
  navigator.clipboard.writeText(text).then(() => toast("Copied " + what), () => toast("Could not copy", "err"));
}

function footFor(kind) {
  $("drawerSave").classList.toggle("hidden", kind === "settings");
  $("drawerDelete").classList.toggle("hidden", kind === "settings");
  $("drawerExtra").classList.toggle("hidden", kind === "settings");
  $("jsonState").textContent = "";
}

function openDocEditor(doc, draft) {
  const coll = S.route.name;
  const isNew = !doc;
  footFor("doc");
  const initial = pretty(doc || draft || { name: "" });
  $("drawerKicker").textContent = isNew ? "New document in " + coll : coll;
  $("drawerTitle").textContent = isNew ? "New document" : doc._id;
  $("copyId").classList.toggle("hidden", isNew);
  const { wrap, ta } = codeEditor(initial);
  const body = $("drawerBody");
  body.replaceChildren(wrap);
  if (isNew) body.append(h(`<div class="meta"><span>Leave out <code>_id</code> to get a generated one.</span></div>`));
  else {
    const tools = h(`<div class="tools"></div>`);
    tools.append(
      btn("Duplicate", "dup", "ghost", () => { const c = parseJSON(ta.value); delete c._id; openDocEditor(null, c); }, "Open a copy as a new document"),
      btn("Copy JSON", "copy", "ghost", () => copyText(ta.value, "JSON")),
      btn("Copy as Lua", "copy", "ghost", () => { try { copyText(toLua(parseJSON(ta.value)), "as Lua table"); } catch { toast("Fix the JSON first.", "err"); } }, "A Lua table you can paste into a FiveM script"),
    );
    body.prepend(tools);
  }
  const state = $("jsonState");
  const check = () => {
    try {
      const v = parseJSON(ta.value);
      if (typeof v !== "object" || v === null || Array.isArray(v)) throw new Error("must be a JSON object");
      state.className = "json-state ok"; state.textContent = "Valid JSON"; wrap.classList.remove("err"); return v;
    } catch (e) {
      state.className = "json-state bad"; state.innerHTML = svg("alert") + esc(e.message.replace(/^JSON\.parse: /, "")); wrap.classList.add("err"); return null;
    }
  };
  ta.addEventListener("input", check); check();

  $("drawerDelete").classList.toggle("hidden", isNew);
  const extra = $("drawerExtra");
  extra.classList.remove("hidden");
  extra.textContent = "Format";
  extra.onclick = () => { const v = check(); if (v) { ta.value = pretty(v); ta.dispatchEvent(new Event("input")); } };

  const save = async () => {
    const v = check();
    if (!v) return toast("Fix the JSON first.", "err");
    try {
      let id = doc && doc._id;
      if (isNew) {
        ({ _id: id } = await api("POST", `/collections/${enc(coll)}/docs`, v));
        toast("Inserted " + id);
      } else {
        if (v._id !== undefined && v._id !== doc._id) return toast("_id can't be changed. Duplicate the document instead.", "err");
        await api("PUT", `/collections/${enc(coll)}/docs/${enc(id)}`, v);
        toast("Saved");
      }
      const fresh = await api("GET", `/collections/${enc(coll)}/docs/${enc(id)}`);
      await refreshNav();
      if (S.route.type === "coll" && S.route.name === coll) await runQuery();
      openDocEditor(fresh);
    } catch (e) { toast(e.message, "err"); }
  };
  const del = async () => {
    const ok = !S.prefs.confirmDelete || await modal({ title: "Delete document?", text: `<code>${esc(doc._id)}</code> will be permanently deleted.`, ok: "Delete", danger: true });
    if (!ok) return;
    try {
      await api("DELETE", `/collections/${enc(coll)}/docs/${enc(doc._id)}`);
      toast("Deleted " + doc._id);
      await closeDrawer(true); await refreshNav(); runQuery();
    } catch (e) { toast(e.message, "err"); }
  };
  $("drawerSave").onclick = save;
  $("drawerDelete").onclick = del;
  openDrawer({ kind: "doc", id: isNew ? null : doc._id, save, dirty: () => ta.value !== initial });
  setTimeout(() => ta.focus(), 200);
}

// ---------- drawer: key-value ---------------------------------------------------------
async function openKvEditor(key) {
  const bucket = S.route.name;
  const isNew = key === null;
  let value = "", expiresAt = 0;
  footFor("kv");
  if (!isNew) {
    try { ({ value, expires_at: expiresAt = 0 } = await api("GET", `/kv/${enc(bucket)}/${enc(key)}`)); }
    catch (e) { toast(e.message, "err"); return loadKeys(); }
  }
  $("drawerKicker").textContent = isNew ? "New key in " + bucket : bucket;
  $("drawerTitle").textContent = isNew ? "New key" : key;
  $("copyId").classList.toggle("hidden", isNew);
  const form = h(`<div class="kv-form">
      <label>Key <input id="kvKey" spellcheck="false" autocomplete="off"></label>
      <label style="flex:1;min-height:0">Value</label>
      <div class="row"><label>Expires after <input id="kvTtl" type="number" min="0" value="0"></label>
        <label>Unit <select id="kvUnit"><option value="1">seconds</option><option value="60">minutes</option><option value="3600">hours</option><option value="86400">days</option></select></label></div>
      <div class="meta"><span>0 means the key never expires. Saving again resets the timer.</span></div>
    </div>`);
  const { wrap, ta } = codeEditor(value);
  form.children[1].append(wrap);
  if (expiresAt) {
    const left = Math.max(0, Math.round((expiresAt - Date.now()) / 1000));
    const at = new Date(expiresAt);
    const box = h(`<div class="expiry">Expires in <b>${fmtUptime(left)}</b><span class="muted">at ${at.toLocaleString()}</span></div>`);
    form.insertBefore(box, form.children[2]);
    // Prefill so saving keeps roughly the same expiry.
    const [n, unit] = left >= 86400 && left % 86400 === 0 ? [left / 86400, 86400] : left >= 3600 ? [Math.round(left / 60), 60] : [left, 1];
    setTimeout(() => { $("kvTtl").value = n; $("kvUnit").value = String(unit); }, 0);
  }
  $("drawerBody").replaceChildren(form);
  const keyInp = $("kvKey");
  keyInp.value = isNew ? "" : key;
  keyInp.disabled = !isNew;
  const state = $("jsonState");
  const looksJson = () => { const t = ta.value.trim(); if (!/^[[{]/.test(t)) { state.className = "json-state"; state.textContent = `${ta.value.length} characters`; return; }
    try { JSON.parse(t); state.className = "json-state ok"; state.textContent = "Valid JSON"; } catch { state.className = "json-state bad"; state.innerHTML = svg("alert") + "Looks like JSON but isn't valid"; } };
  ta.addEventListener("input", looksJson); looksJson();
  $("drawerDelete").classList.toggle("hidden", isNew);
  const extra = $("drawerExtra");
  extra.classList.remove("hidden");
  extra.textContent = "Format JSON";
  extra.onclick = () => { try { ta.value = toJSON(parseJSON(ta.value), S.prefs.indent); ta.dispatchEvent(new Event("input")); } catch { toast("The value is not JSON.", "err"); } };

  const save = async () => {
    const k = keyInp.value;
    if (!k) return toast("Enter a key.", "err");
    const ttl = Math.max(0, Number($("kvTtl").value) || 0) * Number($("kvUnit").value);
    try {
      if (isNew) {
        const existing = await api("GET", `/kv/${enc(bucket)}/${enc(k)}`).then(() => true, () => false);
        if (existing && !(await modal({ title: "Overwrite key?", text: `<code>${esc(k)}</code> already exists in ${esc(bucket)}.`, ok: "Overwrite", danger: true }))) return;
      }
      await api("PUT", `/kv/${enc(bucket)}/${enc(k)}`, { value: ta.value, ttl_seconds: ttl });
      toast("Saved " + k);
      await refreshNav();
      if (S.route.type === "bucket" && S.route.name === bucket) await loadKeys();
      openKvEditor(k);
    } catch (e) { toast(e.message, "err"); }
  };
  const del = async () => {
    const ok = !S.prefs.confirmDelete || await modal({ title: "Delete key?", text: `<code>${esc(key)}</code> will be permanently deleted.`, ok: "Delete", danger: true });
    if (!ok) return;
    try {
      await api("DELETE", `/kv/${enc(bucket)}/${enc(key)}`);
      toast("Deleted " + key);
      await closeDrawer(true); await refreshNav(); loadKeys();
    } catch (e) { toast(e.message, "err"); }
  };
  $("drawerSave").onclick = save;
  $("drawerDelete").onclick = del;
  openDrawer({ kind: "kv", key: isNew ? null : key, save, dirty: () => ta.value !== value || (isNew && keyInp.value !== "") });
  setTimeout(() => (isNew ? keyInp : ta).focus(), 200);
}

// ---------- settings page ------------------------------------------------------------
function openSettings() { go({ type: "settings" }); }
$("openSettings").onclick = openSettings;

let savedFlash;
function setPref(key, value) {
  S.prefs[key] = value;
  applyPrefs();
  savePrefs();
  const f = $("savedFlash");
  if (f) { f.textContent = "Saved"; f.classList.add("on"); clearTimeout(savedFlash); savedFlash = setTimeout(() => f.classList.remove("on"), 1200); }
}

// One row of the settings table: label and help on the left, control on the right.
function optRow(label, help, control) {
  const row = h(`<div class="opt"><div class="opt-text"><div class="opt-label"></div><div class="opt-help"></div></div><div class="opt-ctl"></div></div>`);
  row.querySelector(".opt-label").textContent = label;
  row.querySelector(".opt-help").textContent = help;
  row.querySelector(".opt-ctl").append(control);
  return row;
}
function segCtl(key, options) {
  const el = h(`<div class="seg"></div>`);
  for (const [val, text] of options) {
    const b = h(`<button type="button"></button>`);
    b.textContent = text;
    b.classList.toggle("on", String(S.prefs[key]) === String(val));
    b.onclick = () => { setPref(key, val); el.querySelectorAll("button").forEach((x) => x.classList.toggle("on", x === b)); };
    el.append(b);
  }
  return el;
}
function selectCtl(key, options) {
  const el = h(`<select></select>`);
  for (const [val, text] of options) {
    const o = h(`<option></option>`); o.value = String(val); o.textContent = text;
    o.selected = String(S.prefs[key]) === String(val); el.append(o);
  }
  el.onchange = () => { const raw = el.value; const num = Number(raw); setPref(key, raw !== "" && !isNaN(num) && typeof DEFAULTS[key] === "number" ? num : raw); };
  return el;
}
function toggleCtl(key) {
  const el = h(`<label class="switch"><input type="checkbox"><span></span></label>`);
  const inp = el.querySelector("input");
  inp.checked = !!S.prefs[key];
  inp.onchange = () => setPref(key, inp.checked);
  return el;
}

function renderSettings() {
  setHeader(`<span>Settings</span><span class="tag saved-flash" id="savedFlash"></span>`, [
    btn("Reset to defaults", "", "ghost", resetPrefs),
  ]);
  const v = $("view");
  v.innerHTML = `<div class="settings-page">
    <nav class="settings-nav" id="setNav"></nav>
    <div class="settings-body" id="setBody"></div>
  </div>`;
  const body = $("setBody"), nav = $("setNav");
  const section = (id, title, intro) => {
    const sec = h(`<section class="set-sec" id="sec-${id}"><h2></h2><p class="set-intro"></p></section>`);
    sec.querySelector("h2").textContent = title;
    sec.querySelector(".set-intro").textContent = intro;
    body.append(sec);
    const a = h(`<a href="#"></a>`); a.textContent = title;
    a.onclick = (e) => { e.preventDefault(); sec.scrollIntoView({ behavior: "smooth", block: "start" }); };
    nav.append(a);
    return sec;
  };

  const look = section("look", "Appearance", "How DuoDB looks on this computer.");
  look.append(
    optRow("Theme", S.web ? "Follow system switches between light and dark with your computer." : "Follow Windows switches between light and dark with your system.", segCtl("theme", [["system", S.web ? "Follow system" : "Follow Windows"], ["light", "Light"], ["dark", "Dark"]])),
    optRow("Density", "Compact fits more rows on screen.", segCtl("density", [["comfortable", "Comfortable"], ["compact", "Compact"]])),
    optRow("Text size", "Size of text across the app.", selectCtl("fontSize", [[13, "Small (13)"], [14, "Normal (14)"], [15, "Large (15)"], [16, "Larger (16)"]])),
    optRow("Editor text size", "Size of text in the JSON editor and JSON view.", selectCtl("editorFontSize", [[12, "12"], [13, "13"], [14, "14"], [15, "15"], [16, "16"]])),
  );

  const data = section("data", "Data display", "How documents are shown in tables.");
  data.append(
    optRow("Rows per page", "Used when you open a collection.", selectCtl("pageSize", [[25, "25"], [50, "50"], [100, "100"], [250, "250"], [500, "500"]])),
    optRow("Default view", "Table or JSON when you open a collection.", segCtl("defaultView", [["table", "Table"], ["json", "JSON"]])),
    optRow("Columns in tables", "Most fields shown as columns. The rest are in the editor.", selectCtl("maxColumns", [[6, "6"], [8, "8"], [12, "12"], [20, "20"], [50, "All (up to 50)"]])),
    optRow("Number format", "Display only. Stored values never change.", segCtl("numberFormat", [["plain", "1234567"], ["en", "1,234,567"], ["nl", "1.234.567"]])),
    optRow("Show timestamps as dates", "Numbers in fields like created_at or last_seen are shown as a date and time.", toggleCtl("showDates")),
  );

  const edit = section("edit", "Editing", "How the editor writes JSON and how careful it is.");
  edit.append(
    optRow("Indent", "Spaces per level in the JSON editor.", segCtl("indent", [[2, "2 spaces"], [4, "4 spaces"]])),
    optRow("Sort fields A to Z", "Order fields alphabetically when a document opens in the editor.", toggleCtl("sortKeys")),
    optRow("Ask before deleting", "Confirm before deleting a document or key. Dropping a collection always asks.", toggleCtl("confirmDelete")),
  );

  const beh = section("behaviour", "Behaviour", "What DuoDB does on its own.");
  beh.append(
    optRow("Start on", "Which page opens when DuoDB starts.", segCtl("startPage", [["overview", "Overview"], ["last", "Last page I had open"]])),
    optRow("Refresh counts", "How often the sidebar and overview update.", selectCtl("autoRefresh", [[0, "Off"], [5, "Every 5 seconds"], [15, "Every 15 seconds"], [60, "Every minute"]])),
  );

  const conns = S.web ? h(`<section></section>`) : section("connections", "Connections", "Servers you use often, with their token. Click one on the connect screen to connect straight away.");
  const list = h(`<div class="profiles" id="profileList"></div>`);
  const addForm = h(`<form class="profile-add">
      <input id="pName" placeholder="Name, e.g. Live server" autocomplete="off">
      <input id="pHost" placeholder="http://127.0.0.1:8090" autocomplete="off" spellcheck="false">
      <input id="pToken" type="password" placeholder="Token (empty = current one)" autocomplete="off">
      <button class="btn primary" type="submit">Save connection</button>
    </form>`);
  addForm.querySelector("#pHost").value = S.host;
  addForm.onsubmit = async (e) => {
    e.preventDefault();
    const body = { name: $("pName").value.trim(), host: $("pHost").value.trim() };
    if ($("pToken").value) body.token = $("pToken").value;
    if (!body.name) return toast("Give the connection a name.", "err");
    try { await call("POST", "api/profiles", body); toast("Saved " + body.name); $("pName").value = ""; $("pToken").value = ""; loadProfileList(); }
    catch (er) { toast(er.message, "err"); }
  };
  conns.append(list, addForm);
  if (!S.web) loadProfileList();

  const queries = section("queries", "Queries", "Recent and saved filters, kept per collection.");
  const nSaved = Object.values(S.prefs.saved).reduce((a, l) => a + l.length, 0);
  const nHist = Object.values(S.prefs.history).reduce((a, l) => a + l.length, 0);
  queries.append(
    optRow("Recent queries", `${fmtNum(nHist)} remembered.`, btn("Clear", "", "", () => { S.prefs.history = {}; setPref("history", {}); renderSettings(); })),
    optRow("Saved queries", `${fmtNum(nSaved)} saved.`, btn("Delete all", "", "danger-ghost", async () => {
      if (await modal({ title: "Delete all saved queries?", ok: "Delete", danger: true })) { setPref("saved", {}); renderSettings(); }
    })),
  );

  const store = section("storage", "Where settings are saved", S.web
    ? "In this browser. Another browser or computer has its own settings."
    : "Settings belong to your Windows user. Other users on this PC have their own.");
  const path = h(`<div class="path mono"></div>`); path.textContent = S.web ? "Browser storage (localStorage)" : S.settingsPath || "Unknown";
  const tools = h(`<div class="row-btns"></div>`);
  tools.append(
    ...(S.web ? [] : [btn("Copy path", "copy", "", () => copyText(S.settingsPath, "path"))]),
    btn("Export settings", "download", "", exportPrefs),
    btn("Import settings", "upload", "", importPrefs),
  );
  store.append(path, tools);

  const keys = section("keys", "Keyboard", "Shortcuts that work everywhere.");
  keys.append(h(`<table class="kbd-table"><tbody>
    <tr><td><kbd>Ctrl+K</kbd></td><td>Jump to a collection, bucket or action</td></tr>
    <tr><td><kbd>Ctrl+Enter</kbd></td><td>Run the filter</td></tr>
    <tr><td><kbd>Ctrl+S</kbd></td><td>Save the open document or key</td></tr>
    <tr><td><kbd>Ctrl+R</kbd></td><td>Refresh</td></tr>
    <tr><td><kbd>Esc</kbd></td><td>Close the panel or dialog</td></tr></tbody></table>`));
}

async function loadProfileList() {
  const list = $("profileList"); if (!list) return;
  try {
    const { profiles } = await call("GET", "api/profiles");
    list.replaceChildren();
    if (!profiles.length) { list.append(h(`<div class="muted small" style="padding:10px 0">No saved connections yet.</div>`)); return; }
    for (const p of profiles) {
      const row = h(`<div class="profile-row"><div><b></b><div class="mono small muted"></div></div><span class="small muted"></span></div>`);
      row.querySelector("b").textContent = p.name;
      row.querySelector(".mono").textContent = p.host + (p.hasToken ? "  · token saved" : "");
      row.querySelector("span.small").textContent = p.active ? "Connected now" : "";
      if (!p.active) row.append(btn("Connect", "", "", () => connectProfile(p.name)));
      row.append(btn("Remove", "", "danger-ghost", async () => { await call("DELETE", "api/profiles/" + enc(p.name)); loadProfileList(); }));
      list.append(row);
    }
  } catch (e) { list.textContent = e.message; }
}

async function resetPrefs() {
  if (!(await modal({ title: "Reset settings?", text: "All options go back to their defaults. Saved queries, recent queries and saved connections are kept.", ok: "Reset" }))) return;
  const keep = { history: S.prefs.history, saved: S.prefs.saved, sqlText: S.prefs.sqlText, sqlHistory: S.prefs.sqlHistory };
  S.prefs = { ...structuredClone(DEFAULTS), ...keep };
  applyPrefs(); savePrefs(); renderSettings();
  toast("Settings reset");
}
function exportPrefs() {
  const { lastRoute, ...rest } = S.prefs;
  download("duodb-settings.json", new Blob([JSON.stringify(rest, null, 2)], { type: "application/json" }));
}
function importPrefs() {
  const f = $("importFile");
  f.value = "";
  f.onchange = async () => {
    try {
      const data = JSON.parse(await f.files[0].text());
      if (!data || typeof data !== "object" || Array.isArray(data)) throw new Error("not a settings file");
      for (const k of Object.keys(DEFAULTS)) if (k in data && k !== "lastRoute") S.prefs[k] = data[k];
      applyPrefs(); savePrefs(); renderSettings();
      toast("Settings imported");
    } catch (e) { toast("Could not import: " + e.message, "err"); }
  };
  f.click();
}

// ---------- command palette ---------------------------------------------------------------
let palItems = [], palIndex = 0;
function openPalette() {
  if ($("app").classList.contains("hidden")) return;
  $("palette").classList.remove("hidden");
  const inp = $("paletteInput");
  inp.value = ""; renderPalette();
  setTimeout(() => inp.focus(), 20);
}
function closePalette() { $("palette").classList.add("hidden"); }
function paletteSource() {
  const st = S.stats || { collections: [], buckets: [] };
  return [
    { label: "Overview", kind: "Page", run: () => go({ type: "overview" }) },
    { label: "SQL", kind: "Page", run: () => go({ type: "sql" }) },
    ...st.collections.map((c) => ({ label: c.name, kind: `Collection · ${fmtNum(c.count)}`, run: () => go({ type: "coll", name: c.name }) })),
    ...st.buckets.map((b) => ({ label: b.name, kind: `Bucket · ${fmtNum(b.keys)}`, run: () => go({ type: "bucket", name: b.name }) })),
    { label: "New collection", kind: "Action", run: () => $("addColl").click() },
    { label: "New bucket", kind: "Action", run: () => $("addBucket").click() },
    { label: "Download backup", kind: "Action", run: downloadBackup },
    { label: "Restore backup", kind: "Action", run: restoreBackup },
    { label: "Settings", kind: "Action", run: openSettings },
    ...(S.canImport ? [{ label: "Import from MySQL, MariaDB, PostgreSQL or MongoDB", kind: "Page", run: () => go({ type: "import" }) }] : []),
    S.web ? { label: "Log out", kind: "Action", run: logout } : { label: "Change server", kind: "Action", run: () => showConnect() },
  ];
}
function renderPalette() {
  const q = $("paletteInput").value.trim().toLowerCase();
  const score = (l) => { l = l.toLowerCase(); if (!q) return 1; if (l.startsWith(q)) return 3; if (l.includes(q)) return 2; let i = 0; for (const ch of l) if (ch === q[i]) i++; return i === q.length ? 1 : 0; };
  palItems = paletteSource().map((it) => ({ ...it, s: score(it.label) })).filter((it) => it.s > 0).sort((a, b) => b.s - a.s).slice(0, 40);
  palIndex = Math.min(palIndex, Math.max(0, palItems.length - 1));
  const list = $("paletteList");
  list.replaceChildren();
  if (!palItems.length) list.append(h(`<div class="menu"><div class="none">Nothing matches.</div></div>`).firstChild);
  palItems.forEach((it, i) => {
    const el = h(`<div class="palette-item${i === palIndex ? " hi" : ""}"><span></span><span class="k"></span></div>`);
    el.children[0].textContent = it.label; el.children[1].textContent = it.kind;
    el.onmouseenter = () => { palIndex = i; list.querySelectorAll(".palette-item").forEach((x, j) => x.classList.toggle("hi", j === i)); };
    el.onclick = () => { closePalette(); it.run(); };
    list.append(el);
  });
}
$("paletteInput").addEventListener("input", () => { palIndex = 0; renderPalette(); });
$("paletteInput").addEventListener("keydown", (e) => {
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    palIndex = (palIndex + (e.key === "ArrowDown" ? 1 : -1) + palItems.length) % Math.max(1, palItems.length);
    renderPalette();
    $("paletteList").querySelector(".hi")?.scrollIntoView({ block: "nearest" });
  }
  if (e.key === "Enter" && palItems[palIndex]) { e.preventDefault(); closePalette(); palItems[palIndex].run(); }
});
$("palette").addEventListener("click", (e) => { if (e.target.id === "palette") closePalette(); });
$("openPalette").onclick = openPalette;

// ---------- keyboard -------------------------------------------------------------------
document.addEventListener("keydown", (e) => {
  const mod = e.ctrlKey || e.metaKey;
  if (mod && e.key.toLowerCase() === "k") { e.preventDefault(); return $("palette").classList.contains("hidden") ? openPalette() : closePalette(); }
  if (e.key === "Escape") {
    if (!$("palette").classList.contains("hidden")) return closePalette();
    if (!$("menu").classList.contains("hidden")) return hideMenu();
    if (!$("modal").classList.contains("hidden")) return modal.cancel && modal.cancel();
    if (S.drawer) return closeDrawer();
  }
  if (mod && e.key.toLowerCase() === "s" && S.drawer) { e.preventDefault(); S.drawer.save(); }
  if (mod && e.key === "Enter" && S.route.type === "coll" && !S.drawer) { e.preventDefault(); $("qForm")?.requestSubmit(); }
  if (mod && e.key === "Enter" && S.route.type === "sql" && !S.drawer) { e.preventDefault(); runSQL(); }
  if (mod && e.key.toLowerCase() === "r") { e.preventDefault(); refreshNav().then(render).catch((er) => toast(er.message, "err")); }
});

// Keep counts fresh and notice when the server goes away.
let refreshTimer;
function scheduleRefresh() {
  clearInterval(refreshTimer);
  const sec = Number(S.prefs.autoRefresh) || 0;
  if (!sec) return;
  refreshTimer = setInterval(async () => {
    if ($("app").classList.contains("hidden") || document.hidden) return;
    try {
      await refreshNav();
      if (S.route.type === "overview" && !S.drawer && $("modal").classList.contains("hidden")) renderOverview();
    } catch { /* setOnline(false) already shown */ }
  }, sec * 1000);
}

// ---------- SQL ---------------------------------------------------------------
// Runs SQL through POST /v1/sql. Tables are collections, so the results are
// the same data the Collections pages show.
const SQLS = { results: null, error: "", ms: 0, running: false };
function renderSQL() {
  setHeader(`<span>SQL</span><span class="tag">MySQL-compatible</span>`, [
    btn("Recent", "history", "ghost", (e) => showSQLHistory(e.currentTarget), "Recent queries"),
    btn("Run", "play", "primary", () => runSQL(), "Run (Ctrl+Enter)"),
  ]);
  const v = $("view");
  v.innerHTML = `<div class="sql-page">
    <div class="sql-editor" id="sqlEditor"></div>
    <div class="sql-status muted small" id="sqlStatus"></div>
    <div class="sql-results" id="sqlResults"></div>
  </div>`;
  const ed = codeEditor(S.prefs.sqlText || "SELECT * FROM users LIMIT 50;");
  ed.ta.id = "sqlText";
  ed.ta.placeholder = "SELECT identifier, job FROM users WHERE job = 'police' ORDER BY job_grade DESC";
  ed.ta.addEventListener("input", () => { S.prefs.sqlText = ed.ta.value; savePrefs(); });
  $("sqlEditor").append(ed.wrap);
  renderSQLResults();
  ed.ta.focus();
}
// The statement under the cursor when nothing is selected, else the selection.
// With more than one statement and no selection, all of them run.
function sqlToRun() {
  const ta = $("sqlText");
  if (!ta) return "";
  const sel = ta.value.slice(ta.selectionStart, ta.selectionEnd).trim();
  return sel || ta.value.trim();
}
async function runSQL() {
  const q = sqlToRun();
  if (!q || SQLS.running) return;
  SQLS.running = true; SQLS.error = "";
  $("sqlStatus").innerHTML = svg("loader", "spin") + " Running…";
  const t0 = performance.now();
  try {
    const r = await api("POST", "/sql", { query: q });
    SQLS.results = r.results;
  } catch (e) {
    SQLS.results = null;
    SQLS.error = e.status === 404 ? "This server has no SQL yet. Update duodb-server to v0.3.1 or newer." : e.message;
  } finally {
    SQLS.running = false;
    SQLS.ms = Math.round(performance.now() - t0);
  }
  const hist = (S.prefs.sqlHistory ||= []);
  const i = hist.indexOf(q);
  if (i >= 0) hist.splice(i, 1);
  hist.unshift(q);
  hist.length = Math.min(hist.length, 30);
  savePrefs();
  renderSQLResults();
  if (!SQLS.error && /^\s*(create|drop|alter|truncate|rename|insert|replace|delete)\b/im.test(q)) refreshNav().catch(() => {});
}
function renderSQLResults() {
  const box = $("sqlResults"), st = $("sqlStatus");
  if (!box) return;
  box.replaceChildren();
  if (SQLS.error) {
    st.textContent = "";
    const e = h(`<div class="form-error"></div>`);
    e.textContent = SQLS.error;
    box.append(e);
    return;
  }
  if (!SQLS.results) {
    st.textContent = "Ctrl+Enter runs the query. Select part of the text to run only that.";
    box.append(emptyState("table", "Run a query", "Tables are your collections: SELECT * FROM users works on the users collection."));
    return;
  }
  st.textContent = `${SQLS.results.length === 1 ? "1 statement" : SQLS.results.length + " statements"} in ${SQLS.ms} ms`;
  for (const res of SQLS.results) {
    const card = h(`<div class="sql-result card"></div>`);
    if (!res.columns) {
      let msg = `${fmtNum(res.affected)} ${res.affected === 1 ? "row" : "rows"} affected`;
      if (res.insert_id) msg += ` · insert id ${isBig(res.insert_id) ? bigDigits(res.insert_id) : res.insert_id}`;
      if (res.info) msg += ` · ${res.info}`;
      const p = h(`<div class="sql-ok"></div>`);
      p.textContent = msg;
      card.append(p);
      box.append(card);
      continue;
    }
    const rows = res.rows || [];
    const t = h(`<table><thead><tr>${res.columns.map((c) => `<th title="${esc(c.type)}">${esc(c.name)}</th>`).join("")}</tr></thead><tbody></tbody></table>`);
    const tb = t.querySelector("tbody");
    for (const row of rows.slice(0, 2000)) {
      const tr = h(`<tr>${row.map((v, i) => `<td title="${esc(v === null ? "NULL" : isBig(v) ? bigDigits(v) : String(v))}">${v === null ? `<span class="v-null">NULL</span>` : cell(v, res.columns[i].name)}</td>`).join("")}</tr>`);
      tr.onclick = () => copyText(row.map((v) => (v === null ? "NULL" : isBig(v) ? bigDigits(v) : String(v))).join("\t"), "row");
      tb.append(tr);
    }
    const wrap = h(`<div class="table-wrap"></div>`);
    wrap.append(t);
    const foot = h(`<div class="pager"></div>`);
    foot.textContent = `${fmtNum(rows.length)} ${rows.length === 1 ? "row" : "rows"}${rows.length > 2000 ? ", first 2,000 shown" : ""} · click a row to copy it`;
    card.append(wrap, foot);
    box.append(card);
  }
}
function showSQLHistory(anchor) {
  const hist = S.prefs.sqlHistory || [];
  if (!hist.length) return toast("No recent queries yet");
  showMenu(anchor, (m) => {
    m.append(h(`<h5>Recent</h5>`));
    for (const q of hist) {
      const it = h(`<div class="menu-item">${svg("history")}<span class="q"></span></div>`);
      it.querySelector(".q").textContent = q.length > 90 ? q.slice(0, 90) + "…" : q;
      it.onclick = () => {
        hideMenu();
        const ta = $("sqlText");
        ta.value = q; ta.dispatchEvent(new Event("input")); ta.focus();
      };
      m.append(it);
    }
  });
}

// ---------- import ------------------------------------------------------------
// Copy a whole MySQL/MariaDB, PostgreSQL or MongoDB database into DuoDB. The
// server does the work; this page picks the source and shows live progress.
const SOURCES = {
  mysql: { label: "MariaDB / MySQL", scheme: "mysql", port: 3306, user: "root", db: "es_extended" },
  postgres: { label: "PostgreSQL", scheme: "postgres", port: 5432, user: "postgres", db: "postgres" },
  mongodb: { label: "MongoDB", scheme: "mongodb", port: 27017, user: "", db: "" },
  url: { label: "URL" },
};
function impState() {
  if (!S.imp) {
    const last = S.prefs.importLast || {};
    const kind = SOURCES[last.kind] ? last.kind : "mysql";
    S.imp = {
      kind, host: last.host || "127.0.0.1", port: last.port || SOURCES[kind].port || "",
      user: last.user ?? SOURCES[kind].user ?? "", pass: "", db: last.db ?? SOURCES[kind].db ?? "", url: "",
      info: null, picked: new Set(), prefix: "", replace: false, parseJSON: true,
      running: null, progress: {}, result: null,
    };
  }
  return S.imp;
}
function impURL(hidePass) {
  const I = impState();
  if (I.kind === "url") return I.url.trim();
  const src = SOURCES[I.kind];
  let auth = "";
  if (I.user) auth = encodeURIComponent(I.user) + (I.pass ? ":" + (hidePass ? "•••••" : encodeURIComponent(I.pass)) : "") + "@";
  const port = I.port ? ":" + I.port : "";
  const q = I.kind === "mongodb" && I.user ? "?authSource=admin" : "";
  return `${src.scheme}://${auth}${I.host.trim()}${port}/${encodeURIComponent(I.db.trim())}${q}`;
}

function renderImport() {
  const I = impState();
  setHeader(`<span>Import</span><span class="tag">from another database</span>`);
  const v = $("view");
  v.innerHTML = `<div class="imp">
    <section class="imp-step" id="impStep1">
      <div class="imp-no">1</div>
      <div class="imp-body">
        <h2>Source</h2>
        <p class="muted">Where the data is now. Every table becomes a collection, every row a document, and the primary key becomes its <code>_id</code>.</p>
        <div class="seg" id="impKind"></div>
        <div class="imp-fields" id="impFields"></div>
        <div class="imp-url mono small" id="impPreview"></div>
        <p class="muted small" id="impWhere"></p>
        <div class="row-btns"><button class="btn primary" id="impInspect">${svg("search")}Find tables</button></div>
        <div id="impErr" class="form-error hidden"></div>
      </div>
    </section>
    <section class="imp-step" id="impStep2"><div class="imp-no">2</div><div class="imp-body" id="impTables"></div></section>
    <section class="imp-step" id="impStep3"><div class="imp-no">3</div><div class="imp-body" id="impRun"></div></section>
  </div>`;
  $("impWhere").textContent = S.web
    ? "The DuoDB server connects to this address, so 127.0.0.1 means the machine DuoDB runs on."
    : "The DuoDB server connects to this address, so 127.0.0.1 means the machine duodb-server.exe runs on.";
  const seg = $("impKind");
  for (const [k, src] of Object.entries(SOURCES)) {
    const b = h(`<button type="button"></button>`);
    b.textContent = src.label;
    b.classList.toggle("on", I.kind === k);
    b.onclick = () => {
      if (I.running) return;
      const was = SOURCES[I.kind];
      if (k !== "url") {
        if (!I.port || Number(I.port) === was.port) I.port = SOURCES[k].port;
        if (I.user === (was.user ?? "")) I.user = SOURCES[k].user;
        if (I.db === (was.db ?? "")) I.db = SOURCES[k].db;
      } else if (!I.url && I.kind !== "url") I.url = impURL(false);
      I.kind = k; I.info = null;
      renderImport();
    };
    seg.append(b);
  }
  const fields = $("impFields");
  const field = (key, label, attrs = "") => {
    const l = h(`<label>${esc(label)}<input ${attrs} spellcheck="false" autocomplete="off"></label>`);
    const inp = l.querySelector("input");
    inp.value = I[key] ?? "";
    inp.oninput = () => { I[key] = inp.value; I.info = null; $("impPreview").textContent = impURL(true); renderImpTables(); };
    inp.onkeydown = (e) => { if (e.key === "Enter") { e.preventDefault(); inspectSource(); } };
    fields.append(l);
    return inp;
  };
  if (I.kind === "url") {
    fields.classList.add("one");
    field("url", "Connection URL", `placeholder="mysql://user:pass@127.0.0.1:3306/es_extended"`);
  } else {
    field("host", "Host", `placeholder="127.0.0.1"`);
    field("port", "Port", `inputmode="numeric"`);
    field("user", "User", I.kind === "mongodb" ? `placeholder="Empty if there is no login"` : "");
    field("pass", "Password", `type="password"`);
    field("db", "Database", I.kind === "mysql" ? `placeholder="es_extended"` : "");
  }
  $("impPreview").textContent = impURL(true);
  $("impInspect").onclick = inspectSource;
  renderImpTables();
  renderImpRun();
}

async function inspectSource() {
  const I = impState();
  if (I.running) return;
  const b = $("impInspect"), err = $("impErr");
  err.classList.add("hidden");
  if (I.kind !== "url" && !I.db.trim()) { err.textContent = "Fill in the database name."; err.classList.remove("hidden"); return; }
  b.disabled = true; b.innerHTML = svg("loader", "spin") + " Connecting…";
  try {
    I.info = await api("POST", "/import/inspect", { source: impURL(false), prefix: I.prefix });
    I.picked = new Set(I.info.tables.map((t) => t.name));
    I.result = null; I.progress = {};
    if (I.kind !== "url") { S.prefs.importLast = { kind: I.kind, host: I.host, port: I.port, user: I.user, db: I.db }; savePrefs(); }
  } catch (e) {
    I.info = null;
    err.textContent = e.message; err.classList.remove("hidden");
  } finally {
    b.disabled = false; b.innerHTML = svg("search") + "Find tables";
  }
  renderImpTables(); renderImpRun();
  if (I.info) $("impStep2").scrollIntoView({ behavior: "smooth", block: "start" });
}

function impCollName(t) {
  return (impState().prefix + t).replace(/\./g, "_");
}
function renderImpTables() {
  const I = impState(), box = $("impTables");
  if (!box) return;
  $("impStep2").classList.toggle("off", !I.info);
  if (!I.info) {
    box.innerHTML = `<h2>Tables</h2><p class="muted">Find the tables first.</p>`;
    return;
  }
  const existing = new Set((S.stats?.collections || []).map((c) => c.name));
  const total = I.info.tables.reduce((a, t) => a + (I.picked.has(t.name) ? t.rows : 0), 0);
  box.innerHTML = `<h2>Tables <small>${esc(I.info.kind)} · ${esc(I.info.database)}</small></h2>
    <div class="imp-opts">
      <label>Put before every collection name<input id="impPrefix" placeholder="optional, e.g. esx_" spellcheck="false" autocomplete="off"></label>
      <label class="imp-check"><span class="switch"><input type="checkbox" id="impReplace"><span></span></span>Empty collections that already exist first</label>
      <label class="imp-check"><span class="switch"><input type="checkbox" id="impJSON"><span></span></span>Turn JSON text (inventory, accounts, position) into real objects</label>
    </div>
    <table class="imp-table"><thead><tr><th class="ck"><input type="checkbox" id="impAll"></th><th>Table</th><th class="num">Rows</th><th>Becomes collection</th></tr></thead><tbody></tbody></table>
    <div class="imp-foot"><span class="muted" id="impCount"></span><button class="btn primary" id="impGo">${svg("import")}Import</button></div>`;
  const pre = $("impPrefix"); pre.value = I.prefix;
  pre.oninput = () => { I.prefix = pre.value.trim(); box.querySelectorAll("[data-coll]").forEach((el) => { el.querySelector(".cn").textContent = impCollName(el.dataset.coll); }); markClashes(); };
  $("impReplace").checked = I.replace; $("impReplace").onchange = (e) => { I.replace = e.target.checked; markClashes(); };
  $("impJSON").checked = I.parseJSON; $("impJSON").onchange = (e) => { I.parseJSON = e.target.checked; };
  const tb = box.querySelector("tbody");
  if (!I.info.tables.length) tb.append(h(`<tr><td colspan="4" class="muted">This database has no tables.</td></tr>`));
  for (const t of I.info.tables) {
    const tr = h(`<tr data-coll="${esc(t.name)}"><td class="ck"><input type="checkbox"></td><td class="mono"></td><td class="num"></td><td><span class="mono cn"></span> <span class="tag small clash hidden"></span></td></tr>`);
    tr.children[1].textContent = t.name;
    tr.children[2].textContent = fmtNum(t.rows);
    tr.querySelector(".cn").textContent = impCollName(t.name);
    const ck = tr.querySelector("input");
    ck.checked = I.picked.has(t.name);
    ck.onchange = () => { ck.checked ? I.picked.add(t.name) : I.picked.delete(t.name); updateCount(); };
    tb.append(tr);
  }
  const all = $("impAll");
  all.onchange = () => { I.picked = new Set(all.checked ? I.info.tables.map((t) => t.name) : []); tb.querySelectorAll("input").forEach((c) => { c.checked = all.checked; }); updateCount(); };
  function markClashes() {
    tb.querySelectorAll("[data-coll]").forEach((el) => {
      const c = el.querySelector(".clash"), exists = existing.has(impCollName(el.dataset.coll));
      c.classList.toggle("hidden", !exists);
      c.textContent = I.replace ? "exists, will be emptied" : "exists, same _id is overwritten";
      c.classList.toggle("warn", exists && I.replace);
    });
  }
  function updateCount() {
    const rows = I.info.tables.reduce((a, t) => a + (I.picked.has(t.name) ? t.rows : 0), 0);
    $("impCount").textContent = `${fmtNum(I.picked.size)} of ${fmtNum(I.info.tables.length)} tables, about ${fmtNum(rows)} rows`;
    all.checked = I.picked.size === I.info.tables.length && I.picked.size > 0;
    all.indeterminate = I.picked.size > 0 && I.picked.size < I.info.tables.length;
    $("impGo").disabled = !I.picked.size || !!I.running;
  }
  markClashes(); updateCount(); void total;
  $("impGo").onclick = runImport;
}

function renderImpRun() {
  const I = impState(), box = $("impRun");
  if (!box) return;
  const rows = Object.values(I.progress);
  $("impStep3").classList.toggle("off", !rows.length && !I.result);
  if (!rows.length && !I.result) { box.innerHTML = `<h2>Copy</h2><p class="muted">Choose tables, then import.</p>`; return; }
  const done = rows.reduce((a, p) => a + p.done, 0);
  const total = Math.max(done, rows.reduce((a, p) => a + Math.max(p.total, p.done), 0), I.running?.expected || 0);
  const pct = total ? Math.min(100, (done / total) * 100) : 0;
  const state = I.running ? "Copying…" : I.result?.error ? "Stopped" : "Done";
  box.innerHTML = `<h2>Copy <small>${state}</small></h2>
    <div class="imp-big"><span class="fig-num">${fmtNum(done)}</span><span class="muted">of about ${fmtNum(total)} rows</span></div>
    <div class="imp-bar${I.result?.error ? " bad" : ""}"><span style="width:${pct.toFixed(1)}%"></span></div>
    <div id="impMsg"></div>
    <div class="imp-rows"></div>
    <div class="row-btns" id="impBtns"></div>`;
  const list = box.querySelector(".imp-rows");
  for (const p of rows) {
    const r = h(`<div class="bar-row${p.finished ? "" : " top"}"><span class="name mono"></span><div class="bar"><span style="width:${(p.total ? Math.min(100, p.done / Math.max(p.total, p.done) * 100) : p.finished ? 100 : 0).toFixed(1)}%"></span></div><span class="n">${fmtNum(p.done)}</span></div>`);
    r.querySelector(".name").textContent = p.collection;
    r.title = p.table + " → " + p.collection;
    r.onclick = () => { if (!I.running) go({ type: "coll", name: p.collection }); };
    list.append(r);
  }
  const msg = $("impMsg");
  if (I.result?.error) { msg.className = "form-error"; msg.textContent = I.result.error; }
  else if (I.result) { msg.className = "imp-ok"; msg.textContent = `Imported ${fmtNum(I.result.summary.documents)} documents into ${fmtNum(I.result.summary.tables)} collections in ${(I.result.ms / 1000).toFixed(1)} s. Click a collection to open it.`; }
  const btns = $("impBtns");
  if (I.running) btns.append(btn("Stop", "x", "danger-ghost", () => I.running.abort.abort()));
}

async function runImport() {
  const I = impState();
  if (I.running || !I.picked.size) return;
  const names = I.info.tables.filter((t) => I.picked.has(t.name));
  if (I.replace) {
    const existing = new Set((S.stats?.collections || []).map((c) => c.name));
    const hit = names.map((t) => impCollName(t.name)).filter((c) => existing.has(c));
    if (hit.length && !(await modal({ title: `Empty ${hit.length === 1 ? hit[0] : hit.length + " collections"} first?`, text: `These collections already exist and are emptied before the import: ${hit.join(", ")}. This cannot be undone. Download a backup first if you are not sure.`, ok: "Empty and import", danger: true }))) return;
  }
  I.running = { abort: new AbortController(), expected: names.reduce((a, t) => a + t.rows, 0) };
  I.progress = {}; I.result = null;
  for (const t of names) I.progress[t.name] = { table: t.name, collection: impCollName(t.name), done: 0, total: t.rows };
  renderImpTables(); renderImpRun();
  $("impStep3").scrollIntoView({ behavior: "smooth", block: "start" });
  const started = performance.now();
  let last = 0;
  const handle = (m) => {
    if (m.progress) { I.progress[m.progress.table] = m.progress; }
    if (m.done || m.error) I.result = { ...m, ms: performance.now() - started };
    if (m.done || m.error || performance.now() - last > 120) { last = performance.now(); renderImpRun(); }
  };
  try {
    const r = await fetch("server/v1/import/run", {
      method: "POST", signal: I.running.abort.signal,
      headers: { "X-DuoDB-GUI": "1", "Content-Type": "application/json" },
      body: toJSON({ source: impURL(false), tables: names.map((t) => t.name), prefix: I.prefix, replace: I.replace, parse_json_text: I.parseJSON }),
    });
    if (!r.ok) {
      let msg = r.statusText;
      try { msg = parseJSON(await r.text()).error || msg; } catch { /* not JSON */ }
      throw new Error(msg);
    }
    const reader = r.body.getReader(), dec = new TextDecoder();
    let buf = "";
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      buf += dec.decode(value, { stream: true });
      let i;
      while ((i = buf.indexOf("\n")) >= 0) {
        const line = buf.slice(0, i).trim(); buf = buf.slice(i + 1);
        if (line) handle(parseJSON(line));
      }
    }
    if (!I.result) I.result = { error: "The connection closed before the import finished.", ms: performance.now() - started };
  } catch (e) {
    I.result = { error: e.name === "AbortError" ? "Stopped. Rows copied so far are kept." : e.message, ms: performance.now() - started };
  } finally {
    I.running = null;
  }
  try { await refreshNav(); } catch { /* shown in the sidebar */ }
  if (S.route.type === "import") { renderImpTables(); renderImpRun(); }
  toast(I.result.error ? "Import stopped" : `Imported ${fmtNum(I.result.summary.documents)} documents`, I.result.error ? "err" : "ok");
}

boot();
