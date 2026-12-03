"use strict";

// The web version (the site) runs the app's server inside this page and
// talks to the tablet over WebUSB; web.js sets this up before this script.
const WEB = window.booxWeb || null;

// The secret token is in the page address after "#". It never leaves this
// computer: the address fragment isn't sent with requests.
const token = WEB ? "web" : location.hash.slice(1);

// Requests go to the local app, or to the server inside the page.
const send = WEB ? (url, opts) => WEB.fetch(url, opts) : (url, opts) => fetch(url, opts);

if (!WEB) {
  // Remember the token so the Help page's icon can link back here.
  try { if (token) localStorage.setItem("boox-debloat-token", token); } catch (_) { /* storage blocked */ }

  // A new address from the app means a new token: start fresh.
  window.addEventListener("hashchange", () => location.reload());
}

const $ = (id) => document.getElementById(id);

const state = {
  status: null,
  apps: null,      // { remove, disable, protected, google, unreviewed, googleAccount }
  keepGoogle: new Set(), // Google extras to keep when de-Googling
  pending: new Map(), // id -> action
  busy: false,
  picture: null,   // File
  choose: false,   // Debloat: the lists are open under the summary
  view: "debloat", // debloat | apps | files | tablet
  path: "/sdcard", // folder shown under Files
  userApps: null,
};

// ---------------------------------------------------------------------------
// API
// ---------------------------------------------------------------------------

async function api(path, options = {}) {
  const res = await send("/api/" + path, {
    ...options,
    headers: { "X-Token": token, ...(options.headers || {}) },
  });
  let data = {};
  try { data = await res.json(); } catch (_) { /* empty body */ }
  if (!res.ok) {
    const err = new Error(data.error || "Something went wrong (" + res.status + ").");
    err.status = res.status;
    throw err;
  }
  return data;
}

const postJSON = (path, body) =>
  api(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) });

// ---------------------------------------------------------------------------
// Small DOM helpers
// ---------------------------------------------------------------------------

function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === false || v == null) continue;
    if (k === "class") node.className = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat()) {
    if (c == null || c === false) continue;
    node.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return node;
}

function show(id, visible) { $(id).hidden = !visible; }

function flash() {
  document.body.classList.remove("flash");
  void document.body.offsetWidth; // restart the animation
  document.body.classList.add("flash");
  setTimeout(() => document.body.classList.remove("flash"), 500);
}

// ---------------------------------------------------------------------------
// Connection status
// ---------------------------------------------------------------------------

const platformToolsURL = "https://developer.android.com/tools/releases/platform-tools";

const installCommand = {
  mac: "brew install --cask android-platform-tools",
  windows: "scoop install adb",
  linux: "sudo apt install adb",
};

// The steps to turn on USB debugging on the C69 M Star.
function usbDebugSteps() {
  return el("div", {},
    el("ol", { class: "steps" },
      el("li", {}, "On the tablet, open ", el("strong", {}, "Apps"), ", tap the menu at the top right, then ", el("strong", {}, "App management"), "."),
      el("li", {}, "Turn on ", el("strong", {}, "USB Debug Mode"), "."),
      el("li", {}, "Connect the tablet with a USB cable that carries data."),
      el("li", {}, "Tap ", el("strong", {}, "Allow"), " when the tablet asks to allow USB debugging, and tick ", el("strong", {}, "Always allow from this computer"), ".")),
    x6DebugSteps());
}

// The same on the Boyue X6, which hides USB debugging under About device.
function x6DebugSteps() {
  return el("details", { class: "wifi-how" },
    el("summary", {}, "On an X6 (Boyue)"),
    el("ol", { class: "steps" },
      el("li", {}, "Open ", el("strong", {}, "Settings"), " and tap the round arrow beside the device details at the top. This opens ", el("strong", {}, "About device"), "."),
      el("li", {}, "Tap ", el("strong", {}, "Build number"), " seven times, until it says Developer options is on."),
      el("li", {}, "Open ", el("strong", {}, "Developer options"), " near the bottom of the same list and turn on ", el("strong", {}, "USB debugging"), "."),
      el("li", {}, "Connect the X6 and tap ", el("strong", {}, "OK"), " when it asks to allow USB debugging, ticking ", el("strong", {}, "Always allow from this computer"), ".")));
}

// Shown when adb is missing: download it from Google with one click, or
// install it by hand.
function adbInstallBlock(status) {
  const parts = [el("p", {}, "boox-debloat uses Android platform tools (adb) to talk to the tablet. It's a free tool from Google.")];
  if (status.canInstall) {
    const out = el("p", { class: "install-out", hidden: true });
    const btn = el("button", { type: "button", class: "button" }, "Download Android platform tools");
    btn.addEventListener("click", async () => {
      state.busy = true; // keep the page from redrawing while it downloads
      btn.disabled = true;
      btn.textContent = "Downloading…";
      out.hidden = false;
      out.classList.remove("bad");
      out.textContent = "Downloading from Google. This usually takes under a minute.";
      try {
        await postJSON("install-adb");
        out.textContent = "Installed. Looking for your tablet…";
        state.busy = false;
        await refreshStatus();
      } catch (err) {
        out.classList.add("bad");
        out.textContent = err.message;
        btn.disabled = false;
        btn.textContent = "Try again";
      } finally {
        state.busy = false;
      }
    });
    parts.push(el("div", { class: "install-row" }, btn, el("span", { class: "row-why" }, "About 10 MB. Kept in the app's own folder; no admin rights needed.")), out);
    parts.push(el("p", { class: "row-why" }, "Already have adb somewhere else? Install it with ", el("code", {}, installCommand[status.os] || installCommand.linux), " or ",
      el("a", { href: platformToolsURL, target: "_blank", rel: "noopener noreferrer" }, "download it from Google"), ", then press Refresh."));
  } else {
    parts.push(el("p", {}, "Install it with this command, then press Refresh:"), el("p", {}, el("code", {}, installCommand[status.os] || installCommand.linux)));
    parts.push(el("p", {}, "Or ", el("a", { href: platformToolsURL, target: "_blank", rel: "noopener noreferrer" }, "download Android platform tools from Google"), ", then press Refresh."));
  }
  return parts;
}

// ---------------------------------------------------------------------------
// The web version: connect over USB, or try the demo
// ---------------------------------------------------------------------------

const demoTablets = [
  ["c69", "Onyx C69 M Star"],
  ["x6", "Boyue X6"],
  ["unknown", "A tablet without a reviewed list (Android 11)"],
  ["android6", "An older tablet (Android 6)"],
];

let webError = null; // { kind, message } from the last Connect

const appLink = (text) => el("a", { href: WEB.appURL, target: "_blank", rel: "noopener noreferrer" }, text);

function demoPicker() {
  const select = el("select", { "aria-label": "Pretend tablet" },
    ...demoTablets.map(([k, label]) => el("option", { value: k, selected: k === (WEB.demo || "c69") }, label)));
  return select;
}

function webConnectBlock() {
  const tryDemo = () => {
    const pick = demoPicker();
    return el("div", { class: "install-row" },
      el("button", { type: "button", class: "text-button", onclick: () => WEB.startDemo(pick.value) }, "Try the demo"),
      pick,
      el("span", { class: "row-why" }, "A pretend tablet. Works in any browser."));
  };
  if (!WEB.usb) {
    return {
      title: "This browser can't reach USB devices.",
      body: [
        el("p", {}, "Open this page in Chrome or Edge on a computer, or in Chrome on an Android phone with a USB-OTG cable. Firefox and Safari can't talk to USB devices."),
        el("p", {}, "Or ", appLink("download the Boox Debloat app"), ", which works with any browser."),
        tryDemo(),
      ],
    };
  }
  const out = el("p", { class: "install-out bad", hidden: !webError });
  if (webError) {
    out.append(webError.message);
    if (webError.kind === "busy" || webError.kind === "driver" || (webError.kind === "cancelled" && WEB.windows)) {
      out.append(" ", appLink("Download the Boox Debloat app"), webError.kind === "busy" ? " if it keeps happening." : ", which works with any driver.");
    }
  }
  const btn = el("button", { type: "button", class: "button" }, "Connect");
  btn.addEventListener("click", async () => {
    btn.disabled = true;
    btn.textContent = "Connecting…";
    webError = null;
    try {
      await WEB.connect();
    } catch (err) {
      webError = { kind: err.kind || "other", message: err.message };
    }
    $("message").dataset.key = ""; // redraw with the result
    await refreshStatus();
  });
  return {
    title: "Plug in your tablet and press Connect.",
    body: [
      usbDebugSteps(),
      el("div", { class: "install-row" }, btn, el("span", { class: "row-why" }, "Your browser asks which device to use. Pick the tablet.")),
      out,
      el("p", { class: "row-why" }, "Nothing about your tablet leaves this browser. For Wi-Fi, Firefox or Safari, use the ", appLink("Boox Debloat app"), "."),
      tryDemo(),
    ],
  };
}

