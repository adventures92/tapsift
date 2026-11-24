package cli

import (
	"bytes"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

func TestVersionJSON(t *testing.T) {
	var out, diagnostics bytes.Buffer
	if err := Run(t.Context(), []string{"version", "--json"}, nil, &out, &diagnostics, nil); err != nil {
		t.Fatal(err)
	}
	if diagnostics.Len() != 0 || out.Len() > 4096 || !json.Valid(out.Bytes()) {
		t.Fatalf("invalid version response: %q, diagnostics: %q", out.String(), diagnostics.String())
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"version", "commit", "build_date", "go_version", "goos", "goarch", "dirty"} {
		if _, present := fields[key]; !present {
			t.Fatalf("build metadata is missing the %q field", key)
		}
	}
	for key, want := range map[string]string{"goos": runtime.GOOS, "goarch": runtime.GOARCH, "go_version": runtime.Version()} {
		var value string
		if err := json.Unmarshal(fields[key], &value); err != nil || value != want {
			t.Fatalf("metadata %s = %q, want %q, error %v", key, value, want, err)
		}
	}
	var version string
	if err := json.Unmarshal(fields["version"], &version); err != nil || version == "" {
		t.Fatalf("missing version: %q, %v", version, err)
	}
	var dirty *bool
	if err := json.Unmarshal(fields["dirty"], &dirty); err != nil {
		t.Fatalf("dirty must be a bool or null: %v", err)
	}
}

func TestVersionHumanReportAndHelp(t *testing.T) {
	for _, test := range []struct {
		args, expected []string
		help           bool
	}{
		{args: []string{"version"}, expected: []string{"tapsift ", runtime.Version(), runtime.GOOS + "/" + runtime.GOARCH, "commit", "build date", "source tree"}},
		{args: []string{"version", "--help"}, expected: []string{"tapsift version [--json]"}, help: true},
		{args: []string{"--help"}, expected: []string{"tapsift version [--json]"}},
	} {
		var out, diagnostics bytes.Buffer
		if err := Run(t.Context(), test.args, nil, &out, &diagnostics, nil); err != nil {
			t.Fatal(err)
		}
		output := out.String()
		if test.help {
			output = diagnostics.String()
		}
		for _, expected := range test.expected {
			if !strings.Contains(output, expected) {
				t.Fatalf("version command %v did not report %q: %q", test.args, expected, output)
			}
		}
	}
}

func TestVersionRejectsUnknownArguments(t *testing.T) {
	for _, suffix := range [][]string{{"unknown"}, {"--theme", "dracula"}, {"--json", "extra"}, {"--json=invalid"}} {
		var out, diagnostics bytes.Buffer
		args := append([]string{"version"}, suffix...)
		if err := Run(t.Context(), args, nil, &out, &diagnostics, nil); err == nil || out.Len() != 0 {
			t.Fatalf("invalid version command %v produced result: %q, %v", args, out.String(), err)
		}
	}
}
