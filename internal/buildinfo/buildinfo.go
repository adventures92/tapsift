// Package buildinfo reports the metadata of the running TapSift binary.
package buildinfo

import (
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

// Version, Commit, and Date are set by the release build using linker flags.
// Date is the build timestamp in RFC3339 format.
var Version, Commit, Date string

// Info describes the binary. Empty commit and date fields are unknown, as is a
// nil Dirty field when Go did not record the state of the source tree.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	GoVersion string `json:"go_version"`
	GOOS      string `json:"goos"`
	GOARCH    string `json:"goarch"`
	Dirty     *bool  `json:"dirty"`
}

// Current reports the running binary's linker stamps and embedded Go build information.
func Current() Info {
	embedded, _ := debug.ReadBuildInfo()
	return resolve(Version, Commit, Date, embedded)
}

func resolve(version, commit, date string, embedded *debug.BuildInfo) Info {
	info := Info{
		Version: safeValue(version), Commit: safeValue(commit),
		GoVersion: safeValue(runtime.Version()), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
	}
	if date = safeValue(date); date != "" {
		if _, err := time.Parse(time.RFC3339, date); err == nil {
			info.BuildDate = date
		}
	}
	if embedded != nil {
		if info.Version == "" && embedded.Main.Version != "(devel)" {
			info.Version = safeValue(embedded.Main.Version)
		}
		if toolchain := safeValue(embedded.GoVersion); toolchain != "" {
			info.GoVersion = toolchain
		}
		for _, setting := range embedded.Settings {
			switch setting.Key {
			case "vcs.revision":
				if info.Commit == "" {
					info.Commit = safeValue(setting.Value)
				}
			case "vcs.modified":
				if setting.Value == "true" || setting.Value == "false" {
					dirty := setting.Value == "true"
					info.Dirty = &dirty
				}
			}
		}
	}
	if info.Version == "" {
		info.Version = "dev"
	}
	if info.GoVersion == "" {
		info.GoVersion = "unknown"
	}
	return info
}

func safeValue(value string) string {
	// Keep the version output bounded and safe to print in a terminal, including
	// builds that pass arbitrary strings to the linker.
	if len(value) > 128 || strings.TrimSpace(value) != value {
		return ""
	}
	for i := 0; i < len(value); i++ {
		if value[i] < ' ' || value[i] > '~' {
			return ""
		}
	}
	return value
}
