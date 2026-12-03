package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// tabletReport is what "Help add this tablet" collects: enough to write a
// reviewed device file, and nothing personal. It never reads the serial
// number, MAC or IMEI, accounts or Wi-Fi names, and scrubs anything that
// looks like one from the text it does read.
type tabletReport struct {
	Draft   draftDevice   `json:"draft"`
	Details reportDetails `json:"details"`
}

type draftDevice struct {
	Name      string   `json:"name"`
	Match     Match    `json:"match"`
	Features  Features `json:"features"`
	Remove    []App    `json:"remove"`
	Disable   []App    `json:"disable"`
	Protected []App    `json:"protected"`
	Google    []App    `json:"google"`
	// Unreviewed lists every other firmware app. Whoever reviews the
	// tablet moves each one into a list above, or leaves it out.
	Unreviewed []string `json:"unreviewed"`
}

type reportDetails struct {
	Model    string `json:"model"`
	Brand    string `json:"brand"`
	Maker    string `json:"maker"`
	Android  string `json:"android"`
	SDK      int    `json:"sdk"`
	Firmware string `json:"firmware"`
	Screen   string `json:"screen,omitempty"`
	Density  string `json:"density,omitempty"`
	Phone    bool   `json:"phone"`
	Launcher string `json:"launcher,omitempty"`
	Keyboard string `json:"keyboard,omitempty"`
}

var (
	macLike    = regexp.MustCompile(`(?i)\b[0-9a-f]{2}(:[0-9a-f]{2}){5}\b`)
	longNumber = regexp.MustCompile(`\b\d{14,}\b`) // IMEI and the like
)

// scrub removes the serial and anything shaped like a MAC address or IMEI.
func scrub(s, serial string) string {
	if serial != "" {
		s = strings.ReplaceAll(s, serial, "[serial]")
	}
	s = macLike.ReplaceAllString(s, "[hidden]")
	return longNumber.ReplaceAllString(s, "[hidden]")
}

// sizeOf reads "Physical size: 758x1024" from wm.
func sizeOf(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if _, v, ok := strings.Cut(line, ":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func buildReport(t tabletInfo, screen, density string) tabletReport {
	sc := func(s string) string { return scrub(s, t.Serial) }
	name := strings.TrimSpace(t.Brand + " " + t.Model)
	if t.Brand != "" && strings.HasPrefix(strings.ToLower(t.Model), strings.ToLower(t.Brand)) {
		name = t.Model
	}
	d := draftDevice{
		Name:    sc(name),
		Match:   Match{Model: []string{sc(t.Model)}},
		Remove:  []App{},
		Disable: []App{},
		Google:  []App{},
	}
	if t.Brand != "" {
		d.Match.Brand = []string{sc(t.Brand)}
	}
	gen := genericCatalog(t)
	d.Remove = append(d.Remove, gen.Remove...)
	if t.Launcher != "" {
		d.Protected = append(d.Protected, App{ID: t.Launcher, Name: "Home screen", Why: "The tablet's home screen"})
	}
	for id := range t.System {
		if gen.group(id) != "" || gen.kept(id) || id == t.Launcher || id == t.Keyboard {
			continue
		}
		d.Unreviewed = append(d.Unreviewed, id)
	}
	sort.Strings(d.Unreviewed)
	return tabletReport{
		Draft: d,
		Details: reportDetails{
			Model: sc(t.Model), Brand: sc(t.Brand), Maker: sc(t.Maker),
			Android: t.Android, SDK: t.SDK, Firmware: sc(t.Firmware),
			Screen: sc(screen), Density: sc(density), Phone: t.Phone,
			Launcher: t.Launcher, Keyboard: t.Keyboard,
		},
	}
}

// issueURL opens a prefilled "New tablet" issue. Only the model and the
// Android version go in the address; the person pastes the details.
func issueURL(d reportDetails) string {
	title := "New tablet: " + strings.TrimSpace(d.Brand+" "+d.Model) + " (Android " + d.Android + ")"
	body := "Paste the tablet details from Help add this tablet below this line, then say which apps you've removed on your tablet without problems.\n\n"
	return "https://github.com/RodrickRK/boox-debloat/issues/new?title=" + url.QueryEscape(title) + "&body=" + url.QueryEscape(body)
}

func (s *Server) handleTabletReport(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.readyDevice(w, false)
	if !ok {
		return
	}
	s.forgetTablet(dev.Serial)
	t, err := s.tablet(dev.Serial)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	screen, _ := s.be.Shell(dev.Serial, "wm", "size")
	density, _ := s.be.Shell(dev.Serial, "wm", "density")
	rep := buildReport(t, sizeOf(screen), sizeOf(density))
	text, _ := json.MarshalIndent(rep, "", "  ")
	s.log.add("Collected this tablet's details for a new device file")
	writeJSON(w, http.StatusOK, map[string]any{
		"report": rep,
		"text":   string(text),
		"issue":  issueURL(rep.Details),
	})
}
