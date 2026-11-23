package adb

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type AppPermission struct {
	ID    string
	Label string
}

// AppPermissions returns the supported individual Android runtime grants.
func AppPermissions() []AppPermission {
	return []AppPermission{
		{"android.permission.CAMERA", "Camera"},
		{"android.permission.RECORD_AUDIO", "Microphone"},
		{"android.permission.ACCESS_COARSE_LOCATION", "Approximate location"},
		{"android.permission.ACCESS_FINE_LOCATION", "Precise location"},
		{"android.permission.POST_NOTIFICATIONS", "Notifications"},
		{"android.permission.READ_CONTACTS", "Read contacts"},
	}
}

var (
	launcherClassName = regexp.MustCompile(`^\.?[A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)*$`)
	launcherSummary   = regexp.MustCompile(`^priority=-?\d+ preferredOrder=-?\d+ match=0x[0-9a-fA-F]+ specificIndex=-?\d+ isDefault=(true|false)$`)
	appEmulatorSerial = regexp.MustCompile(`^emulator-[0-9]+$`)
)

// VerifyAppDevice checks the selected identity before an app action. The
// emulator console is addressed by serial, so check the transport both before
// and after the read-only console query. App actions stay transport-scoped.
func (c Client) VerifyAppDevice(ctx context.Context, serial, expectedAVD string) error {
	if err := validateSerial(serial); err != nil {
		return err
	}
	if c.transportID == "" {
		return errors.New("app controls require a verified adb transport; refresh targets")
	}
	emulator := appEmulatorSerial.MatchString(serial)
	if emulator && expectedAVD == "" {
		return errors.New("app controls require an identified Android emulator; refresh targets")
	}
	if expectedAVD != "" && (!emulator || expectedAVD == "." || expectedAVD == ".." ||
		strings.HasPrefix(expectedAVD, "-") || strings.ContainsAny(expectedAVD, "/\\") ||
		strings.ContainsFunc(expectedAVD, unicode.IsControl)) {
		return errors.New("invalid selected Android emulator identity; refresh targets")
	}
	if err := c.verifyAppSerial(ctx, serial); err != nil || expectedAVD == "" {
		return err
	}
	output, err := New(c.Path).runAppADB(ctx, "verify selected AVD", "-s", serial, "emu", "avd", "name")
	if err != nil {
		return err
	}
	name, status, hasStatus := strings.Cut(strings.TrimRight(output, "\r\n"), "\n")
	name = strings.TrimSuffix(name, "\r")
	if name != expectedAVD || name == "KO" || strings.HasPrefix(name, "KO:") ||
		(hasStatus && status != "OK") || (!hasStatus && name == "OK") {
		return errors.New("selected emulator no longer matches its AVD; refresh targets")
	}
	return c.verifyAppSerial(ctx, serial)
}

func (c Client) verifyAppSerial(ctx context.Context, serial string) error {
	output, err := c.runAppADB(ctx, "verify selected device", "-t", c.transportID, "get-serialno")
	if err != nil {
		return err
	}
	if strings.TrimRight(output, "\r\n") != serial {
		return errors.New("selected Android transport no longer matches its serial; refresh targets")
	}
	return nil
}

func (c Client) verifyAppActionTarget(ctx context.Context, serial, pkg string, uid uint32) (string, error) {
	if err := validateSerial(serial); err != nil {
		return "", err
	}
	if c.transportID == "" {
		return "", errors.New("app controls require a verified adb transport; refresh targets")
	}
	if !packageName.MatchString(pkg) {
		return "", errors.New("valid Android package name is required")
	}
	if uid > math.MaxInt32 {
		return "", errors.New("Android UID is out of range")
	}
	// Android encodes the user ID in the UID. Pin the user from the selected
	// app rather than letting each command resolve the current foreground user.
	const perUserRange = 100000
	user := strconv.FormatUint(uint64(uid/perUserRange), 10)
	output, err := c.runAppAction(ctx, "verify app UID", "pm", "list", "packages", "--user", user, "-U", pkg)
	if err != nil {
		return "", err
	}
	wantUID := "uid:" + strconv.FormatUint(uint64(uid), 10)
	var found bool
	for line := range strings.SplitSeq(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name, packageLine := strings.CutPrefix(fields[0], "package:")
		if !packageLine || !packageName.MatchString(name) || len(fields) != 2 || !strings.HasPrefix(fields[1], "uid:") {
			return "", errors.New("Android returned unexpected package information; reselect the app")
		}
		if name != pkg {
			continue
		}
		if found || fields[1] != wantUID {
			return "", errors.New("selected app UID has changed or is ambiguous; reselect the app")
		}
		found = true
	}
	if !found {
		return "", errors.New("selected app UID could not be verified; reselect the app")
	}
	return user, nil
}

func (c Client) StartApp(ctx context.Context, serial, pkg string, uid uint32) error {
	user, err := c.verifyAppActionTarget(ctx, serial, pkg, uid)
	if err != nil {
		return err
	}
	component, err := c.resolveLauncher(ctx, user, pkg)
	if err != nil {
		return err
	}
	return c.startActivity(ctx, user, component)
}

