package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotBindsAppLookupAndCaptureToSelectedTransport(t *testing.T) {
	dir := t.TempDir()
	adb := filepath.Join(dir, "fake-adb")
	trace := filepath.Join(dir, "trace")
	t.Setenv("TAPSIFT_TEST_TRACE", trace)
	t.Setenv("TAPSIFT_TEST_REPLACED", filepath.Join(dir, "replaced"))
	// After pm resolves the package a replacement takes the same serial.
	// The old transport can fail while an unpinned serial command would succeed.
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$TAPSIFT_TEST_TRACE"
case "$*" in
"devices -l")
	id=1
	if [ -f "$TAPSIFT_TEST_REPLACED" ]; then id=2; fi
	printf 'List of devices attached\nemulator-5554 device model:Pixel transport_id:%s\n' "$id"
	;;
"-t 1 shell pm list packages -U --user current")
	printf 'package:com.example.app uid:10100\n'
	if [ "$TAPSIFT_TEST_REUSE" = yes ]; then : > "$TAPSIFT_TEST_REPLACED"; fi
	;;
"-t 1 logcat -v threadtime -v year -d --uid=10100 *:V")
	if [ -f "$TAPSIFT_TEST_REPLACED" ]; then echo 'device offline' >&2; exit 1; fi
	printf '2026-11-18 12:04:11.001 8102 8120 I Tag: scoped\n'
	;;
"-t 1 logcat -v threadtime -v year -d *:V")
	printf '2026-11-18 12:04:11.001 8102 8120 I Tag: all\n'
	;;
"-s emulator-5554 logcat"*|"-t 2 logcat"*)
	printf '2026-11-18 12:04:11.001 9000 9000 I Tag: wrong-device\n'
	;;
*) exit 42;;
esac
`
	if err := os.WriteFile(adb, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	common := []string{"--device", "emulator-5554", "--adb", adb}
	if _, err := invoke(t, append([]string{"logs"}, common...)...); err == nil || !strings.Contains(err.Error(), "--app") {
		t.Fatalf("emulator snapshot accepted a missing app selection: %v", err)
	}
	b, err := invoke(t, append([]string{"apps"}, common...)...)
	if err != nil || !bytes.Contains(b, []byte("com.example.app")) {
		t.Fatalf("app listing %s %v", b, err)
	}
	b, err = invoke(t, append([]string{"query", "--all"}, common...)...)
	if err != nil {
		t.Fatal(err)
	}
	var all response
	if err := json.Unmarshal(b, &all); err != nil || all.Scope != "all_device" || all.Read != 1 {
		t.Fatalf("all-device snapshot %s %v", b, err)
	}
	root := filepath.Join(dir, "records")
	args := append([]string{"logs", "--app", "com.example.app", "--save", "--history-dir", root, "--max-bytes", "1024", "--format", "json"}, common...)
	b, err = invoke(t, args...)
	if err != nil {
		t.Fatal(err)
	}
	var saved response
	if err := json.Unmarshal(b, &saved); err != nil || saved.History == nil || saved.History.Saved != 1 || saved.Scope != "app_uid" || saved.UID == nil || *saved.UID != 10100 || len(b) > 1024 {
		t.Fatalf("scoped snapshot %s %v", b, err)
	}
	t.Setenv("TAPSIFT_TEST_REUSE", "yes")
	b, err = invoke(t, args...)
	if err == nil || len(b) != 0 {
		t.Fatalf("captured replacement device: %s %v", b, err)
	}
	commands, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(commands, []byte("-s emulator-5554")) || bytes.Contains(commands, []byte("-t 2")) || strings.Count(string(commands), "devices -l") != 4 {
		t.Fatalf("discovery/retry broke selection: %s", commands)
	}
	b, err = invoke(t, "history", "--history-dir", root)
	if err != nil || !bytes.Contains(b, []byte(`"status":"error"`)) {
		t.Fatalf("failed capture history %s %v", b, err)
	}
}

func TestUnpinnedEmulatorRejectedBeforePackageLookupOrCapture(t *testing.T) {
	dir := t.TempDir()
	tool, trace := filepath.Join(dir, "fake-adb"), filepath.Join(dir, "trace")
	t.Setenv("TAPSIFT_UNPINNED_TRACE", trace)
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$TAPSIFT_UNPINNED_TRACE"
case "$*" in
"devices -l")
	printf 'List of devices attached\n%s device model:Pixel%s\n' "$TAPSIFT_UNPINNED_SERIAL" "$TAPSIFT_UNPINNED_ID"
	;;
"-s PHONE shell pm list packages -U --user current")
	printf 'package:com.example.app uid:10100\n'
	;;
"-s PHONE logcat -v threadtime -v year -d --uid=10100 *:V")
	printf '2026-11-18 12:04:11.001 8102 8120 I Tag: physical\n'
	;;
*) exit 42;;
esac
`
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, id, want string
		args           []string
	}{
		{"app scope", "", "requires an ADB transport ID", []string{"query", "--app", "com.example.app"}},
		{"all scope", "", "requires an ADB transport ID", []string{"query", "--all"}},
		{"app listing", "", "requires an ADB transport ID", []string{"apps"}},
		{"invalid transport", " transport_id:0", "invalid or duplicate transport ID", []string{"query", "--all"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(trace, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TAPSIFT_UNPINNED_SERIAL", "emulator-5554")
			t.Setenv("TAPSIFT_UNPINNED_ID", test.id)
			args := append(test.args, "--device", "emulator-5554", "--adb", tool)
			if output, err := invoke(t, args...); err == nil || !strings.Contains(err.Error(), test.want) || len(output) != 0 {
				t.Fatalf("unpinned emulator returned %q, %v", output, err)
			}
			if got, err := os.ReadFile(trace); err != nil || string(got) != "devices -l\n" {
				t.Fatalf("unpinned emulator ran a command after discovery: %q, %v", got, err)
			}
		})
	}
	t.Run("physical fallback", func(t *testing.T) {
		t.Setenv("TAPSIFT_UNPINNED_SERIAL", "PHONE")
		t.Setenv("TAPSIFT_UNPINNED_ID", "")
		out, err := invoke(t, "query", "--device", "PHONE", "--app", "com.example.app", "--adb", tool)
		var snapshot response
		if err != nil || json.Unmarshal(out, &snapshot) != nil || snapshot.Read != 1 || snapshot.Scope != "app_uid" {
			t.Fatalf("physical serial fallback returned %q, %v", out, err)
		}
	})
}
