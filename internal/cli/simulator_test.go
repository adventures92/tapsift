package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	testSimulatorUDID = "FABCD123-3456-7890-ABCD-123456789ABC"
	testSimulatorApp  = "dev.tapsift.sample"
)

func TestSimulatorSnapshotDumpAndSavedReplay(t *testing.T) {
	tool := fakeSimulatorTool(t)
	target := "ios:" + strings.ToLower(testSimulatorUDID)
	appList, err := invoke(t, "apps", "--device", target, "--xcrun", tool)
	if err != nil || !strings.Contains(string(appList), `"bundle_id":"`+testSimulatorApp+`"`) || !strings.Contains(string(appList), `"executable":"Sample"`) {
		t.Fatalf("simulator apps: %s, %v", appList, err)
	}
	dir := filepath.Join(t.TempDir(), "history")
	query, err := invoke(t, "query", "--device", target, "--app", testSimulatorApp, "--xcrun", tool, "--save", "--history-dir", dir)
	if err != nil {
		t.Fatal(err)
	}
	var meta response
	if err := json.Unmarshal(query, &meta); err != nil {
		t.Fatal(err)
	}
	canonicalTarget := "ios:" + testSimulatorUDID
	if meta.Source != "simulator" || meta.Scope != "app_process_path" || meta.Device != testSimulatorUDID || meta.Target != canonicalTarget ||
		meta.App != testSimulatorApp || meta.UID != nil || meta.Window != "5m" || meta.Read != 1 || meta.History == nil ||
		meta.History.Source != "simulator" || meta.History.Target != canonicalTarget || meta.History.Saved != 1 {
		t.Fatalf("wrong simulator snapshot metadata: %s", query)
	}
	saved, err := invoke(t, "query", "--session", meta.History.ID, "--history-dir", dir)
	if err != nil || !strings.Contains(string(saved), `"scope":"app_process_path"`) {
		t.Fatalf("saved simulator log failed to replay: %s, %v", saved, err)
	}
	output := filepath.Join(t.TempDir(), "snapshot.log")
	if _, err := invoke(t, "dump", "--device", target, "--app", testSimulatorApp, "--xcrun", tool, "--output", output); err != nil {
		t.Fatal(err)
	}
	rawReplay, err := invoke(t, "query", "--file", output, "--text", "sample failure")
	if err != nil || !strings.Contains(string(rawReplay), `"matched_records":1`) || !strings.Contains(string(rawReplay), `"unparsed_records":0`) {
		t.Fatalf("raw simulator dump was not portable: %s, %v", rawReplay, err)
	}
	all, err := invoke(t, "query", "--device", target, "--all", "--xcrun", tool)
	if err != nil || !strings.Contains(string(all), `"scope":"all_simulator"`) || strings.Contains(string(all), `"app":`) {
		t.Fatalf("all simulator snapshot: %s, %v", all, err)
	}
}

func TestSimulatorSnapshotRequiresExplicitScopeAndExactBundleID(t *testing.T) {
	tool := fakeSimulatorTool(t)
	target := "ios:" + testSimulatorUDID
	if _, err := invoke(t, "query", "--device", target, "--xcrun", tool); err == nil || !strings.Contains(err.Error(), "--app BUNDLE_ID") {
		t.Fatalf("accepted missing simulator scope: %v", err)
	}
	if _, err := invoke(t, "query", "--device", target, "--app", "dev.tapsift", "--xcrun", tool); err == nil || !strings.Contains(err.Error(), "cannot resolve a unique executable path") {
		t.Fatalf("accepted partial bundle ID: %v", err)
	}
	if _, err := invoke(t, "query", "--device", "ios:booted", "--all", "--xcrun", tool); err == nil || !strings.Contains(err.Error(), "UDID is required") {
		t.Fatalf("accepted implicit booted selector: %v", err)
	}
}

func fakeSimulatorTool(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake xcrun requires POSIX shell")
	}
	const appPath = "/Simulator/Sample.app/Sample"
	script := `#!/bin/sh
set -eu
test "$1" = simctl
test "$3" = '` + testSimulatorUDID + `'
case "$2" in
  listapps)
    printf '%s\n' '{"` + testSimulatorApp + `":{"CFBundleExecutable":"Sample","Path":"/Simulator/Sample.app"}}'
    ;;
  spawn)
    case "$*" in
      'simctl spawn ` + testSimulatorUDID + ` log show --style ndjson --last 5m --info --debug --no-pager --predicate processImagePath == "` + appPath + `"' | \
      'simctl spawn ` + testSimulatorUDID + ` log show --style ndjson --last 5m --info --debug --no-pager') ;;
      *) exit 17 ;;
    esac
    printf '%s\n' '{"eventType":"logEvent","processImagePath":"` + appPath + `","processID":123,"threadID":4,"timestamp":"2026-11-18 14:15:00.123456+0000","messageType":"Error","eventMessage":"sample failure"}' '{"finished":true}'
    ;;
  *) exit 18 ;;
esac
`
	path := filepath.Join(t.TempDir(), "xcrun")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
