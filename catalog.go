package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// devices holds one file per reviewed tablet. c69.json is the default: its
// lists are what demo mode shows first.
//
//go:embed devices/*.json
var deviceFiles embed.FS

// App is one Android package the tool knows about.
type App struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Why  string `json:"why"`
	Core bool   `json:"core,omitempty"` // Google: removed and restored as a set
	// KeepData: De-Google keeps this app's data (the GSF ID lives in
	// Services Framework's). Apps installed after the firmware, like Play
	// Store, mustn't keep theirs: Android then refuses an older APK.
	KeepData bool `json:"keepData,omitempty"`
}

// Match says which tablets a device file is for. Every list that's given
// must match: the model, and the brand or maker if listed, and every
// package in Packages must be on the tablet. Packages tells apart tablets
// that share a generic model name, like "X6".
type Match struct {
	Model    []string `json:"model"`
	Brand    []string `json:"brand,omitempty"`
	Packages []string `json:"packages,omitempty"`
}

// SleepPicture is the size of the tablet's sleep screen.
type SleepPicture struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Features are the parts that only work on some firmware. Someone checked
// each one on a real tablet; a tablet without a device file gets none.
type Features struct {
	SleepPicture *SleepPicture `json:"sleepPicture,omitempty"`
	SleepCheck   bool          `json:"sleepCheck,omitempty"` // warn when Onyx sync (ksync) is removed
	DeGoogle     bool          `json:"deGoogle,omitempty"`
	PlayStore    bool          `json:"playStore,omitempty"` // the Google Play switch and Play Store install
}

// Catalog is one tablet's app lists and features.
type Catalog struct {
	Name     string   `json:"name"`
	Match    Match    `json:"match"`
	Features Features `json:"features"`
	// The remove list is the reviewed "bloat" tier: removed on a real
	// tablet with nothing breaking. Disable holds optional apps.
	Remove    []App `json:"remove"`
	Disable   []App `json:"disable"`
	Protected []App `json:"protected"`
	Google    []App `json:"google"` // only removed through De-Google
	// Unknown marks the stand-in list for a tablet without a device file.
	Unknown bool `json:"-"`
}

const (
	groupRemove    = "remove"
	groupDisable   = "disable"
	groupProtected = "protected"
	groupGoogle    = "google"
)

// neverTouch lists packages the tablet needs to work properly. Nothing in
// this tool removes or turns them off, whatever a request asks for. It's
// checked right before each command, on top of the catalog's own rules.
var neverTouch = map[string]bool{
	"android":                                 true,
	"com.android.systemui":                    true,
	"com.android.settings":                    true,
	"com.android.phone":                       true,
	"com.android.shell":                       true,
	"com.google.android.webview":              true, // the only WebView on the C69
	"com.android.webview":                     true,
	"com.android.permissioncontroller":        true,
	"com.google.android.permissioncontroller": true,
	"com.android.packageinstaller":            true,
	"com.google.android.packageinstaller":     true,
	"com.android.ext.services":                true,
	"com.google.android.ext.services":         true,
	"com.android.networkstack":                true,
	"com.google.android.networkstack":         true,
	"com.android.modulemetadata":              true,
	"com.google.android.modulemetadata":       true,
	"com.android.inputmethod.latin":           true,
	"com.google.android.inputmethod.latin":    true,
	"com.android.providers.settings":          true,
	"com.android.providers.downloads":         true,
	"com.android.externalstorage":             true,
	"com.android.documentsui":                 true,
}

// loadCatalog returns the default tablet's lists (the C69).
func loadCatalog() (*Catalog, error) {
	cats, err := loadCatalogs()
	if err != nil {
		return nil, err
	}
	return cats[0], nil
}

func parseCatalog(data []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("reading the app list: %w", err)
	}
	if c.Name == "" || len(c.Match.Model) == 0 {
		return nil, fmt.Errorf("a device file needs a name and at least one model")
	}
	return &c, nil
}

// loadCatalogs reads every device file, the C69 first.
func loadCatalogs() ([]*Catalog, error) {
	names, err := fs.Glob(deviceFiles, "devices/*.json")
	if err != nil {
		return nil, err
	}
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == "devices/c69.json") != (names[j] == "devices/c69.json") {
			return names[i] == "devices/c69.json"
		}
		return names[i] < names[j]
	})
	out := make([]*Catalog, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		data, err := deviceFiles.ReadFile(n)
		if err != nil {
			return nil, err
		}
		c, err := parseCatalog(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		if seen[c.Name] {
			return nil, fmt.Errorf("two device files are called %s", c.Name)
		}
		seen[c.Name] = true
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no device files")
	}
	return out, nil
}

// matches reports whether a device file is for this tablet.
func (c *Catalog) matches(t tabletInfo) bool {
	if !hasFold(c.Match.Model, t.Model) {
		return false
	}
	if len(c.Match.Brand) > 0 && !hasFold(c.Match.Brand, t.Brand) && !hasFold(c.Match.Brand, t.Maker) {
		return false
	}
	for _, p := range c.Match.Packages {
		if !t.Packages[p] {
			return false
		}
	}
	return true
}

func hasFold(list []string, v string) bool {
	if v == "" {
		return false
	}
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// catalogFor returns the reviewed lists for a tablet, or nil.
func catalogFor(cats []*Catalog, t tabletInfo) *Catalog {
	for _, c := range cats {
		if c.matches(t) {
			return c
		}
	}
	return nil
}

// supportedNames lists the reviewed tablets for messages, like "C69 M Star or X6 (Boyue)".
func supportedNames(cats []*Catalog) string {
	names := make([]string, 0, len(cats))
	for _, c := range cats {
		names = append(names, c.Name)
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// group returns which list an app is in, or "" if the tool doesn't know it.
func (c *Catalog) group(id string) string {
	for _, a := range c.Remove {
		if a.ID == id {
			return groupRemove
		}
	}
	for _, a := range c.Disable {
		if a.ID == id {
			return groupDisable
		}
	}
	for _, a := range c.Protected {
		if a.ID == id {
			return groupProtected
		}
	}
	for _, a := range c.Google {
		if a.ID == id {
			return groupGoogle
		}
	}
	return ""
}

// kept reports whether a package must never be removed or turned off.
func (c *Catalog) kept(id string) bool {
	return neverTouch[id] || lockedPrefix(id) || c.group(id) == groupProtected
}

// all returns every app in the catalog.
func (c *Catalog) all() []App {
	out := make([]App, 0, len(c.Remove)+len(c.Disable)+len(c.Protected)+len(c.Google))
	out = append(out, c.Remove...)
	out = append(out, c.Disable...)
	out = append(out, c.Protected...)
	out = append(out, c.Google...)
	return out
}
