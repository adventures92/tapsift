package adb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const actionFixtureApp = "com.example.app"

func TestVerifyAppDevice(t *testing.T) {
	const selected = "emulator-5554"
	const avd = "Pixel_API_35"
	const pinned = "-t 42 get-serialno\n"
	const console = "-s emulator-5554 emu avd name\n"
	for _, test := range []struct {
		name, serial, expectedAVD, firstSerial, nextSerial, consoleOutput, calls string
		fail                                                                     bool
	}{
		{name: "phone", serial: "phone", firstSerial: "phone\r\n", calls: pinned},
		{name: "reused physical transport", serial: "phone", firstSerial: "fixture-secret\n", calls: pinned, fail: true},
		{name: "spaced serial output", serial: "phone", firstSerial: "phone \n", calls: pinned, fail: true},
		{name: "named AVD", serial: selected, expectedAVD: avd, firstSerial: selected, nextSerial: selected, consoleOutput: avd + "\r\nOK\r\n", calls: pinned + console + pinned},
		{name: "named AVD without OK", serial: selected, expectedAVD: avd, firstSerial: selected, nextSerial: selected, consoleOutput: avd + "\n", calls: pinned + console + pinned},
		{name: "unidentified emulator", serial: selected, fail: true},
		{name: "different serial", serial: selected, expectedAVD: avd, firstSerial: "emulator-5556", calls: pinned, fail: true},
		{name: "recycled AVD alias", serial: selected, expectedAVD: avd, firstSerial: selected, consoleOutput: "fixture-secret\nOK\n", calls: pinned + console, fail: true},
		{name: "console failure status", serial: selected, expectedAVD: avd, firstSerial: selected, consoleOutput: avd + "\nKO: fixture-secret\n", calls: pinned + console, fail: true},
		{name: "oversized console output", serial: selected, expectedAVD: avd, firstSerial: selected, consoleOutput: avd + "\n" + strings.Repeat("x", 4096), calls: pinned + console, fail: true},
		{name: "transport changed during lookup", serial: selected, expectedAVD: avd, firstSerial: selected, nextSerial: "fixture-secret", consoleOutput: avd, calls: pinned + console + pinned, fail: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := filepath.Join(t.TempDir(), "calls")
			t.Setenv("TAPSIFT_FIXTURE_CALLS", calls)
			t.Setenv("TAPSIFT_FIXTURE_FIRST_SERIAL", test.firstSerial)
			t.Setenv("TAPSIFT_FIXTURE_NEXT_SERIAL", test.nextSerial)
			t.Setenv("TAPSIFT_FIXTURE_CONSOLE", test.consoleOutput)
			client := fakeADB(t, `
case "$*" in
  '-t 42 get-serialno')
    if [ -e "$TAPSIFT_FIXTURE_CALLS" ]; then output="$TAPSIFT_FIXTURE_NEXT_SERIAL"
    else output="$TAPSIFT_FIXTURE_FIRST_SERIAL"; fi ;;
  '-s emulator-5554 emu avd name') output="$TAPSIFT_FIXTURE_CONSOLE" ;;
  *) exit 1 ;;
esac
printf '%s\n' "$*" >> "$TAPSIFT_FIXTURE_CALLS"
printf '%s' "$output"
`)
			client, err := client.WithTransportID("42")
			if err != nil {
				t.Fatal(err)
			}
			err = client.VerifyAppDevice(t.Context(), test.serial, test.expectedAVD)
			if (err != nil) != test.fail || err != nil && strings.Contains(err.Error(), "fixture-secret") {
				t.Fatalf("error = %v, want failure = %t", err, test.fail)
			}
			got, err := os.ReadFile(calls)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if string(got) != test.calls {
				t.Fatalf("calls = %q, want %q", got, test.calls)
			}
		})
	}
}