function renderMessage(status) {
  const box = $("message");
  let title, body = [];
  if (WEB && !status.demo && status.state === "none") {
    ({ title, body } = webConnectBlock());
  } else if (!token) {
    title = "This page needs to be opened from the app.";
    body = [el("p", {}, "Run boox-debloat again; it opens the right address for you.")];
  } else if (status.expired) {
    title = "This page has expired.";
    body = [el("p", {}, "Close it and run boox-debloat again. Each run opens a new address.")];
  } else if (status.stopped) {
    title = "boox-debloat isn't running.";
    body = [el("p", {}, "Run boox-debloat again to reopen the app.")];
  } else if (!status.adb) {
    title = "Install Android platform tools.";
    body = adbInstallBlock(status);
  } else if (status.state === "unauthorized") {
    title = "Allow USB debugging on the tablet.";
    body = [el("p", {}, "A prompt is waiting on the tablet's screen. Unlock it, tap Allow, and tick Always allow from this computer.")];
  } else if (status.state === "multiple") {
    title = "More than one Android device is connected.";
    body = [el("p", {}, "Unplug the others, or start the app with boox-debloat -serial <serial>.")];
  } else if (status.state === "nopermission") {
    title = "Linux needs permission to use the tablet.";
    body = [
      el("p", {}, "adb can see the tablet but isn't allowed to talk to it. Give your user USB access, then unplug and replug the tablet:"),
      el("p", {}, "Debian or Ubuntu: ", el("code", {}, "sudo apt install android-sdk-platform-tools-common"), " then ", el("code", {}, "sudo usermod -aG plugdev $USER")),
      el("p", {}, "Fedora: ", el("code", {}, "sudo dnf install android-tools")),
      el("p", {}, "Arch: ", el("code", {}, "sudo pacman -S android-udev")),
      el("p", {}, "Then log out and back in, run ", el("code", {}, "adb kill-server"), ", and press Refresh. The ", el("a", { href: "help.html#linux", target: "_blank", rel: "noopener" }, "help page"), " has more."),
    ];
  } else if (status.state === "offline") {
    title = "The tablet isn't responding.";
    body = [el("p", {}, "Unplug it, plug it back in, and unlock the screen.")];
  } else {
    title = "Plug in your tablet and turn on USB debugging.";
    body = [usbDebugSteps(), el("p", { class: "row-why" }, "This page finds the tablet by itself. Press Refresh to check now.")];
  }
  // Only redraw when the message changes, so buttons and links stay put.
  const key = title + (status.canInstall ? "1" : "") + (webError ? webError.message : "");
  if (box.dataset.key === key) return;
  box.dataset.key = key;
  box.replaceChildren(el("h2", {}, title), ...body,
    el("p", { class: "row-why" }, "Stuck? Read the ", el("a", { href: "help.html", target: "_blank", rel: "noopener" }, "help and FAQ"), "."));
}

// Show which build is running, so two copies can't be mixed up.
function renderVersion(status) {
  if (!status.version) return;
  const label = status.version === "dev" ? "Development build" : "Version " + status.version;
  $("appVersion").textContent = label;
  $("appVersion").hidden = false;
  document.title = status.version === "dev" ? "Boox Debloat (dev)" : `Boox Debloat ${status.version}`;
}

// The demo bar in the web version: switch pretend tablets, or leave.
if (WEB && WEB.demo) {
  const pick = demoPicker();
  pick.addEventListener("change", () => WEB.startDemo(pick.value));
  $("demo").replaceChildren("Demo: nothing is sent to a tablet. ", pick, " ",
    el("button", { type: "button", class: "text-button", onclick: () => WEB.leaveDemo() }, "Leave the demo"));
}

function renderDevice(status) {
  renderVersion(status);
  show("demo", status.demo);
  const connected = token && status.adb && status.state === "device";
  renderConnection(status, connected);
  if (!connected) {
    $("deviceName").textContent = "Boox Debloat";
    show("deviceMeta", false);
    show("views", false);
    show("banners", false);
    return;
  }
  show("views", true);
  $("deviceName").textContent = status.name || status.model || "Android tablet";
  const fw = (status.firmware.match(/(\d+\.\d+\.\d+)/) || [])[1] || status.firmware;
  const meta = $("deviceMeta");
  meta.textContent = fw ? `Firmware ${fw} · Android ${status.android}` : `Android ${status.android}`;
  meta.title = status.firmware; // full build name on hover
  show("deviceMeta", true);
  renderTabletTab(status);
}

// The Tablet tab: only what this tablet's firmware supports.
function renderTabletTab(status) {
  const f = status.features || {};
  const pic = f.sleepPicture;
  // Wireless debugging needs Android 11 or later.
  show("wifiBtn", !WEB && !status.wifi && !status.demo && parseFloat(status.android) >= 11);
  show("pictureForm", !!pic);
  $("screen").style.aspectRatio = pic ? `${pic.width} / ${pic.height}` : "3 / 4";
  $("tablet").classList.toggle("generic", !status.known);
  $("tablet").classList.toggle("can-drop", !!pic);
  show("screenHint", !!pic && !state.picture);
  if (pic) $("fitLabel").textContent = `Fit to screen (${pic.width} × ${pic.height})`;
  const note = $("noPicture");
  note.hidden = !!pic;
  note.textContent = status.known
    ? `Setting a sleep picture from here isn't supported on the ${status.name}'s firmware.`
    : "Sleep pictures are set differently on each firmware, so this tablet needs a reviewed list first.";
  show("addTablet", !status.known);
}

// The line under the tablet's name: a dot, what's happening, and Refresh.
function renderConnection(status, connected) {
  let text;
  if (connected) text = status.wifi ? "Connected over Wi-Fi" : "Connected";
  else if (status.expired || status.stopped) text = "Not connected to the app";
  else if (status.adb === false) text = "adb isn't installed";
  else if (status.state === "unauthorized") text = "Waiting for USB permission";
  else if (status.state === "multiple") text = "More than one device connected";
  else text = "No tablet connected";
  $("connText").textContent = text;
  $("conn").classList.toggle("on", !!connected);
  // Refresh works whenever the app is running: it re-checks the connection
  // and, once connected, reloads the app list.
  show("refreshBtn", !!token && !status.expired && !status.stopped);
}

// Re-reads the tablet: connection, firmware and every app's state.
async function refreshAll() {
  const n = state.pending.size;
  if (n > 0) {
    const body = [el("p", {}, `Refreshing reloads the app list from the tablet and drops your ${n} unapplied change${n === 1 ? "" : "s"}.`)];
    if (!(await confirmDialog("Discard unapplied changes?", body, "Discard and refresh"))) return;
  }
  const btn = $("refreshBtn");
  btn.disabled = true;
  btn.textContent = "Refreshing…";
  state.pending.clear();
  state.apps = null; // makes refreshStatus reload the list
  try {
    await refreshStatus();
  } finally {
    btn.disabled = false;
    btn.textContent = "Refresh";
  }
}

$("refreshBtn").addEventListener("click", refreshAll);

async function refreshStatus() {
  if (state.busy) return;
  let status;
  try {
    status = token ? await api("status") : { adb: true, state: "none" };
  } catch (err) {
    status = {
      adb: true,
      state: "none",
      error: err.message,
      expired: err.status === 401,
      stopped: err.status === undefined, // the request never reached the app
    };
  }
  const was = state.status;
  state.status = status;
  renderDevice(status);

  const connected = token && status.adb && status.state === "device";
  show("message", !connected);
  showWifi(status, connected);
  showView(connected);
  if (!connected) {
    renderMessage(status);
    state.apps = null;
    state.pending.clear();
    show("result", false);
    return;
  }
  const fresh = !was || was.state !== "device" || was.serial !== status.serial;
  if (fresh || !state.apps) await loadApps();
  if (fresh) loadView();
}

// ---------------------------------------------------------------------------
// Sections: Debloat, Apps, Files
// ---------------------------------------------------------------------------

function showView(connected) {
  show("lists", connected && state.view === "debloat");
  show("bar", connected && state.view === "debloat" && (state.choose || state.pending.size > 0));
  show("appsView", connected && state.view === "apps");
  show("filesView", connected && state.view === "files");
  show("tabletView", connected && state.view === "tablet");
  for (const b of document.querySelectorAll(".view-link")) {
    if (b.dataset.view === state.view) b.setAttribute("aria-current", "page");
    else b.removeAttribute("aria-current");
  }
}

function loadView() {
  if (state.view === "apps") loadUserApps();
  if (state.view === "files") loadVolumes().then(() => loadFiles(state.path));
}

function goView(view) {
  if (state.view === view) return;
  state.view = view;
  show("result", false);
  const s = state.status;
  showView(!!(token && s && s.adb && s.state === "device"));
  loadView();
  window.scrollTo({ top: 0 });
}

for (const b of document.querySelectorAll(".view-link")) {
  b.addEventListener("click", () => goView(b.dataset.view));
}

const supportedNow = () => !!(state.status && state.status.supported);

function setStatus(id, text, kind) {
  const p = $(id);
  p.textContent = text || "";
  p.hidden = !text;
  p.classList.toggle("bad", kind === "bad");
  p.classList.toggle("good", kind === "good");
}

// A Files action failed. In the web version, a failure the browser caused
// (not a wrong name or the like) points to the desktop app, which can.
function filesError(err) {
  const msg = err.message === "Failed to fetch" ? "The app isn't running." : err.message;
  const browserFault = WEB && !(state.status && state.status.demo) && !(err.status >= 400 && err.status < 500);
  if (!browserFault) {
    setStatus("filesStatus", msg, "bad");
    return;
  }
  const p = $("filesStatus");
  p.replaceChildren("Files couldn't do this in the browser. ",
    el("a", { href: WEB.appURL, target: "_blank", rel: "noopener noreferrer" }, "Download the Boox Debloat app"),
    ` to manage files. (${msg})`);
  p.hidden = false;
  p.classList.add("bad");
  p.classList.remove("good");
}

function formatSize(n) {
  if (n < 1000) return n + " B";
  if (n < 1e6) return (n / 1e3).toFixed(0) + " KB";
  if (n < 1e9) return (n / 1e6).toFixed(1) + " MB";
  return (n / 1e9).toFixed(2) + " GB";
}

// Uploads with progress. Resolves with the JSON answer or throws its error.
function upload(path, form, onProgress) {
  if (WEB) {
    // Inside the page there's no network upload to measure.
    return api(path, { method: "POST", body: form }).then((data) => {
      if (onProgress) onProgress(1);
      return data;
    });
  }
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", "/api/" + path);
    xhr.setRequestHeader("X-Token", token);
    xhr.upload.onprogress = (e) => { if (e.lengthComputable && onProgress) onProgress(e.loaded / e.total); };
    xhr.onload = () => {
      let data = {};
      try { data = JSON.parse(xhr.responseText); } catch (_) { /* empty */ }
      if (xhr.status >= 200 && xhr.status < 300) resolve(data);
      else reject(new Error(data.error || "Something went wrong (" + xhr.status + ")."));
    };
    xhr.onerror = () => reject(new Error("The app isn't running."));
    xhr.send(form);
  });
}

// ---------------------------------------------------------------------------
// Apps: install, your apps, recommended
// ---------------------------------------------------------------------------

async function loadUserApps() {
  try {
    state.userApps = await api("user-apps");
  } catch (err) {
    setStatus("apkStatus", err.message, "bad");
    return;
  }
  renderUserApps();
}

