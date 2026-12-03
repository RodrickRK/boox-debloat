package main

import (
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
	if len(cats) != 2 || cats[0].Model != "C69_M_STAR" || cats[1].Model != "X6" {
		t.Fatalf("want the C69 first, then the X6; got %d lists", len(cats))
	}
	if got := supportedNames(cats); got != "C69 M Star or X6 (Boyue)" {
		t.Errorf("supportedNames = %q", got)
	}
	if !cats[0].OnyxExtras || cats[1].OnyxExtras {
		t.Error("only the C69 should have the Onyx extras")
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
					t.Errorf("%s: %s is in both %s and %s", c.Model, a.ID, prev, list.name)
				}
				seen[a.ID] = list.name
				if a.Name == "" || a.Why == "" {
					t.Errorf("%s: %s needs a name and a reason", c.Model, a.ID)
				}
				if (list.name == "remove" || list.name == "disable") && neverTouch[a.ID] {
					t.Errorf("%s: %s is never touched, so it can't be in %s", c.Model, a.ID, list.name)
				}
			}
		}
		if c.Name == "" {
			t.Errorf("%s needs a name for the page", c.Model)
		}
	}
}

func TestCatalogFor(t *testing.T) {
	cats := testCatalogs(t)
	if c := catalogFor(cats, "X6"); c == nil || c.Name != "X6 (Boyue)" {
		t.Fatal("the X6 should be supported")
	}
	if catalogFor(cats, "C69_M_STAR") == nil {
		t.Fatal("the C69 should be supported")
	}
	if catalogFor(cats, "x6") != nil || catalogFor(cats, "") != nil {
		t.Error("models must match exactly")
	}
}

func TestX6Rules(t *testing.T) {
	x6 := catalogFor(testCatalogs(t), "X6")
	if err := validate(x6, []Change{{ID: "com.DeviceTest", Action: actRemove}}); err != nil {
		t.Errorf("the factory test should be removable on the X6: %v", err)
	}
	for _, ch := range []Change{
		{ID: "com.boyue.app.byreader", Action: actRemove}, // the X6's home screen
		{ID: "com.android.gallery3d", Action: actRemove},  // only turned off, never removed
		{ID: "com.onyx.mail", Action: actRemove},          // a C69 app, not on the X6's list
	} {
		if validate(x6, []Change{ch}) == nil {
			t.Errorf("%s %s should be refused on the X6", ch.Action, ch.ID)
		}
	}
	if !x6.kept("com.boyue.app.byreader") || !x6.kept("com.boyue.filemanager") {
		t.Error("the X6's reader and file manager must always be kept")
	}
}

// modelBackend is the demo tablet reporting another model.
type modelBackend struct {
	*demoBackend
	model string
}

func (m modelBackend) Shell(serial string, args ...string) (string, error) {
	if strings.Join(args, " ") == "getprop ro.product.model" {
		return m.model + "\n", nil
	}
	return m.demoBackend.Shell(serial, args...)
}

func modelServer(t *testing.T, model string) *Server {
	cats := testCatalogs(t)
	return &Server{cats: cats, be: modelBackend{newDemoBackend(cats[0]), model}, token: "t", host: "127.0.0.1:1", log: newActivityLog()}
}

func TestStatusNamesTheTablet(t *testing.T) {
	for _, tc := range []struct {
		model, name string
		supported   bool
		onyx        bool
	}{
		{"C69_M_STAR", "C69 M Star", true, true},
		{"X6", "X6 (Boyue)", true, false},
		{"Mystery", "", false, false},
	} {
		rec := httptest.NewRecorder()
		modelServer(t, tc.model).handleStatus(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
		var got statusResp
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Supported != tc.supported || got.Name != tc.name || got.OnyxExtras != tc.onyx {
			t.Errorf("%s: supported %v, name %q, onyx %v", tc.model, got.Supported, got.Name, got.OnyxExtras)
		}
		if got.Expected != "C69 M Star or X6 (Boyue)" {
			t.Errorf("expected = %q", got.Expected)
		}
	}
}

func TestChangesNeedASupportedTablet(t *testing.T) {
	for model, want := range map[string]bool{"X6": true, "C69_M_STAR": true, "Mystery": false} {
		s := modelServer(t, model)
		rec := httptest.NewRecorder()
		_, ok := s.readyDevice(rec, true)
		if ok != want {
			t.Errorf("%s: changes allowed = %v, want %v (%s)", model, ok, want, rec.Body.String())
		}
	}
}

func TestOnyxOnlyFeaturesAreOffOnTheX6(t *testing.T) {
	s := modelServer(t, "X6")
	rec := httptest.NewRecorder()
	s.handleEnablePlay(rec, httptest.NewRequest(http.MethodPost, "/api/enable-play", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Onyx firmware") {
		t.Errorf("Google Play on the X6: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleDegoogle(rec, httptest.NewRequest(http.MethodPost, "/api/degoogle", strings.NewReader(`{"keep":[]}`)))
	if rec.Code != http.StatusConflict {
		t.Errorf("De-Google on the X6: %d %s", rec.Code, rec.Body.String())
	}
}

func TestX6AppsComeFromItsOwnList(t *testing.T) {
	s := modelServer(t, "X6")
	rec := httptest.NewRecorder()
	s.handleApps(rec, httptest.NewRequest(http.MethodGet, "/api/apps", nil))
	var got appsResp
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Remove) != 13 || got.Remove[0].ID != "com.DeviceTest" || len(got.Google) != 0 {
		t.Errorf("want the X6's 13 removable apps and no Google list, got %d and %d", len(got.Remove), len(got.Google))
	}
}