func TestAppActionsUsePinnedTransportAndUser(t *testing.T) {
	for _, test := range []struct {
		name string
		uid  uint32
		user string
		run  func(Client, uint32) error
		want [][]string
	}{
		{"start", 10123, "0", func(c Client, uid uint32) error {
			return c.StartApp(t.Context(), "fixture", actionFixtureApp, uid)
		}, [][]string{resolveArgs("0"), launchArgs("0", actionFixtureApp+"/.MainActivity")}},
		{"restart", 1010123, "10", func(c Client, uid uint32) error {
			return c.RestartApp(t.Context(), "fixture", actionFixtureApp, uid)
		}, [][]string{resolveArgs("10"), {"am", "force-stop", "--user", "10", actionFixtureApp}, launchArgs("10", actionFixtureApp+"/.MainActivity")}},
		{"stop without a launcher", 1010123, "10", func(c Client, uid uint32) error {
			return c.StopApp(t.Context(), "fixture", actionFixtureApp, uid)
		}, [][]string{{"am", "force-stop", "--user", "10", actionFixtureApp}}},
		{"clear and restart", 1010123, "10", func(c Client, uid uint32) error {
			return c.ClearAndRestartApp(t.Context(), "fixture", actionFixtureApp, uid)
		}, [][]string{resolveArgs("10"), {"pm", "clear", "--user", "10", actionFixtureApp}, launchArgs("10", actionFixtureApp+"/.MainActivity")}},
		{"grant", 1010123, "10", func(c Client, uid uint32) error {
			return c.GrantPermission(t.Context(), "fixture", actionFixtureApp, "android.permission.CAMERA", uid)
		}, [][]string{{"pm", "grant", "--user", "10", actionFixtureApp, "android.permission.CAMERA"}}},
		{"revoke", 1010123, "10", func(c Client, uid uint32) error {
			return c.RevokePermission(t.Context(), "fixture", actionFixtureApp, "android.permission.RECORD_AUDIO", uid)
		}, [][]string{{"pm", "revoke", "--user", "10", actionFixtureApp, "android.permission.RECORD_AUDIO"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, calls := appActionFixture(t, test.uid)
			if err := test.run(c, test.uid); err != nil {
				t.Fatal(err)
			}
			checkAppActionCalls(t, calls, append([][]string{verifyArgs(test.user)}, test.want...)...)
		})
	}
}

func TestAppActionRefusesUnverifiedTarget(t *testing.T) {
	for _, test := range []struct {
		name, output string
	}{
		{"changed UID", "package:com.example.app uid:10124"},
		{"ambiguous UID", "package:com.example.app uid:10123\npackage:com.example.app uid:10123"},
		{"similar package only", "package:com.example.app.other uid:10123"},
		{"runtime diagnostic", "package:com.example.app uid:10123\nError: fixture secret"},
	} {
		t.Run(test.name, func(t *testing.T) {
			const uid = 10123
			c, calls := appActionFixture(t, uid)
			t.Setenv("TAPSIFT_FIXTURE_PACKAGES", test.output)
			if err := c.ClearAndRestartApp(t.Context(), "fixture", actionFixtureApp, uid); err == nil || strings.Contains(err.Error(), "fixture secret") {
				t.Fatalf("error = %v", err)
			}
			checkAppActionCalls(t, calls, verifyArgs("0"))
		})
	}
	t.Run("no transport or invalid arguments", func(t *testing.T) {
		c, calls := appActionFixture(t, 10123)
		if err := New(c.Path).RestartApp(t.Context(), "fixture", actionFixtureApp, 10123); err == nil {
			t.Fatal("restart accepted unverified transport")
		}
		if err := c.ClearAndRestartApp(t.Context(), "fixture", actionFixtureApp+";invalid", 10123); err == nil {
			t.Fatal("clear accepted invalid package")
		}
		if err := c.GrantPermission(t.Context(), "fixture", actionFixtureApp, "android.permission.MANAGE_EXTERNAL_STORAGE", 10123); err == nil {
			t.Fatal("grant accepted unsupported permission")
		}
		if err := c.RevokePermission(t.Context(), "fixture", actionFixtureApp, "--all-permissions", 10123); err == nil {
			t.Fatal("revoke accepted a broad permission option")
		}
		if _, err := c.PermissionState(t.Context(), "fixture", actionFixtureApp, "android.permission.CAMERA;invalid", 10123); err == nil {
			t.Fatal("permission query accepted unsupported input")
		}
		checkAppActionCalls(t, calls)
	})
}

func TestAppActionRequiresPackageOwnedLauncherBeforeMutation(t *testing.T) {
	for name, output := range map[string]string{
		"no launcher":      "No activity found",
		"wrong package":    "android/com.android.internal.app.ResolverActivity",
		"trailing command": actionFixtureApp + "/.MainActivity;invalid",
		"two launchers":    actionFixtureApp + "/.MainActivity\n" + actionFixtureApp + "/.OtherActivity",
	} {
		t.Run(name, func(t *testing.T) {
			c, calls := appActionFixture(t, 10123)
			t.Setenv("TAPSIFT_FIXTURE_RESOLVE", output)
			if err := c.RestartApp(t.Context(), "fixture", actionFixtureApp, 10123); err == nil {
				t.Fatal("restart accepted invalid launcher")
			}
			if err := c.ClearAndRestartApp(t.Context(), "fixture", actionFixtureApp, 10123); err == nil {
				t.Fatal("clear accepted invalid launcher")
			}
			checkAppActionCalls(t, calls, verifyArgs("0"), resolveArgs("0"), verifyArgs("0"), resolveArgs("0"))
		})
	}
}

func TestAppActionPreservesInnerClassSyntax(t *testing.T) {
	c, calls := appActionFixture(t, 10123)
	component := actionFixtureApp + "/com.example.app.Outer$Inner"
	t.Setenv("TAPSIFT_FIXTURE_RESOLVE", component)
	if err := c.StartApp(t.Context(), "fixture", actionFixtureApp, 10123); err != nil {
		t.Fatal(err)
	}
	checkAppActionCalls(t, calls, verifyArgs("0"), resolveArgs("0"), launchArgs("0", "'"+component+"'"))
}

func TestAppActionDetectsSemanticFailureAndPartialClear(t *testing.T) {
	t.Run("clear rejected", func(t *testing.T) {
		c, calls := appActionFixture(t, 10123)
		t.Setenv("TAPSIFT_FIXTURE_CLEAR", "Failed")
		if err := c.ClearAndRestartApp(t.Context(), "fixture", actionFixtureApp, 10123); err == nil || !strings.Contains(err.Error(), "clear app data") {
			t.Fatalf("error = %v", err)
		}
		checkAppActionCalls(t, calls, verifyArgs("0"), resolveArgs("0"), []string{"pm", "clear", "--user", "0", actionFixtureApp})
	})
	t.Run("clear succeeded then start failed despite zero exit", func(t *testing.T) {
		c, calls := appActionFixture(t, 10123)
		t.Setenv("TAPSIFT_FIXTURE_START_ERROR", "Error type 3\nActivity class contains fixture secret and does not exist.")
		if err := c.ClearAndRestartApp(t.Context(), "fixture", actionFixtureApp, 10123); err == nil ||
			!strings.Contains(err.Error(), "app data was cleared") || strings.Contains(err.Error(), "fixture secret") {
			t.Fatalf("error = %v", err)
		}
		checkAppActionCalls(t, calls, verifyArgs("0"), resolveArgs("0"), []string{"pm", "clear", "--user", "0", actionFixtureApp}, launchArgs("0", actionFixtureApp+"/.MainActivity"))
	})
	t.Run("permission rejected", func(t *testing.T) {
		c, calls := appActionFixture(t, 10123)
		t.Setenv("TAPSIFT_FIXTURE_GRANT_ERROR", "SecurityException: fixture secret")
		perm := "android.permission.CAMERA"
		if err := c.GrantPermission(t.Context(), "fixture", actionFixtureApp, perm, 10123); err == nil || strings.Contains(err.Error(), "fixture secret") {
			t.Fatalf("error = %v", err)
		}
		checkAppActionCalls(t, calls, verifyArgs("0"), []string{"pm", "grant", "--user", "0", actionFixtureApp, perm})
	})
}

func TestCancelAppActionDuringLauncherResolution(t *testing.T) {
	c, calls := appActionFixture(t, 10123)
	t.Setenv("TAPSIFT_FIXTURE_BLOCK_RESOLVE", "1")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- c.ClearAndRestartApp(ctx, "fixture", actionFixtureApp, 10123) }()
	for {
		data, _ := os.ReadFile(calls)
		if strings.Count(string(data), "\n") == 2 {
			cancel()
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("launcher resolution did not start")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want canceled", err)
	}
	checkAppActionCalls(t, calls, verifyArgs("0"), resolveArgs("0"))
}

func TestPermissionStateUsesOnlyTheSelectedPackageAndUser(t *testing.T) {
	const perm = "android.permission.CAMERA"
	const prefix = `Packages:
  Package [com.example.app] (abcdef):
    install permissions:
      android.permission.CAMERA: granted=true
    User 0: installed=true
      runtime permissions:
        android.permission.CAMERA: granted=true
    User 10: ceDataInode=123 installed=true stopped=false
      runtime permissions:
        android.permission.RECORD_AUDIO: granted=true
`
	const row = "        android.permission.CAMERA: granted=false, flags=[ USER_SET ]\n"
	const hidden = `Hidden system packages:
  Package [com.example.app] (bcdefa):
    User 10: installed=true
      runtime permissions:
        android.permission.CAMERA: granted=true
`
	for _, test := range []struct {
		name, output, want string
	}{
		{"selected user denied", prefix + row + hidden, "denied"},
		{"fresh report granted", strings.ReplaceAll(prefix+strings.Replace(row, "false", "true", 1), "\n", "\r\n"), "granted"},
		{"no explicit state", prefix + hidden, ""},
		{"uninstalled for selected user", strings.Replace(prefix+row, "ceDataInode=123 installed=true", "ceDataInode=123 installed=false", 1), ""},
		{"wrong package", strings.Replace(prefix+row, "[com.example.app]", "[com.example.app.other]", 1), ""},
		{"duplicate permission", prefix + row + row, ""},
		{"malformed permission", prefix + strings.Replace(row, "false", "unknown", 1), ""},
		{"truncated flags", prefix + strings.Replace(row, " ]", "", 1), ""},
		{"service timeout", prefix + row + "*** SERVICE 'package' DUMP TIMEOUT (10000ms) EXPIRED ***\n", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, calls := appActionFixture(t, 1010123)
			t.Setenv("TAPSIFT_FIXTURE_PERMISSION_DUMP", test.output)
			state, err := c.PermissionState(t.Context(), "fixture", actionFixtureApp, perm, 1010123)
			if state != test.want || (err != nil) != (test.want == "") {
				t.Fatalf("state = %q, error = %v, want state %q", state, err, test.want)
			}
			checkAppActionCalls(t, calls, verifyArgs("10"), []string{"dumpsys", "package", actionFixtureApp})
		})
	}
}

