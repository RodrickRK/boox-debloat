# Universal tablets and new UI plan

Decided with the user on 2026-12-03/04 (grill session). **v0.8 built 2026-12-04 on branch `v0.8-universal`** (local, not pushed); PR #1 merged on GitHub and into the branch. Tested in demo mode (c69, x6, unknown, android6) and with `go test`; not yet run on a real tablet.

Changes from the plan while building:
- **No `tier` field.** The `remove` list already is the reviewed bloat tier and `disable` the optional one, so a tier field would repeat it.
- **The X6 matches on model + a package** (`com.boyue.app.byreader`) instead of brand, because the X6's real `ro.product.brand` isn't known. `brand` is supported for later files.
- **The `runner` seam already existed** as the `Backend` interface in `adb.go`, so no new interface was needed for the web build.
- Unreviewed apps can be removed or brought back, not turned off.

## Starting point

- Today the tool only accepts the C69 M Star: one `apps.json`, and every other model is refused.
- PR #1 adds a second list (`apps_x6.json`), picks the list by exact model (`"X6"`), and gates Onyx-only parts behind one `onyxExtras` flag. Tested on a real X6, install included. **It merges cleanly onto the current uncommitted work; `go vet` and all 62 tests pass on the merged tree** (checked 2026-12-03 in a scratch worktree).
- Removal is `pm uninstall -k --user 0`, restore is `cmd package install-existing` (`device.go:166`).
- The user also owns a **Bridge C68HD Carta, Android 4.4.4** (Onyx-made, old firmware). It's the test tablet for old Android.

## Decisions

### 1. Two tiers of tablet

- **Known tablets:** a reviewed device file with their own lists and features.
- **Unknown tablets:** a generic safe list only; everything else listed but marked unreviewed.

### 2. Device files, built in

- A `devices/` folder, embedded with `go:embed`. No downloading lists at runtime.
- One file per tablet:

  ```json
  {
    "name": "X6 (Boyue)",
    "match": { "model": ["X6"], "brand": ["Boyue"] },
    "features": {
      "sleepPicture": { "size": [758, 1024] },
      "deGoogle": false,
      "playStore": false,
      "wifiDebug": false
    },
    "remove":    [ { "id": "...", "name": "...", "why": "...", "tier": "bloat" } ],
    "disable":   [ ... ],
    "protected": [ ... ],
    "google":    [ ... ]
  }
  ```