function renderUserApps() {
  const data = state.userApps;
  if (!data) return;
  const list = data.apps || [];
  $("userAppsCount").textContent = list.length ? `${list.length} installed` : "";
  $("userAppsList").replaceChildren(...(list.length ? list.map(userAppRow) : [el("li", { class: "row" }, el("span", { class: "row-why" }, "No apps installed yet."))]));

  const abi = data.abi ? ` This tablet uses ${data.abi}: pick that APK or the universal one when a page offers several.` : "";
  $("recNote").textContent = "Lightweight apps that work well on this tablet. Download the APK from the official page, then drop it under Install an app." + abi;
  $("recList").replaceChildren(...(data.recommended || []).map((g) =>
    el("div", { class: "rec-group" },
      el("h3", {}, g.group),
      el("ul", { class: "rows" }, g.apps.map(recRow)))));
}

function userAppRow(app) {
  const text = el("div", { class: "row-text" },
    el("span", { class: "row-name" }, app.name || app.id),
    el("span", { class: "row-why" }, app.version ? "Version " + app.version : "Version unknown"),
    app.name ? el("span", { class: "row-id" }, app.id) : null);
  const btn = el("button", { type: "button", class: "text-button danger", disabled: !supportedNow(), onclick: () => uninstall(app) }, "Uninstall");
  return el("li", { class: "row" }, text, el("div", { class: "row-actions" }, btn));
}

function recRow(app) {
  const text = el("div", { class: "row-text" },
    el("span", { class: "row-name" }, app.name, app.mine ? el("span", { class: "tag-mine" }, "More from me") : null),
    el("span", { class: "row-why" }, app.why));
  const actions = el("div", { class: "rec-actions" },
    app.installed ? el("span", { class: "tag-installed" }, "Installed") : null,
    el("a", { href: app.url, target: "_blank", rel: "noopener noreferrer" }, app.source === "GitHub" ? "GitHub releases" : app.source === "F-Droid" ? "Get on F-Droid" : app.source));
  return el("li", { class: "row" }, text, actions);
}

async function uninstall(app) {
  const name = app.name || app.id;
  const body = [el("p", {}, `${name} and its data are removed from the tablet. You can install it again later from its APK.`)];
  if (!(await confirmDialog(`Uninstall ${name}?`, body, "Uninstall"))) return;
  state.busy = true;
  try {
    await postJSON("uninstall", { id: app.id });
    flash();
    setStatus("apkStatus", `Uninstalled ${name}.`, "good");
  } catch (err) {
    setStatus("apkStatus", err.message, "bad");
  } finally {
    state.busy = false;
    await loadUserApps();
  }
}

async function installAPK(file) {
  if (!file) return;
  if (!/\.apk$/i.test(file.name)) {
    setStatus("apkStatus", "Choose an .apk file. Split bundles (.apks, .xapk) aren't supported.", "bad");
    return;
  }
  if (!supportedNow()) return;
  const drop = $("apkDrop");
  drop.classList.add("busy");
  state.busy = true;
  setStatus("apkStatus", `Sending ${file.name}…`);
  const form = new FormData();
  form.append("apk", file);
  try {
    await upload("install", form, (f) => {
      setStatus("apkStatus", f < 1 ? `Sending ${file.name}… ${Math.round(f * 100)}%` : `Installing ${file.name}…`);
    });
    flash();
    setStatus("apkStatus", `Installed ${file.name}.`, "good");
  } catch (err) {
    setStatus("apkStatus", err.message, "bad");
  } finally {
    drop.classList.remove("busy");
    state.busy = false;
    $("apkInput").value = "";
    await loadUserApps();
  }
}

$("apkInput").addEventListener("change", (e) => installAPK(e.target.files[0]));
dropTarget($("apkDrop"), $("apkDrop"), (files) => installAPK(files[0]));

// Makes `zone` accept dropped files, highlighting `mark` while dragging.
function dropTarget(zone, mark, onFiles) {
  zone.addEventListener("dragover", (e) => {
    if (!e.dataTransfer.types.includes("Files")) return;
    e.preventDefault();
    mark.classList.add("dragging");
  });
  zone.addEventListener("dragleave", (e) => {
    if (!zone.contains(e.relatedTarget)) mark.classList.remove("dragging");
  });
  zone.addEventListener("drop", async (e) => {
    e.preventDefault();
    mark.classList.remove("dragging");
    // Entries must be taken before the first await, while the drop is live.
    const entries = [...e.dataTransfer.items]
      .map((it) => (it.kind === "file" && it.webkitGetAsEntry ? it.webkitGetAsEntry() : null));
    if (entries.some((en) => en && en.isDirectory)) {
      const files = [];
      for (const en of entries) if (en) await collectEntry(en, "", files);
      if (files.length) onFiles(files);
      return;
    }
    if (e.dataTransfer.files.length) onFiles([...e.dataTransfer.files]);
  });
}

// Walks a dropped file or folder, adding each file with `rel` set to its
// path inside the drop ("Folder/sub/file.txt").
async function collectEntry(entry, prefix, out) {
  const rel = prefix + entry.name;
  if (entry.isFile) {
    const file = await new Promise((res, rej) => entry.file(res, rej));
    file.rel = rel;
    out.push(file);
    return;
  }
  const reader = entry.createReader();
  for (;;) {
    const batch = await new Promise((res, rej) => reader.readEntries(res, rej));
    if (!batch.length) break;
    for (const child of batch) await collectEntry(child, rel + "/", out);
  }
}

// ---------------------------------------------------------------------------
// Files
// ---------------------------------------------------------------------------

// The storage being shown: the tablet's own, or an SD card.
const fm = {
  volumes: [{ path: "/sdcard", name: "Tablet storage", writable: true }],
  entries: [],
  selected: new Set(), // names in the folder shown
  renaming: null,      // name being renamed
  creating: false,     // typing a new folder's name
  working: false,      // a delete or download is running
};

const volumeOf = (p) => fm.volumes.find((v) => p === v.path || p.startsWith(v.path + "/")) || fm.volumes[0];
const currentVolume = () => volumeOf(state.path);
const canWrite = () => supportedNow() && currentVolume().writable;

// "Storage / Books", or "SD card / Books".
function placeName(p) {
  const v = volumeOf(p);
  return [v.name, ...p.slice(v.path.length).split("/").filter(Boolean)].join(" / ");
}

// Mirrors the server: a storage root and its Android folder stay put.
function deletable(p) {
  const root = volumeOf(p).path;
  return p !== root && p !== root + "/Android" && !p.startsWith(root + "/Android/");
}

async function loadVolumes() {
  try {
    const data = await api("volumes");
    fm.volumes = data.volumes;
  } catch (_) { /* keep what we had */ }
  if (!fm.volumes.some((v) => state.path === v.path || state.path.startsWith(v.path + "/"))) state.path = "/sdcard";
  renderVolumes();
}

function renderVolumes() {
  const box = $("volumes");
  box.hidden = fm.volumes.length < 2;
  const cur = currentVolume().path;
  box.replaceChildren(...fm.volumes.map((v) =>
    el("button", {
      type: "button",
      class: "volume",
      "aria-pressed": v.path === cur ? "true" : "false",
      onclick: () => { if (v.path !== cur) openFolder(v.path); },
    }, v.name)));
}

async function loadFiles(path) {
  let data;
  try {
    data = await api("files?path=" + encodeURIComponent(path));
  } catch (err) {
    filesError(err);
    const root = volumeOf(path).path;
    if (path !== root) return loadFiles(root);
    if (path !== "/sdcard") return loadFiles("/sdcard");
    return;
  }
  if (data.path !== state.path) {
    fm.selected.clear();
    fm.renaming = null;
    fm.creating = false;
  }
  state.path = data.path;
  fm.entries = data.entries;
  // Forget picks that are gone.
  for (const n of [...fm.selected]) if (!fm.entries.some((e) => e.name === n)) fm.selected.delete(n);
  renderVolumes();
  renderCrumbs(data.path);
  renderFiles();
}

function renderCrumbs(path) {
  const v = volumeOf(path);
  const parts = path.slice(v.path.length).split("/").filter(Boolean);
  const crumbs = [{ label: v.name, full: v.path }];
  parts.forEach((part, i) => crumbs.push({ label: part, full: v.path + "/" + parts.slice(0, i + 1).join("/") }));
  const nodes = [];
  crumbs.forEach((c, i) => {
    if (i > 0) nodes.push(el("span", { class: "sep", "aria-hidden": "true" }, "/"));
    if (i === crumbs.length - 1) nodes.push(el("span", { "aria-current": "location" }, c.label));
    else nodes.push(el("button", { type: "button", onclick: () => openFolder(c.full) }, c.label));
  });
  $("crumbs").replaceChildren(...nodes);
}

function openFolder(path) {
  setStatus("filesStatus", "");
  fm.selected.clear();
  loadFiles(path);
}

const fullPath = (name) => state.path + "/" + name;
const selectable = () => fm.entries.filter((e) => deletable(fullPath(e.name)));

function renderFiles() {
  const write = canWrite();
  for (const id of ["uploadInput", "uploadFolderInput"]) {
    $(id).disabled = !write;
    $(id).parentElement.classList.toggle("disabled", !write);
  }
  $("newFolder").disabled = !write || fm.working;
  const v = currentVolume();
  $("filesNote").textContent = v.writable
    ? "Drop files or folders anywhere on this list to copy them into this folder."
    : "This tablet only lets the app read the SD card. You can download from it, but not change it.";

  const rows = fm.entries.map(fileRow);
  if (fm.creating) rows.unshift(newFolderRow());
  $("filesList").replaceChildren(...(rows.length ? rows : [el("li", { class: "empty" }, write ? "This folder is empty. Drop files here to copy them in." : "This folder is empty.")]));
  renderSelectBar();
  const input = $("filesList").querySelector("input.name-input");
  if (input) { input.focus(); input.select(); }
}