func TestPermissionStateRejectsUnverifiedReports(t *testing.T) {
	const uid = 10123
	const perm = "android.permission.CAMERA"
	const valid = `Packages:
  Package [com.example.app] (abcdef):
    User 0: installed=true
      runtime permissions:
        android.permission.CAMERA: granted=true
`
	for _, test := range []struct {
		name, behavior string
	}{
		{"nonzero exit", "fail"},
		{"diagnostic with zero exit", "warn"},
		{"oversized report", "large"},
		{"deadline", "block"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, calls := appActionFixture(t, uid)
			t.Setenv("TAPSIFT_FIXTURE_PERMISSION_BEHAVIOR", test.behavior)
			t.Setenv("TAPSIFT_FIXTURE_PERMISSION_DUMP", valid)
			ctx := t.Context()
			if test.behavior == "block" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
				defer cancel()
			}
			state, err := c.PermissionState(ctx, "fixture", actionFixtureApp, perm, uid)
			if state != "" || err == nil || strings.Contains(err.Error(), "fixture secret") {
				t.Fatalf("state = %q, error = %v", state, err)
			}
			if test.behavior == "block" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("permission query did not preserve the deadline: %v", err)
			}
			checkAppActionCalls(t, calls, verifyArgs("0"), []string{"dumpsys", "package", actionFixtureApp})
		})
	}
}