func (c Client) RestartApp(ctx context.Context, serial, pkg string, uid uint32) error {
	user, err := c.verifyAppActionTarget(ctx, serial, pkg, uid)
	if err != nil {
		return err
	}
	component, err := c.resolveLauncher(ctx, user, pkg)
	if err != nil {
		return err
	}
	if err := c.stopApp(ctx, user, pkg); err != nil {
		return err
	}
	if err := c.startActivity(ctx, user, component); err != nil {
		return fmt.Errorf("app was stopped, but could not restart: %w", err)
	}
	return nil
}

// StopApp force-stops the selected package for the Android user encoded in uid.
func (c Client) StopApp(ctx context.Context, serial, pkg string, uid uint32) error {
	user, err := c.verifyAppActionTarget(ctx, serial, pkg, uid)
	if err != nil {
		return err
	}
	return c.stopApp(ctx, user, pkg)
}

func (c Client) stopApp(ctx context.Context, user, pkg string) error {
	output, err := c.runAppAction(ctx, "stop app", "am", "force-stop", "--user", user, pkg)
	if err != nil {
		return err
	}
	if output != "" {
		return errors.New("stop app: Android did not confirm the stop")
	}
	return nil
}

// ClearAndRestartApp permanently clears the selected package's data for the
// Android user encoded in uid. The caller must obtain confirmation first.
func (c Client) ClearAndRestartApp(ctx context.Context, serial, pkg string, uid uint32) error {
	user, err := c.verifyAppActionTarget(ctx, serial, pkg, uid)
	if err != nil {
		return err
	}
	component, err := c.resolveLauncher(ctx, user, pkg)
	if err != nil {
		return err
	}
	output, err := c.runAppAction(ctx, "clear app data", "pm", "clear", "--user", user, pkg)
	if err != nil {
		return err
	}
	if output != "Success" {
		return errors.New("clear app data: Android did not confirm that data was cleared")
	}
	if err := c.startActivity(ctx, user, component); err != nil {
		return fmt.Errorf("app data was cleared, but the app could not start: %w", err)
	}
	return nil
}

func (c Client) GrantPermission(ctx context.Context, serial, pkg, permission string, uid uint32) error {
	return c.changePermission(ctx, serial, pkg, permission, uid, "grant")
}

func (c Client) RevokePermission(ctx context.Context, serial, pkg, permission string, uid uint32) error {
	return c.changePermission(ctx, serial, pkg, permission, uid, "revoke")
}

func isAppPermission(permission string) bool {
	for _, allowed := range AppPermissions() {
		if permission == allowed.ID {
			return true
		}
	}
	return false
}

func (c Client) changePermission(ctx context.Context, serial, pkg, permission string, uid uint32, verb string) error {
	if !isAppPermission(permission) {
		return errors.New("choose a supported Android runtime permission")
	}
	user, err := c.verifyAppActionTarget(ctx, serial, pkg, uid)
	if err != nil {
		return err
	}
	output, err := c.runAppAction(ctx, verb+" permission", "pm", verb, "--user", user, pkg, permission)
	if err != nil {
		return err
	}
	if output != "" {
		return fmt.Errorf("%s permission: Android did not confirm the change", verb)
	}
	return nil
}

// PermissionState reports the selected user's recorded runtime grant for one
// permission. AppOps and other runtime restrictions are separate from this grant.
func (c Client) PermissionState(ctx context.Context, serial, pkg, permission string, uid uint32) (string, error) {
	if !isAppPermission(permission) {
		return "", errors.New("choose a supported Android runtime permission")
	}
	user, err := c.verifyAppActionTarget(ctx, serial, pkg, uid)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := c.command(ctx, "-t", c.transportID, "shell", "dumpsys", "package", pkg)
	var stdout permissionDumpOutput
	var stderr diagnostics
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err := appADBError("check permission", err, stderr.String()); err != nil {
		return "", err
	}
	if stdout.truncated || strings.TrimSpace(stderr.String()) != "" {
		return "", errors.New("check permission: Android did not return a complete package report")
	}
	return parsePermissionState(stdout.text.String(), pkg, user, permission)
}

type permissionDumpOutput struct {
	text      strings.Builder
	truncated bool
}

func (o *permissionDumpOutput) Write(p []byte) (int, error) {
	const limit = 256 * 1024
	remaining := limit - o.text.Len()
	o.truncated = o.truncated || len(p) > remaining
	_, _ = o.text.Write(p[:min(remaining, len(p))])
	return len(p), nil
}

