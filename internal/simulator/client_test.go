package simulator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

const (
	fixtureUDID = "ABCDEF12-3456-789A-BCDE-F0123456789A"
	fixturePath = "/Simulator/Apps/Test App.app/App Test"
	fixtureApps = `{"com.example.app":{"CFBundleDisplayName":"App Test","CFBundleIdentifier":"com.example.app","CFBundleExecutable":"App Test","Bundle":"file:///Simulator/Apps/Test%20App.app/","Path":"/Simulator/Apps/Test App.app"}}`
	fixtureLog  = `{"eventType":"logEvent","processImagePath":"` + fixturePath + `","processID":73,"threadID":19,"timestamp":"2026-11-18 14:15:00.123456+0530","messageType":"Error","subsystem":"sample","category":"Network","eventMessage":"first\n--------- beginning of main"}`
)

func TestScopedDumpUsesLiteralPredicateAndProducesReplayableRecords(t *testing.T) {
	client := fakeXcrun(t, `
test "$1" = simctl
test "$3" = '`+fixtureUDID+`'
if [ "$2" = listapps ]; then
  test "$#" -eq 3
  cat <<'APPS'
`+fixtureApps+`
APPS
  exit 0
fi
test "$2" = spawn
shift 3
test "$#" -eq 11
test "$1 $2 $3 $4 $5 $6 $7 $8 $9" = 'log show --style ndjson --last 5m --info --debug --no-pager'
shift 9
test "$1" = --predicate
test "$2" = 'processImagePath == "`+fixturePath+`"'
cat <<'LOG'
Filtering the log data using a path predicate
`+fixtureLog+`
{"finished":1}
LOG
`)
	app, err := client.ResolveApp(t.Context(), strings.ToLower(fixtureUDID), "com.example.app")
	if err != nil || app.ProcessPath != fixturePath || app.Executable != "App Test" || app.Name != "App Test" {
		t.Fatalf("app resolution = %+v, %v", app, err)
	}
	var records []logcat.Event
	err = client.Dump(t.Context(), fixtureUDID, &app, func(event logcat.Event) error {
		records = append(records, event)
		return nil
	})
	if err != nil || len(records) != 1 {
		t.Fatalf("dump returned %d records, %v", len(records), err)
	}
	event := records[0]
	if event.Timestamp != "2026-11-18 08:45:00.123456000" || event.Tag != "sample/Network" || event.Priority != logcat.Error ||
		event.PID != 73 || event.TID != 19 || event.Message != "first\n--------- beginning of main" || event.Buffer != "unified" {
		t.Fatalf("unified record has wrong metadata: %+v", event)
	}
	var replayed []logcat.Event
	if err := logcat.Read(strings.NewReader(event.Raw+"\n"), func(e logcat.Event) error {
		replayed = append(replayed, e)
		return nil
	}); err != nil || len(replayed) != 1 || replayed[0].Priority != event.Priority || replayed[0].Message != `first\n--------- beginning of main` {
		t.Fatalf("synthetic threadtime record did not replay: %+v, %v", replayed, err)
	}
}

func TestScopeMustMatchAppBindingAndReturnedPath(t *testing.T) {
	client := fakeXcrun(t, `
if [ "$2" = listapps ]; then
  cat <<'APPS'
`+fixtureApps+`
APPS
else
  cat <<'LOG'
`+strings.Replace(fixtureLog, fixturePath, "/Other.app/Other", 1)+`
{"finished":true}
LOG
fi
`)
	app, err := client.ResolveApp(t.Context(), fixtureUDID, "com.example.app")
	if err != nil {
		t.Fatal(err)
	}
	reject := func(logcat.Event) error { t.Fatal("out-of-scope record reached callback"); return nil }
	if err := client.Dump(t.Context(), "11111111-2222-3333-4444-555555555555", &app, reject); err == nil || !strings.Contains(err.Error(), "verified executable path") {
		t.Fatalf("cross-device app accepted: %v", err)
	}
	if err := client.Dump(t.Context(), fixtureUDID, &app, reject); err == nil || !strings.Contains(err.Error(), "outside the selected app path") {
		t.Fatalf("unmatched path accepted: %v", err)
	}
	app.ProcessPath = "/Other.app/Other"
	if err := client.Dump(t.Context(), fixtureUDID, &app, reject); err == nil || !strings.Contains(err.Error(), "verified executable path") {
		t.Fatalf("mutated app binding accepted: %v", err)
	}
}

