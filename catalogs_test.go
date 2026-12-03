package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testCatalogs(t *testing.T) []*Catalog {
	t.Helper()
	cats, err := loadCatalogs()
	if err != nil {
		t.Fatal(err)
	}
	return cats
}

func TestCatalogsLoad(t *testing.T) {
	cats := testCatalogs(t)
	if len(cats) != 2 || cats[0].Name != "C69 M Star" || cats[1].Name != "X6 (Boyue)" {
		t.Fatalf("want the C69 first, then the X6; got %d lists", len(cats))
	}
	if got := supportedNames(cats); got != "C69 M Star or X6 (Boyue)" {
		t.Errorf("supportedNames = %q", got)
	}
	c69, x6 := cats[0].Features, cats[1].Features
	if c69.SleepPicture == nil || c69.SleepPicture.Width != 758 || !c69.DeGoogle || !c69.PlayStore || !c69.SleepCheck {
		t.Errorf("the C69 should have every feature: %+v", c69)
	}
	if x6.SleepPicture != nil || x6.DeGoogle || x6.PlayStore || x6.SleepCheck {
		t.Errorf("the X6 should have no Onyx features: %+v", x6)
	}
}

// Every list follows the same rules as the C69's: no app in two groups,
// every app explained, and nothing the tablet needs offered for removal.
func TestEveryCatalogIsSafe(t *testing.T) {
	for _, c := range testCatalogs(t) {
		seen := map[string]string{}
		for _, list := range []struct {
			name string
			apps []App
		}{{"remove", c.Remove}, {"disable", c.Disable}, {"protected", c.Protected}, {"google", c.Google}} {
			for _, a := range list.apps {
				if prev, ok := seen[a.ID]; ok {
					t.Errorf("%s: %s is in both %s and %s", c.Name, a.ID, prev, list.name)
				}
				seen[a.ID] = list.name
				if a.Name == "" || a.Why == "" {
					t.Errorf("%s: %s needs a name and a reason", c.Name, a.ID)
				}
				if (list.name == "remove" || list.name == "disable") && (neverTouch[a.ID] || lockedPrefix(a.ID)) {
					t.Errorf("%s: %s is never touched, so it can't be in %s", c.Name, a.ID, list.name)
				}
			}
		}
	}
}

func info(model string, pkgs ...string) tabletInfo {
	t := tabletInfo{Model: model, SDK: 30, Packages: map[string]bool{}, System: map[string]bool{}}
	for _, p := range pkgs {
		t.Packages[p], t.System[p] = true, true
	}
	return t
}

func TestCatalogFor(t *testing.T) {
	cats := testCatalogs(t)
	if c := catalogFor(cats, info("X6", "com.boyue.app.byreader")); c == nil || c.Name != "X6 (Boyue)" {
		t.Fatal("the X6 should be recognised")
	}
	if catalogFor(cats, info("X6")) != nil {
		t.Error("another tablet called X6, without Boyue's reader, must not get the X6's list")
	}
	if catalogFor(cats, info("C69_M_STAR")) == nil {
		t.Fatal("the C69 should be recognised")
	}
	if catalogFor(cats, info("")) != nil || catalogFor(cats, info("Mystery")) != nil {
		t.Error("unknown models must not match")
	}
}

func TestX6Rules(t *testing.T) {
	x6 := catalogFor(testCatalogs(t), info("X6", "com.boyue.app.byreader"))
	if err := validate(x6, []Change{{ID: "com.DeviceTest", Action: actRemove}}, rules{SDK: 27}); err != nil {
		t.Errorf("the factory test should be removable on the X6: %v", err)
	}
	for _, ch := range []Change{
		{ID: "com.boyue.app.byreader", Action: actRemove}, // the X6's home screen
		{ID: "com.android.gallery3d", Action: actRemove},  // only turned off, never removed
		{ID: "com.onyx.mail", Action: actRemove},          // a C69 app, not on the X6's list
	} {
		if validate(x6, []Change{ch}, rules{SDK: 27}) == nil {
			t.Errorf("%s %s should be refused on the X6", ch.Action, ch.ID)
		}
	}
	if !x6.kept("com.boyue.app.byreader") || !x6.kept("com.boyue.filemanager") {
		t.Error("the X6's reader and file manager must always be kept")
	}
}

func demoServer(t *testing.T, key string) *Server {
	t.Helper()
	cats := testCatalogs(t)
	tab, ok := demoTabletFor(key)
	if !ok {
		t.Fatal("no demo tablet", key)
	}
	var c *Catalog
	for _, x := range cats {
		if strings.EqualFold(x.Match.Model[0], tab.Model) {
			c = x
		}
	}
	return &Server{cats: cats, be: newDemoTablet(tab, c), token: "t", host: "127.0.0.1:1", log: newActivityLog(), demo: true}
}

