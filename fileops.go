package main

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Storage volumes: the tablet's own storage and any SD card
// ---------------------------------------------------------------------------

type volume struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Card     bool   `json:"card"`
	Writable bool   `json:"writable"`
}

// parseVolumes reads `ls /storage` and keeps SD cards, skipping the
// emulated internal storage and the "self" link.
func parseVolumes(out string) []string {
	var cards []string
	for _, f := range strings.Fields(out) {
		if p := "/storage/" + f; cardRootRe.MatchString(p) {
			cards = append(cards, p)
		}
	}
	return cards
}

func (s *Server) handleVolumes(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.readyDevice(w, false)
	if !ok {
		return
	}
	list := []volume{{Path: storageRoot, Name: "Tablet storage", Writable: true}}
	out, _ := s.be.Shell(dev.Serial, "ls /storage")
	cards := parseVolumes(out)
	for i, c := range cards {
		name := "SD card"
		if len(cards) > 1 {
			name = fmt.Sprintf("SD card %d", i+1)
		}
		// Some Android versions let adb read a card but not change it.
		test := quote(c + "/.boox-debloat-test")
		res, _ := s.be.Shell(dev.Serial, "touch "+test+" && rm -f "+test+" && echo writable")
		list = append(list, volume{Path: c, Name: name, Card: true, Writable: strings.Contains(res, "writable")})
	}
	writeJSON(w, http.StatusOK, map[string]any{"volumes": list})
}

// ---------------------------------------------------------------------------
// Selections of several files and folders
// ---------------------------------------------------------------------------

// readPaths decodes {"paths": [...]} and checks every path. All of them must
// be in one folder, as they are when picked from one list.
func readPaths(r *http.Request) ([]string, error) {
	var body struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&body); err != nil {
		return nil, errors.New("bad request")
	}
	if len(body.Paths) == 0 {
		return nil, errors.New("Choose something first.")
	}
	var list []string
	seen := map[string]bool{}
	for _, p := range body.Paths {
		c, err := cleanPath(p)
		if err != nil {
			return nil, err
		}
		if c == rootOf(c) {
			return nil, errors.New("Choose files or folders inside the storage, not the storage itself.")
		}
		if len(list) > 0 && path.Dir(c) != path.Dir(list[0]) {
			return nil, errors.New("Choose files from one folder at a time.")
		}
		if !seen[c] {
			seen[c] = true
			list = append(list, c)
		}
	}
	return list, nil
}

// shellChunks splits commands into groups that keep each adb shell call
// short, since a selection can hold hundreds of names.
func shellChunks(cmds []string) []string {
	var out []string
	var b strings.Builder
	for _, c := range cmds {
		if b.Len() > 0 && b.Len()+len(c) > 3000 {
			out = append(out, b.String())
			b.Reset()
		}
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		b.WriteString(c)
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

type selStats struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	// Dirs says which of the chosen paths are folders, in order.
	Dirs []bool `json:"-"`
}

// Every chosen path prints a type line, then its file count and size:
// "@ D 214 1310720" (folder, 214 files, 1310720 KB on disk).
const statLine = `if [ -d %[1]s ]; then t=D; else t=F; fi; echo "@ $t $(find %[1]s -type f 2>/dev/null | wc -l) $(du -sk %[1]s 2>/dev/null | cut -f1)"`

func parseStats(out string, want int) (selStats, error) {
	var st selStats
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 2 || f[0] != "@" {
			continue
		}
		st.Dirs = append(st.Dirs, f[1] == "D")
		if len(f) > 2 {
			n, _ := strconv.Atoi(f[2])
			st.Files += n
		}
		if len(f) > 3 {
			kb, _ := strconv.ParseInt(f[3], 10, 64)
			st.Bytes += kb * 1024
		}
	}
	if len(st.Dirs) != want {
		return st, errors.New("the tablet didn't answer for every item")
	}
	return st, nil
}

