package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed apps.json
var appsJSON []byte

// apps_x6.json is the Boyue-built X6 (Android 8.1). Its lists were checked
// on a real X6, firmware Read-V3.1.0.
//
//go:embed apps_x6.json
var appsX6JSON []byte

// catalogFiles are the supported tablets, in order. The first is the default:
// it's shown, read-only, when an unsupported device is connected.
var catalogFiles = [][]byte{appsJSON, appsX6JSON}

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

// Catalog holds the app lists from apps.json.
type Catalog struct {
	Model string `json:"model"`
	// Name is what the page calls the tablet, like "C69 M Star".
	Name string `json:"name"`
	// OnyxExtras turns on the parts that only work on Onyx firmware: the
	// sleep-picture setter, the sleep-screen check, De-Google and the Google
	// Play switch.
	OnyxExtras bool  `json:"onyxExtras,omitempty"`
	Remove     []App `json:"remove"`
	Disable    []App `json:"disable"`
	Protected  []App `json:"protected"`
	Google     []App `json:"google"` // only removed through De-Google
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

func loadCatalog() (*Catalog, error) {
	return parseCatalog(appsJSON)
}

func parseCatalog(data []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("reading the app list: %w", err)
	}
	if c.Model == "" {
		return nil, fmt.Errorf("an app list has no model")
	}
	return &c, nil
}

// loadCatalogs reads every supported tablet's app list.
func loadCatalogs() ([]*Catalog, error) {
	out := make([]*Catalog, 0, len(catalogFiles))
	seen := map[string]bool{}
	for _, data := range catalogFiles {
		c, err := parseCatalog(data)
		if err != nil {
			return nil, err
		}
		if seen[c.Model] {
			return nil, fmt.Errorf("two app lists are for %s", c.Model)
		}
		seen[c.Model] = true
		out = append(out, c)
	}
	return out, nil
}

// catalogFor returns the app list for a model, or nil if it isn't supported.
func catalogFor(cats []*Catalog, model string) *Catalog {
	for _, c := range cats {
		if c.Model == model {
			return c
		}
	}
	return nil
}

// supportedNames lists the supported tablets for messages, like "C69 M Star or X6 (Boyue)".
func supportedNames(cats []*Catalog) string {
	names := make([]string, 0, len(cats))
	for _, c := range cats {
		name := c.Name
		if name == "" {
			name = c.Model
		}
		names = append(names, name)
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
	return neverTouch[id] || c.group(id) == groupProtected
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
