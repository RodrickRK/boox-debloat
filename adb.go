package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Backend talks to Android devices. The real one runs adb; the demo one
// pretends to be a C69 M Star so the UI can be tried without a tablet.
type Backend interface {
	Available() bool
	Devices() ([]DeviceEntry, error)
	Shell(serial string, args ...string) (string, error)
	Push(serial, local, remote string) error
	Pull(serial, remote, local string) error
	Install(serial, apk string) (string, error)
	Reboot(serial string) error
	// Wi-Fi: pair with a code, connect to an address, switch a USB
	// connection to Wi-Fi, and list tablets adb found on the network.
	Pair(addr, code string) (string, error)
	Connect(addr string) (string, error)
	TCPIP(serial string, port int) (string, error)
	MdnsServices() (string, error)
	// RestartServer stops and starts adb's background server.
	RestartServer() error
}

// Copying big files and installing apps can take a while.
const transferTimeout = 15 * time.Minute

// DeviceEntry is one line of `adb devices`.
type DeviceEntry struct {
	Serial string
	State  string // device, unauthorized, offline, ...
}

// ---------------------------------------------------------------------------
// Real adb
// ---------------------------------------------------------------------------

type adbBackend struct {
	path string
}

// findAdb looks for adb on PATH and in the usual install locations.
func findAdb() string {
	if p, err := exec.LookPath("adb"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	// The copy the app downloaded itself comes first.
	candidates := []string{filepath.Join(platformToolsDir(), adbExe())}
	switch runtime.GOOS {
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		candidates = append(candidates,
			filepath.Join(home, "scoop", "shims", "adb.exe"),
			filepath.Join(local, "Android", "Sdk", "platform-tools", "adb.exe"),
			filepath.Join(local, "Microsoft", "WinGet", "Links", "adb.exe"),
		)
	case "darwin":
		candidates = append(candidates,
			"/opt/homebrew/bin/adb",
			"/usr/local/bin/adb",
			filepath.Join(home, "Library", "Android", "sdk", "platform-tools", "adb"),
		)
	default:
		candidates = append(candidates,
			"/usr/bin/adb",
			filepath.Join(home, "Android", "Sdk", "platform-tools", "adb"),
		)
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// Available reports whether adb can be used. If it wasn't found at start,
// it looks again, so installing adb while the app is open just works.
func (a *adbBackend) Available() bool {
	if a.path == "" {
		a.path = findAdb()
	}
	return a.path != ""
}

func (a *adbBackend) run(timeout time.Duration, args ...string) (string, error) {
	if a.path == "" {
		return "", errors.New("adb is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, a.path, args...).CombinedOutput()
	text := strings.ReplaceAll(string(out), "\r", "")
	if ctx.Err() == context.DeadlineExceeded {
		return text, errors.New("the tablet stopped responding")
	}
	return text, err
}

func (a *adbBackend) Devices() ([]DeviceEntry, error) {
	out, err := a.run(15*time.Second, "devices")
	if err != nil {
		return nil, err
	}
	return parseDevices(out), nil
}

func parseDevices(out string) []DeviceEntry {
	var list []DeviceEntry
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || strings.HasPrefix(line, "List of devices") || strings.HasPrefix(line, "*") {
			continue
		}
		state := f[1]
		// Linux without udev rules: "SERIAL	no permissions (user ... udev rules?) ..."
		if state == "no" && len(f) > 2 && strings.HasPrefix(f[2], "permissions") {
			state = "nopermission"
		}
		list = append(list, DeviceEntry{Serial: f[0], State: state})
	}
	return list
}

func (a *adbBackend) Shell(serial string, args ...string) (string, error) {
	full := append([]string{"-s", serial, "shell"}, args...)
	return a.run(60*time.Second, full...)
}

func (a *adbBackend) Push(serial, local, remote string) error {
	out, err := a.run(transferTimeout, "-s", serial, "push", local, remote)
	if err != nil {
		return errors.New(strings.TrimSpace(out))
	}
	return nil
}

func (a *adbBackend) Pull(serial, remote, local string) error {
	out, err := a.run(transferTimeout, "-s", serial, "pull", remote, local)
	if err != nil {
		return errors.New(strings.TrimSpace(out))
	}
	return nil
}

// Install runs `adb install -r`, which installs or updates an app.
func (a *adbBackend) Install(serial, apk string) (string, error) {
	return a.run(transferTimeout, "-s", serial, "install", "-r", apk)
}

func (a *adbBackend) Reboot(serial string) error {
	_, err := a.run(30*time.Second, "-s", serial, "reboot")
	return err
}

func (a *adbBackend) Pair(addr, code string) (string, error) {
	return a.run(30*time.Second, "pair", addr, code)
}

func (a *adbBackend) Connect(addr string) (string, error) {
	return a.run(12*time.Second, "connect", addr)
}

func (a *adbBackend) TCPIP(serial string, port int) (string, error) {
	return a.run(20*time.Second, "-s", serial, "tcpip", strconv.Itoa(port))
}

func (a *adbBackend) MdnsServices() (string, error) {
	return a.run(10*time.Second, "mdns", "services")
}

func (a *adbBackend) RestartServer() error {
	a.run(10*time.Second, "kill-server") // fine if none was running
	_, err := a.run(30*time.Second, "start-server")
	return err
}

// ---------------------------------------------------------------------------
// Demo backend
// ---------------------------------------------------------------------------

// demoTablet is one pretend tablet for demo mode.
type demoTablet struct {
	Key      string // what -demo-tablet takes
	Serial   string
	Model    string
	Brand    string
	Firmware string
	Release  string
	SDK      int
	Phone    bool
	Launcher string
	Extra    []string // more firmware apps, shown as unreviewed
}

var demoTablets = []demoTablet{
	{Key: "c69", Serial: "DEMO-C69", Model: "C69_M_STAR", Brand: "Onyx", Firmware: "2023-07-20_17-44_3.2.2-bridge_1d80e860a", Release: "11", SDK: 30,
		Launcher: "com.onyx", Extra: []string{"com.android.calculator2", "com.android.deskclock", "com.android.soundrecorder", "com.android.bluetooth"}},
	{Key: "x6", Serial: "DEMO-X6", Model: "X6", Brand: "Boyue", Firmware: "Read-V3.1.0", Release: "8.1.0", SDK: 27,
		Launcher: "com.boyue.app.byreader", Extra: []string{"com.android.calculator2", "com.android.deskclock", "com.android.bluetooth"}},
	{Key: "unknown", Serial: "DEMO-INKPAD", Model: "Inkpad Lite", Brand: "Generic", Firmware: "1.4.2", Release: "11", SDK: 30,
		Launcher: "com.example.ereader.home", Extra: []string{"com.example.ereader.home", "com.example.ereader.store", "com.example.ereader.cloud", "com.android.calculator2", "com.android.deskclock", "com.android.bluetooth", "com.android.providers.media"}},
	{Key: "android6", Serial: "DEMO-OLD6", Model: "Reader 6 Pro", Brand: "Generic", Firmware: "6.0-20170311", Release: "6.0.1", SDK: 23,
		Launcher: "com.example.oldreader.home", Extra: []string{"com.example.oldreader.home", "com.example.oldreader.shop", "com.android.calculator2", "com.android.providers.media"}},
}

// demoTabletFor returns the pretend tablet for a -demo-tablet value.
func demoTabletFor(key string) (demoTablet, bool) {
	for _, t := range demoTablets {
		if t.Key == key {
			return t, true
		}
	}
	return demoTablet{}, false
}

type demoBackend struct {
	tab   demoTablet
	mu    sync.Mutex          // downloads copy without the server lock
	state map[string]string   // package -> enabled | disabled | removed
	added map[string]bool     // installed after the firmware: removing deletes the APK
	user  map[string]string   // apps you installed: package -> version
	files map[string][]string // folder -> "d name" or "f name size"
}

// newDemoBackend is the default pretend tablet: the C69 with its own lists.
func newDemoBackend(c *Catalog) *demoBackend {
	return newDemoTablet(demoTablets[0], c)
}

// newDemoTablet makes a pretend tablet. c is its device file, or nil for a
// tablet without one, which then gets the generic extras.
func newDemoTablet(t demoTablet, c *Catalog) *demoBackend {
	if c == nil {
		c = &Catalog{Remove: genericRemove}
		c.Remove = append(append([]App(nil), genericRemove...), genericNoPhone...)
		c.Protected = []App{{ID: "com.android.webview"}, {ID: "com.android.documentsui"}, {ID: "com.android.inputmethod.latin"}}
	}
	d := &demoBackend{
		tab:   t,
		state: map[string]string{},
		added: map[string]bool{playStorePkg: true},
		user: map[string]string{
			"org.koreader.launcher.fdroid": "2025.10",
			"info.plateaukao.einkbro":      "14.2.0",
			"com.aurora.store":             "4.8.4",
			"org.fdroid.fdroid":            "1.23.1",
		},
		files: map[string][]string{
			"/sdcard":              {"d Alarms", "d Android", "d Books", "d Download", "d Pictures", "d Empty folder"},
			"/sdcard/Books":        {"f Pride and Prejudice.epub 512340", "f The Odyssey.pdf 4823010", "d Manga"},
			"/sdcard/Books/Manga":  {},
			"/sdcard/Download":     {"f KOReader-v2025.10.apk 41230000", "f notes.txt 1204"},
			"/sdcard/Pictures":     {"f screensaver-sleep.png 302114"},
			"/sdcard/Alarms":       {},
			"/sdcard/Android":      {"d data", "d media", "d obb"},
			"/sdcard/Empty folder": {},
			// An SD card.
			"/storage/4A0A-0BED":                {"d Books", "d Music", "f readme.txt 120"},
			"/storage/4A0A-0BED/Books":          {"f War and Peace.epub 1803200", "f Moby Dick.epub 902311", "d Classics"},
			"/storage/4A0A-0BED/Books/Classics": {"f Emma.epub 640220", "f Ulysses.epub 1210554"},
			"/storage/4A0A-0BED/Music":          {},
		},
	}
	for i, a := range c.Remove {
		if i%3 == 0 {
			d.state[a.ID] = "removed"
		} else {
			d.state[a.ID] = "enabled"
		}
	}
	for _, a := range c.Disable {
		d.state[a.ID] = "enabled"
	}
	for _, a := range c.Protected {
		d.state[a.ID] = "enabled"
	}
	for _, p := range append([]string{"android", "com.android.settings", "com.android.systemui", t.Launcher}, t.Extra...) {
		d.state[p] = "enabled"
	}
	if c.Features.SleepCheck {
		d.c69Extras(c)
	}
	return d
}

// c69Extras sets up the C69's own story: ksync removed by an older guide,
// no Play Store, and Google extras for De-Google to show.
func (d *demoBackend) c69Extras(c *Catalog) {
	// Show the most common problem: ksync removed by an older guide.
	d.state["com.onyx.android.ksync"] = "removed"
	// Like the real Star Education firmware: no Play Store at all, and
	// (to show the Turn on step too) Play services turned off.
	for _, p := range playPackages {
		d.state[p] = "disabled"
	}
	delete(d.state, playStorePkg)
	// Extras the Play Store installs by itself, so De-Google has
	// something to show.
	for _, a := range c.Google {
		if !a.Core {
			d.state[a.ID] = "enabled"
			d.added[a.ID] = true
		}
	}
}

func (d *demoBackend) props() map[string]string {
	return map[string]string{
		"ro.product.model":         d.tab.Model,
		"ro.product.brand":         d.tab.Brand,
		"ro.product.manufacturer":  d.tab.Brand,
		"ro.build.display.id":      d.tab.Firmware,
		"ro.build.version.release": d.tab.Release,
		"ro.build.version.sdk":     strconv.Itoa(d.tab.SDK),
		"ro.product.cpu.abi":       "arm64-v8a",
	}
}

func (d *demoBackend) Available() bool { return true }

func (d *demoBackend) Devices() ([]DeviceEntry, error) {
	return []DeviceEntry{{Serial: d.tab.Serial, State: "device"}}, nil
}

func (d *demoBackend) Shell(serial string, args ...string) (string, error) {
	time.Sleep(120 * time.Millisecond)
	d.mu.Lock()
	defer d.mu.Unlock()
	cmd := strings.Join(args, " ")
	last := ""
	if len(args) > 0 {
		last = args[len(args)-1]
	}
	switch {
	case cmd == "getprop":
		var b strings.Builder
		for k, v := range d.props() {
			fmt.Fprintf(&b, "[%s]: [%s]\n", k, v)
		}
		return b.String(), nil
	case strings.HasPrefix(cmd, "getprop "):
		return d.props()[last] + "\n", nil
	case cmd == "wm size":
		return "Physical size: 758x1024\n", nil
	case cmd == "wm density":
		return "Physical density: 212\n", nil
	case cmd == "pm list features":
		out := "feature:android.hardware.touchscreen\nfeature:android.hardware.wifi\n"
		if d.tab.Phone {
			out += "feature:android.hardware.telephony\n"
		}
		return out, nil
	case strings.HasPrefix(cmd, "cmd package resolve-activity"):
		return "priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=true\n" + d.tab.Launcher + "/.Home\n", nil
	case cmd == "settings get secure default_input_method":
		return "com.android.inputmethod.latin/.LatinIME\n", nil
	case cmd == "pm list packages -s -u":
		var b strings.Builder
		for p := range d.state {
			if !d.added[p] {
				b.WriteString("package:" + p + "\n")
			}
		}
		return b.String(), nil
	case strings.HasPrefix(cmd, "pm install-existing "):
		if !d.added[last] {
			d.state[last] = "enabled"
		}
		return "Package " + last + " installed for user: 0\n", nil
	case cmd == userAppsCmd:
		var b strings.Builder
		for p, v := range d.user {
			b.WriteString(p + " versionName=" + v + "\n")
		}
		return b.String(), nil
	case strings.HasPrefix(cmd, "dumpsys account"):
		return "1\n", nil
	case cmd == "pm list packages -u -3":
		var b strings.Builder
		for p := range d.added {
			if _, ok := d.state[p]; ok {
				b.WriteString("package:" + p + "\n")
			}
		}
		for p := range d.user {
			b.WriteString("package:" + p + "\n")
		}
		return b.String(), nil
	case strings.HasPrefix(cmd, "pm path "):
		if s := d.state[last]; s == "enabled" || s == "disabled" {
			return "package:/data/app/" + last + "/base.apk\n", nil
		}
		if _, ok := d.user[last]; ok {
			return "package:/data/app/" + last + "/base.apk\n", nil
		}
		return "", errors.New("exit status 1")
	case strings.HasPrefix(cmd, "pm uninstall -k --user 0 "):
		d.state[last] = "removed"
		return "Success\n", nil
	case cmd == "pm list packages -3":
		var b strings.Builder
		for p := range d.user {
			b.WriteString("package:" + p + "\n")
		}
		return b.String(), nil
	case strings.HasPrefix(cmd, "pm uninstall ") && !strings.HasPrefix(cmd, "pm uninstall --user"):
		if _, ok := d.user[last]; !ok {
			return "Failure [DELETE_FAILED_INTERNAL_ERROR]\n", nil
		}
		delete(d.user, last)
		return "Success\n", nil
	case strings.HasPrefix(cmd, "ls -la "):
		return d.ls(unquote(strings.TrimPrefix(cmd, "ls -la ")))
	case cmd == "ls /storage":
		return "4A0A-0BED\nemulated\nself\n", nil
	case strings.HasPrefix(cmd, "touch "):
		return "writable\n", nil
	case strings.HasPrefix(cmd, "if [ -d "):
		return d.stats(cmd), nil
	case strings.HasPrefix(cmd, "if rm -rf -- "):
		return d.removeAll(cmd), nil
	case strings.HasPrefix(cmd, "if [ -e ") || strings.HasPrefix(cmd, "mv -- "):
		return d.makeOrRename(cmd), nil
	case strings.HasPrefix(cmd, "pm list packages"):
		var b strings.Builder
		for p, s := range d.state {
			show := false
			switch {
			case strings.HasSuffix(cmd, " -u"):
				show = true
			case strings.HasSuffix(cmd, " -e"):
				show = s == "enabled"
			case strings.HasSuffix(cmd, " -d"):
				show = s == "disabled"
			default:
				show = s != "removed"
			}
			if show {
				b.WriteString("package:" + p + "\n")
			}
		}
		return b.String(), nil
	case strings.HasPrefix(cmd, "pm uninstall --user 0 "):
		d.state[last] = "removed"
		return "Success\n", nil
	case strings.HasPrefix(cmd, "cmd package install-existing "):
		// Like Android: an app added after the firmware has no APK left
		// to restore, yet the command still claims success.
		if !d.added[last] {
			d.state[last] = "enabled"
		}
		return "Package " + last + " installed for user: 0\n", nil
	case strings.HasPrefix(cmd, "pm enable --user 0 "):
		d.state[last] = "enabled"
		return "Package " + last + " new state: enabled\n", nil
	case strings.HasPrefix(cmd, "pm disable-user --user 0 "):
		d.state[last] = "disabled"
		return "Package " + last + " new state: disabled-user\n", nil
	case strings.HasPrefix(cmd, "am broadcast"):
		return "Broadcast completed: result=0\n", nil
	}
	return "", nil
}

func (d *demoBackend) Push(serial, local, remote string) error {
	time.Sleep(400 * time.Millisecond)
	d.mu.Lock()
	defer d.mu.Unlock()
	dir, name := path.Split(remote)
	dir = strings.TrimSuffix(dir, "/")
	if _, ok := d.files[dir]; ok {
		size := int64(0)
		if st, err := os.Stat(local); err == nil {
			size = st.Size()
		}
		d.files[dir] = append(d.dropFile(dir, name), fmt.Sprintf("f %s %d", name, size))
	}
	return nil
}

func (d *demoBackend) Pull(serial, remote, local string) error {
	d.mu.Lock()
	kids, isDir := d.files[remote]
	kids = append([]string(nil), kids...)
	d.mu.Unlock()
	if !isDir {
		time.Sleep(300 * time.Millisecond) // slow enough to see progress
		return os.WriteFile(local, []byte("Demo file: "+remote+"\n"), 0o644)
	}
	if err := os.MkdirAll(local, 0o755); err != nil {
		return err
	}
	for _, e := range kids {
		name := entryName(e)
		if err := d.Pull(serial, remote+"/"+name, filepath.Join(local, name)); err != nil {
			return err
		}
	}
	return nil
}

func (d *demoBackend) Install(serial, apk string) (string, error) {
	time.Sleep(600 * time.Millisecond)
	d.mu.Lock()
	defer d.mu.Unlock()
	if pkg, err := apkPackageName(apk); err == nil && pkg == playStorePkg {
		d.state[pkg] = "enabled"
		return "Performing Streamed Install\nSuccess\n", nil
	}
	d.user["com.example.demo"+strconv.Itoa(len(d.user))] = "1.0"
	return "Performing Streamed Install\nSuccess\n", nil
}

func unquote(s string) string {
	s = strings.TrimSuffix(strings.TrimPrefix(s, "'"), "'")
	return strings.ReplaceAll(s, `'\''`, "'")
}

func (d *demoBackend) dropFile(dir, name string) []string {
	keep := []string{}
	for _, e := range d.files[dir] {
		if entryName(e) != name {
			keep = append(keep, e)
		}
	}
	return keep
}

func (d *demoBackend) ls(dir string) (string, error) {
	dir = strings.TrimSuffix(dir, "/")
	entries, ok := d.files[dir]
	if !ok {
		return "ls: " + dir + ": No such file or directory\n", errors.New("exit status 1")
	}
	var b strings.Builder
	b.WriteString("total 0\ndrwxrwx--x 4 root sdcard_rw 3488 2024-03-02 09:15 .\n")
	for _, e := range entries {
		f := strings.Fields(e)
		if f[0] == "d" {
			fmt.Fprintf(&b, "drwxrwx--x 2 root sdcard_rw 3488 2024-03-02 09:15 %s\n", strings.Join(f[1:], " "))
		} else {
			fmt.Fprintf(&b, "-rw-rw---- 1 root sdcard_rw %s 2024-05-18 21:40 %s\n", f[len(f)-1], strings.Join(f[1:len(f)-1], " "))
		}
	}
	return b.String(), nil
}

// quotedArgs returns the quoted values in a command built with quote().
func quotedArgs(cmd string) []string {
	var out []string
	for i := 0; i < len(cmd); i++ {
		if cmd[i] != '\'' {
			continue
		}
		var b strings.Builder
		for {
			end := strings.IndexByte(cmd[i+1:], '\'')
			if end < 0 {
				return out
			}
			b.WriteString(cmd[i+1 : i+1+end])
			i += end + 1
			if strings.HasPrefix(cmd[i:], `'\''`) {
				b.WriteByte('\'')
				i += 3
				continue
			}
			break
		}
		out = append(out, b.String())
	}
	return out
}

// entryName is the name in a "d name" or "f name size" entry.
func entryName(e string) string {
	f := strings.Fields(e)
	if f[0] == "f" {
		return strings.Join(f[1:len(f)-1], " ")
	}
	return strings.Join(f[1:], " ")
}

func (d *demoBackend) exists(p string) bool {
	if _, ok := d.files[p]; ok {
		return true
	}
	dir, name := path.Split(p)
	for _, e := range d.files[strings.TrimSuffix(dir, "/")] {
		if entryName(e) == name {
			return true
		}
	}
	return false
}

// tree counts the files under p and their size in KB.
func (d *demoBackend) tree(p string) (int, int64) {
	kids, isDir := d.files[p]
	if !isDir {
		dir, name := path.Split(p)
		for _, e := range d.files[strings.TrimSuffix(dir, "/")] {
			if f := strings.Fields(e); f[0] == "f" && entryName(e) == name {
				size, _ := strconv.ParseInt(f[len(f)-1], 10, 64)
				return 1, (size + 1023) / 1024
			}
		}
		return 0, 0
	}
	files, kb := 0, int64(4)
	for _, e := range kids {
		n, k := d.tree(p + "/" + entryName(e))
		files += n
		kb += k
	}
	return files, kb
}

// stats answers the type, file count and size command for each path.
func (d *demoBackend) stats(cmd string) string {
	var b strings.Builder
	for _, part := range strings.Split(cmd, "if [ -d ")[1:] {
		p := quotedArgs(part)[0]
		t := "F"
		if _, ok := d.files[p]; ok {
			t = "D"
		}
		n, kb := d.tree(p)
		fmt.Fprintf(&b, "@ %s %d %d\n", t, n, kb)
	}
	return b.String()
}

// removeAll answers the delete command: each path goes with everything in it.
func (d *demoBackend) removeAll(cmd string) string {
	var b strings.Builder
	for i, part := range strings.Split(cmd, "if rm -rf -- ")[1:] {
		p := quotedArgs(part)[0]
		for k := range d.files {
			if k == p || strings.HasPrefix(k, p+"/") {
				delete(d.files, k)
			}
		}
		dir, name := path.Split(p)
		dir = strings.TrimSuffix(dir, "/")
		d.files[dir] = d.dropFile(dir, name)
		fmt.Fprintf(&b, "@ok %d\n", i)
	}
	return b.String()
}

// makeOrRename answers the new folder and rename commands.
func (d *demoBackend) makeOrRename(cmd string) string {
	args := quotedArgs(cmd)
	if strings.Contains(cmd, "mkdir") {
		p := args[0]
		if d.exists(p) {
			return "exists\n"
		}
		dir, name := path.Split(p)
		dir = strings.TrimSuffix(dir, "/")
		d.files[dir] = append(d.files[dir], "d "+name)
		d.files[p] = []string{}
		return "made\n"
	}
	var from, to string
	if strings.HasPrefix(cmd, "mv -- ") { // letter case only: via a temporary name
		from, to = args[0], args[len(args)-1]
	} else {
		from, to = args[1], args[2]
		if d.exists(to) {
			return "exists\n"
		}
	}
	dir, oldName := path.Split(from)
	dir = strings.TrimSuffix(dir, "/")
	newName := path.Base(to)
	for i, e := range d.files[dir] {
		if entryName(e) == oldName {
			f := strings.Fields(e)
			if f[0] == "f" {
				d.files[dir][i] = "f " + newName + " " + f[len(f)-1]
			} else {
				d.files[dir][i] = "d " + newName
			}
		}
	}
	for k, v := range d.files {
		if k == from || strings.HasPrefix(k, from+"/") {
			delete(d.files, k)
			d.files[to+strings.TrimPrefix(k, from)] = v
		}
	}
	return "renamed\n"
}

func (d *demoBackend) Reboot(serial string) error { return nil }

func (d *demoBackend) Pair(addr, code string) (string, error) {
	time.Sleep(300 * time.Millisecond)
	return "Successfully paired to " + addr + " [guid=adb-DEMO]\n", nil
}

func (d *demoBackend) Connect(addr string) (string, error) {
	time.Sleep(300 * time.Millisecond)
	return "connected to " + addr + "\n", nil
}

func (d *demoBackend) TCPIP(serial string, port int) (string, error) {
	return "restarting in TCP mode port: " + strconv.Itoa(port) + "\n", nil
}

func (d *demoBackend) RestartServer() error { return nil }

func (d *demoBackend) MdnsServices() (string, error) {
	return "List of discovered mdns services\nadb-DEMO-C69\t_adb-tls-pairing._tcp\t192.168.1.42:37145\n", nil
}
