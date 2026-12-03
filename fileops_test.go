package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestQuotedArgs(t *testing.T) {
	cmd := "mv -n -- " + quote("/sdcard/it's here") + " " + quote("/sdcard/b")
	got := quotedArgs(cmd)
	if len(got) != 2 || got[0] != "/sdcard/it's here" || got[1] != "/sdcard/b" {
		t.Fatalf("quotedArgs: %q", got)
	}
}

func TestParseVolumes(t *testing.T) {
	got := parseVolumes("4A0A-0BED\nemulated\nself\n")
	if len(got) != 1 || got[0] != "/storage/4A0A-0BED" {
		t.Fatalf("parseVolumes: %q", got)
	}
}

func TestParseStats(t *testing.T) {
	st, err := parseStats("@ D 214 1310720\nnoise\n@ F 1 8\n", 2)
	if err != nil || st.Files != 215 || st.Bytes != (1310720+8)*1024 || !st.Dirs[0] || st.Dirs[1] {
		t.Fatalf("parseStats: %+v %v", st, err)
	}
	if _, err := parseStats("@ D 1 4\n", 2); err == nil {
		t.Fatal("a missing answer should fail")
	}
}

func TestParseDeletes(t *testing.T) {
	done, fails := map[int]bool{}, map[int]string{}
	parseDeletes("@ok 0\nrm: /sdcard/x: Permission denied\n@fail 1\n@ok 2\n", done, fails)
	if !done[0] || !done[2] || done[1] || tidyErr(fails[1]) != "permission denied" {
		t.Fatalf("parseDeletes: %v %q", done, fails)
	}
}

func TestShellChunks(t *testing.T) {
	cmds := make([]string, 100)
	for i := range cmds {
		cmds[i] = strings.Repeat("x", 100)
	}
	chunks := shellChunks(cmds)
	if len(chunks) < 3 || strings.Count(strings.Join(chunks, "; "), "x") != 100*100 {
		t.Fatalf("got %d chunks", len(chunks))
	}
}

func TestNewName(t *testing.T) {
	for _, bad := range []string{"", " ", ".", "..", "a/b", "a\nb"} {
		if _, err := newName(bad); err == nil {
			t.Errorf("newName(%q) should fail", bad)
		}
	}
	if n, err := newName(" Comics "); err != nil || n != "Comics" {
		t.Fatalf("newName: %q %v", n, err)
	}
}

func names(t *testing.T, s *Server, dir string) []string {
	t.Helper()
	rec := call(s, "GET", "/api/files?path="+dir, "")
	var resp struct{ Entries []fileEntry }
	json.Unmarshal(rec.Body.Bytes(), &resp)
	var out []string
	for _, e := range resp.Entries {
		out = append(out, e.Name)
	}
	return out
}

