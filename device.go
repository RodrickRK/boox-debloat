package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// App states as shown in the UI.
const (
	stateEnabled  = "enabled"
	stateDisabled = "disabled"
	stateRemoved  = "removed" // uninstalled for user 0, can be restored
	stateMissing  = "missing" // not part of this firmware
)

// Actions a change can ask for.
const (
	actRemove  = "remove"
	actRestore = "restore"
	actDisable = "disable"
	actEnable  = "enable"
	// actRemoveKeep removes for user 0 but keeps the app's data, so the
	// GSF ID survives if Google comes back. Only De-Google uses it; the
	// API never accepts it from the page.
	actRemoveKeep = "remove-keep-data"
)

// Change is one requested action on one app.
type Change struct {
	ID     string `json:"id"`
	Action string `json:"action"`
}

// Result reports how one change went.
type Result struct {
	ID      string `json:"id"`
	Action  string `json:"action"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func listPackages(b Backend, serial string, flags ...string) (map[string]bool, error) {
	args := append([]string{"pm", "list", "packages"}, flags...)
	out, err := b.Shell(serial, args...)
	if err != nil {
		return nil, fmt.Errorf("reading the app list: %w", err)
	}
	set := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if p, ok := strings.CutPrefix(line, "package:"); ok && p != "" {
			set[p] = true
		}
	}
	return set, nil
}

// pkgSets is one reading of the tablet's package lists.
type pkgSets struct {
	enabled, disabled, everything, added map[string]bool
}

func readSets(b Backend, serial string) (pkgSets, error) {
	var p pkgSets
	var err error
	if p.enabled, err = listPackages(b, serial, "--user", "0", "-e"); err != nil {
		return p, err
	}
	if p.disabled, err = listPackages(b, serial, "--user", "0", "-d"); err != nil {
		return p, err
	}
	if p.everything, err = listPackages(b, serial, "-u"); err != nil {
		return p, err
	}
	// Apps installed after the firmware (like Play Store here) lose their
	// APK when removed: Android keeps only a record and the data, and
	// install-existing can't bring them back. Count those as missing.
	if p.added, err = listPackages(b, serial, "-u", "-3"); err != nil {
		return p, err
	}
	return p, nil
}

func (p pkgSets) state(id string) string {
	switch {
	case p.enabled[id]:
		return stateEnabled
	case p.disabled[id]:
		return stateDisabled
	case p.everything[id] && !p.added[id]:
		return stateRemoved
	default:
		return stateMissing
	}
}

// readStates returns the state of every package the catalog knows about,
// and of any extra apps given.
func readStates(b Backend, serial string, c *Catalog, extra ...App) (map[string]string, error) {
	p, err := readSets(b, serial)
	if err != nil {
		return nil, err
	}
	states := map[string]string{}
	for _, a := range c.all() {
		states[a.ID] = p.state(a.ID)
	}
	for _, a := range extra {
		states[a.ID] = p.state(a.ID)
	}
	return states, nil
}

// playPackages are what Boox's "Enable Google Play" switch turns on.
var playPackages = []string{"com.google.android.gsf", "com.google.android.gms", "com.android.vending"}

// playChanges returns what's needed to turn Google Play on: restore what
// was removed and enable what was turned off. Missing packages are skipped.
func playChanges(states map[string]string) []Change {
	var out []Change
	for _, id := range playPackages {
		switch states[id] {
		case stateRemoved:
			out = append(out, Change{ID: id, Action: actRestore})
		case stateDisabled:
			out = append(out, Change{ID: id, Action: actEnable})
		}
	}
	return out
}

// rules is what a request may do on this tablet.
type rules struct {
	SDK        int
	Unreviewed map[string]bool // apps that may be removed behind warnings
	// Acknowledged: the person ticked "I understand this may break features
	// on my tablet". Confirm: what they typed on Android 5 to 7 ("REMOVE").
	Acknowledged bool
	Confirm      string
}

const strictConfirm = "REMOVE"

// validate checks every change before anything is sent to the tablet.
// Protected apps can only ever be restored or enabled.
func validate(c *Catalog, changes []Change, r rules) error {
	if len(changes) == 0 {
		return fmt.Errorf("no changes to apply")
	}
	for _, ch := range changes {
		switch ch.Action {
		case actRestore, actEnable, actRemove, actDisable:
		default:
			return fmt.Errorf("unknown action %q", ch.Action)
		}
		removing := ch.Action == actRemove || ch.Action == actDisable
		if removing && !canRemove(r.SDK) {
			return fmt.Errorf("this Android version can't remove or turn off apps without root, so nothing was changed")
		}
		if removing && c.kept(ch.ID) {
			return fmt.Errorf("%s is always kept: the tablet needs it", ch.ID)
		}
		g := c.group(ch.ID)
		if g == "" {
			if !r.Unreviewed[ch.ID] {
				return fmt.Errorf("%s isn't on this tool's list, so it can't be changed here", ch.ID)
			}
			switch ch.Action {
			case actRestore, actEnable:
				continue
			case actDisable:
				return fmt.Errorf("%s isn't reviewed for this tablet; it can only be removed, with the warnings", ch.ID)
			}
			if !r.Acknowledged {
				return fmt.Errorf("%s isn't reviewed for this tablet. Tick the box that says you understand it may break features", ch.ID)
			}
			if strictAndroid(r.SDK) && r.Confirm != strictConfirm {
				return fmt.Errorf("on this Android version, type %s to remove apps that aren't reviewed", strictConfirm)
			}
			continue
		}
		switch ch.Action {
		case actRemove:
			if g == groupGoogle {
				return fmt.Errorf("%s is removed with De-Google, together with the rest of Google", ch.ID)
			}
			if g != groupRemove {
				return fmt.Errorf("%s can't be removed with this tool", ch.ID)
			}
		case actDisable:
			if g != groupDisable {
				return fmt.Errorf("%s can't be turned off with this tool", ch.ID)
			}
		}
	}
	return nil
}

// restoreArgs is the command that brings back an app removed for the user.
func restoreArgs(sdk int, id string) []string {
	if sdk >= sdkNougat {
		return []string{"cmd", "package", "install-existing", id}
	}
	return []string{"pm", "install-existing", id}
}

// applyChange runs one change and checks adb's answer. It refuses to remove
// or turn off anything the tablet needs, whatever the caller asked.
func applyChange(b Backend, c *Catalog, serial string, sdk int, ch Change) Result {
	switch ch.Action {
	case actRemove, actRemoveKeep, actDisable:
		if c.kept(ch.ID) {
			return Result{ID: ch.ID, Action: ch.Action, Message: "The tablet needs this app, so it's always kept."}
		}
		if !canRemove(sdk) {
			return Result{ID: ch.ID, Action: ch.Action, Message: "This Android version can't remove apps without root."}
		}
	}
	var args []string
	var want string
	switch ch.Action {
	case actRemove:
		args, want = []string{"pm", "uninstall", "--user", "0", ch.ID}, "Success"
	case actRemoveKeep:
		args, want = []string{"pm", "uninstall", "-k", "--user", "0", ch.ID}, "Success"
	case actRestore:
		args, want = restoreArgs(sdk, ch.ID), "installed for user"
	case actDisable:
		args, want = []string{"pm", "disable-user", "--user", "0", ch.ID}, "disabled"
	case actEnable:
		args, want = []string{"pm", "enable", "--user", "0", ch.ID}, "enabled"
	}
	out, err := b.Shell(serial, args...)
	out = strings.TrimSpace(out)
	r := Result{ID: ch.ID, Action: ch.Action, Message: out}
	if err == nil && strings.Contains(out, want) {
		r.OK = true
	} else if err != nil && out == "" {
		r.Message = err.Error()
	}
	// install-existing says "installed" even when only a record is left
	// and the APK is gone. Check the app really has its files.
	if r.OK && ch.Action == actRestore {
		if p, _ := b.Shell(serial, "pm", "path", ch.ID); !strings.Contains(p, "package:") {
			r.OK = false
			r.Message = "This app was installed after the firmware, so removing it deleted it. Install it again from its APK."
		}
	}
	return r
}

// Backup is a snapshot of app states saved before every change.
type Backup struct {
	Time     time.Time         `json:"time"`
	Serial   string            `json:"serial"`
	Model    string            `json:"model"`
	Firmware string            `json:"firmware"`
	States   map[string]string `json:"states"`
}

func backupDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "boox-debloat", "backups")
}

func saveBackup(bk Backup) (string, error) {
	dir := backupDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%s.json", safeName(bk.Serial), bk.Time.Format("20060102-150405"))
	path := filepath.Join(dir, name)
	data, err := json.MarshalIndent(bk, "", "  ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, data, 0o644)
}

// safeName keeps letters, digits, dash and underscore.
func safeName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "device"
	}
	return out
}