function renderSelectBar() {
  const can = selectable();
  const n = fm.selected.size;
  const all = $("selectAll");
  all.disabled = !can.length || fm.working;
  all.checked = can.length > 0 && n === can.length;
  all.indeterminate = n > 0 && n < can.length;
  $("selectCount").textContent = n ? `${n} selected` : "Select all";
  show("selectActions", n > 0);
  $("selDownload").disabled = fm.working;
  $("selDelete").disabled = fm.working || !canWrite();
  $("selClear").disabled = fm.working;
  const skipped = fm.entries.length - can.length;
  $("selectNote").textContent = n && n === can.length && skipped ? "Android folder skipped (app data)" : "";
  $("selectBar").hidden = !fm.entries.length;
}

function toggle(name, on) {
  if (on) fm.selected.add(name); else fm.selected.delete(name);
  renderSelectBar();
}

function fileRow(entry) {
  const full = fullPath(entry.name);
  const canPick = deletable(full);
  const box = el("input", {
    type: "checkbox",
    class: "pick",
    "aria-label": "Select " + entry.name,
    disabled: !canPick || fm.working,
    title: canPick ? null : "App data: can't be selected",
    onchange: (e) => toggle(entry.name, e.target.checked),
  });
  box.checked = fm.selected.has(entry.name);

  let name;
  if (fm.renaming === entry.name) {
    name = nameInput(entry.name, (v) => renameEntry(entry, v), () => { fm.renaming = null; renderFiles(); });
  } else {
    name = entry.dir
      ? el("button", { type: "button", class: "file-name dir", onclick: () => openFolder(full) }, entry.name)
      : el("span", { class: "file-name" }, entry.name);
  }
  const meta = entry.dir ? "Folder" : `${formatSize(entry.size)}, ${entry.modified}`;
  const write = canWrite() && canPick && !fm.working;
  const actions = el("div", { class: "row-actions" },
    el("button", { type: "button", class: "text-button", disabled: fm.working, onclick: () => downloadPaths([full]) }, "Download"),
    canPick ? el("button", { type: "button", class: "text-button", disabled: !write, onclick: () => { fm.renaming = entry.name; fm.creating = false; renderFiles(); } }, "Rename") : null,
    canPick ? el("button", { type: "button", class: "text-button danger", disabled: !write, onclick: () => deletePaths([entry.name]) }, "Delete") : null);
  return el("li", { class: "row file-row" + (box.checked ? " picked" : "") }, box,
    el("div", { class: "row-text" }, name, el("span", { class: "row-why" }, meta)), actions);
}

// A text field for a name: Enter saves, Esc cancels.
function nameInput(value, onSave, onCancel) {
  let done = false;
  const input = el("input", { type: "text", class: "name-input", value, "aria-label": "Name", spellcheck: "false", autocomplete: "off" });
  const finish = (save) => {
    if (done) return;
    done = true;
    if (save && input.value.trim() && input.value.trim() !== value) onSave(input.value.trim());
    else onCancel();
  };
  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); finish(true); }
    if (e.key === "Escape") { e.preventDefault(); finish(false); }
  });
  input.addEventListener("blur", () => finish(false));
  return input;
}

function newFolderRow() {
  const input = nameInput("", createFolder, () => { fm.creating = false; renderFiles(); });
  input.placeholder = "New folder name";
  return el("li", { class: "row file-row" }, el("span", { class: "pick" }),
    el("div", { class: "row-text" }, input, el("span", { class: "row-why" }, "Enter to make it, Esc to cancel")));
}

async function createFolder(name) {
  try {
    await postJSON("mkdir", { path: state.path, name });
    fm.creating = false;
    setStatus("filesStatus", `Made the folder ${name}.`, "good");
  } catch (err) {
    filesError(err);
    fm.creating = false;
  }
  await loadFiles(state.path);
}

async function renameEntry(entry, name) {
  try {
    await postJSON("rename", { path: fullPath(entry.name), name });
    if (fm.selected.delete(entry.name)) fm.selected.add(name);
    setStatus("filesStatus", `Renamed ${entry.name} to ${name}.`, "good");
  } catch (err) {
    filesError(err);
  }
  fm.renaming = null;
  await loadFiles(state.path);
}

$("newFolder").addEventListener("click", () => {
  fm.creating = true;
  fm.renaming = null;
  renderFiles();
});
$("selectAll").addEventListener("change", (e) => {
  fm.selected = new Set(e.target.checked ? selectable().map((x) => x.name) : []);
  renderFiles();
});
$("selClear").addEventListener("click", () => { fm.selected.clear(); renderFiles(); });
$("selDelete").addEventListener("click", () => deletePaths([...fm.selected]));
$("selDownload").addEventListener("click", () => downloadPaths([...fm.selected].map(fullPath)));

const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;

// Runs fn with the list locked, so nothing changes under a long job.
async function working(fn) {
  fm.working = true;
  state.busy = true;
  renderFiles();
  try {
    return await fn();
  } finally {
    fm.working = false;
    state.busy = false;
  }
}