func TestAppsRejectAmbiguousExecutablePaths(t *testing.T) {
	const entries = `{
"com.example.a":{"CFBundleExecutable":"A","Path":"/Same.app"},
"com.example.b":{"CFBundleExecutable":"A","Path":"/Same.app"},
"com.example.c":{"CFBundleExecutable":"C","Path":"/One.app","Bundle":"file:///Other.app"},
"com.example.d":{"CFBundleExecutable":"../D","Path":"/D.app"},
"com.example.e":{"CFBundleIdentifier":"com.example.other","CFBundleExecutable":"E","Path":"/E.app"}}`
	apps, err := parseApps([]byte(entries), fixtureUDID)
	if err != nil || len(apps) != 5 {
		t.Fatalf("list = %+v, %v", apps, err)
	}
	for _, app := range apps {
		if app.ProcessPath != "" || app.boundTo(fixtureUDID) {
			t.Fatalf("ambiguous or invalid app accepted: %+v", app)
		}
	}
	if _, err := parseApps([]byte(`{"com.example.a":{},"com.example.a":{}}`), fixtureUDID); err == nil {
		t.Fatal("duplicate bundle ID accepted")
	}
	if _, err := processPredicate(`/A's "Name".app/App`); err == nil {
		t.Fatal("path with ambiguous predicate quoting accepted")
	}
}

func TestDevelopmentBundleIDDoesNotBlockSimulatorAppInventory(t *testing.T) {
	const entries = `{
"com.example.app":{"CFBundleExecutable":"App","Path":"/Apps/App.app"},
"com.example.dev_app":{"CFBundleIdentifier":"com.example.dev_app","CFBundleExecutable":"Dev","Path":"/Apps/Dev.app"}}
`
	client := fakeXcrun(t, "test \"$2\" = listapps\ncat <<'APPS'\n"+entries+"APPS\n")
	apps, err := client.Apps(t.Context(), fixtureUDID)
	if err != nil || len(apps) != 2 {
		t.Fatalf("development bundle blocked app inventory: count=%d, err=%v", len(apps), err)
	}
	for id, want := range map[string]string{
		"com.example.app":     "/Apps/App.app/App",
		"com.example.dev_app": "/Apps/Dev.app/Dev",
	} {
		app, err := client.ResolveApp(t.Context(), fixtureUDID, id)
		if err != nil || app.ProcessPath != want || !app.boundTo(fixtureUDID) {
			t.Fatalf("app %q lost its exact executable binding: %+v, %v", id, app, err)
		}
	}
	for _, id := range []string{"com.example.bad;id", "com.example.bad/id", "com.example.bad id", "com.example.bad\n", "com.example.bad\\id"} {
		if _, err := client.ResolveApp(t.Context(), fixtureUDID, id); err == nil {
			t.Fatalf("unsafe bundle ID accepted: %q", id)
		}
	}
}

func TestOpenStepAppInventoryThroughInstalledPlutil(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Apple plutil is required for this fixture")
	}
	client := fakeXcrun(t, `
test "$*" = 'simctl listapps `+fixtureUDID+`'
cat <<'APPS'
{
    "com.example.app" = {
        CFBundleExecutable = "App Test";
        Bundle = "file:///Simulator/Apps/Test%20App.app/";
    };
}
APPS
`)
	got, err := client.ResolveApp(t.Context(), fixtureUDID, "com.example.app")
	if err != nil || got.ProcessPath != fixturePath {
		t.Fatalf("OpenStep app inventory = %+v, %v", got, err)
	}
}

func TestAllStreamEmitsImmediatelyAndCancels(t *testing.T) {
	client := fakeXcrun(t, `
test "$*" = 'simctl spawn `+fixtureUDID+` log stream --style ndjson --level debug'
cat <<'LOG'
`+fixtureLog+`
LOG
exec sleep 30
`)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	received := false
	err := client.Stream(ctx, fixtureUDID, nil, func(logcat.Event) error {
		received = true
		cancel()
		return nil
	})
	if !received || !errors.Is(err, context.Canceled) {
		t.Fatalf("live stream did not deliver and cancel: received %v, err %v", received, err)
	}
}

func TestSnapshotRejectsMissingFooterAndOversizedInput(t *testing.T) {
	client := fakeXcrun(t, `
printf '%s\n' '`+fixtureLog+`'
`)
	num := 0
	if err := client.Dump(t.Context(), fixtureUDID, nil, func(logcat.Event) error { num++; return nil }); err == nil || !strings.Contains(err.Error(), "completion record") || num != 1 {
		t.Fatalf("no-footer input: %d records, err %v", num, err)
	}
	if _, err := readUnified(strings.NewReader(strings.Repeat("x", maxJSONLine+10)), "", func(logcat.Event) error { return nil }); err == nil {
		t.Fatal("oversized JSON record accepted")
	}
	input := strings.Replace(fixtureLog, "first", strings.Repeat("x", maxRawLine), 1)
	if _, err := readUnified(strings.NewReader(input), "", func(e logcat.Event) error {
		if !e.Truncated || len(e.Raw) != maxRawLine {
			t.Fatalf("record did not honor raw cap: %d bytes, truncated=%v", len(e.Raw), e.Truncated)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func fakeXcrun(t *testing.T, script string) Client {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture executable requires POSIX shell")
	}
	path := filepath.Join(t.TempDir(), "fake xcrun")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return New(path)
}
