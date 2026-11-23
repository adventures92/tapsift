package devices

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const iosID = "AAAAAAAA-1111-2222-3333-BBBBBBBBBBBB"

func testService(t *testing.T, adbBody, emulatorBody, xcrunBody string) (*Service, string) {
	t.Helper()
	fixture := t.TempDir()
	t.Setenv("TAPSIFT_DEVICE_FIXTURE", fixture)
	executable := func(name, body string) string {
		path := filepath.Join(fixture, name)
		if body == "" {
			return path
		}
		contents := "#!/bin/sh\nset -eu\nf=$TAPSIFT_DEVICE_FIXTURE\n" +
			"printf '%s\\n' \"$*\" >> \"$f/" + name + ".calls\"\n" + body
		if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	config := Config{
		ADBPath:      executable("adb", adbBody),
		EmulatorPath: executable("emulator", emulatorBody),
		XcrunPath:    executable("xcrun", xcrunBody),
		HostOS:       "darwin",
	}
	return New(config), fixture
}

func testCalls(t *testing.T, fixture, tool string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixture, tool+".calls"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func markFixture(t *testing.T, fixture, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(fixture, name), nil, 0o600); err != nil {
		t.Error(err)
	}
}

func stopFakeEmulator(t *testing.T, svc *Service, fixture, name string) {
	t.Helper()
	process := svc.currentLaunch(name)
	markFixture(t, fixture, "stop")
	if process != nil {
		select {
		case <-process.done:
		case <-time.After(time.Second):
			t.Error("fake emulator did not exit")
		}
	}
}

func TestSDKPathsPreferExplicitThenConfiguredSDK(t *testing.T) {
	sdk := t.TempDir()
	for _, relative := range []string{"platform-tools/adb", "emulator/emulator"} {
		path := filepath.Join(sdk, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ANDROID_HOME", sdk)
	svc := New(Config{HostOS: "darwin"})
	if svc.ADBPath() != filepath.Join(sdk, "platform-tools", "adb") || svc.config.EmulatorPath != filepath.Join(sdk, "emulator", "emulator") {
		t.Fatalf("SDK paths = %+v", svc.config)
	}
	explicit := filepath.Join(t.TempDir(), "explicit-adb")
	if got := New(Config{ADBPath: explicit}).ADBPath(); got != explicit {
		t.Fatalf("adb path = %q, want %q", got, explicit)
	}
}

func TestDiscoverMergesRunningAVDAndFiltersUnavailableSimulators(t *testing.T) {
	svc, _ := testService(t, `
case "$*" in
  'devices -l')
    printf 'List of devices attached\r\nemulator-5554 device model:Emulated_Phone transport_id:48\r\nUSB123 unauthorized model:Pixel_9 transport_id:50\r\n'
    ;;
  '-s emulator-5554 emu avd name') printf 'Pixel_API_35\r\nOK\r\n' ;;
  '-t 48 get-serialno') printf 'emulator-5554\r\n' ;;
  *) exit 99 ;;
esac
`, `
[ "$*" = '-list-avds' ]
printf 'Pixel_API_35\nPixel_API_36\n'
`, `
[ "$*" = 'simctl list devices available --json' ]
cat <<'JSON'
{
  "devices": {
    "com.apple.CoreSimulator.SimRuntime.iOS-26-4": [
      {"udid":"`+iosID+`","name":"iPhone 16","state":"Shutdown","isAvailable":true},
      {"udid":"AAAAAAAA-1111-2222-3333-CCCCCCCCCCCC","name":"Old iPhone","state":"Shutdown","isAvailable":false}
    ],
    "com.apple.CoreSimulator.SimRuntime.tvOS-26-4": [
      {"udid":"AAAAAAAA-1111-2222-3333-DDDDDDDDDDDD","name":"Apple TV","state":"Shutdown","isAvailable":true}
    ]
  }
}
JSON
`)
	got := svc.Discover(t.Context())
	want := []Target{
		{ID: "android:USB123", Kind: KindAndroidDevice, Name: "Pixel 9", Serial: "USB123", TransportID: "50", State: "unauthorized"},
		{ID: "avd:Pixel_API_35", Kind: KindAndroidAVD, Name: "Pixel_API_35", Serial: "emulator-5554", TransportID: "48", State: "device", CanBoot: true, CanWake: true},
		{ID: "avd:Pixel_API_36", Kind: KindAndroidAVD, Name: "Pixel_API_36", State: "stopped", CanBoot: true},
		{ID: "ios:" + iosID, Kind: KindIOSSimulator, Name: "iPhone 16", Runtime: "iOS 26.4", State: "shutdown", CanBoot: true},
	}
	if !slices.Equal(got.Targets, want) || len(got.Issues) != 0 {
		t.Fatalf("inventory = %+v, want targets %+v without issues", got, want)
	}
}

func TestDiscoveryPreservesAvailableSources(t *testing.T) {
	t.Run("Android without Xcode", func(t *testing.T) {
		svc, _ := testService(t, "printf 'List of devices attached\\nPHONE device\\n'", "", "")
		inventory := svc.Discover(t.Context())
		if len(inventory.Targets) != 1 || inventory.Targets[0].ID != "android:PHONE" {
			t.Fatalf("inventory = %+v", inventory)
		}
		if len(inventory.Issues) != 2 || inventory.Issues[0].Source != "emulator" || inventory.Issues[1].Source != "simulator" {
			t.Fatalf("issues = %+v", inventory.Issues)
		}
	})
	t.Run("iOS without SDK", func(t *testing.T) {
		svc, _ := testService(t, "", "", `
printf '%s' '{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-26-4":[{"udid":"`+iosID+`","name":"iPhone","state":"Booted"}]}}'
`)
		inventory := svc.Discover(t.Context())
		if len(inventory.Targets) != 1 || inventory.Targets[0].ID != "ios:"+iosID {
			t.Fatalf("inventory = %+v", inventory)
		}
		if len(inventory.Issues) != 2 || inventory.Issues[0].Source != "adb" || inventory.Issues[1].Source != "emulator" {
			t.Fatalf("issues = %+v", inventory.Issues)
		}
	})
}

func TestAndroidBootWaitsForSelectedAVDAndLaunchesOnce(t *testing.T) {
	svc, fixture := testService(t, `
case "$*" in
  'devices -l')
    printf 'List of devices attached\nemulator-5554 device transport_id:21\n'
    if [ -f "$f/launched" ]; then printf 'emulator-5556 device transport_id:22\n'; fi
    ;;
  '-s emulator-5554 emu avd name') printf 'Other_AVD\nOK\n' ;;
  '-s emulator-5556 emu avd name') printf 'Selected_AVD\nOK\n' ;;
  '-t 21 get-serialno') printf 'emulator-5554\n' ;;
  '-t 22 get-serialno') printf 'emulator-5556\n' ;;
  '-t 22 shell getprop sys.boot_completed')
    if [ -f "$f/ready" ]; then printf '1\n'; else printf '0\n'; fi
    : > "$f/readiness_checked"
    ;;
  *) exit 99 ;;
esac
`, `
case "$*" in
  '-list-avds') printf 'Other_AVD\nSelected_AVD\n' ;;
  '-avd Selected_AVD')
    : > "$f/launched"
    until [ -f "$f/stop" ]; do sleep 0.03; done
    ;;
  *) exit 99 ;;
esac
`, "")
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	t.Cleanup(func() { stopFakeEmulator(t, svc, fixture, "Selected_AVD") })

	type outcome struct {
		target Target
		err    error
	}
	results := make(chan outcome, 2)
	for range 2 {
		go func() {
			target, err := svc.Boot(ctx, "avd:Selected_AVD")
			results <- outcome{target, err}
		}()
	}
	waitForFixtureFile(t, ctx, filepath.Join(fixture, "readiness_checked"))
	select {
	case early := <-results:
		t.Fatalf("boot finished before Android reported it was ready: %+v", early)
	default:
	}
	if inventory := svc.Discover(ctx); !slices.ContainsFunc(inventory.Targets, func(target Target) bool {
		return target.ID == "avd:Selected_AVD" && target.State == "device"
	}) {
		t.Fatalf("discovery did not distinguish ADB transport state: %+v", inventory)
	}
	markFixture(t, fixture, "ready")
	for range 2 {
		got := <-results
		if got.err != nil || got.target.ID != "avd:Selected_AVD" || got.target.Serial != "emulator-5556" ||
			got.target.TransportID != "22" || got.target.State != "ready" {
			t.Fatalf("boot result = %+v", got)
		}
	}
	if got, err := svc.Boot(ctx, "avd:Selected_AVD"); err != nil || got.Serial != "emulator-5556" {
		t.Fatalf("repeat boot = %+v, %v", got, err)
	}
	if process := svc.currentLaunch("Selected_AVD"); process == nil || process.exitError() != nil {
		t.Fatal("the emulator stopped after readiness wait returned")
	}
	var launches int
	for _, call := range testCalls(t, fixture, "emulator") {
		if call == "-avd Selected_AVD" {
			launches++
		}
	}
	if launches != 1 {
		t.Fatalf("emulator launched %d times", launches)
	}
}

func waitForFixtureFile(t *testing.T, ctx context.Context, path string) {
	t.Helper()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s", filepath.Base(path))
		case <-ticker.C:
		}
	}
}

func TestCancelledAndroidBootLeavesStartedEmulatorRunning(t *testing.T) {
	svc, fixture := testService(t, `
[ "$*" = 'devices -l' ]
printf 'List of devices attached\n'
`, `
case "$*" in
  '-list-avds') printf 'Slow_AVD\n' ;;
  '-avd Slow_AVD')
    : > "$f/launched"
    until [ -f "$f/stop" ]; do sleep 0.03; done
    ;;
  *) exit 99 ;;
esac
`, "")
	t.Cleanup(func() { stopFakeEmulator(t, svc, fixture, "Slow_AVD") })
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := svc.Boot(ctx, "avd:Slow_AVD")
		result <- err
	}()
	waitForFixtureFile(t, ctx, filepath.Join(fixture, "launched"))
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled boot = %v", err)
	}
	process := svc.currentLaunch("Slow_AVD")
	if process == nil || process.exitError() != nil {
		t.Fatal("the emulator stopped when boot was canceled")
	}
	inventory := svc.Discover(t.Context())
	if len(inventory.Targets) != 1 || inventory.Targets[0].State != "booting" {
		t.Fatalf("discovery after cancellation = %+v", inventory)
	}
}

