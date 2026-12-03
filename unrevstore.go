package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// unrevStore remembers which unreviewed apps this tool removed on each
// tablet, so Restore all can bring back exactly those and nothing the
// firmware itself left uninstalled. It's a small file per tablet next to
// the backups; demo mode keeps it in memory.
type unrevStore struct {
	mu  sync.Mutex
	mem map[string]map[string]bool
}

func unrevPath(serial string) string {
	return filepath.Join(filepath.Dir(backupDir()), "unreviewed", safeName(serial)+".json")
}

func (u *unrevStore) load(serial string, demo bool) map[string]bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.loadLocked(serial, demo)
}

func (u *unrevStore) loadLocked(serial string, demo bool) map[string]bool {
	set := map[string]bool{}
	if demo {
		for id := range u.mem[serial] {
			set[id] = true
		}
		return set
	}
	data, err := os.ReadFile(unrevPath(serial))
	if err != nil {
		return set
	}
	var ids []string
	if json.Unmarshal(data, &ids) == nil {
		for _, id := range ids {
			set[id] = true
		}
	}
	return set
}

func (u *unrevStore) save(serial string, demo bool, set map[string]bool) {
	if demo {
		if u.mem == nil {
			u.mem = map[string]map[string]bool{}
		}
		u.mem[serial] = set
		return
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	path := unrevPath(serial)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	data, _ := json.MarshalIndent(ids, "", "  ")
	os.WriteFile(path, data, 0o644)
}

func (u *unrevStore) add(serial string, ids []string, demo bool) {
	if len(ids) == 0 {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	set := u.loadLocked(serial, demo)
	for _, id := range ids {
		set[id] = true
	}
	u.save(serial, demo, set)
}

func (u *unrevStore) drop(serial string, ids []string, demo bool) {
	if len(ids) == 0 {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	set := u.loadLocked(serial, demo)
	for _, id := range ids {
		delete(set, id)
	}
	u.save(serial, demo, set)
}