func TestFilesOnDemoTablet(t *testing.T) {
	s := testServer(t, newDemoBackend(testCatalog(t)))

	rec := call(s, "GET", "/api/volumes", "")
	if !strings.Contains(rec.Body.String(), `"/storage/4A0A-0BED"`) || !strings.Contains(rec.Body.String(), `"writable":true`) {
		t.Fatalf("volumes: %s", rec.Body)
	}

	rec = call(s, "POST", "/api/stats", `{"paths":["/sdcard/Books","/sdcard/Download"]}`)
	var st selStats
	json.Unmarshal(rec.Body.Bytes(), &st)
	if st.Files != 4 || st.Bytes == 0 {
		t.Fatalf("stats: %s", rec.Body)
	}

	// Folders are deleted with everything in them.
	rec = call(s, "POST", "/api/delete", `{"paths":["/sdcard/Books","/sdcard/Alarms"]}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"deleted":2`) {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(names(t, s, "/sdcard"), ","); strings.Contains(got, "Books") || strings.Contains(got, "Alarms") {
		t.Fatalf("still there: %s", got)
	}
	for _, body := range []string{`{"paths":["/sdcard/Android/data"]}`, `{"paths":["/sdcard"]}`, `{"paths":["/storage/4A0A-0BED"]}`, `{"paths":["/sdcard/a","/sdcard/Download/b"]}`} {
		if rec := call(s, "POST", "/api/delete", body); rec.Code != 400 {
			t.Errorf("delete %s: %d, want 400", body, rec.Code)
		}
	}

	// New folder, and no overwriting.
	if rec := call(s, "POST", "/api/mkdir", `{"path":"/storage/4A0A-0BED","name":"Comics"}`); rec.Code != 200 {
		t.Fatalf("mkdir: %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, "POST", "/api/mkdir", `{"path":"/storage/4A0A-0BED","name":"Comics"}`); rec.Code != 409 {
		t.Fatalf("mkdir twice: %d", rec.Code)
	}
	if rec := call(s, "POST", "/api/mkdir", `{"path":"/sdcard","name":"Android"}`); rec.Code != 400 {
		t.Fatalf("mkdir Android: %d", rec.Code)
	}

	// Rename, refusing a taken name, and allowing a letter-case change.
	if rec := call(s, "POST", "/api/rename", `{"path":"/storage/4A0A-0BED/Comics","name":"Music"}`); rec.Code != 409 {
		t.Fatalf("rename onto Music: %d", rec.Code)
	}
	if rec := call(s, "POST", "/api/rename", `{"path":"/storage/4A0A-0BED/Books","name":"Library"}`); rec.Code != 200 {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, "POST", "/api/rename", `{"path":"/storage/4A0A-0BED/readme.txt","name":"README.txt"}`); rec.Code != 200 {
		t.Fatalf("rename case: %d %s", rec.Code, rec.Body)
	}
	got := names(t, s, "/storage/4A0A-0BED")
	sort.Strings(got)
	if strings.Join(got, ",") != "Comics,Library,Music,README.txt" {
		t.Fatalf("after rename: %q", got)
	}
	if got := names(t, s, "/storage/4A0A-0BED/Library/Classics"); len(got) != 2 {
		t.Fatalf("renamed folder lost its contents: %q", got)
	}
}

func waitReady(t *testing.T, s *Server, id string) {
	t.Helper()
	for i := 0; i < 100; i++ {
		rec := call(s, "GET", "/api/download/progress?id="+id, "")
		if rec.Code != 200 {
			t.Fatalf("progress: %d %s", rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), `"ready":true`) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("download never finished")
}

func fetch(s *Server, id string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/download/"+id, nil)
	req.Host = s.host
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	return rec
}

func TestDownloadZip(t *testing.T) {
	s := testServer(t, newDemoBackend(testCatalog(t)))
	rec := call(s, "POST", "/api/download/start", `{"paths":["/storage/4A0A-0BED/Books","/storage/4A0A-0BED/readme.txt"]}`)
	var start struct {
		ID    string
		Files int
		Name  string
	}
	json.Unmarshal(rec.Body.Bytes(), &start)
	if start.Files != 5 || start.Name != "boox-files.zip" {
		t.Fatalf("start: %s", rec.Body)
	}
	waitReady(t, s, start.ID)
	rec = fetch(s, start.ID)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("zip: %d %s", rec.Code, rec.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range zr.File {
		got = append(got, f.Name)
	}
	sort.Strings(got)
	want := "Books/,Books/Classics/,Books/Classics/Emma.epub,Books/Classics/Ulysses.epub,Books/Moby Dick.epub,Books/War and Peace.epub,readme.txt"
	if strings.Join(got, ",") != want {
		t.Fatalf("zip has %q", got)
	}
	// Used once.
	if rec := fetch(s, start.ID); rec.Code != http.StatusNotFound {
		t.Fatalf("second fetch: %d", rec.Code)
	}
}

func TestDownloadSingleFile(t *testing.T) {
	s := testServer(t, newDemoBackend(testCatalog(t)))
	rec := call(s, "POST", "/api/download/start", `{"paths":["/sdcard/Download/notes.txt"]}`)
	var start struct{ ID, Name string }
	json.Unmarshal(rec.Body.Bytes(), &start)
	if start.Name != "notes.txt" {
		t.Fatalf("start: %s", rec.Body)
	}
	waitReady(t, s, start.ID)
	rec = fetch(s, start.ID)
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "Demo file: /sdcard/Download/notes.txt") {
		t.Fatalf("file: %d %q", rec.Code, rec.Body)
	}
	if rec := fetch(s, "nope"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id: %d", rec.Code)
	}
}