func TestAndroidBootDoesNotStartDuplicateForOfflineOrAmbiguousAVD(t *testing.T) {
	svc, fixture := testService(t, `
case "$*" in
  'devices -l')
    printf 'List of devices attached\nemulator-5554 offline\n'
    if [ -f "$f/duplicate" ]; then printf 'emulator-5556 device\n'; fi
    ;;
  '-s emulator-5554 emu avd name'|'-s emulator-5556 emu avd name') printf 'Selected_AVD\nOK\n' ;;
  *) exit 99 ;;
esac
`, `
[ "$*" = '-list-avds' ]
printf 'Selected_AVD\n'
`, "")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if target, err := svc.Boot(ctx, "avd:Selected_AVD"); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("offline boot = %+v, %v", target, err)
	}
	markFixture(t, fixture, "duplicate")
	if target, err := svc.Boot(t.Context(), "avd:Selected_AVD"); err == nil || !strings.Contains(err.Error(), "multiple running emulators") {
		t.Fatalf("ambiguous boot = %+v, %v", target, err)
	}
	if calls := testCalls(t, fixture, "emulator"); !slices.Equal(calls, []string{"-list-avds", "-list-avds"}) {
		t.Fatalf("emulator calls = %v", calls)
	}
}

func TestWakeUsesOnlyReadyExplicitAndroidTarget(t *testing.T) {
	svc, fixture := testService(t, `
case "$*" in
  'devices -l') printf 'List of devices attached\nPHONE device\nBOOTING device\nDENIED unauthorized\n' ;;
  '-s PHONE shell getprop sys.boot_completed') printf '1\n' ;;
  '-s BOOTING shell getprop sys.boot_completed') printf '0\n' ;;
  '-s PHONE shell input keyevent 224') ;;
  *) exit 99 ;;
esac
`, "", "")
	for _, id := range []string{"android:BOOTING", "android:DENIED", "android:MISSING", "ios:" + iosID, "android:-d", ""} {
		if target, err := svc.Wake(t.Context(), id); err == nil {
			t.Fatalf("wake %q = %+v, want error", id, target)
		}
	}
	target, err := svc.Wake(t.Context(), "android:PHONE")
	if err != nil || target.Serial != "PHONE" || target.State != "ready" {
		t.Fatalf("wake = %+v, %v", target, err)
	}
	var inputs []string
	for _, call := range testCalls(t, fixture, "adb") {
		if strings.Contains(call, " input ") {
			inputs = append(inputs, call)
		}
	}
	if !slices.Equal(inputs, []string{"-s PHONE shell input keyevent 224"}) {
		t.Fatalf("input calls = %v", inputs)
	}
}

