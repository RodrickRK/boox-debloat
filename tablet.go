package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Android versions that change what the tool may do.
const (
	sdkLollipop = 21 // Android 5: first version where apps can be removed for the user
	sdkNougat   = 24 // Android 7: `cmd package` exists
	sdkOreo     = 26 // Android 8: removing and bringing back is fully reliable
)

// canRemove reports whether apps can be removed or turned off at all.
// Android 4.4 can't without root, so it's view only.
func canRemove(sdk int) bool { return sdk >= sdkLollipop }

// strictAndroid is Android 5 to 7: bringing an unreviewed app back may need
// a factory reset, so those removals need a typed confirm too.
func strictAndroid(sdk int) bool { return sdk >= sdkLollipop && sdk < sdkOreo }

// tabletInfo is what the tool reads about the connected tablet.
type tabletInfo struct {
	Serial   string
	Model    string
	Brand    string
	Maker    string
	Firmware string
	Android  string
	SDK      int
	ABI      string
	Phone    bool   // has phone hardware (android.hardware.telephony)
	Launcher string // the home screen app
	Keyboard string // the current keyboard app
	Packages map[string]bool
	System   map[string]bool // packages that came with the firmware
}

// parseGetprop reads `getprop` output: lines like "[name]: [value]".
func parseGetprop(out string) map[string]string {
	props := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		k, v, ok := strings.Cut(line, "]: [")
		if !ok || !strings.HasPrefix(k, "[") || !strings.HasSuffix(v, "]") {
			continue
		}
		props[k[1:]] = v[:len(v)-1]
	}
	return props
}

// pkgOf returns the package in "pkg/.Activity" or "pkg/pkg.Service".
func pkgOf(component string) string {
	component = strings.TrimSpace(component)
	if i := strings.LastIndex(component, "\n"); i >= 0 {
		component = strings.TrimSpace(component[i+1:])
	}
	p, _, ok := strings.Cut(component, "/")
	if !ok || strings.ContainsAny(p, " =:") {
		return ""
	}
	return p
}

// readTablet reads everything the tool needs to know about the tablet.
func readTablet(b Backend, serial string) (tabletInfo, error) {
	t := tabletInfo{Serial: serial}
	out, err := b.Shell(serial, "getprop")
	if err != nil {
		return t, fmt.Errorf("reading the tablet's details: %w", err)
	}
	p := parseGetprop(out)
	t.Model = p["ro.product.model"]
	t.Brand = p["ro.product.brand"]
	t.Maker = p["ro.product.manufacturer"]
	t.Firmware = p["ro.build.display.id"]
	t.Android = p["ro.build.version.release"]
	t.ABI = p["ro.product.cpu.abi"]
	t.SDK, _ = strconv.Atoi(p["ro.build.version.sdk"])

	if t.Packages, err = listPackages(b, serial, "-u"); err != nil {
		return t, err
	}
	if t.System, err = listPackages(b, serial, "-s", "-u"); err != nil {
		return t, err
	}
	if f, err := b.Shell(serial, "pm", "list", "features"); err == nil {
		for _, line := range strings.Split(f, "\n") {
			if strings.TrimSpace(line) == "feature:android.hardware.telephony" {
				t.Phone = true
			}
		}
	}
	if t.SDK >= sdkNougat {
		if out, err := b.Shell(serial, "cmd", "package", "resolve-activity", "--brief", "-a", "android.intent.action.MAIN", "-c", "android.intent.category.HOME"); err == nil {
			t.Launcher = pkgOf(out)
		}
	}
	if out, err := b.Shell(serial, "settings", "get", "secure", "default_input_method"); err == nil {
		t.Keyboard = pkgOf(out)
	}
	return t, nil
}

// tabletCache keeps what readTablet found for a short while, so one page
// load doesn't ask the tablet the same things many times.
type tabletCache struct {
	info tabletInfo
	at   time.Time
}

const tabletCacheFor = 15 * time.Second

// tablet returns the connected tablet's details. Caller holds s.mu.
func (s *Server) tablet(serial string) (tabletInfo, error) {
	if c, ok := s.tablets[serial]; ok && time.Since(c.at) < tabletCacheFor {
		return c.info, nil
	}
	t, err := readTablet(s.be, serial)
	if err != nil {
		return t, err
	}
	if s.tablets == nil {
		s.tablets = map[string]tabletCache{}
	}
	s.tablets[serial] = tabletCache{info: t, at: time.Now()}
	return t, nil
}

// forgetTablet drops the cached details after apps change. Caller holds s.mu.
func (s *Server) forgetTablet(serial string) { delete(s.tablets, serial) }

// ---------------------------------------------------------------------------
// Tablets without a device file
// ---------------------------------------------------------------------------

