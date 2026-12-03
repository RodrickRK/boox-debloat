# Web version plan

Asked for by the user on 2026-12-04 and grilled the same day. Builds on `universal-and-ui.md`. Ships as **v0.9**, right after v0.8 Universal; Old Android moves to v0.10 and reaches the web build automatically (shared rules).

**v0.9 built 2026-12-04 on branch `v0.9-web`.** Checked in the browser in demo mode (C69, Android 6, apply, Files upload and zip download). **Not yet run against a real tablet over WebUSB.**

How it was built, and where it differs from below:
- **The whole server runs in the page**, not just the rules. `web_js.go` (build tag `js && wasm`) starts the same `Server` and hands each `/api/` request to its `http.Handler` in-process (`booxGo.request`). `app.js` only swaps `fetch` for `booxWeb.fetch`, so no `api.js` layer was needed.
- **The `Backend` is `webBackend`**, which calls `booxAdb` in `webusb/src/web.js` (Tango 2.x: shell protocol with exit codes, sync push/pull, `pm install` from `/data/local/tmp`). Wi-Fi calls return "use the app".
- **Temporary files live in an in-memory file system** (`webusb/src/memfs.js`) that Go's runtime uses as `globalThis.fs`, so uploads, installs, zips and backups work unchanged. Backups and the unreviewed-removals list (`~/.config/`) are kept in localStorage between visits.
- **The demo is the same Go demo backend**, chosen with `?demo=c69|x6|unknown|android6`; the demo bar switches tablets or leaves.
- Build: `scripts/build-site.sh` → `site/` (about 3 MB gzipped, mostly the WebAssembly). Deploy: `.github/workflows/pages.yml` on `v*` tags. **Pages has to be turned on once**: repo Settings → Pages → Source: GitHub Actions.

## Goal

Debloat a tablet from a web page, without downloading or running the app. Plug the tablet into the computer, open the site, click Connect.

## How it works

- **WebUSB + the adb protocol in the browser.** Chrome and Edge can talk to USB devices directly. An open-source adb library written in TypeScript (Tango / `@yume-chan/adb`, MIT) speaks adb over WebUSB: shell, install, push/pull and the key-approval prompt on the tablet.
- **Same rules as the app, compiled to WebAssembly.** The Go code that decides what's safe (device files, `neverTouch`, tiers, unreviewed warnings, Android version gates, `ls` parsing, APK minSdk) is built with `GOOS=js GOARCH=wasm`. Only the adb transport changes: the Go side calls a small JS bridge that runs commands over WebUSB. One set of rules, so the web version can't drift into being less safe.
  - Prerequisite: in the Go code, put every adb call behind one interface (`runner`: shell, install, push, pull). The demo mode already fakes adb, so most of this seam exists.
- **Same front end.** `web/` is reused; the API calls (`/api/...`) go to the WASM module in place of the local server. One `api.js` layer switches between the two.
- **Hosting:** a static site (GitHub Pages or Netlify). No server and no accounts. Nothing about the tablet leaves the browser.

## What works and what doesn't

| Feature | Web | Why |
|---|---|---|
| Debloat, restore | yes | adb shell |
| Install APKs | yes | the user picks the file; adb install over WebUSB |
| Files | try it; fall back to the app | adb sync protocol (see below) |
| Sleep picture | yes | push |
| Help add this tablet | yes | |
| Wi-Fi debugging / pairing | **no** | browsers can't open raw TCP connections |
| Download APKs for the user | **no** | other sites block it (CORS); link out instead, as the app already does |
| Firefox, Safari | **no** | no WebUSB; show "Use Chrome or Edge, or download the app" |
| Android phone as the host | yes (bonus) | Chrome on Android supports WebUSB over a USB-OTG cable |

## Catches to design for

- **Only one program can hold the USB connection.** If adb (or the desktop app) is running on the computer, the browser can't connect. Detect the failure and say "Close the Boox Debloat app or run `adb kill-server`, then try again."
- **Windows needs a USB driver** that WebUSB can use (WinUSB). Some tablets come up with it, some don't. Help page: how to install it with Zadig, or use the desktop app.
- **Key approval:** the tablet asks "Allow USB debugging?" the first time. The library stores its key in the browser (IndexedDB); clearing site data means approving again.
- **Big transfers** (folders in Files) are slower over WebUSB; show progress and keep the existing per-file flow.
- **Safety rules run in the page.** Someone could edit them in DevTools, but that only affects their own tablet, just like changing the app's code. The rules ship unchanged from the app.

## Build order

1. Put adb behind a `runner` interface in the Go code (also helps tests). No behaviour change. **Done during v0.8**, alongside the device-file rework.
2. Build the rules as WASM; JS bridge to `@yume-chan/adb` over WebUSB.
3. `api.js` switch: local server or WASM. Hide Wi-Fi in the web build.
4. Connect screen: browser check, Connect button, "adb is already running" and Windows-driver messages.
5. Test on the C69 (Android 11) in Chrome on macOS and Windows, then from Chrome on an Android phone.
6. Publish as a static site; the README and the app's help link to it.

## Decided (grill, 2026-12-04)

- **Web is the front door, the desktop app stays.** README and posts lead with the site; the app is for Wi-Fi, Firefox/Safari, Windows without the driver, and offline use. One codebase builds both. The site says when to switch and why.
- **Files in the browser: try it, fall back to the app.** Build Files on the adb sync protocol. If a Files action fails in the web build (USB transfer error, a folder listing that can't be read, an upload that stalls), show: "Files couldn't do this in the browser. Download the Boox Debloat app to manage files," with the download link and the error in the activity log. Don't retry silently. Debloat, Apps and Tablet keep working.

- **Hosting: GitHub Pages** from this repo, at `rodrickrk.github.io/boox-debloat`. A custom domain can be added later without other changes.

- **Deploys on release tags only** (`v*`), never on pushes to `main`. A GitHub Action builds the page and the WASM rules from the tag and publishes to Pages, so the site always matches the downloadable app.
- **"Try the demo" button** on the Connect screen: runs the existing `--demo` pretend tablet in the browser, no USB, works in any browser (phones and Safari included). A fixed bar says "Demo: nothing is sent to a tablet". After v0.8 the demo offers the C69, the X6, an unknown tablet and an Android 6 tablet.

- **Windows driver problems → the desktop app, no Zadig guide.** If the device picker is empty or connecting fails on Windows: "Your PC's USB driver doesn't let the browser reach the tablet. Download the Boox Debloat app, which works with any driver." Same for "adb already has the tablet": name the fix (close the app or `adb kill-server`) and still offer the app. One rule for the web version: if the browser can't do something, the app can.
- **No analytics or tracking** on the site (default; nothing about the tablet or the visitor leaves the browser).

## Still to test

- Does Android 4.4 (the Bridge) speak adb well enough over WebUSB? Test in v0.10 (Old Android).