func TestWakeDoesNotSendInputToAReusedSerial(t *testing.T) {
	svc, fixture := testService(t, `
case "$*" in
  'devices -l') printf 'List of devices attached\nemulator-5554 device transport_id:71\n' ;;
  '-t 71 shell getprop sys.boot_completed') printf '1\n' ;;
  '-t 71 shell input keyevent 224')
    printf 'adb: transport 71 not found\n' >&2
    exit 1
    ;;
  '-s emulator-5554 shell input keyevent 224') ;;
  *) exit 99 ;;
esac
`, "", "")
	if _, err := svc.Wake(t.Context(), "android:emulator-5554"); err == nil {
		t.Fatal("wake succeeded after the selected transport disconnected")
	}
	calls := testCalls(t, fixture, "adb")
	if !slices.Equal(calls, []string{"devices -l", "-t 71 shell getprop sys.boot_completed", "-t 71 shell input keyevent 224"}) {
		t.Fatalf("wake calls = %v", calls)
	}
	if _, err := svc.WakeOnTransport(t.Context(), "android:emulator-5554", "70"); err == nil || !strings.Contains(err.Error(), "selected Android connection changed") {
		t.Fatalf("wake on originally selected transport = %v", err)
	}
	calls = testCalls(t, fixture, "adb")
	if len(calls) != 4 || calls[3] != "devices -l" {
		t.Fatalf("stale selection issued device commands: %v", calls)
	}
}