func getStatus(t *testing.T, s *Server) statusResp {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleStatus(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	var got statusResp
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func getApps(t *testing.T, s *Server) appsResp {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleApps(rec, httptest.NewRequest(http.MethodGet, "/api/apps", nil))
	var got appsResp
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(rec.Body.String(), err)
	}
	return got
}

func apply(t *testing.T, s *Server, body any) *httptest.ResponseRecorder {
	t.Helper()
	data, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	s.handleApply(rec, httptest.NewRequest(http.MethodPost, "/api/apply", bytes.NewReader(data)))
	return rec
}

func TestStatusNamesTheTablet(t *testing.T) {
	for _, tc := range []struct {
		key, name        string
		known, canRemove bool
		strict, picture  bool
	}{
		{"c69", "C69 M Star", true, true, false, true},
		{"x6", "X6 (Boyue)", true, true, false, false},
		{"unknown", "Inkpad Lite", false, true, false, false},
		{"android6", "Reader 6 Pro", false, true, true, false},
	} {
		got := getStatus(t, demoServer(t, tc.key))
		if !got.Supported || got.Name != tc.name || got.Known != tc.known || got.CanRemove != tc.canRemove || got.Strict != tc.strict || (got.Features.SleepPicture != nil) != tc.picture {
			t.Errorf("%s: %+v", tc.key, got)
		}
	}
}

func TestOnyxOnlyFeaturesAreOffElsewhere(t *testing.T) {
	for _, key := range []string{"x6", "unknown"} {
		s := demoServer(t, key)
		rec := httptest.NewRecorder()
		s.handleEnablePlay(rec, httptest.NewRequest(http.MethodPost, "/api/enable-play", nil))
		if rec.Code != http.StatusConflict {
			t.Errorf("Google Play on %s: %d %s", key, rec.Code, rec.Body.String())
		}
		rec = httptest.NewRecorder()
		s.handleDegoogle(rec, httptest.NewRequest(http.MethodPost, "/api/degoogle", strings.NewReader(`{"keep":[]}`)))
		if rec.Code != http.StatusConflict {
			t.Errorf("De-Google on %s: %d %s", key, rec.Code, rec.Body.String())
		}
	}
}

func TestX6AppsComeFromItsOwnList(t *testing.T) {
	got := getApps(t, demoServer(t, "x6"))
	if len(got.Remove) != 13 || got.Remove[0].ID != "com.DeviceTest" || len(got.Google) != 0 {
		t.Errorf("want the X6's 13 removable apps and no Google list, got %d and %d", len(got.Remove), len(got.Google))
	}
}

func TestUnknownTabletGetsOnlyGenericExtras(t *testing.T) {
	got := getApps(t, demoServer(t, "unknown"))
	if len(got.Remove) != len(genericRemove)+len(genericNoPhone) {
		t.Errorf("an unknown tablet without phone hardware gets the generic extras, got %d", len(got.Remove))
	}
	for _, a := range got.Remove {
		if strings.HasPrefix(a.ID, "com.example.") {
			t.Errorf("%s is the tablet's own app; it must not be in the safe list", a.ID)
		}
	}
	unrev := map[string]bool{}
	for _, a := range got.Unreviewed {
		unrev[a.ID] = true
	}
	if !unrev["com.example.ereader.store"] {
		t.Error("the tablet's own store should be listed as unreviewed")
	}
	for _, id := range []string{"com.example.ereader.home", "com.android.providers.media", "com.android.settings", "com.android.inputmethod.latin"} {
		if unrev[id] {
			t.Errorf("%s must never be offered, not even as unreviewed", id)
		}
	}
}

func TestPhoneExtrasNeedNoPhone(t *testing.T) {
	c := genericCatalog(info("Phone tablet", "com.android.egg", "com.android.smspush"))
	if len(c.Remove) != 2 {
		t.Fatalf("no phone hardware: both should be offered, got %d", len(c.Remove))
	}
	ti := info("Phone tablet", "com.android.egg", "com.android.smspush")
	ti.Phone = true
	if c := genericCatalog(ti); len(c.Remove) != 1 || c.Remove[0].ID != "com.android.egg" {
		t.Errorf("with phone hardware, SMS push must not be offered: %+v", c.Remove)
	}
}

func TestUnreviewedNeedsAcknowledgement(t *testing.T) {
	s := demoServer(t, "unknown")
	ch := []Change{{ID: "com.example.ereader.store", Action: actRemove}}
	if rec := apply(t, s, map[string]any{"changes": ch}); rec.Code != http.StatusBadRequest {
		t.Errorf("without the tick box: %d %s", rec.Code, rec.Body.String())
	}
	rec := apply(t, s, map[string]any{"changes": ch, "acknowledgedUnreviewed": true})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("with the tick box: %d %s", rec.Code, rec.Body.String())
	}
	// Restore all brings back what the tool removed.
	rr := httptest.NewRecorder()
	s.handleRestoreAll(rr, httptest.NewRequest(http.MethodPost, "/api/restore-all", nil))
	if !strings.Contains(rr.Body.String(), "com.example.ereader.store") {
		t.Errorf("Restore all should bring back the unreviewed app: %s", rr.Body.String())
	}
}