func (s *Server) stats(serial string, paths []string) (selStats, error) {
	var cmds []string
	for _, p := range paths {
		cmds = append(cmds, fmt.Sprintf(statLine, quote(p)))
	}
	var all strings.Builder
	for _, c := range shellChunks(cmds) {
		out, err := s.be.Shell(serial, c)
		if err != nil && !strings.Contains(out, "@") {
			return selStats{}, errors.New(oneLine(strings.TrimSpace(out+" "+errText(err)), 200))
		}
		all.WriteString(out + "\n")
	}
	return parseStats(all.String(), len(paths))
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	paths, err := readPaths(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.readyDevice(w, false)
	if !ok {
		return
	}
	st, err := s.stats(dev.Serial, paths)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Couldn't look inside: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// ---------------------------------------------------------------------------
// Delete
// ---------------------------------------------------------------------------

type failure struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

// parseDeletes reads the "@ok N" and "@fail N" markers the delete command
// prints. Lines before a marker are that item's error message.
func parseDeletes(out string, done map[int]bool, fails map[int]string) {
	var msg []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		var i int
		switch {
		case scanMarker(line, "@ok ", &i):
			done[i] = true
			msg = nil
		case scanMarker(line, "@fail ", &i):
			fails[i] = strings.Join(msg, " ")
			msg = nil
		case line != "":
			msg = append(msg, line)
		}
	}
}

func scanMarker(line, prefix string, i *int) bool {
	if !strings.HasPrefix(line, prefix) {
		return false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(line, prefix))
	*i = n
	return err == nil
}

// tidyErr turns rm's message into something short: "rm: x: Permission
// denied" becomes "permission denied".
func tidyErr(msg string) string {
	if i := strings.LastIndex(msg, ": "); i >= 0 {
		msg = msg[i+2:]
	}
	msg = strings.ToLower(strings.TrimSpace(msg))
	if msg == "" {
		return "the tablet refused"
	}
	return oneLine(msg, 120)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	paths, err := readPaths(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, p := range paths {
		if !canDelete(p) {
			writeErr(w, http.StatusBadRequest, "This tool doesn't delete anything in the Android folder, where apps keep their data.")
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.readyDevice(w, true)
	if !ok {
		return
	}
	// Folders go with everything in them. The page has already shown how
	// many files that is.
	var cmds []string
	for i, p := range paths {
		cmds = append(cmds, fmt.Sprintf("if rm -rf -- %s 2>&1; then echo '@ok %d'; else echo '@fail %d'; fi", quote(p), i, i))
	}
	done := map[int]bool{}
	fails := map[int]string{}
	for _, c := range shellChunks(cmds) {
		out, _ := s.be.Shell(dev.Serial, c)
		parseDeletes(out, done, fails)
	}
	var deleted []string
	failed := []failure{}
	for i, p := range paths {
		switch {
		case done[i]:
			deleted = append(deleted, path.Base(p))
		case fails[i] != "":
			failed = append(failed, failure{path.Base(p), tidyErr(fails[i])})
		default:
			failed = append(failed, failure{path.Base(p), "the tablet didn't answer"})
		}
	}
	// Let book and gallery apps notice the files are gone.
	s.be.Shell(dev.Serial, "am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d "+quote("file://"+path.Dir(paths[0])))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": len(deleted), "failed": failed})
}

// ---------------------------------------------------------------------------
// New folder and rename
// ---------------------------------------------------------------------------

// newName checks a name typed for a new folder or a rename.
func newName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("Type a name.")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, "/\x00\n\r") {
		return "", errors.New("Names can't contain / or be . or ..")
	}
	if len(name) > 255 {
		return "", errors.New("That name is too long.")
	}
	return name, nil
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request")
		return
	}
	dir, err := cleanPath(body.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, err := newName(body.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	target := dir + "/" + name
	if !canDelete(target) {
		writeErr(w, http.StatusBadRequest, "This tool doesn't change the Android folder, where apps keep their data.")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.readyDevice(w, true)
	if !ok {
		return
	}
	q := quote(target)
	out, err := s.be.Shell(dev.Serial, "if [ -e "+q+" ]; then echo exists; else mkdir -- "+q+" 2>&1 && echo made; fi")
	switch {
	case strings.Contains(out, "exists"):
		writeErr(w, http.StatusConflict, fmt.Sprintf("There's already a %s in this folder.", name))
	case strings.Contains(out, "made"):
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
	default:
		writeErr(w, http.StatusBadGateway, "Couldn't make the folder: "+tidyErr(out+" "+errText(err)))
	}
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request")
		return
	}
	old, err := cleanPath(body.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, err := newName(body.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	target := path.Dir(old) + "/" + name
	if !canDelete(old) || !canDelete(target) {
		writeErr(w, http.StatusBadRequest, "This tool doesn't rename the storage itself or anything in the Android folder.")
		return
	}
	if target == old {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.readyDevice(w, true)
	if !ok {
		return
	}
	qo, qt := quote(old), quote(target)
	var cmd string
	if strings.EqualFold(path.Base(old), name) {
		// Storage ignores letter case, so "notes" and "Notes" are the same
		// name: rename through a temporary one.
		tmp := quote(old + ".boox-rename")
		cmd = "mv -- " + qo + " " + tmp + " 2>&1 && mv -- " + tmp + " " + qt + " 2>&1 && echo renamed"
	} else {
		cmd = "if [ -e " + qt + " ]; then echo exists; else mv -n -- " + qo + " " + qt + " 2>&1 && echo renamed; fi"
	}
	out, err := s.be.Shell(dev.Serial, cmd)
	switch {
	case strings.Contains(out, "exists"):
		writeErr(w, http.StatusConflict, fmt.Sprintf("There's already a %s in this folder.", name))
	case strings.Contains(out, "renamed"):
		s.be.Shell(dev.Serial, "am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d "+quote("file://"+path.Dir(old)))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
	default:
		writeErr(w, http.StatusBadGateway, "Couldn't rename it: "+tidyErr(out+" "+errText(err)))
	}
}

// ---------------------------------------------------------------------------
// Downloads: copy from the tablet with progress, then let the browser save
// one file, or a zip of folders and several items
// ---------------------------------------------------------------------------

type dlJob struct {
	mu      sync.Mutex
	dir     string   // temp folder the items are copied into
	items   []string // their names, also their place in the zip
	name    string   // what the browser saves
	single  bool     // one file: send it as itself
	files   int      // files to copy
	ready   bool
	err     string
	created time.Time
}

type downloads struct {
	mu   sync.Mutex
	jobs map[string]*dlJob
}

func (d *downloads) add(j *dlJob) string {
	b := make([]byte, 16)
	rand.Read(b)
	id := hex.EncodeToString(b)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.jobs == nil {
		d.jobs = map[string]*dlJob{}
	}
	// Drop downloads nobody collected within an hour.
	for k, old := range d.jobs {
		if time.Since(old.created) > time.Hour {
			os.RemoveAll(old.dir)
			delete(d.jobs, k)
		}
	}
	d.jobs[id] = j
	return id
}

func (d *downloads) get(id string) *dlJob {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.jobs[id]
}

func (d *downloads) take(id string) *dlJob {
	d.mu.Lock()
	defer d.mu.Unlock()
	j := d.jobs[id]
	delete(d.jobs, id)
	return j
}

// zipName is what a download of these paths is called.
func zipName(paths []string, single bool) string {
	if single {
		return path.Base(paths[0])
	}
	if len(paths) == 1 {
		return path.Base(paths[0]) + ".zip"
	}
	return "boox-files.zip"
}

func (s *Server) handleDownloadStart(w http.ResponseWriter, r *http.Request) {
	paths, err := readPaths(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	dev, ok := s.readyDevice(w, false)
	if !ok {
		s.mu.Unlock()
		return
	}
	st, err := s.stats(dev.Serial, paths)
	s.mu.Unlock()
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Couldn't look inside: "+err.Error())
		return
	}
	dir, err := os.MkdirTemp("", "boox-pull-*")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	j := &dlJob{dir: dir, files: st.Files, created: time.Now()}
	j.single = len(paths) == 1 && !st.Dirs[0]
	j.name = zipName(paths, j.single)
	for _, p := range paths {
		j.items = append(j.items, path.Base(p))
	}
	id := s.dl.add(j)
	go s.pullAll(j, dev.Serial, paths)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "files": st.Files, "bytes": st.Bytes, "name": j.name})
}

// pullAll copies each item into the job's folder. It doesn't hold the
// tablet lock, so the page keeps working during a long copy.
func (s *Server) pullAll(j *dlJob, serial string, paths []string) {
	for _, p := range paths {
		if err := s.be.Pull(serial, p, filepath.Join(j.dir, path.Base(p))); err != nil {
			j.mu.Lock()
			j.err = fmt.Sprintf("Couldn't copy %s from the tablet: %s", path.Base(p), oneLine(err.Error(), 200))
			j.mu.Unlock()
			return
		}
	}
	j.mu.Lock()
	j.ready = true
	j.mu.Unlock()
}

// countFiles counts files copied so far.
func countFiles(dir string) int {
	n := 0
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func (s *Server) handleDownloadProgress(w http.ResponseWriter, r *http.Request) {
	j := s.dl.get(r.URL.Query().Get("id"))
	if j == nil {
		writeErr(w, http.StatusNotFound, "That download has expired. Try again.")
		return
	}
	j.mu.Lock()
	ready, msg := j.ready, j.err
	j.mu.Unlock()
	if msg != "" {
		s.dl.take(r.URL.Query().Get("id"))
		os.RemoveAll(j.dir)
		writeErr(w, http.StatusBadGateway, msg)
		return
	}
	done := countFiles(j.dir)
	if ready {
		done = j.files
	}
	writeJSON(w, http.StatusOK, map[string]any{"done": min(done, j.files), "files": j.files, "ready": ready})
}

// handleDownloadFile sends a finished download. The browser opens this
// address itself, so it can't send the token header: the long random id,
// used once, stands in for it.
func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/download/")
	j := s.dl.get(id)
	if r.Method != http.MethodGet || j == nil {
		http.Error(w, "This download has expired. Go back to boox-debloat and download it again.", http.StatusNotFound)
		return
	}
	j.mu.Lock()
	ready := j.ready
	j.mu.Unlock()
	if !ready {
		http.Error(w, "This download isn't ready yet.", http.StatusConflict)
		return
	}
	s.dl.take(id)
	defer os.RemoveAll(j.dir)

	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(j.name))
	w.Header().Set("Cache-Control", "no-store")
	if j.single {
		f, err := os.Open(filepath.Join(j.dir, j.items[0]))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer f.Close()
		if st, err := f.Stat(); err == nil {
			w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		io.Copy(w, f)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	if err := zipItems(w, j.dir, j.items); err != nil {
		s.log.add("zip download: %v", err)
	}
}

// zipItems streams the items as a zip without compressing them: books and
// pictures are compressed already, and this keeps it quick.
func zipItems(out io.Writer, dir string, items []string) error {
	zw := zip.NewWriter(out)
	for _, item := range items {
		root := filepath.Join(dir, item)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			name := filepath.ToSlash(rel)
			info, err := d.Info()
			if err != nil {
				return err
			}
			if d.IsDir() {
				_, err := zw.CreateHeader(&zip.FileHeader{Name: name + "/", Modified: info.ModTime()})
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			hdr := &zip.FileHeader{Name: name, Method: zip.Store, Modified: info.ModTime()}
			hdr.SetMode(0o644)
			dst, err := zw.CreateHeader(hdr)
			if err != nil {
				return err
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(dst, f)
			return err
		})
		if err != nil {
			return err
		}
	}
	return zw.Close()
}
