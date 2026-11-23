package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
)

func TestSessionSnapshotThenReplayThroughQuery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	args := []string{"query", "--demo", "--tag", "Network", "--history-dir", dir}
	if _, err := invoke(t, args...); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only query created history: %v", err)
	}
	data, err := invoke(t, append(args, "--save")...)
	if err != nil {
		t.Fatal(err)
	}
	var r response
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if r.History == nil || r.History.Saved != 3 || r.History.Status != history.StatusCompleted || r.Summary.Total != 2 {
		t.Fatalf("expected full private capture and filtered query: %s", data)
	}
	id := r.History.ID
	for _, args := range [][]string{{"history", "--history-dir", dir}, {"history", "list", "--history-dir", dir}, {"history", "show", "--history-dir", dir, "--id", id}} {
		data, err = invoke(t, args...)
		if err != nil || !json.Valid(data) || !bytes.Contains(data, []byte(id)) || bytes.Contains(data, []byte("timeout")) {
			t.Fatalf("metadata %v: %s %v", args, data, err)
		}
	}
	data, err = invoke(t, "logs", "--session", id, "--history-dir", dir, "--tag", "Lifecycle", "--format", "json", "--adb", "/cannot-run-adb", "--max-bytes", "1024")
	if err != nil {
		t.Fatal(err)
	}
	var replay struct {
		response
		Records []wireEvent `json:"events"`
	}
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatal(err)
	}
	if len(data) > 1024 || replay.Source != "history" || replay.Scope != "synthetic" || replay.History.Source != "demo" || !replay.CompleteInput || replay.Read != 3 || len(replay.Records) != 1 || replay.Records[0].Message != "Started" || bytes.Contains(data, []byte(`"raw"`)) {
		t.Fatalf("incorrect filtered replay: %s", data)
	}
}

func TestFailedAndCancelledCapturesRemainIdentifiable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	args := []string{"query", "--file", "-", "--save", "--history-dir", dir}
	input := strings.NewReader(sample + strings.Repeat("f", 70000))
	err := Run(context.Background(), args, input, io.Discard, io.Discard, nil)
	if !errors.Is(err, logcat.ErrLineTooLong) {
		t.Fatal(err)
	}
	repo, err := historyRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	list, err := repo.List()
	if err != nil || len(list) != 1 || list[0].Status != history.StatusError || list[0].Saved != 3 {
		t.Fatalf("incomplete session %v (%v)", list, err)
	}
	data, err := invoke(t, "query", "--session", list[0].ID, "--history-dir", dir)
	if err != nil {
		t.Fatal(err)
	}
	var replay response
	if err := json.Unmarshal(data, &replay); err != nil || replay.CompleteInput || replay.Read != 3 {
		t.Fatalf("partial replay %s %v", data, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r, w := io.Pipe()
	defer w.Close()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, args, r, io.Discard, io.Discard, nil) }()
	// This write completes once the reader has opened its history session.
	if _, err := io.WriteString(w, sample); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	list, err = repo.List()
	if err != nil || len(list) != 2 {
		t.Fatalf("list after cancellation: %v %v", list, err)
	}
	found := false
	for _, m := range list {
		if m.Status == history.StatusInterrupted {
			found = true
		}
	}
	if !found {
		t.Fatal("canceled command recorded successful completion")
	}
}

