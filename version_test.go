package kit

import (
	"runtime/debug"
	"testing"
)

func TestMainVersion(t *testing.T) {
	tagged := &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}
	devel := &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}
	for _, c := range []struct {
		name, ldflags string
		info          *debug.BuildInfo
		ok            bool
		want          string
	}{
		{"ldflags win", "v9.9.9", tagged, true, "v9.9.9"},
		{"build info of go install", "", tagged, true, "v1.2.3"},
		{"a local build", "", devel, true, "dev"},
		{"no version recorded", "", &debug.BuildInfo{}, true, "dev"},
		{"no build info", "", nil, false, "dev"},
	} {
		if got := mainVersion(c.ldflags, c.info, c.ok); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := BuildVersion("v0.0.1"); got != "v0.0.1" {
		t.Errorf("BuildVersion: %q", got)
	}
	if BuildVersion("") == "" {
		t.Error("BuildVersion gave an empty version")
	}
}

func TestKitVersionFrom(t *testing.T) {
	dep := &debug.BuildInfo{Deps: []*debug.Module{{Path: "example.com/other", Version: "v1.0.0"}, {Path: modulePath, Version: "v0.2.0"}}}
	self := &debug.BuildInfo{Main: debug.Module{Path: modulePath}}
	other := &debug.BuildInfo{Main: debug.Module{Path: "example.com/app"}}
	for _, c := range []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{"as a dependency", dep, true, "v0.2.0"},
		{"the module's own tests", self, true, "devel"},
		{"a binary without the module", other, true, "unknown"},
		{"no build info", nil, false, "unknown"},
	} {
		if got := kitVersionFrom(c.info, c.ok); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if kitVersion() == "" {
		t.Error("kitVersion gave an empty version")
	}
}