func verifyArgs(user string) []string {
	return []string{"pm", "list", "packages", "--user", user, "-U", actionFixtureApp}
}

func resolveArgs(user string) []string {
	return []string{"cmd", "package", "resolve-activity", "--brief", "--user", user,
		"-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", "-p", actionFixtureApp}
}

func launchArgs(user, component string) []string {
	return []string{"am", "start", "--user", user, "-n", component}
}

func appActionFixture(t *testing.T, uid uint32) (Client, string) {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("TAPSIFT_FIXTURE_CALLS", calls)
	t.Setenv("TAPSIFT_FIXTURE_PACKAGES", "package:"+actionFixtureApp+" uid:"+strconv.FormatUint(uint64(uid), 10))
	t.Setenv("TAPSIFT_FIXTURE_RESOLVE", "priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=true\r\n"+actionFixtureApp+"/.MainActivity")
	t.Setenv("TAPSIFT_FIXTURE_CLEAR", "Success")
	t.Setenv("TAPSIFT_FIXTURE_START_ERROR", "")
	t.Setenv("TAPSIFT_FIXTURE_GRANT_ERROR", "")
	t.Setenv("TAPSIFT_FIXTURE_BLOCK_RESOLVE", "")
	t.Setenv("TAPSIFT_FIXTURE_PERMISSION_DUMP", "")
	t.Setenv("TAPSIFT_FIXTURE_PERMISSION_BEHAVIOR", "")
	c := fakeADB(t, `
{ printf '%s\t' "$@"; printf '\n'; } >> "$TAPSIFT_FIXTURE_CALLS"
test "$1:$2:$3" = '-t:42:shell'
case "$4:$5" in
  pm:list) printf '%s\n' "$TAPSIFT_FIXTURE_PACKAGES" ;;
  cmd:package)
    if [ "$TAPSIFT_FIXTURE_BLOCK_RESOLVE" = '1' ]; then exec sleep 60; fi
    printf '%s\n' "$TAPSIFT_FIXTURE_RESOLVE" ;;
  am:start)
    printf 'Starting: Intent { cmp=%s }\n' "$9"
    if [ -n "$TAPSIFT_FIXTURE_START_ERROR" ]; then printf '%s\n' "$TAPSIFT_FIXTURE_START_ERROR" >&2; fi ;;
  am:force-stop) ;;
  pm:clear) printf '%s\n' "$TAPSIFT_FIXTURE_CLEAR" ;;
  pm:grant)
    if [ -n "$TAPSIFT_FIXTURE_GRANT_ERROR" ]; then printf '%s\n' "$TAPSIFT_FIXTURE_GRANT_ERROR" >&2; fi ;;
  pm:revoke) ;;
  dumpsys:package)
    printf '%s' "$TAPSIFT_FIXTURE_PERMISSION_DUMP"
    case "$TAPSIFT_FIXTURE_PERMISSION_BEHAVIOR" in
      fail) printf 'fixture secret\n' >&2; exit 19 ;;
      warn) printf 'fixture secret\n' >&2 ;;
      large) head -c 270000 /dev/zero ;;
      block) exec sleep 60 ;;
    esac ;;
  *) exit 1 ;;
esac
`)
	c, err := c.WithTransportID("42")
	if err != nil {
		t.Fatal(err)
	}
	return c, calls
}

func checkAppActionCalls(t *testing.T, path string, want ...[]string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var got []string
	for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line != "" {
			got = append(got, strings.TrimSuffix(line, "\t"))
		}
	}
	var expected []string
	for _, args := range want {
		expected = append(expected, strings.Join(append([]string{"-t", "42", "shell"}, args...), "\t"))
	}
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("calls = %q, want %q", got, expected)
	}
}
