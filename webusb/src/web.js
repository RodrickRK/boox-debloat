// The web version's start-up: an in-memory file system and the WebUSB adb
// bridge for the Go server (compiled to WebAssembly), then the same page
// script the desktop app uses.

import "./globals.js";
import "../build/wasm_exec.js";
import { Adb, AdbDaemonTransport } from "@yume-chan/adb";
import { AdbDaemonWebUsbDevice, AdbDaemonWebUsbDeviceManager } from "@yume-chan/adb-daemon-webusb";
import AdbWebCredentialStore from "@yume-chan/adb-credential-web";
import { ReadableStream } from "@yume-chan/stream-extra";
import { mkdirp, snapshot, restore } from "./memfs.js";
import { withExitCode, parseExit } from "./oldshell.js";

const HOME = "/home/web";
const KEEP = HOME + "/.config/";
const STORE = "boox-debloat-files";

mkdirp(KEEP);
try { restore(JSON.parse(localStorage.getItem(STORE) || "{}")); } catch (_) { /* nothing kept */ }

const saveFiles = () => {
  try { localStorage.setItem(STORE, JSON.stringify(snapshot(KEEP))); } catch (_) { /* storage full or blocked */ }
};

const APP_URL = "https://github.com/RodrickRK/boox-debloat/releases/latest";
const params = new URLSearchParams(location.search);
const demoKind = params.get("demo");
const isWindows = /Windows/.test(navigator.userAgent);

// ---------------------------------------------------------------------------
// adb over WebUSB
// ---------------------------------------------------------------------------

const conn = { adb: null, state: "none", serial: "", error: "" };

// What went wrong, in words, with what to do about it.
function explain(e) {
  const msg = String((e && e.message) || e);
  if (e && (e.name === "NotFoundError" || /No device selected/i.test(msg))) {
    return { kind: "cancelled", message: isWindows
      ? "No tablet was chosen. If your tablet wasn't in the list, your PC's USB driver doesn't let the browser reach it."
      : "No tablet was chosen." };
  }
  if (e instanceof AdbDaemonWebUsbDevice.DeviceBusyError || /claim|busy|in use/i.test(msg)) {
    return { kind: "busy", message: "Another program is using the tablet's USB connection, usually adb or the Boox Debloat app. Close the app, or run adb kill-server, then try again." };
  }
  if (isWindows && (e.name === "SecurityError" || e.name === "NetworkError" || /access denied/i.test(msg))) {
    return { kind: "driver", message: "Your PC's USB driver doesn't let the browser reach the tablet." };
  }
  return { kind: "other", message: "Couldn't connect to the tablet: " + msg };
}

async function useDevice(device) {
  conn.serial = device.serial;
  conn.error = "";
  const connection = await device.connect();
  // The tablet shows "Allow USB debugging?" now, the first time.
  conn.state = "unauthorized";
  const transport = await AdbDaemonTransport.authenticate({
    serial: device.serial,
    connection,
    credentialStore: new AdbWebCredentialStore("Boox Debloat"),
  });
  const adb = new Adb(transport);
  conn.adb = adb;
  conn.state = "device";
  adb.disconnected.then(() => {
    if (conn.adb === adb) Object.assign(conn, { adb: null, state: "none" });
  });
}

async function connectWith(device) {
  try {
    await useDevice(device);
  } catch (e) {
    Object.assign(conn, { adb: null, state: "none" });
    const ex = explain(e);
    conn.error = ex.message;
    const err = new Error(ex.message);
    err.kind = ex.kind;
    throw err;
  }
}

function need() {
  if (!conn.adb) throw new Error("The tablet was disconnected.");
  return conn.adb;
}

function streamOf(bytes) {
  let i = 0;
  return new ReadableStream({
    pull(c) {
      if (i >= bytes.length) { c.close(); return; }
      c.enqueue(bytes.subarray(i, i + 65536));
      i += 65536;
    },
  });
}

async function withSync(fn) {
  const sync = await need().sync();
  try { return await fn(sync); } finally { await sync.dispose(); }
}

async function shell(cmd) {
  const adb = need();
  const sp = adb.subprocess.shellProtocol;
  if (sp && sp.isSupported) {
    const r = await sp.spawnWaitText(cmd);
    return { out: r.stdout + r.stderr, code: r.exitCode };
  }
  // Before Android 7: the plain shell service (see oldshell.js).
  const socket = await adb.createSocket("shell:" + withExitCode(cmd));
  const decoder = new TextDecoder();
  let text = "";
  const reader = socket.readable.getReader();
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    text += decoder.decode(value, { stream: true });
  }
  return parseExit(text + decoder.decode());
}