func parsePermissionState(output, pkg, user, permission string) (string, error) {
	unknown := errors.New("check permission: Android did not report a verified runtime permission state")
	packageHeader := "Package [" + pkg + "] ("
	userHeader := "User " + user + ":"
	permissionPrefix := permission + ": granted="
	var inPackages, packageSeen, userSeen bool
	var packageIndent, userIndent, runtimeIndent int
	var state string
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimRight(line, " \r\t")
		entry := strings.TrimLeft(line, " ")
		indent := len(line) - len(entry)
		switch {
		case line == "":
			continue
		case strings.HasPrefix(line, "*** SERVICE 'package' DUMP TIMEOUT ("):
			return "", unknown
		case indent == 0:
			inPackages = entry == "Packages:"
			packageIndent, userIndent, runtimeIndent = 0, 0, 0
		case !inPackages:
			continue
		case strings.HasPrefix(entry, "Package [") && (packageIndent == 0 || indent <= packageIndent):
			packageIndent, userIndent, runtimeIndent = 0, 0, 0
			if strings.HasPrefix(entry, packageHeader) && strings.HasSuffix(entry, "):") {
				if packageSeen {
					return "", unknown
				}
				packageSeen, packageIndent = true, indent
			}
		case packageIndent == 0 || indent <= packageIndent:
			continue
		case strings.HasPrefix(entry, "User ") && (userIndent == 0 || indent <= userIndent):
			userIndent, runtimeIndent = 0, 0
			if attributes, ok := strings.CutPrefix(entry, userHeader); ok {
				if userSeen {
					return "", unknown
				}
				userSeen = true
				for _, field := range strings.Fields(attributes) {
					if field == "installed=true" {
						userIndent = indent
					}
				}
			}
		case userIndent != 0 && indent >= userIndent && entry == "runtime permissions:":
			runtimeIndent = indent
		case runtimeIndent != 0 && indent <= runtimeIndent:
			runtimeIndent = 0
		case runtimeIndent != 0 && strings.HasPrefix(entry, permission+":"):
			flag, ok := strings.CutPrefix(entry, permissionPrefix)
			if !ok || state != "" {
				return "", unknown
			}
			value, flags, hasFlags := strings.Cut(flag, ", flags=[")
			if hasFlags && !strings.HasSuffix(flags, "]") {
				return "", unknown
			}
			switch value {
			case "true":
				state = "granted"
			case "false":
				state = "denied"
			default:
				return "", unknown
			}
		}
	}
	if state == "" {
		return "", unknown
	}
	return state, nil
}

func (c Client) resolveLauncher(ctx context.Context, user, pkg string) (string, error) {
	output, err := c.runAppAction(ctx, "resolve launcher", "cmd", "package", "resolve-activity", "--brief", "--user", user,
		"-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", "-p", pkg)
	if err != nil {
		return "", err
	}
	// Android may print a single ResolveInfo summary before the component.
	if summary, component, ok := strings.Cut(output, "\n"); ok && launcherSummary.MatchString(strings.TrimSuffix(summary, "\r")) {
		output = strings.TrimSpace(component)
	}
	owner, class, ok := strings.Cut(output, "/")
	if !ok || owner != pkg || !launcherClassName.MatchString(class) {
		return "", errors.New("resolve launcher: no verified launcher activity for the selected app")
	}
	return output, nil
}

func (c Client) startActivity(ctx context.Context, user, component string) error {
	// ADB shell joins arguments for the device shell. The validated class can
	// contain '$' in an inner-class name, which needs shell quoting.
	if strings.Contains(component, "$") {
		component = "'" + component + "'"
	}
	output, err := c.runAppAction(ctx, "start app", "am", "start", "--user", user, "-n", component)
	if err != nil {
		return err
	}
	lines := strings.Split(output, "\n")
	if !strings.HasPrefix(lines[0], "Starting: Intent {") {
		return errors.New("start app: Android did not confirm the launch")
	}
	for _, line := range lines[1:] {
		switch strings.TrimSpace(line) {
		case "", "Warning: Activity not started, intent has been delivered to currently running top-most instance.",
			"Warning: Activity not started, its current task has been brought to the front":
		default:
			return errors.New("start app: Android did not confirm the launch")
		}
	}
	return nil
}

func (c Client) runAppAction(ctx context.Context, operation string, args ...string) (string, error) {
	output, err := c.runAppADB(ctx, operation, append([]string{"-t", c.transportID, "shell"}, args...)...)
	return strings.TrimSpace(output), err
}

func (c Client) runAppADB(ctx context.Context, operation string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cmd := c.command(ctx, args...)
	// Some Android commands print failure diagnostics on stderr with a zero
	// exit code. Inspect both streams, with the diagnostics buffer's 4 KiB cap.
	var output diagnostics
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err := appADBError(operation, err, output.String()); err != nil {
		return "", err
	}
	if len(output.String()) == 4*1024 {
		return "", fmt.Errorf("%s: adb output exceeds the expected size", operation)
	}
	return output.String(), nil
}

func appADBError(operation string, err error, diagnostic string) error {
	if reason := diagnosticReason(diagnostic, false); reason != nil {
		return fmt.Errorf("%s: %w", operation, reason)
	}
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s: adb executable not found", operation)
	}
	if err != nil {
		return fmt.Errorf("%s: adb command failed", operation)
	}
	return nil
}
