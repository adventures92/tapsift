package adb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

func TestInventoryLimitRejectsPartialLists(t *testing.T) {
	t.Setenv("TAPSIFT_TEST_BLOCKS", strconv.Itoa(maxInventoryBytes/(64<<10)))
	client := fakeADB(t, `
case "$*" in
  'devices -l') printf 'List of devices attached\nusb-1 device\n' ;;
  '-s usb-1 shell pm list packages -U --user current') printf 'package:com.example.app uid:10100\n' ;;
  '-s usb-1 shell ps -A -o UID,PID,S') printf 'UID PID S\n10100 2 R\n' ;;
  *) exit 1 ;;
esac
printf 'private-fixture-diagnostic\n' >&2
dd if=/dev/zero bs=65536 count="$TAPSIFT_TEST_BLOCKS" 2>/dev/null
exec sleep 10
`)
	check := func(operation string, count int, err error) {
		t.Helper()
		if count != 0 || !errors.Is(err, errInventoryLimit) ||
			!strings.Contains(err.Error(), operation) || strings.Contains(err.Error(), "private-fixture") {
			t.Fatalf("%s returned %d entries with error %v", operation, count, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	devices, err := client.Devices(ctx)
	check("list devices", len(devices), err)
	packages, err := client.Packages(ctx, "usb-1")
	check("list packages", len(packages), err)
	uids, err := client.RunningUIDs(ctx, "usb-1")
	check("list running processes", len(uids), err)
}

func TestInventoryAcceptsExactByteLimit(t *testing.T) {
	t.Setenv("TAPSIFT_TEST_BLOCKS", strconv.Itoa(maxInventoryBytes/(64<<10)))
	client := fakeADB(t, `exec dd if=/dev/zero bs=65536 count="$TAPSIFT_TEST_BLOCKS" 2>/dev/null`)
	data, err := client.output(t.Context(), "list devices", "devices", "-l")
	if err != nil || len(data) != maxInventoryBytes {
		t.Fatalf("at-limit inventory returned %d bytes with error %v", len(data), err)
	}
}

func TestDevicesRetainUnavailableStates(t *testing.T) {
	client := fakeADB(t, `
test "$*" = 'devices -l'
cat <<'OUTPUT'
List of devices attached
usb-1 device usb:1 model:Pixel_9 device:tokay transport_id:12
emulator-5554 offline
usb-2 unauthorized usb:2 transport_id:914
? no permissions (missing udev rule)
OUTPUT
`)
	devices, err := client.Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 4 || devices[0].Serial != "usb-1" || devices[0].Model != "Pixel_9" || devices[0].TransportID != "12" ||
		devices[1].State != "offline" || devices[1].TransportID != "" ||
		devices[2].State != "unauthorized" || devices[2].TransportID != "914" || devices[3].State != "no permissions" {
		t.Fatalf("unavailable devices or metadata lost: %#v", devices)
	}
}

func TestInvalidTransportIDsAreRejected(t *testing.T) {
	for _, value := range []string{"", "0", "-12", "+4", "0x4", "4 ", "18446744073709551616"} {
		if _, err := New("adb").WithTransportID(value); err == nil {
			t.Errorf("accepted transport ID %q", value)
		}
	}
	client := fakeADB(t, `
printf 'List of devices attached\nemulator-5554 device transport_id:bad\n'
`)
	if _, err := client.Devices(t.Context()); err == nil {
		t.Fatal("malformed discovery transport ID was treated as an unbound device")
	}
}

func TestBoundClientNeverFallsBackToReusedSerial(t *testing.T) {
	client := fakeADB(t, `
case "$*" in
  'devices -l') printf 'List of devices attached\nemulator-5554 device transport_id:2\n' ;;
  '-t 1 shell pm list packages -U --user current') printf 'package:com.example.old uid:10124\n' ;;
  '-t 1 logcat -v threadtime -v year -d --uid=10124 *:V'|'-t 1 logcat -v threadtime -v year --uid=10124 *:V')
    printf 'adb: transport 1 not found\n' >&2
    exit 1
    ;;
  '-s emulator-5554 logcat '*)
    printf '2026-11-18 09:00:00.001  12  34 E Other: wrong device\n'
    ;;
  *) exit 99 ;;
esac
`)
	bound, err := client.WithTransportID("01")
	if err != nil || bound.Path != client.Path {
		t.Fatalf("bound client = %#v, %v", bound, err)
	}
	packages, err := bound.Packages(t.Context(), "emulator-5554")
	if err != nil || len(packages) != 1 || packages[0].UID == nil {
		t.Fatalf("bound package list = %#v, %v", packages, err)
	}
	attached, err := bound.Devices(t.Context())
	if err != nil || len(attached) != 1 || attached[0].TransportID != "2" {
		t.Fatalf("bound client's global discovery = %#v, %v", attached, err)
	}
	emit := func(logcat.Event) error {
		t.Error("capture read from a different transport after the serial was reused")
		return nil
	}
	for _, capture := range []func(context.Context, string, *uint32, func(logcat.Event) error) error{bound.Dump, bound.Stream} {
		if err := capture(t.Context(), "emulator-5554", packages[0].UID, emit); err == nil || !strings.Contains(err.Error(), "selected adb transport is unavailable") {
			t.Fatalf("capture error = %v", err)
		}
	}
}

func TestPackagesDistinguishZeroMissingAndAmbiguousUIDs(t *testing.T) {
	client := fakeADB(t, `
test "$*" = '-s usb-1 shell pm list packages -U --user current'
cat <<'OUTPUT'
package:android uid:0
package:com.example.zero uid:0
package:com.example.valid uid:10124
package:com.example.missing
package:com.example.ambiguous uid:10120,1010120
package:com.example.invalid uid:-1
package:com.example.duplicate uid:10121
package:com.example.duplicate uid:10122
OUTPUT
`)
	packages, err := client.Packages(context.Background(), "usb-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 7 || packages[0].Name != "android" || packages[6].Name != "com.example.zero" {
		t.Fatalf("invalid package list: %#v", packages)
	}
	for _, app := range packages {
		switch app.Name {
		case "android", "com.example.zero":
			if app.UID == nil || *app.UID != 0 {
				t.Fatalf("zero UID lost for %s", app.Name)
			}
		case "com.example.valid":
			if app.UID == nil || *app.UID != 10124 {
				t.Fatalf("valid UID lost for %s", app.Name)
			}
		default:
			if app.UID != nil {
				t.Fatalf("invalid or ambiguous UID accepted for %s", app.Name)
			}
		}
	}
}

func TestDumpScopesToZeroUIDAndKeepsContinuations(t *testing.T) {
	client := fakeADB(t, `
test "$*" = '-s usb-1 logcat -v threadtime -v year -d --uid=0 *:V'
printf '2026-11-18 09:00:00.001  12  34 E Test: first\n\tsecond\n'
`)
	var received []logcat.Event
	uid := uint32(0)
	err := client.Dump(context.Background(), "usb-1", &uid, func(event logcat.Event) error {
		received = append(received, event)
		return nil
	})
	if err != nil || len(received) != 1 || received[0].Message != "first\n\tsecond" {
		t.Fatalf("scoped dump returned %#v with %v", received, err)
	}
}

func TestDumpRejectsUnsupportedUID(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "stderr and exit", true: "legacy stdout and no exit status"}[legacy], func(t *testing.T) {
			diagnostic := `printf '%s\n' 'logcat: unrecognized option --uid=10124' >&2
exit 1`
			if legacy {
				diagnostic = `printf '%s\n' 'logcat: unrecognized option --uid=10124'`
			}
			client := fakeADB(t, `
test "$*" = '-s usb-1 logcat -v threadtime -v year -d --uid=10124 *:V'
`+diagnostic)
			uid := uint32(10124)
			err := client.Dump(context.Background(), "usb-1", &uid, func(logcat.Event) error {
				t.Error("diagnostic was emitted as a log event")
				return nil
			})
			if !errors.Is(err, ErrUIDUnsupported) {
				t.Fatalf("got %v, want UID support error", err)
			}
		})
	}
}