func TestIOSBootUsesSelectedUDIDAndWaitsForReadiness(t *testing.T) {
	svc, fixture := testService(t, "", "", `
case "$*" in
  'simctl list devices available --json')
    if [ -f "$f/booted" ]; then state=Booted; else state=Shutdown; fi
    printf '{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-26-4":[{"udid":"`+iosID+`","name":"iPhone","state":"%s","isAvailable":true}]}}' "$state"
    ;;
  'simctl bootstatus `+iosID+` -b')
    : > "$f/booted"
    if [ -f "$f/wait" ]; then exec sleep 10; fi
    ;;
  *) exit 99 ;;
esac
`)
	for range 2 {
		target, err := svc.Boot(t.Context(), "ios:"+iosID)
		if err != nil || target.Kind != KindIOSSimulator || target.State != "ready" || target.Serial != "" {
			t.Fatalf("simulator boot = %+v, %v", target, err)
		}
	}
	markFixture(t, fixture, "wait")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if target, err := svc.Boot(ctx, "ios:"+iosID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("simulator wait = %+v, %v", target, err)
	}
	calls := testCalls(t, fixture, "xcrun")
	if len(calls) != 6 || calls[5] != "simctl bootstatus "+iosID+" -b" {
		t.Fatalf("simctl calls = %v", calls)
	}
}
