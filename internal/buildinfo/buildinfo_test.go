package buildinfo

import (
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestBuildInfoPrefersReleaseStamps(t *testing.T) {
	embedded := &debug.BuildInfo{
		GoVersion: "go1.26.1",
		Main:      debug.Module{Version: "v1.0.0+dirty"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "f00cafe"},
			{Key: "vcs.time", Value: "2026-11-18T02:30:00Z"},
			{Key: "vcs.modified", Value: "true"},
		},
	}
	info := resolve("0.1.0", "cad1cafe", "2026-11-23T03:30:00Z", embedded)
	if info.Version != "0.1.0" || info.Commit != "cad1cafe" || info.BuildDate != "2026-11-23T03:30:00Z" {
		t.Fatalf("release stamps were not preserved: %+v", info)
	}
	if info.GoVersion != embedded.GoVersion || info.GOOS != runtime.GOOS || info.GOARCH != runtime.GOARCH || info.Dirty == nil || !*info.Dirty {
		t.Fatalf("current runtime and VCS metadata were not retained: %+v", info)
	}
}

func TestBuildInfoFallsBackToEmbeddedModuleAndVCS(t *testing.T) {
	embedded := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "c7c0de0"},
			{Key: "vcs.time", Value: "2026-11-18T02:30:00Z"},
			{Key: "vcs.modified", Value: "false"},
		},
	}
	info := resolve("", "", "", embedded)
	if info.Version != "v0.1.0" || info.Commit != "c7c0de0" || info.BuildDate != "" || info.Dirty == nil || *info.Dirty {
		t.Fatalf("incorrect embedded metadata or commit date mistaken for build date: %+v", info)
	}
	embedded.Settings = nil
	info = resolve("", "", "", embedded)
	if info.Version != "v0.1.0" || info.Commit != "" || info.BuildDate != "" || info.Dirty != nil {
		t.Fatalf("module-only build did not preserve version without inventing VCS metadata: %+v", info)
	}
}

func TestBuildInfoHonestDevFallback(t *testing.T) {
	for _, embedded := range []*debug.BuildInfo{nil, {Main: debug.Module{Version: "(devel)"}}} {
		info := resolve("", "", "", embedded)
		if info.Version != "dev" || info.Commit != "" || info.BuildDate != "" || info.Dirty != nil ||
			info.GoVersion != runtime.Version() {
			t.Fatalf("incorrect development metadata: %+v", info)
		}
	}
}

func TestBuildInfoRejectsControlOversizedAndInvalidValues(t *testing.T) {
	embedded := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.0"}, GoVersion: "go1.26.1\nunsafe",
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "1c0ffee"},
			{Key: "vcs.modified", Value: "unknown"},
		},
	}
	info := resolve(strings.Repeat("v", 129), "\x1b[31m", "not a timestamp", embedded)
	if info.Version != "v0.1.0" || info.Commit != "1c0ffee" || info.BuildDate != "" ||
		info.GoVersion != runtime.Version() || info.Dirty != nil {
		t.Fatalf("malformed values entered the version report: %+v", info)
	}
}