async function deletePaths(names) {
  if (!names.length) return;
  const paths = names.map(fullPath);
  let st;
  setStatus("filesStatus", "Counting what's inside…");
  try {
    st = await postJSON("stats", { paths });
  } catch (err) {
    filesError(err);
    return;
  }
  setStatus("filesStatus", "");
  const entries = names.map((n) => fm.entries.find((e) => e.name === n)).filter(Boolean);
  const dirs = entries.filter((e) => e.dir).length;
  const title = names.length === 1
    ? `Delete ${names[0]}?`
    : `Delete ${plural(names.length, "item")}?`;
  const what = dirs || names.length > 1
    ? `${plural(st.files, "file")}, ${formatSize(st.bytes)}${dirs ? `, including everything inside ${dirs === 1 && names.length === 1 ? "the folder" : plural(dirs, "folder")}` : ""}.`
    : `${formatSize(entries[0] ? entries[0].size : st.bytes)}.`;
  const body = [el("p", {}, `${what} ${names.length === 1 ? "It's" : "They're"} deleted from the tablet for good. This can't be undone.`)];
  if (names.length > 1) {
    const shown = names.slice(0, 6);
    body.push(el("ul", { class: "dialog-list" }, shown.map((n) => el("li", {}, n)),
      names.length > shown.length ? el("li", { class: "more" }, `and ${names.length - shown.length} more`) : null));
  }
  if (!(await confirmDialog(title, body, "Delete"))) return;
  await working(async () => {
    setStatus("filesStatus", `Deleting ${plural(names.length, "item")}…`);
    try {
      const res = await postJSON("delete", { paths });
      for (const n of names) fm.selected.delete(n);
      if (!res.failed.length) {
        flash();
        setStatus("filesStatus", names.length === 1 ? `Deleted ${names[0]}.` : `Deleted ${plural(res.deleted, "item")}.`, "good");
      } else {
        const list = res.failed.map((f) => `${f.name} (${f.error})`).join(", ");
        setStatus("filesStatus", `Deleted ${res.deleted} of ${names.length}. Couldn't delete: ${list}.`, "bad");
      }
    } catch (err) {
      filesError(err);
    }
  });
  await loadFiles(state.path);
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// Copies the items from the tablet with progress, then lets the browser
// save them: one file as itself, anything else as a zip.
async function downloadPaths(paths) {
  if (!paths.length) return;
  const names = paths.map((p) => p.slice(p.lastIndexOf("/") + 1));
  const label = names.length === 1 ? names[0] : plural(names.length, "item");
  const multi = names.length > 1 || fm.entries.some((e) => e.dir && e.name === names[0]);
  if (multi) {
    setStatus("filesStatus", "Counting what's inside…");
    let st;
    try {
      st = await postJSON("stats", { paths });
    } catch (err) {
      filesError(err);
      return;
    }
    if (st.bytes > 2e9) {
      setStatus("filesStatus", "");
      const body = [el("p", {}, `${label} is ${formatSize(st.bytes)} (${plural(st.files, "file")}). It's copied to this computer first, then saved as one zip, so you need about twice that much free space.`)];
      if (!(await confirmDialog("This is a big download", body, "Download"))) return;
    }
  }
  await working(async () => {
    try {
      setStatus("filesStatus", `Copying ${label} from the tablet…`);
      const job = await postJSON("download/start", { paths });
      for (;;) {
        const p = await api("download/progress?id=" + job.id);
        if (p.ready) break;
        setStatus("filesStatus", p.files > 1
          ? `Copying from the tablet… ${p.done} of ${p.files} files`
          : `Copying ${label} from the tablet…`);
        await sleep(500);
      }
      // The browser fetches it itself and shows its own progress, so a
      // big zip never sits in this page's memory.
      let href = "/download/" + job.id;
      if (WEB) {
        const res = await send(href, { headers: { "X-Token": token } });
        if (!res.ok) throw new Error("The copy from the tablet couldn't be saved.");
        href = URL.createObjectURL(await res.blob());
        setTimeout(() => URL.revokeObjectURL(href), 60000);
      }
      const a = el("a", { href, download: job.name, hidden: true });
      document.body.append(a);
      a.click();
      a.remove();
      setStatus("filesStatus", `Saving ${job.name}. It's in your browser's downloads.`, "good");
    } catch (err) {
      filesError(err);
    }
  });
  renderFiles();
}

// Splits files into requests of at most 200 files or 256 MB, so a big
// folder stays under the server's per-request limits.
function uploadBatches(files) {
  const batches = [];
  let cur = [], bytes = 0;
  for (const f of files) {
    if (cur.length && (cur.length >= 200 || bytes + f.size > 256 << 20)) {
      batches.push(cur);
      cur = [];
      bytes = 0;
    }
    cur.push(f);
    bytes += f.size;
  }
  if (cur.length) batches.push(cur);
  return batches;
}

async function uploadFiles(files) {
  if (!files.length || !canWrite()) return;
  const total = files.reduce((n, f) => n + f.size, 0);
  const rel = (f) => f.rel || f.webkitRelativePath || "";
  const top = new Set(files.map((f) => rel(f).split("/")[0]).filter(Boolean));
  const label = top.size === 1 && rel(files[0]).includes("/")
    ? `${[...top][0]} (${files.length} file${files.length === 1 ? "" : "s"})`
    : files.length === 1 ? files[0].name : `${files.length} files`;
  state.busy = true;
  setStatus("filesStatus", `Sending ${label} (${formatSize(total)})…`);
  try {
    let sent = 0;
    for (const batch of uploadBatches(files)) {
      const form = new FormData();
      form.append("path", state.path);
      for (const f of batch) {
        form.append("files", f);
        form.append("rel", rel(f));
      }
      const size = batch.reduce((n, f) => n + f.size, 0);
      await upload("upload", form, (f) => {
        const pct = total ? Math.round(((sent + f * size) / total) * 100) : 100;
        setStatus("filesStatus", pct < 100 ? `Sending ${label}… ${pct}%` : `Copying ${label} to the tablet…`);
      });
      sent += size;
    }
    flash();
    setStatus("filesStatus", `Copied ${label} to ${placeName(state.path)}.`, "good");
  } catch (err) {
    filesError(err);
  } finally {
    state.busy = false;
    $("uploadInput").value = "";
    $("uploadFolderInput").value = "";
    await loadFiles(state.path);
  }
}

$("uploadInput").addEventListener("change", (e) => uploadFiles([...e.target.files]));
$("uploadFolderInput").addEventListener("change", (e) => uploadFiles([...e.target.files]));
dropTarget($("filesView"), $("filesList"), uploadFiles);

// ---------------------------------------------------------------------------
// App lists
// ---------------------------------------------------------------------------

async function loadApps() {
  try {
    state.apps = await api("apps");
  } catch (err) {
    showResult([el("p", { class: "bad" }, err.message)]);
    return;
  }
  render();
}

const installed = (s) => s === "enabled" || s === "disabled";

const can = () => !!(state.status && state.status.supported);
const canRemoveNow = () => can() && !!state.status.canRemove;
const features = () => (state.status && state.status.features) || {};

// Queues or unqueues one change. Pressing it again undoes it.
function setPending(id, action, on) {
  if (on) state.pending.set(id, action); else state.pending.delete(id);
  render();
}

const pendingText = {
  remove: "Will be removed",
  restore: "Will come back",
  disable: "Will be turned off",
  enable: "Will be turned on",
};

const stateText = { enabled: "Installed", disabled: "Turned off", removed: "Removed", missing: "Not on this firmware" };

// A checkbox like "Remove" or "Turn off". Ticked means the change is queued.
function pickBox(app, action, label) {
  const box = el("input", {
    type: "checkbox",
    checked: state.pending.get(app.id) === action,
    disabled: !canRemoveNow(),
    onchange: (e) => setPending(app.id, action, e.target.checked),
  });
  return el("label", { class: "pick" + (app._group === "unreviewed" ? " danger" : "") }, box, label);
}

// A one-tap "Bring back" or "Turn on" that turns into Undo once queued.
function backButton(app, action, label) {
  const queued = state.pending.get(app.id) === action;
  return el("button", {
    type: "button",
    class: "text-button",
    disabled: !can(),
    onclick: () => setPending(app.id, action, !queued),
  }, queued ? "Undo" : label);
}

function appRow(app) {
  const pending = state.pending.get(app.id);
  const lines = [el("span", { class: "row-name" }, app.name,
    app._group === "unreviewed" ? el("span", { class: "tag-unreviewed" }, "Not reviewed") : null)];
  if (app._group !== "unreviewed") lines.push(el("span", { class: "row-why" }, app.why));
  if (app.name !== app.id) lines.push(el("span", { class: "row-id" }, app.id));
  if (pending) lines.push(el("span", { class: "row-pending" }, pendingText[pending]));
  const text = el("div", { class: "row-text" }, ...lines);
  const act = (...kids) => el("div", { class: "row-act" }, el("span", { class: "row-state" }, stateText[app.state] || app.state), ...kids);

  if (app.state === "missing") {
    return el("li", { class: "row missing" }, text, act());
  }

  if (app._group === "protected") {
    const problem = app.state === "removed" || app.state === "disabled";
    if (!problem) return el("li", { class: "row locked" }, text, act());
    return el("li", { class: "row problem" }, text,
      act(backButton(app, app.state === "removed" ? "restore" : "enable", app.state === "removed" ? "Bring back" : "Turn on")));
  }

  if (app.state === "removed") {
    return el("li", { class: "row" }, text, act(backButton(app, "restore", "Bring back")));
  }
  if (app._group === "disable") {
    if (app.state === "disabled") return el("li", { class: "row" }, text, act(backButton(app, "enable", "Turn on")));
    return el("li", { class: "row" }, text, act(pickBox(app, "disable", "Turn off")));
  }
  const label = app._group === "unreviewed" ? "Remove anyway" : "Remove";
  return el("li", { class: "row" }, text, act(pickBox(app, "remove", label)));
}

const countOf = (n, one, many) => `${n} ${n === 1 ? one : many}`;

// The card at the top of Debloat: what can go, in one sentence, and one tap.
function renderSummary(remove, disable, unrev) {
  const st = state.status || {};
  const canGo = remove.filter((a) => installed(a.state));
  const canOff = disable.filter((a) => a.state === "enabled");
  const gone = remove.filter((a) => a.state === "removed");
  let title, text;
  if (!st.canRemove) {
    title = `Android ${st.android || ""} can't remove apps without root.`;
    text = "You can still look through the lists, install apps and manage files.";
  } else if (canGo.length || canOff.length) {
    const parts = [];
    if (canGo.length) parts.push(`${countOf(canGo.length, "app", "apps")} can be removed`);
    if (canOff.length) parts.push(`${canOff.length} can be turned off`);
    title = parts.join(" · ") + ".";
    text = st.known
      ? "Everything here was checked on a real tablet. Nothing you use is touched, and every app can be brought back."
      : "These are standard Android extras that are safe on any tablet. This tablet isn't reviewed yet, so its own apps are under Unreviewed.";
  } else {
    title = gone.length ? `All ${countOf(gone.length, "safe app is", "safe apps are")} already removed.` : "Nothing to remove on this tablet.";
    text = st.known ? "The tablet is already clean." : "This tablet isn't reviewed yet, so only standard Android extras are offered. Its own apps are under Unreviewed.";
  }
  if (st.strict) text += " This is Android " + st.android + ": removing unreviewed apps needs extra confirmation, because bringing them back may need a factory reset.";
  $("summaryTitle").textContent = title;
  $("summaryText").textContent = text;
  const btn = $("summaryRemove");
  btn.hidden = !st.canRemove || canGo.length === 0;
  btn.disabled = !canRemoveNow() || state.busy;
  btn.textContent = `Review and remove ${canGo.length}`;
  $("chooseApps").textContent = state.choose ? "Hide the lists" : "Choose apps";
  $("chooseApps").setAttribute("aria-expanded", String(state.choose));
  if (unrev.length && !st.known) $("chooseApps").textContent = state.choose ? "Hide the lists" : "Choose apps and see unreviewed";
}

// Warnings above every tab, each with its fix.
function renderBanners() {
  const box = $("banners");
  const st = state.status || {};
  const connected = st.state === "device" && st.adb;
  const items = [];
  if (connected && st.supported && !st.known) {
    items.push(el("div", { class: "banner" },
      el("p", {}, el("strong", {}, "This tablet isn't reviewed yet. "), "Only standard Android extras can be removed without warnings. Apps and Files work as usual."),
      el("button", { type: "button", class: "text-button", onclick: () => goView("tablet") }, "Help add this tablet")));
  }
  if (connected && st.supported && st.canRemove === false) {
    items.push(el("div", { class: "banner" },
      el("p", {}, el("strong", {}, `Android ${st.android} can't remove apps without root. `), "You can still install apps and manage files.")));
  }
  // Sleep screen health: on Onyx firmware the apps it needs must be on.
  const broken = sleepProblems();
  if (connected && broken.length) {
    items.push(el("div", { class: "banner warn" },
      el("p", {}, el("strong", {}, "The sleep screen won't work. "), `${broken.map((a) => a.name).join(" and ")} ${broken.length === 1 ? "was" : "were"} removed or turned off.`),
      el("button", { type: "button", class: "outline-button small", disabled: !can() || state.busy, onclick: () => bringBack(broken) }, "Bring it back")));
  }
  box.replaceChildren(...items);
  box.hidden = items.length === 0;
}

const sleepNeeds = ["com.onyx", "com.onyx.android.ksync", "com.onyx.screenmanager", "com.android.providers.media"];

function sleepProblems() {
  if (!state.apps || !features().sleepCheck) return [];
  return state.apps.protected.filter((a) => sleepNeeds.includes(a.id) && (a.state === "removed" || a.state === "disabled"));
}

async function bringBack(apps) {
  const changes = apps.map((a) => ({ id: a.id, action: a.state === "removed" ? "restore" : "enable" }));
  const body = [el("p", {}, "Turns these on again:"), el("ul", {}, apps.map((a) => el("li", {}, a.name)))];
  if (!(await confirmDialog("Bring them back?", body, "Bring back", { note: "Your current app list is saved as a backup first." }))) return;
  await apply(() => postJSON("apply", { changes }));
}

function render() {
  if (!state.apps) return;
  const tag = (list, group) => (list || []).map((a) => ({ ...a, _group: group }));
  const remove = tag(state.apps.remove, "remove");
  const disable = tag(state.apps.disable, "disable");
  const keep = tag(state.apps.protected, "protected");
  const unrev = tag(state.apps.unreviewed, "unreviewed");
  const google = tag(state.apps.google, "google");

  renderSummary(remove, disable, unrev);
  show("choose", state.choose);
  $("removeList").replaceChildren(...(remove.length ? remove.map(appRow) : [el("li", { class: "row empty" }, "Nothing on this list for this tablet.")]));
  $("disableList").replaceChildren(...disable.map(appRow));
  show("disableGroup", disable.length > 0);
  $("protectedList").replaceChildren(...keep.map(appRow));
  const keptProblems = keep.filter((a) => a.state === "removed" || a.state === "disabled").length;
  $("keptTitle").textContent = `${countOf(keep.length, "app is", "apps are")} always kept. Why?` + (keptProblems ? ` (${keptProblems} need${keptProblems === 1 ? "s" : ""} bringing back)` : "");
  if (keptProblems) $("keptGroup").open = true;
  $("unrevList").replaceChildren(...unrev.map(appRow));
  $("unrevTitle").textContent = `Unreviewed apps (${unrev.length})`;
  show("unrevGroup", unrev.length > 0);
  renderGoogle(google);
  renderBanners();

  const sleep = $("sleepStatus");
  sleep.hidden = !features().sleepCheck;
  const broken = sleepProblems();
  sleep.classList.toggle("bad", broken.length > 0);
  sleep.textContent = broken.length ? "Sleep screen: not working. See the warning at the top." : "Sleep screen: ready";

  if (features().playStore) renderPlay(google);
  else $("playStatus").hidden = true;

  const removable = remove.filter((a) => installed(a.state));
  $("removeAll").disabled = !canRemoveNow() || removable.length === 0;
  $("removeAll").textContent = removable.length && removable.every((a) => state.pending.get(a.id) === "remove") ? "Untick all" : "Tick all";

  const n = state.pending.size;
  $("review").disabled = n === 0 || !can();
  $("review").textContent = n === 0 ? "Review changes" : `Review ${n} change${n === 1 ? "" : "s"}`;
  show("discard", n > 0);
  $("restoreAll").disabled = !can();
  showView(true);
}

// Google Play: Boox ships it turned off. Offer to turn it on only when it isn't.
const playIds = ["com.google.android.gsf", "com.google.android.gms", "com.android.vending"];

function renderPlay(google) {
  const apps = google.filter((a) => playIds.includes(a.id));
  const box = $("playStatus");
  const btn = $("enablePlay");
  box.hidden = false;
  const byId = Object.fromEntries(apps.map((a) => [a.id, a.state]));
  const has = (id) => byId[id] && byId[id] !== "missing";
  const present = apps.filter((a) => a.state !== "missing");
  // Off: something that's on the tablet isn't turned on. The Play Store
  // can be missing at the same time (removed, or never in the firmware).
  const off = present.some((a) => a.state !== "enabled");
  const needStore = !has("com.android.vending");
  let text;
  if (!has("com.google.android.gms") || !has("com.google.android.gsf")) {
    text = "Google Play: not on this firmware";
  } else if (present.every((a) => a.state === "removed")) {
    text = "Google: removed";
  } else if (off) {
    text = needStore ? "Google Play: off, Play Store missing" : "Google Play: off";
  } else if (needStore) {
    text = "Google Play: Play Store missing";
  } else {
    text = "Google Play: on";
  }
  $("playText").textContent = text;
  box.classList.toggle("off", off || needStore);
  btn.hidden = !off || !has("com.google.android.gms") || !has("com.google.android.gsf");
  btn.disabled = !(state.status && state.status.supported) || state.busy;
  // Offer the Play Store APK once Play services and the framework are on.
  $("playInstall").hidden = !needStore || off || !has("com.google.android.gms");
  $("playInput").disabled = !(state.status && state.status.supported) || state.busy;
}

$("playInput").addEventListener("change", async (e) => {
  const file = e.target.files[0];
  e.target.value = "";
  if (!file || !supportedNow()) return;
  const form = new FormData();
  form.append("apk", file);
  state.busy = true;
  $("playInput").disabled = true;
  setStatus("playMsg", `Sending ${file.name}…`);
  try {
    await upload("install-play", form, (f) => {
      setStatus("playMsg", f < 1 ? `Sending ${file.name}… ${Math.round(f * 100)}%` : "Checking it's signed by Google, then installing…");
    });
    flash();
    setStatus("playMsg", "Play Store is installed. Open it on the tablet and sign in. To stop Play Protect blocking apps you install yourself, turn off Scan apps with Play Protect (Play Store, profile picture, Play Protect, settings).", "good");
  } catch (err) {
    setStatus("playMsg", err.message, "bad");
  } finally {
    state.busy = false;
    await loadApps();
  }
});

// ---------------------------------------------------------------------------
// Google: De-Google and Bring Google back
// ---------------------------------------------------------------------------

const googleStateText = { enabled: "On", disabled: "Off", removed: "Removed", missing: "Not on tablet" };

function renderGoogle(google) {
  const supported = !!(state.status && state.status.supported);
  $("googleList").replaceChildren(...google.map((app) => {
    const text = el("div", { class: "row-text" },
      el("span", { class: "row-name" }, app.name),
      el("span", { class: "row-why" }, app.why),
      el("span", { class: "row-id" }, app.id));
    // Extras that are still on can be kept when de-Googling.
    if (!app.core && installed(app.state)) {
      const box = el("input", {
        type: "checkbox",
        checked: state.keepGoogle.has(app.id),
        disabled: !supported,
        onchange: (e) => {
          if (e.target.checked) state.keepGoogle.add(app.id); else state.keepGoogle.delete(app.id);
        },
      });
      return el("li", { class: "row" }, text, el("label", { class: "google-keep" }, box, "Keep"));
    }
    const cls = app.state === "missing" ? "row missing" : "row locked";
    return el("li", { class: cls }, text, el("span", { class: "google-state" }, googleStateText[app.state] || app.state));
  }));
  const core = google.filter((a) => a.core);
  const anyOn = google.some((a) => installed(a.state));
  const coreGone = core.length > 0 && core.some((a) => a.state === "removed" || a.state === "disabled" || (a.id === "com.android.vending" && a.state === "missing"));
  $("degoogle").disabled = !supported || !anyOn || state.busy;
  $("googleBack").hidden = !coreGone;
  $("googleBack").disabled = !supported || state.busy;
  $("googleGroup").hidden = google.length === 0 || !features().deGoogle;
}

// The three alternatives that work without Google on this tablet.
const googleAlternatives = [
  ["Aurora Store", "https://f-droid.org/packages/com.aurora.store/", "gets free apps from Google Play without a Google account"],
  ["F-Droid", "https://f-droid.org/", "a store of free, open-source apps"],
  ["Obtainium", "https://github.com/ImranR98/Obtainium/releases/latest", "installs and updates apps straight from their developers' pages"],
];

$("degoogle").addEventListener("click", async () => {
  const google = state.apps.google || [];
  const going = google.filter((a) => installed(a.state) && (a.core || !state.keepGoogle.has(a.id)));
  if (!going.length) return;
  const body = [
    el("p", {}, "These come off the tablet:"),
    el("ul", {}, going.map((a) => el("li", {}, a.name))),
    el("p", { class: "dialog-warn" }, el("strong", {}, "Apps that rely on Google services may not work. "),
      "That includes apps from the Play Store that need Google to run, push notifications, Sign in with Google, and some banking, streaming and messaging apps."),
  ];
  if (state.apps.googleAccount) {
    body.push(el("p", { class: "dialog-warn" }, "A Google account is signed in on this tablet. It will be signed out and removed from the tablet; sign in again if you bring Google back."));
  }
  body.push(
    el("p", {}, "Instead of the Play Store you can use:"),
    el("ul", { class: "alts" }, googleAlternatives.map(([name, url, why]) =>
      el("li", {}, el("a", { href: url, target: "_blank", rel: "noopener noreferrer" }, name), " – ", why))),
    el("p", { class: "row-why" }, "Bring Google back turns Play services and the framework on again with their data, so your GSF ID stays registered. The Play Store needs installing again from its APK."));
  const note = "Your current app list is saved as a backup first.";
  if (!(await confirmDialog("De-Google this tablet?", body, "De-Google", { note, countdown: 10 }))) return;
  await apply(() => postJSON("degoogle", { keep: [...state.keepGoogle] }));
});

$("googleBack").addEventListener("click", async () => {
  const google = state.apps.google || [];
  const byId = Object.fromEntries(google.map((a) => [a.id, a.state]));
  const storeMissing = byId["com.android.vending"] === "missing";
  const toTurnOn = google.filter((a) => a.core && (a.state === "removed" || a.state === "disabled"));
  const storeStep = el("p", {}, "The Play Store was removed with its files, so install it again afterwards with ",
    el("strong", {}, "Install Play Store"), " in the Tablet tab.");
  if (!toTurnOn.length) {
    // Only the Play Store is missing: that's the APK step.
    showResult([storeStep]);
    return;
  }
  const body = [
    el("p", {}, "Turns these on again, with the data they had:"),
    el("ul", {}, toTurnOn.map((a) => el("li", {}, a.name))),
  ];
  if (storeMissing) body.push(storeStep);
  body.push(el("p", { class: "row-why" }, "Afterwards, restart the tablet and sign in to Google again. The Play Store reinstalls the small Google extras by itself."));
  const note = "Your current app list is saved as a backup first.";
  if (!(await confirmDialog("Bring Google back?", body, "Bring Google back", { note }))) return;
  await apply(() => postJSON("enable-play"));
});

$("enablePlay").addEventListener("click", async () => {
  const body = [
    el("p", {}, "Turns on Google Play Store, Google Play services and Google Services Framework. Apps already on are left alone."),
    el("p", {}, "If Play Store then says the tablet isn't Play Protect certified, follow ",
      el("a", { href: "help.html#play", target: "_blank", rel: "noopener" }, "Google Play in Help"), "."),
  ];
  const note = "Your current app list is saved as a backup first.";
  if (!(await confirmDialog("Turn on Google Play?", body, "Turn on", { note }))) return;
  await apply(() => postJSON("enable-play"));
});

$("removeAll").addEventListener("click", () => {
  const removable = state.apps.remove.filter((a) => installed(a.state));
  const all = removable.every((a) => state.pending.get(a.id) === "remove");
  for (const a of removable) {
    if (all) state.pending.delete(a.id); else state.pending.set(a.id, "remove");
  }
  render();
});

// One tap: queue every reviewed app that can go, then the usual review.
$("summaryRemove").addEventListener("click", () => {
  for (const a of state.apps.remove) {
    if (installed(a.state)) state.pending.set(a.id, "remove");
  }
  render();
  reviewChanges();
});

$("chooseApps").addEventListener("click", () => {
  state.choose = !state.choose;
  render();
});

$("discard").addEventListener("click", () => {
  state.pending.clear();
  render();
});

// ---------------------------------------------------------------------------
// Review and apply
// ---------------------------------------------------------------------------

function nameOf(id) {
  for (const list of Object.values(state.apps)) {
    const a = list.find((x) => x.id === id);
    if (a) return a.name;
  }
  return id;
}

const groupTitles = {
  remove: "Remove",
  restore: "Bring back",
  disable: "Turn off",
  enable: "Turn on",
};

// countdown: the OK button stays off for this many seconds, counting down,
// so a serious change can't be confirmed by reflex. Cancel always works.
// gate(okButton): lets the caller keep OK off until something is ticked.
function confirmDialog(title, body, okText, { cancelText = "Cancel", note = "", countdown = 0, gate = null } = {}) {
  $("dialogTitle").textContent = title;
  $("dialogBody").replaceChildren(...body);
  const ok = $("dialogOk");
  ok.textContent = okText;
  ok.disabled = false;
  $("dialogCancel").textContent = cancelText;
  $("dialogNote").textContent = note;
  $("dialogNote").hidden = !note;
  const dialog = $("dialog");
  let timer = null;
  let ready = countdown <= 0;
  if (!ready) {
    let left = countdown;
    ok.disabled = true;
    ok.textContent = `${okText} (${left})`;
    timer = setInterval(() => {
      left -= 1;
      if (left > 0) {
        ok.textContent = `${okText} (${left})`;
      } else {
        clearInterval(timer);
        ready = true;
        ok.disabled = false;
        ok.textContent = okText;
      }
    }, 1000);
  }
  if (gate) gate(ok);
  return new Promise((resolve) => {
    dialog.addEventListener("close", () => {
      clearInterval(timer);
      ok.disabled = false;
      // Enter or a stray click can't get past a running countdown.
      resolve(dialog.returnValue === "ok" && ready);
    }, { once: true });
    dialog.returnValue = "";
    dialog.showModal();
    if (countdown > 0) $("dialogCancel").focus();
  });
}

function isUnreviewed(id) {
  return !!(state.apps && (state.apps.unreviewed || []).some((a) => a.id === id));
}

async function reviewChanges() {
  const byAction = {};
  const risky = [];
  for (const [id, action] of state.pending) {
    if (action === "remove" && isUnreviewed(id)) risky.push(id);
    else (byAction[action] ||= []).push(id);
  }
  const body = Object.entries(byAction).map(([action, ids]) =>
    el("div", {},
      el("h3", {}, `${groupTitles[action]} (${ids.length})`),
      el("ul", {}, ids.map((id) => el("li", {}, nameOf(id))))));
  const strict = !!(state.status && state.status.strict);
  const ack = el("input", { type: "checkbox" });
  const typed = el("input", { type: "text", class: "confirm-input", autocomplete: "off", spellcheck: "false", "aria-label": "Type REMOVE" });
  if (risky.length) {
    const warn = [
      el("h3", { class: "dialog-warn" }, `Not reviewed for this tablet (${risky.length})`),
      el("ul", {}, risky.map((id) => el("li", {}, id))),
      el("p", { class: "dialog-warn" }, "Nobody has checked these on this tablet. Removing the wrong one can break features, like the sleep screen, Wi-Fi or the library."),
    ];
    if (strict) warn.push(el("p", { class: "dialog-warn" }, el("strong", {}, `This is Android ${state.status.android}. `), "Bringing these back may need a factory reset."));
    warn.push(el("label", { class: "check ack" }, ack, el("span", {}, "I understand this may break features on my tablet")));
    if (strict) warn.push(el("label", { class: "confirm-label" }, "Type ", el("strong", {}, "REMOVE"), " to confirm ", typed));
    body.push(el("div", { class: "risky" }, ...warn));
  }
  const ready = () => !risky.length || (ack.checked && (!strict || typed.value.trim() === "REMOVE"));
  const note = "Your current app list is saved as a backup first.";
  const ok = await confirmDialog("Review changes", body, "Apply to tablet", {
    note,
    gate: (btn) => {
      const update = () => { btn.disabled = !ready(); };
      ack.addEventListener("change", update);
      typed.addEventListener("input", update);
      update();
    },
  });
  if (!ok || !ready()) return;
  const changes = [...state.pending].map(([id, action]) => ({ id, action }));
  const payload = { changes };
  if (risky.length) {
    payload.acknowledgedUnreviewed = true;
    if (strict) payload.confirm = typed.value.trim();
  }
  await apply(() => postJSON("apply", payload));
}

$("review").addEventListener("click", reviewChanges);

$("restoreAll").addEventListener("click", async () => {
  const body = [el("p", {}, "Every app this tool removed or turned off comes back, including unreviewed apps it removed. Google stays as it is: use Bring Google back for that. Anything you changed by hand stays as it is.")];
  const note = "Your current app list is saved as a backup first.";
  if (!(await confirmDialog("Restore all apps?", body, "Restore all apps", { note }))) return;
  await apply(() => postJSON("restore-all"));
});

async function apply(call) {
  state.busy = true;
  setBusy(true, "Applying…");
  let changed = false;
  try {
    const res = await call();
    state.pending.clear();
    flash();
    reportResults(res);
    changed = res.results.some((r) => r.ok);
  } catch (err) {
    showResult([el("p", { class: "bad" }, err.message)]);
  } finally {
    state.busy = false;
    setBusy(false);
    await loadApps();
  }
  if (changed) await askToRestart();
}

// After changes, offer a restart: removed apps only fully go away after one.
async function askToRestart() {
  const body = [el("p", {}, "Your changes are applied. They finish taking effect after a restart, which takes about a minute.")];
  if (await confirmDialog("Restart the tablet now?", body, "Restart now", { cancelText: "Later" })) {
    await reboot();
  }
}

function setBusy(on, text) {
  for (const id of ["review", "restoreAll", "removeAll", "discard", "enablePlay", "degoogle", "googleBack", "summaryRemove"]) $(id).disabled = on;
  if (on) $("review").textContent = text;
  document.body.style.cursor = on ? "progress" : "";
}

function reportResults(res) {
  const ok = res.results.filter((r) => r.ok);
  const failed = res.results.filter((r) => !r.ok);
  const parts = [];
  if (res.results.length === 0) {
    parts.push(el("p", {}, "Nothing to change. Every app is already back."));
  } else {
    parts.push(el("p", {}, el("strong", {}, `Applied ${ok.length} change${ok.length === 1 ? "" : "s"}.`), " Restart the tablet to finish."));
  }
  if (failed.length) {
    parts.push(el("p", { class: "bad" }, `${failed.length} didn't work:`));
    parts.push(el("ul", {}, failed.map((r) => el("li", { class: "bad" }, `${nameOf(r.id)}: ${r.message || "no answer from the tablet"}`))));
  }
  if (res.backup) parts.push(el("p", { class: "row-why" }, "Backup: ", res.backup));
  showResult(parts);
}

function showResult(parts) {
  const box = $("result");
  box.replaceChildren(...parts);
  box.hidden = false;
  box.scrollIntoView({ behavior: "smooth", block: "nearest" });
}

async function reboot() {
  $("restartBtn").disabled = true;
  try {
    await postJSON("reboot");
    showResult([el("p", {}, "Restarting. The tablet reconnects here when it's back on.")]);
  } catch (err) {
    showResult([el("p", { class: "bad" }, err.message)]);
  } finally {
    // Leave the button off for a while; the tablet takes about a minute.
    setTimeout(() => { $("restartBtn").disabled = false; }, 30000);
  }
}

$("restartBtn").addEventListener("click", async () => {
  const body = [el("p", {}, "The tablet turns off and on again, which takes about a minute. This page reconnects by itself.")];
  if (state.status && state.status.wifi) {
    body[0] = el("p", {}, "The tablet turns off and on again, which takes about a minute.");
    body.push(el("p", {}, el("strong", {}, "You're connected over Wi-Fi."), " The connection drops when the tablet restarts. Afterwards, connect again over Wi-Fi, or plug in the cable."));
  }
  if (await confirmDialog("Restart the tablet?", body, "Restart tablet")) await reboot();
});

// ---------------------------------------------------------------------------
// Wi-Fi
// ---------------------------------------------------------------------------

let wifiScanTimer = null;

// The Wi-Fi section shows while no tablet is connected. While it's open,
// the page looks for tablets announcing wireless debugging on the network.
function showWifi(status, connected) {
  const visible = !WEB && !connected && !!token && status.adb && !status.expired && !status.stopped && status.state !== "nopermission";
  show("wifi", visible);
  if (visible && !wifiScanTimer) {
    scanWifi();
    wifiScanTimer = setInterval(scanWifi, 5000);
  } else if (!visible && wifiScanTimer) {
    clearInterval(wifiScanTimer);
    wifiScanTimer = null;
  }
}

function wifiMessage(text, bad = false) {
  const msg = $("wifiMsg");
  msg.textContent = text;
  msg.classList.toggle("bad", bad);
  msg.hidden = !text;
}

// Offers what adb found on the network as one-tap buttons that fill the
// address fields. Pairing ports change each time the pairing window opens.
async function scanWifi() {
  let services = [];
  try { services = (await api("wifi/scan")).services || []; } catch (_) { /* best effort */ }
  const box = $("wifiFound");
  const key = services.map((s) => s.kind + s.addr).join(",");
  if (box.dataset.key === key) return;
  box.dataset.key = key;
  if (!services.length) { box.hidden = true; box.replaceChildren(); return; }
  const fill = (svc) => () => {
    const input = svc.kind === "pair" ? $("pairAddr") : $("connectAddr");
    input.value = svc.addr;
    (svc.kind === "pair" ? $("pairCode") : input).focus();
  };
  box.replaceChildren("Found on your network:",
    ...services.map((svc) => el("button", { type: "button", class: "text-button", onclick: fill(svc) },
      (svc.kind === "pair" ? "Pair " : "Connect ") + svc.addr)));
  box.hidden = false;
}

async function wifiSubmit(form, run) {
  // One request per press: Enter or a second click while it runs does nothing.
  if (form.dataset.busy) return;
  form.dataset.busy = "1";
  const buttons = form.querySelectorAll("button");
  buttons.forEach((b) => { b.disabled = true; });
  try {
    await run();
  } catch (err) {
    wifiMessage(err.message, true);
  } finally {
    buttons.forEach((b) => { b.disabled = false; });
    delete form.dataset.busy;
  }
}

$("pairForm").addEventListener("submit", (e) => {
  e.preventDefault();
  wifiSubmit(e.target, async () => {
    wifiMessage("Pairing…");
    const res = await postJSON("wifi/pair", { addr: $("pairAddr").value, code: $("pairCode").value });
    $("pairCode").value = "";
    wifiMessage(res.connected ? "Paired and connected." : "Paired. Waiting for the tablet to connect. If it doesn't within a few seconds, use Connect below.");
    await refreshStatus();
  });
});

$("connectForm").addEventListener("submit", (e) => {
  e.preventDefault();
  wifiSubmit(e.target, async () => {
    wifiMessage("Connecting…");
    const res = await postJSON("wifi/connect", { addr: $("connectAddr").value });
    wifiMessage("Connected to " + res.addr + ".");
    await refreshStatus();
  });
});

$("wifiBtn").addEventListener("click", async () => {
  const btn = $("wifiBtn");
  const note = $("wifiNote");
  btn.disabled = true;
  btn.textContent = "Switching…";
  note.classList.remove("bad");
  note.textContent = "Turning on Wi-Fi debugging on the tablet.";
  note.hidden = false;
  try {
    const res = await postJSON("wifi/switch");
    note.textContent = res.already
      ? "Already connected over Wi-Fi."
      : `Wi-Fi is on at ${res.addr}. You can unplug the cable now. This lasts until the tablet restarts.`;
    $("connectAddr").value = res.addr;
    await refreshStatus();
  } catch (err) {
    note.classList.add("bad");
    note.textContent = err.message;
  } finally {
    btn.disabled = false;
    btn.textContent = "Switch to Wi-Fi";
  }
});

// ---------------------------------------------------------------------------
// Help add this tablet
// ---------------------------------------------------------------------------

$("collectTablet").addEventListener("click", async () => {
  const btn = $("collectTablet");
  const out = $("addOut");
  btn.disabled = true;
  btn.textContent = "Collecting…";
  try {
    const res = await api("tablet-report");
    const n = (res.report.draft.unreviewed || []).length;
    const note = el("p", { class: "copy-note", role: "status" });
    const copy = el("button", {
      type: "button",
      class: "button",
      onclick: async () => {
        try {
          await navigator.clipboard.writeText(res.text);
          note.textContent = "Copied.";
        } catch (_) {
          note.textContent = "Couldn't copy. Select the text above and copy it.";
        }
      },
    }, "Copy details");
    out.replaceChildren(
      el("p", {}, `A draft list for this tablet, with ${countOf(n, "firmware app", "firmware apps")} to review. No serial number, MAC address or accounts are in it.`),
      el("pre", { tabindex: "0" }, res.text),
      el("div", { class: "card-actions" }, copy,
        el("a", { class: "outline-button", href: res.issue, target: "_blank", rel: "noopener noreferrer" }, "Open a GitHub issue")),
      note,
      el("p", { class: "row-why" }, "On GitHub, paste the details into the issue and say which apps you've removed without problems. Only the model and Android version are in the issue link."));
    out.hidden = false;
  } catch (err) {
    out.replaceChildren(el("p", { class: "bad" }, err.message));
    out.hidden = false;
  } finally {
    btn.disabled = false;
    btn.textContent = "Collect again";
  }
});

// ---------------------------------------------------------------------------
// Sleep picture
// ---------------------------------------------------------------------------

function choosePicture(file) {
  if (!file || !file.type.startsWith("image/")) {
    setPictureInfo("That isn't a picture. Use PNG or JPG.", true);
    return;
  }
  state.picture = file;
  show("pictureDone", false);
  const url = URL.createObjectURL(file);
  const img = $("preview");
  img.onload = () => {
    const w = img.naturalWidth, h = img.naturalHeight;
    const mb = (file.size / 1e6).toFixed(1);
    const pic = features().sleepPicture || { width: 758, height: 1024 };
    const size = `${pic.width} × ${pic.height}`;
    const exact = w === pic.width && h === pic.height;
    let text = `${file.name}, ${w} × ${h}, ${mb} MB.`;
    if (!exact && $("fit").checked) text += ` It will be resized to ${size}.`;
    if (!exact && !$("fit").checked) text += ` The best size is ${size}.`;
    setPictureInfo(text, !$("fit").checked && file.size > 10e6);
  };
  img.src = url;
  img.hidden = false;
  show("screenHint", false);
  $("sendPicture").disabled = false;
}

function setPictureInfo(text, bad) {
  $("pictureInfo").textContent = text;
  $("pictureInfo").classList.toggle("bad", !!bad);
}

$("pictureInput").addEventListener("change", (e) => choosePicture(e.target.files[0]));
$("fit").addEventListener("change", () => state.picture && choosePicture(state.picture));
$("screen").addEventListener("click", () => {
  if (!$("pictureForm").hidden) $("pictureInput").click();
});

const tablet = $("tablet");
tablet.addEventListener("dragover", (e) => {
  if ($("pictureForm").hidden) return;
  e.preventDefault();
  tablet.classList.add("dragging");
});
tablet.addEventListener("dragleave", () => tablet.classList.remove("dragging"));
tablet.addEventListener("drop", (e) => {
  e.preventDefault();
  tablet.classList.remove("dragging");
  if (!$("pictureForm").hidden) choosePicture(e.dataTransfer.files[0]);
});

$("pictureForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  if (!state.picture) return;
  const form = new FormData();
  form.append("picture", state.picture);
  form.append("fit", $("fit").checked ? "1" : "0");
  const btn = $("sendPicture");
  btn.disabled = true;
  btn.textContent = "Sending…";
  state.busy = true;
  try {
    const res = await api("picture", { method: "POST", body: form });
    flash();
    const done = $("pictureDone");
    done.textContent = `Sent as ${res.name}. On the tablet: open Storage, then Pictures, long-press the picture and set it as the screensaver.`;
    done.hidden = false;
  } catch (err) {
    setPictureInfo(err.message, true);
  } finally {
    state.busy = false;
    btn.disabled = false;
    btn.textContent = "Send to tablet";
  }
});

