package main

import (
	"runtime"
	"strings"
)

// demoBackendFor is the pretend tablet for -demo and the web page's demo.
func demoBackendFor(cats []*Catalog, kind string) (Backend, bool) {
	t, ok := demoTabletFor(kind)
	if !ok {
		return nil, false
	}
	var c *Catalog
	for _, x := range cats {
		if strings.EqualFold(x.Match.Model[0], t.Model) {
			c = x
		}
	}
	return newDemoTablet(t, c), true
}

func osName() string {
	switch runtime.GOOS {
	case "darwin":
		return "mac"
	case "windows":
		return "windows"
	default:
		return "linux"
	}
}