- `match` checks model **and** brand/manufacturer (`ro.product.model`, `ro.product.brand`, `ro.product.manufacturer`), so a generic model name like "X6" can't match the wrong tablet.
- `features` replaces `onyxExtras`. The server refuses any endpoint whose feature is off (as PR #1 does for De-Google and Play); the page hides it.
- The hard-coded "758 × 1024" in `index.html` comes from `features.sleepPicture.size`.
- **`tier` on every app:** `bloat` (removed on a real tablet, nothing broke) or `optional` (Gallery, Music and the like).
- The removal method is **not** in the file: it's chosen from the Android version at runtime (see 4).

### 3. Unknown-tablet safe list

- Built into the code, an allowlist, never guessed:
  - always: `com.android.egg`, `com.android.cts.ctsshim`, `com.android.cts.priv.ctsshim`, `com.android.bips`, `com.android.printservice.recommendation`;
  - **only if `pm list features` has no `android.hardware.telephony`:** cell broadcast packages, `com.android.smspush`, `com.android.calllogbackup`.
- Only packages actually on the tablet are shown.
- Unknown tablets get no `features` (no sleep picture, De-Google, Play switch).

### 4. Three levels of removal, on every Android version

1. **Bloat tier** (device file, or the unknown-tablet safe list): remove freely.
2. **Unreviewed** (anything else not protected, including everything on an unknown tablet): allowed behind warnings (below).
3. **Never:** `neverTouch` and the device's `protected` list. No warning unlocks these. On unknown tablets also protect the default launcher (resolved HOME activity) and the current keyboard.

**Android version gates:**

| Android | Bloat tier | Unreviewed | Apps / Files |
|---|---|---|---|
| 8 and later | yes | yes, with warnings | yes |
| 5–7 | yes | yes, with extra warnings | yes |
| 4.4 | view only until tested (v0.10) | no | yes, after the 4.4 fixes (v0.10) |

- Restore on 5–7 may work with `pm install-existing`; **unverified**. Until tested on a real tablet, the 5–7 warnings assume a restore may need a factory reset.
- "Restore all apps" must always work for whatever the tool removed.

**Warnings for unreviewed apps (all stacked):**

1. Collapsed by default: "Unreviewed apps (42)". Opening it shows a banner: these haven't been checked for this tablet; removing the wrong one can break features.
2. Each unreviewed row has a "Not reviewed" label; its checkbox reads "Remove anyway".
3. The review dialog lists unreviewed apps in their own group, and Apply stays off until "I understand this may break features on my tablet" is ticked. On Android 5–7 it adds: "Bringing these back may need a factory reset."
4. On Android 5–7, a final confirm: type `REMOVE`.
5. Every unreviewed removal is written to the activity log.

Enforce on the server too: a request to remove an unreviewed app must carry an explicit `acknowledgedUnreviewed: true` (and the typed confirm on 5–7), or it's refused.

### 5. Layout

- **Left sidebar removed.** A **top bar**: small outline tablet icon + name + Android version + status dot on the left; tabs **Debloat · Apps · Files · Tablet** in the middle (real tabs, not underlined links); Help and Activity on the right.
- **Tablet tab:** sleep picture, Google Play / Play Store install, Wi-Fi debugging, restart. Each shows only if the device file has that feature. Unknown tablets: restart and Wi-Fi only, plus "This tablet isn't reviewed yet" and the Help-add button.
- **Warnings become a banner** above the main area, each with its fix button (for example "Sleep screen won't work: Onyx sync was removed. [Bring it back]"). No more red text in the sidebar.
- **Credits** move to a small footer.

### 6. Debloat tab: summary first

- **Summary card:** "20 apps can be removed · 1 can be turned off. Nothing you use is touched." Buttons **Review and remove** and **Choose apps**.
- **Choose apps** opens the lists. Switches are replaced by a **Remove** checkbox per row, with the state in words on the right: "Installed", "Removed · Bring back", "Turned off".
- **Always kept** collapses to one line: "7 apps are always kept. Why?"
- **Google** section at the bottom of Debloat, with De-Google, only when `features.deGoogle`.
- **Unreviewed apps** collapsed below, with the warnings from 4.
- Unknown tablet summary: "4 standard Android extras can be removed. This tablet isn't reviewed yet, so its own apps are unreviewed."
- Android 4.4 summary: "Android 4.4 can't remove apps without root. You can still install apps and manage files."

### 7. Visual style

- Keep the paper, black-and-white look (serif tablet name, ink on off-white).
- The drawn tablet moves into the Tablet tab as the sleep-picture drop target, drawn at the tablet's real screen ratio from `features.sleepPicture.size`; without that feature it's a picture with no drop zone; unknown tablets get a plain generic outline.
- Tighter, even row spacing.
- Red only for destructive actions (De-Google, Delete in Files, Remove anyway). Warnings use the banner style.

### 8. "Help add this tablet"

- Shown on unknown tablets, in the Tablet tab and the Debloat summary.
- Collects: model, brand, manufacturer, Android version and SDK, firmware build (`getprop`); screen size (`wm size`); system packages (`pm list packages -s`) with names and versions; default launcher; telephony feature.
- **Strips personal data:** no serial, MAC, IMEI, account names or Wi-Fi names.
- Output: a draft device file (every app `unreviewed`) plus a summary. Two actions: **Copy**, and **Open a GitHub issue** (a "New tablet" issue form; only model and Android version go in the URL, the user pastes the data). Nothing is sent by the app itself.
- Add `devices/README.md`: how to turn the draft into a reviewed file. Rule: tag an app `bloat` only after removing it on a real tablet and checking nothing broke.

### 9. Apps and Files on other tablets

- Available on every tablet, known or unknown, on Android 4.4 and later (after the v0.10 fixes).
- **`minSdk` on each app in `recommended.json`.** Apps the tablet can't run go to a collapsed "Needs a newer Android (n)" section with the reason. Link a last-compatible version where one exists (KOReader, Librera).
- **Install checks minSdk first** with `apkinfo.go`, and says "This app needs Android 8; your tablet has 4.4" instead of adb's error.
- **Files on 4.4:** a second parser for toolbox `ls -la` output, no `--` in `mkdir`/`mv`. Test fixtures from real Bridge output.

## Build order

### v0.8 "Universal" (C69, X6 data, demo)

0. Already done 2026-12-04 (uncommitted): Kinda for KOReader added to `recommended.json` under Reading, tagged "More from me" (`plugin`, `mine` flags).
1. Commit the current uncommitted work (debloat app files only; leave `koreader/`, `launcher/`, `plans/` out unless the user says otherwise). **Needs the user's OK.**
2. Merge PR #1 on GitHub (keeps the contributor's credit). **Needs the user's OK.**
3. Back end: `devices/` folder (move `apps.json` and `apps_x6.json`), `match`, `features`, `tier`; unknown-tablet safe list and telephony check; the three levels and the server-side acknowledgement; Android version gate. Put every adb call behind one `runner` interface (shell, install, push, pull), the groundwork for the v0.9 web build. Tests for each.
4. Front end: top bar and tabs, Tablet tab, banner, summary-first Debloat, checkboxes, unreviewed section and warnings.
5. Help add this tablet, with personal data stripped. Tests that the output has no serial/MAC.
6. Demo tablets: add an unknown tablet on Android 11 and an Android 6 tablet to `--demo`, so every mode can be checked without hardware.
7. Update README and help.

### v0.9 "Web": see `web-version.md`

### v0.10 "Old Android" (needs the Bridge connected, whenever it is on hand)

8. On the Bridge, capture: `ls -la` output, `pm` usage, whether `pm uninstall --user 0`, `pm install-existing`, `pm hide`, `pm disable-user` work without root.
9. Files 4.4 parser and command changes; minSdk in `recommended.json` and the install check.
10. Decide the 4.4 Debloat mode from what step 8 shows. Turn on Android 5–7 restore claims only after testing restore on a real 5–7 tablet.

## Open items

- Whether `pm install-existing` restores apps on Android 5–7.
- Whether anything can be removed or turned off on Android 4.4 without root.
- Whether the Bridge C68HD reads a sleep picture and from where (old Onyx firmware); if so it gets a device file of its own.