// ---------------------------------------------------------------------------
// Copy logs
// ---------------------------------------------------------------------------

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch (_) {
    // Older browsers: copy through a hidden text box.
    const box = el("textarea", { readonly: true, style: "position:fixed;opacity:0" });
    box.value = text;
    document.body.append(box);
    box.select();
    const ok = document.execCommand("copy");
    box.remove();
    return ok;
  }
}

// ---------------------------------------------------------------------------
// Activity panel: the log, live
// ---------------------------------------------------------------------------

const activity = { open: false, next: 0, timer: null };

function atBottom(box) {
  return box.scrollHeight - box.scrollTop - box.clientHeight < 24;
}

async function pollActivity() {
  const box = $("activityLog");
  const live = $("activityLive");
  try {
    const data = await api("activity?since=" + activity.next);
    const stick = atBottom(box);
    if (data.reset) box.textContent = "";
    const lines = data.lines || [];
    if (lines.length) {
      box.append(document.createTextNode((box.textContent ? "\n" : "") + lines.join("\n")));
      if (stick) box.scrollTop = box.scrollHeight;
    }
    activity.next = data.next;
    live.textContent = "Live";
    live.classList.remove("off");
  } catch (err) {
    live.textContent = err.message === "Failed to fetch" ? "App not running" : err.status === 401 ? "Page expired" : "Paused";
    live.classList.add("off");
  }
}