const shQuote = (s) => "'" + s.replace(/'/g, "'\\''") + "'";

// The calls web_js.go makes. Each returns a promise, except devices().
globalThis.booxAdb = {
  devices: () => (conn.state === "none" ? [] : [{ serial: conn.serial || "usb", state: conn.state }]),
  shell,
  push: (remote, bytes) => withSync((s) => s.write({ filename: remote, file: streamOf(bytes), permission: 0o644 })),
  pull: (remote) => withSync(async (s) => {
    const parts = [];
    let size = 0;
    const reader = s.read(remote).getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      parts.push(value);
      size += value.length;
    }
    const out = new Uint8Array(size);
    let off = 0;
    for (const p of parts) { out.set(p, off); off += p.length; }
    return out;
  }),
  stat: (remote) => withSync(async (s) => ({ dir: await s.isDirectory(remote) })),
  list: (remote) => withSync(async (s) =>
    (await s.readdir(remote)).map((e) => e.name).filter((n) => n !== "." && n !== "..")),
  install: async (bytes) => {
    const tmp = "/data/local/tmp/boox-debloat-install.apk";
    await globalThis.booxAdb.push(tmp, bytes);
    try {
      return await shell("pm install -r " + shQuote(tmp));
    } finally {
      await shell("rm -f " + shQuote(tmp)).catch(() => {});
    }
  },
  reboot: async () => { await need().power.reboot().catch(() => {}); },
};

// ---------------------------------------------------------------------------
// What app.js uses: requests to the Go server, connecting, the demo
// ---------------------------------------------------------------------------

async function bodyBytes(opts) {
  const b = opts.body;
  if (b == null) return { bytes: null };
  if (typeof b === "string") return { bytes: new TextEncoder().encode(b) };
  // FormData and the rest: let the browser encode it, multipart boundary included.
  const req = new Request(location.href, { method: "POST", body: b });
  return { bytes: new Uint8Array(await req.arrayBuffer()), type: req.headers.get("Content-Type") };
}

let started;
const goReady = new Promise((resolve) => { globalThis.booxGoReady = resolve; });

globalThis.booxWeb = {
  usb: !!navigator.usb,
  windows: isWindows,
  demo: demoKind,
  appURL: APP_URL,
  get error() { return conn.error; },
  async fetch(url, opts = {}) {
    await started;
    const { bytes, type } = await bodyBytes(opts);
    const headers = Object.entries(opts.headers || {});
    if (type) headers.push(["Content-Type", type]);
    const r = await globalThis.booxGo.request(opts.method || "GET", url, headers, bytes);
    if (opts.method && opts.method !== "GET") saveFiles();
    return new Response(r.status === 204 ? null : r.body, { status: r.status, headers: r.headers || [] });
  },
  async connect() {
    if (!navigator.usb) throw new Error("This browser can't use USB.");
    let device;
    try {
      device = await AdbDaemonWebUsbDeviceManager.BROWSER.requestDevice();
    } catch (e) {
      const ex = explain(e);
      const err = new Error(ex.message);
      err.kind = ex.kind;
      throw err;
    }
    if (!device) {
      const ex = explain({ name: "NotFoundError" });
      const err = new Error(ex.message);
      err.kind = ex.kind;
      throw err;
    }
    await connectWith(device);
  },
  startDemo(kind) { location.search = "?demo=" + encodeURIComponent(kind || "c69"); },
  leaveDemo() { location.search = ""; },
};

// A tablet this browser was allowed to use before connects without asking.
async function reconnect() {
  if (!navigator.usb || demoKind) return;
  try {
    const list = await AdbDaemonWebUsbDeviceManager.BROWSER.getDevices();
    if (list.length === 1 && conn.state === "none") await connectWith(list[0]).catch(() => {});
  } catch (_) { /* nothing allowed yet */ }
}

if (navigator.usb) {
  navigator.usb.addEventListener("connect", () => reconnect());
  navigator.usb.addEventListener("disconnect", () => {
    // The adb transport notices too; this makes it immediate.
    if (conn.adb) conn.adb.close().catch(() => {});
  });
}

started = (async () => {
  const go = new globalThis.Go();
  go.env = { HOME, TMPDIR: "/tmp" };
  const res = await WebAssembly.instantiateStreaming(fetch("boox.wasm"), go.importObject);
  go.run(res.instance);
  await goReady;
  globalThis.booxGo.start(demoKind ? "demo" : "usb", demoKind || "");
})();

started.then(() => {
  reconnect();
  const s = document.createElement("script");
  s.src = "app.js";
  document.body.append(s);
}).catch((e) => {
  document.body.textContent = "The page couldn't start: " + e.message;
});