func TestHistoryReplayRejectsMixedSources(t *testing.T) {
	for _, args := range [][]string{{"query", "--demo", "--session", "abc"}, {"logs", "--session", "abc", "--save"}, {"query", "--session", "abc", "--device", "SER"}, {"query", "--session", "", "--demo"}, {"tui", "--session", "abc", "--app", "app.example"}, {"dump", "--session", "abc", "--output", "never"}, {"history", "show"}, {"history", "unknown"}} {
		if _, err := invoke(t, args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestEmptyTargetListDistinguishesMissingTools(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "not-installed")
	args := []string{"targets", "--emulator", missing, "--xcrun", missing, "--adb", missing}
	data, err := invoke(t, args...)
	var inv devices.Inventory
	if err == nil || json.Unmarshal(data, &inv) != nil || len(inv.Issues) == 0 || len(inv.Targets) != 0 {
		t.Fatalf("expected structured discovery failure: %s %v", data, err)
	}
	adb := filepath.Join(dir, "adb")
	if err := os.WriteFile(adb, []byte("#!/bin/sh\necho 'List of devices attached'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	args[len(args)-1] = adb
	data, err = invoke(t, args...)
	if err != nil || json.Unmarshal(data, &inv) != nil || len(inv.Targets) != 0 {
		t.Fatalf("expected a valid empty inventory: %s %v", data, err)
	}
}

func TestTargetCommandsRespectExplicitTarget(t *testing.T) {
	dir := t.TempDir()
	adb := filepath.Join(dir, "fake-adb")
	script := `#!/bin/sh
case "$*" in
"devices -l") printf 'List of devices attached\nemulator-5554 device model:Pixel transport_id:7\nPHONE device model:Pixel\n' ;;
"-t 7 get-serialno") echo emulator-5554 ;;
"-s emulator-5554 emu avd name") printf 'Demo\nOK\n' ;;
"-t 7 shell getprop sys.boot_completed"|"-s PHONE shell getprop sys.boot_completed") echo 1 ;;
"-s PHONE shell input keyevent 224") exit 0 ;;
*) exit 42 ;;
esac
`
	if err := os.WriteFile(adb, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	emulator := filepath.Join(dir, "fake-emulator")
	if err := os.WriteFile(emulator, []byte("#!/bin/sh\n[ \"$1\" = '-list-avds' ] && echo Demo\n"), 0700); err != nil {
		t.Fatal(err)
	}
	flags := []string{"--adb", adb, "--emulator", emulator, "--xcrun", "/nonexistent-test-xcrun"}
	data, err := invoke(t, append([]string{"targets"}, flags...)...)
	if err != nil {
		t.Fatal(err)
	}
	var inv devices.Inventory
	if err := json.Unmarshal(data, &inv); err != nil || len(inv.Targets) != 2 {
		t.Fatalf("inventory %s %v", data, err)
	}
	for _, tc := range []struct{ command, id, serial string }{{"boot", "avd:Demo", "emulator-5554"}, {"wake", "android:PHONE", "PHONE"}} {
		data, err = invoke(t, append([]string{tc.command, "--target", tc.id}, flags...)...)
		var target devices.Target
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &target); err != nil || target.ID != tc.id || target.Serial != tc.serial || target.State != "ready" {
			t.Fatalf("%s reply: %s %v", tc.command, data, err)
		}
	}
	for _, args := range [][]string{{"wake", "--target", "android:MISSING"}, {"boot"}, {"wake", "--timeout", "0s", "--target", "android:PHONE"}, {"targets", "--timeout", "8h"}} {
		if _, err := invoke(t, append(args, flags...)...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestSavingPastHistoryLimitKeepsQuerying(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	var input strings.Builder
	line := "2026-11-18 12:04:11.001  8102  8120 I Noise: " + strings.Repeat("a", 60000) + "\n"
	for range 150 {
		input.WriteString(line)
	}
	input.WriteString("2026-11-18 12:04:11.002  8102  8120 E Match: final\n")
	var out bytes.Buffer
	err := Run(context.Background(), []string{"query", "--file", "-", "--history-dir", dir, "--save", "--tag", "Match"}, strings.NewReader(input.String()), &out, io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	var r response
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.TotalMatched != 1 || r.Read != 151 || !r.CompleteInput || r.History.Dropped == 0 || r.History.Saved+r.History.Dropped != 151 {
		t.Fatalf("capped save lost query data: %s", out.Bytes())
	}
	data, err := invoke(t, "query", "--session", r.History.ID, "--history-dir", dir, "--tag", "Match")
	if err != nil {
		t.Fatal(err)
	}
	var replay response
	if err := json.Unmarshal(data, &replay); err != nil || replay.CompleteInput || replay.TotalMatched != 0 || replay.Read != int(r.History.Saved) || replay.History.Dropped != r.History.Dropped {
		t.Fatalf("capped replay lost provenance: %s (%v)", data, err)
	}
}

func TestSaveFailsAtGlobalQuotaBeforeReadingInput(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	repo, err := historyRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	var active []*history.Writer
	defer func() {
		for _, w := range active {
			if err := w.Close(history.StatusInterrupted); err != nil {
				t.Error(err)
			}
		}
	}()
	for range history.DefaultLimits().MaxSessions {
		w, err := repo.Begin(history.Metadata{Source: "demo", Scope: "synthetic"})
		if errors.Is(err, history.ErrQuota) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		active = append(active, w)
	}
	if len(active) == 0 || len(active) >= history.DefaultLimits().MaxSessions {
		t.Fatal("expected to exhaust the byte quota before session count")
	}
	var out bytes.Buffer
	input := strings.NewReader(sample)
	err = Run(context.Background(), []string{"query", "--file", "-", "--save", "--history-dir", dir}, input, &out, io.Discard, nil)
	if !errors.Is(err, history.ErrQuota) || out.Len() != 0 || input.Len() != len(sample) {
		t.Fatalf("quota error should leave input untouched: %v", err)
	}
	list, err := repo.List()
	if err != nil || len(list) != len(active) {
		t.Fatalf("quota refusal left new session: %v %v", len(list), err)
	}
}