function setActivity(open, moveFocus = true) {
  activity.open = open;
  $("activity").hidden = !open;
  document.body.classList.toggle("activity-open", open);
  $("showActivity").setAttribute("aria-expanded", String(open));
  $("showActivity").textContent = open ? "Hide activity" : "Show activity";
  clearInterval(activity.timer);
  activity.timer = null;
  if (open) {
    pollActivity().then(() => { const box = $("activityLog"); box.scrollTop = box.scrollHeight; });
    activity.timer = setInterval(pollActivity, 2000);
    if (moveFocus) $("activityClose").focus();
  } else if (moveFocus) {
    $("showActivity").focus();
  }
  try { localStorage.setItem("activityOpen", open ? "1" : ""); } catch (_) { /* storage blocked */ }
}

$("showActivity").addEventListener("click", () => setActivity(!activity.open));
$("activityClose").addEventListener("click", () => setActivity(false));
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && activity.open && !$("dialog").open) setActivity(false);
});

let activityCopyTimer;
$("activityCopy").addEventListener("click", async () => {
  const btn = $("activityCopy");
  btn.textContent = (await copyText($("activityLog").textContent)) ? "Copied" : "Couldn't copy";
  clearTimeout(activityCopyTimer);
  activityCopyTimer = setTimeout(() => { btn.textContent = "Copy"; }, 3000);
});

