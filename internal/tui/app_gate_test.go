package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/adventures92/tapsift/internal/adb"
)

func TestAppMutationGateWaitsForCanceledWorkerAcrossTabs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ADB fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	tool, started, release := filepath.Join(dir, "fake-adb"), filepath.Join(dir, "started"), filepath.Join(dir, "release")
	t.Setenv("TAPSIFT_GATE_FIXTURE_STARTED", started)
	t.Setenv("TAPSIFT_GATE_FIXTURE_RELEASE", release)
	w := fixtureTabs(t)
	t.Cleanup(func() {
		if err := os.WriteFile(release, nil, 0o600); err != nil {
			t.Error(err)
		}
	})
	w.appendTab(w.options)
	first, second := w.tabs[0].model, w.tabs[1].model
	if first.appMutationGate == nil || first.appMutationGate != second.appMutationGate {
		t.Fatal("workspace tabs do not share an app mutation gate")
	}
	const packageName = "dev.tapsift.fixture"
	uid := uint32(10123)
	for _, m := range []*model{first, second} {
		m.activeTargetID = "android:fixture"
		m.device = adb.Device{Serial: "fixture", State: "device", TransportID: "7"}
		m.app = adb.Package{Name: packageName, UID: &uid}
	}
	first.options.Demo = false
	// The fake ADB child retains stdout after CommandContext kills the parent.
	// Release it explicitly so the worker stays inside Wait until the test checks the gate.
	script := `#!/bin/sh
set -eu
case "$*" in
  '-t 7 get-serialno') printf 'fixture\n' ;;
  '-t 7 shell pm list packages --user 0 -U dev.tapsift.fixture') printf 'package:dev.tapsift.fixture uid:10123\n' ;;
  '-t 7 shell am force-stop --user 0 dev.tapsift.fixture')
    (
      attempts=0
      while [ ! -e "$TAPSIFT_GATE_FIXTURE_RELEASE" ] && [ "$attempts" -lt 100 ]; do
        sleep 0.05
        attempts=$((attempts + 1))
      done
    ) &
    : > "$TAPSIFT_GATE_FIXTURE_STARTED"
    wait ;;
  *) exit 17 ;;
esac
`
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	client, err := adb.New(tool).WithTransportID("7")
	if err != nil {
		t.Fatal(err)
	}
	first.client = client
	stop := first.runAppOperation(appStop, "")
	if stop == nil {
		t.Fatal("first tab did not start Stop")
	}
	waitForAppGateFixture(t, started)
	first.cancelAppOperation()
	request := second.appOpRequest
	if cmd := second.runAppOperation(appStart, ""); cmd != nil || second.appOpBusy || second.appOpRequest != request {
		t.Fatal("second tab scheduled a mutation while the canceled worker was still finishing")
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := first.finishAppOperations(); err != nil {
		t.Fatal(err)
	}
	if stopped := stop().(appOperationFinished); !errors.Is(stopped.err, context.Canceled) {
		t.Fatalf("first app operation did not confirm cancellation: %v", stopped.err)
	}
	if second.appOpRequest != request || second.appOpBusy {
		t.Fatal("blocked mutation started automatically after the previous worker finished")
	}
	retry := second.runAppOperation(appStart, "")
	if retry == nil {
		t.Fatal("app gate did not release after the canceled worker finished")
	}
	if result := retry().(appOperationFinished); result.err != nil || !result.binding.demo || result.binding.app != packageName {
		t.Fatalf("explicit retry did not reach the second tab's selected demo package: %v", result.err)
	}
}

func waitForAppGateFixture(t *testing.T, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("fake app mutation did not reach force-stop")
		case <-ticker.C:
		}
	}
}