// genericRemove are standard Android extras that are safe to remove on any
// tablet. It's a fixed list: nothing is guessed.
var genericRemove = []App{
	{ID: "com.android.egg", Name: "Android Easter egg", Why: "A hidden mini game in Settings"},
	{ID: "com.android.cts.ctsshim", Name: "Android test component", Why: "Only used for Google's compatibility tests"},
	{ID: "com.android.cts.priv.ctsshim", Name: "Android test component (system)", Why: "Only used for Google's compatibility tests"},
	{ID: "com.android.bips", Name: "Built-in print service", Why: "Printing isn't used on e-readers"},
	{ID: "com.android.printservice.recommendation", Name: "Print service suggestions", Why: "Printing isn't used on e-readers"},
}

// genericNoPhone are only offered when the tablet has no phone hardware.
var genericNoPhone = []App{
	{ID: "com.android.cellbroadcastreceiver", Name: "Emergency alerts", Why: "Needs a SIM card, which this tablet doesn't have"},
	{ID: "com.android.cellbroadcastreceiver.module", Name: "Emergency alerts module", Why: "Needs a SIM card, which this tablet doesn't have"},
	{ID: "com.android.cellbroadcastservice", Name: "Emergency alert service", Why: "Needs a SIM card, which this tablet doesn't have"},
	{ID: "com.android.smspush", Name: "SMS push messages", Why: "The tablet has no text messages"},
	{ID: "com.android.calllogbackup", Name: "Call log backup", Why: "The tablet has no phone calls"},
}

// lockedPrefixes are packages no request may remove on any tablet: they
// hold the tablet's settings, media index, contacts and other data stores.
var lockedPrefixes = []string{"com.android.providers.", "com.google.android.providers.", "com.android.server."}

func lockedPrefix(id string) bool {
	for _, p := range lockedPrefixes {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

var friendlyNames = map[string]string{
	"android":                              "Android system",
	"com.android.systemui":                 "System UI",
	"com.android.settings":                 "Settings",
	"com.android.webview":                  "WebView",
	"com.google.android.webview":           "WebView",
	"com.android.documentsui":              "Files picker",
	"com.android.packageinstaller":         "Package installer",
	"com.google.android.packageinstaller":  "Package installer",
	"com.android.inputmethod.latin":        "Keyboard",
	"com.google.android.inputmethod.latin": "Keyboard",
}

// genericCatalog is the stand-in for a tablet without a device file: the
// safe extras it has, and what Android needs listed as always kept.
func genericCatalog(t tabletInfo) *Catalog {
	name := t.Model
	if name == "" {
		name = "This tablet"
	}
	c := &Catalog{Name: name, Unknown: true}
	add := func(apps []App) {
		for _, a := range apps {
			if t.Packages[a.ID] {
				c.Remove = append(c.Remove, a)
			}
		}
	}
	add(genericRemove)
	if !t.Phone {
		add(genericNoPhone)
	}
	kept := map[string]string{}
	for id := range neverTouch {
		if t.Packages[id] {
			kept[id] = "Android needs this to work"
		}
	}
	if t.Launcher != "" {
		kept[t.Launcher] = "The tablet's home screen"
	}
	if t.Keyboard != "" {
		kept[t.Keyboard] = "The keyboard you use"
	}
	ids := make([]string, 0, len(kept))
	for id := range kept {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		n := friendlyNames[id]
		if n == "" {
			n = id
		}
		c.Protected = append(c.Protected, App{ID: id, Name: n, Why: kept[id]})
	}
	return c
}

// catalogOf returns the lists for the connected tablet: its device file,
// or the generic stand-in. Caller holds s.mu.
func (s *Server) catalogOf(serial string) (*Catalog, tabletInfo, error) {
	t, err := s.tablet(serial)
	if err != nil {
		return nil, t, err
	}
	if c := catalogFor(s.cats, t); c != nil {
		return c, t, nil
	}
	return genericCatalog(t), t, nil
}

// unreviewed lists firmware apps nobody has checked for this tablet. They
// can be removed only behind warnings. The tablet's own needs (neverTouch,
// the protected list, data stores, its home screen and keyboard) are never
// on it.
func unreviewed(c *Catalog, t tabletInfo) []App {
	var out []App
	for id := range t.System {
		if c.group(id) != "" || c.kept(id) || id == t.Launcher || id == t.Keyboard {
			continue
		}
		out = append(out, App{ID: id, Name: id, Why: "Not reviewed for this tablet"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func idSet(apps []App) map[string]bool {
	m := make(map[string]bool, len(apps))
	for _, a := range apps {
		m[a.ID] = true
	}
	return m
}