if (token) {
  try { if (localStorage.getItem("activityOpen")) setActivity(true, false); } catch (_) { /* storage blocked */ }
}

let copyTimer;
$("copyLogs").addEventListener("click", async () => {
  const note = $("copyNote");
  note.classList.remove("bad");
  try {
    const res = await fetch("/api/logs", { headers: { "X-Token": token } });
    if (!res.ok) throw new Error(res.status === 401 ? "Page expired. Run boox-debloat again." : "Couldn't read the logs.");
    if (!(await copyText(await res.text()))) throw new Error("Couldn't copy. Try again.");
    note.textContent = "Copied";
  } catch (err) {
    note.classList.add("bad");
    note.textContent = err.message === "Failed to fetch" ? "The app isn't running." : err.message;
  }
  clearTimeout(copyTimer);
  copyTimer = setTimeout(() => { note.textContent = ""; }, 4000);
});

// ---------------------------------------------------------------------------
// Start
// ---------------------------------------------------------------------------

refreshStatus();
setInterval(refreshStatus, 5000);
if (token) {
  postJSON("ping").catch(() => {});
  setInterval(() => postJSON("ping").catch(() => {}), 30000);
}

// A file dropped outside a drop area shouldn't open in the browser and
// leave the app.
window.addEventListener("dragover", (e) => e.preventDefault());
window.addEventListener("drop", (e) => e.preventDefault());