func TestStrictAndroidNeedsTypedConfirm(t *testing.T) {
	s := demoServer(t, "android6")
	ch := []Change{{ID: "com.example.oldreader.shop", Action: actRemove}}
	if rec := apply(t, s, map[string]any{"changes": ch, "acknowledgedUnreviewed": true}); rec.Code != http.StatusBadRequest {
		t.Errorf("Android 6 without REMOVE: %d %s", rec.Code, rec.Body.String())
	}
	if rec := apply(t, s, map[string]any{"changes": ch, "acknowledgedUnreviewed": true, "confirm": "REMOVE"}); rec.Code != http.StatusOK {
		t.Errorf("Android 6 with REMOVE: %d %s", rec.Code, rec.Body.String())
	}
	// The bloat tier needs neither.
	if rec := apply(t, s, map[string]any{"changes": []Change{{ID: "com.android.egg", Action: actRemove}}}); rec.Code != http.StatusOK {
		t.Errorf("Android 6 bloat: %d %s", rec.Code, rec.Body.String())
	}
}

func TestOldAndroidIsViewOnly(t *testing.T) {
	c := genericCatalog(info("Old", "com.android.egg"))
	if validate(c, []Change{{ID: "com.android.egg", Action: actRemove}}, rules{SDK: 19}) == nil {
		t.Error("Android 4.4 must not remove apps")
	}
	if err := validate(c, []Change{{ID: "com.android.egg", Action: actRestore}}, rules{SDK: 19}); err != nil {
		t.Errorf("bringing apps back is always allowed: %v", err)
	}
	if got := strings.Join(restoreArgs(23, "x"), " "); got != "pm install-existing x" {
		t.Errorf("Android 6 restore = %q", got)
	}
	if got := strings.Join(restoreArgs(30, "x"), " "); got != "cmd package install-existing x" {
		t.Errorf("Android 11 restore = %q", got)
	}
}

func TestProtectedNeverRemovableEvenAcknowledged(t *testing.T) {
	s := demoServer(t, "c69")
	for _, id := range []string{"com.onyx.android.ksync", "com.android.settings", "com.android.providers.media"} {
		rec := apply(t, s, map[string]any{"changes": []Change{{ID: id, Action: actRemove}}, "acknowledgedUnreviewed": true, "confirm": "REMOVE"})
		if rec.Code == http.StatusOK {
			t.Errorf("%s was removable: %s", id, rec.Body.String())
		}
	}
}

func TestParseGetprop(t *testing.T) {
	p := parseGetprop("[ro.product.model]: [C69_M_STAR]\n[ro.build.version.sdk]: [30]\n[empty]: []\njunk\n")
	if p["ro.product.model"] != "C69_M_STAR" || p["ro.build.version.sdk"] != "30" || p["empty"] != "" {
		t.Errorf("%v", p)
	}
	if pkgOf("priority=0 match=0x1\ncom.onyx/.Launcher\n") != "com.onyx" || pkgOf("null") != "" {
		t.Error("pkgOf")
	}
}

func TestTabletReportIsPrivate(t *testing.T) {
	s := demoServer(t, "unknown")
	rec := httptest.NewRecorder()
	s.handleTabletReport(rec, httptest.NewRequest(http.MethodGet, "/api/tablet-report", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, body)
	}
	if strings.Contains(body, "DEMO-INKPAD") {
		t.Error("the report must not contain the serial number")
	}
	var got struct {
		Report tabletReport `json:"report"`
		Issue  string       `json:"issue"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	d := got.Report.Draft
	if d.Match.Model[0] != "Inkpad Lite" || len(d.Remove) == 0 || got.Report.Details.Screen != "758x1024" {
		t.Errorf("draft: %+v details: %+v", d, got.Report.Details)
	}
	found := false
	for _, id := range d.Unreviewed {
		found = found || id == "com.example.ereader.store"
		if id == "com.example.ereader.home" || id == "com.android.providers.media" {
			t.Errorf("%s must not be in the unreviewed list", id)
		}
	}
	if !found {
		t.Error("the tablet's own store should be listed for review")
	}
	if strings.Contains(got.Issue, "ereader.store") || !strings.Contains(got.Issue, "Inkpad") {
		t.Errorf("the issue link carries only the model and Android version: %s", got.Issue)
	}
}

func TestScrub(t *testing.T) {
	in := "serial ABC123 mac 18:93:7f:77:99:1e imei 358240051111110 build 2021-12-01_22-22"
	got := scrub(in, "ABC123")
	if strings.Contains(got, "ABC123") || strings.Contains(got, "18:93") || strings.Contains(got, "358240051111110") || !strings.Contains(got, "2021-12-01_22-22") {
		t.Errorf("scrub = %q", got)
	}
}