func TestDumpExplicitAllAndSanitizedErrors(t *testing.T) {
	client := fakeADB(t, `
test "$*" = '-s usb-1 logcat -v threadtime -v year -d *:V'
printf 'private diagnostic\n' >&2
exit 1
`)
	err := client.Dump(context.Background(), "usb-1", nil, func(logcat.Event) error { return nil })
	if err == nil || strings.Contains(err.Error(), "private diagnostic") || !strings.Contains(err.Error(), "exit status 1") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStreamDeliversFirstRecordAndCancels(t *testing.T) {
	client := fakeADB(t, `
test "$*" = '-s usb-1 logcat -v threadtime -v year --uid=1000 *:V'
printf '2026-11-18 09:00:00.001  12  34 D Test: ready\n'
exec sleep 30
`)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	uid := uint32(1000)
	var delivered bool
	err := client.Stream(ctx, "usb-1", &uid, func(event logcat.Event) error {
		delivered = event.Message == "ready"
		cancel()
		return nil
	})
	if !delivered || !errors.Is(err, context.Canceled) {
		t.Fatalf("stream did not emit the first record before EOF or did not stop: delivered %v, error %v", delivered, err)
	}
}

func TestStreamStopsOnCallbackError(t *testing.T) {
	client := fakeADB(t, `
printf '2026-11-18 09:00:00.001  12  34 D Test: ready\n'
exec sleep 30
`)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	stop := errors.New("callback stop")
	err := client.Stream(ctx, "usb-1", nil, func(logcat.Event) error { return stop })
	if !errors.Is(err, stop) {
		t.Fatalf("got %v, want callback error", err)
	}
}

func fakeADB(t *testing.T, script string) Client {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("test fixture uses a POSIX shell")
	}
	path := filepath.Join(t.TempDir(), "fake adb")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return New(path)
}
