package simulator

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSimulatorAppActionsUseOnlyTheBoundDeviceAndBundle(t *testing.T) {
	client := fakeXcrun(t, `
case "$*" in
  'simctl listapps `+fixtureUDID+`')
    printf '%s\n' '`+fixtureApps+`'
    ;;
  'simctl launch `+fixtureUDID+` com.example.app') ;;
  'simctl launch --terminate-running-process `+fixtureUDID+` com.example.app') ;;
  'simctl terminate `+fixtureUDID+` com.example.app') ;;
  'simctl privacy `+fixtureUDID+` revoke microphone com.example.app') ;;
  'simctl privacy `+fixtureUDID+` grant location com.example.app' | \
  'simctl privacy `+fixtureUDID+` grant microphone com.example.app' | \
  'simctl privacy `+fixtureUDID+` grant photos-add com.example.app' | \
  'simctl privacy `+fixtureUDID+` grant photos com.example.app' | \
  'simctl privacy `+fixtureUDID+` grant contacts com.example.app' | \
  'simctl privacy `+fixtureUDID+` grant calendar com.example.app') ;;
  *) exit 17 ;;
esac
`)
	udid := strings.ToLower(fixtureUDID)
	app, err := client.ResolveApp(t.Context(), udid, "com.example.app")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.StartApp(t.Context(), udid, app); err != nil {
		t.Fatalf("launch did not use the exact Simulator and bundle: %v", err)
	}
	if err := client.RestartApp(t.Context(), udid, app); err != nil {
		t.Fatalf("restart did not use the exact single launch command: %v", err)
	}
	if err := client.StopApp(t.Context(), udid, app); err != nil {
		t.Fatalf("stop did not terminate only the selected bundle: %v", err)
	}
	if err := client.RevokePermission(t.Context(), udid, app, "microphone"); err != nil {
		t.Fatalf("revoke did not use only the selected service and bundle: %v", err)
	}
	permissions := AppPermissions()
	if len(permissions) != 6 {
		t.Fatalf("unexpected Simulator permission set: %+v", permissions)
	}
	for _, permission := range permissions {
		if permission.Label == "" {
			t.Fatal("permission missing a UI label")
		}
		if err := client.GrantPermission(t.Context(), udid, app, permission.ID); err != nil {
			t.Fatalf("grant did not use only the selected service and bundle: %v", err)
		}
	}
	permissions[0].ID = "all"
	if AppPermissions()[0].ID == "all" {
		t.Fatal("returned options allow a caller to mutate the grant allowlist")
	}
}

func TestSimulatorAppActionsRefuseImplicitTargetStaleAppAndUnknownPermission(t *testing.T) {
	unused := New("/must-not-run")
	app := appActionFixture(t)
	if err := unused.StartApp(t.Context(), "booted", app); err == nil || !strings.Contains(err.Error(), "UDID is required") {
		t.Fatalf("implicit device selector did not fail validation: %v", err)
	}
	if err := unused.RestartApp(t.Context(), "11111111-2222-3333-4444-555555555555", app); err == nil || !strings.Contains(err.Error(), "not verified") {
		t.Fatalf("cross-Simulator app did not fail validation: %v", err)
	}
	if err := unused.StopApp(t.Context(), "11111111-2222-3333-4444-555555555555", app); err == nil || !strings.Contains(err.Error(), "not verified") {
		t.Fatalf("cross-Simulator stop did not fail validation: %v", err)
	}
	for _, service := range []string{"", "all", "camera", "notifications", "contacts photos"} {
		if err := unused.GrantPermission(t.Context(), fixtureUDID, app, service); err == nil || !strings.Contains(err.Error(), "supported Simulator app permission") {
			t.Fatalf("invalid service %q passed validation: %v", service, err)
		}
		if err := unused.RevokePermission(t.Context(), fixtureUDID, app, service); err == nil || !strings.Contains(err.Error(), "supported Simulator app permission") {
			t.Fatalf("invalid service %q passed revoke validation: %v", service, err)
		}
	}
	app.BundleID = "com.example.unrelated"
	if err := unused.GrantPermission(t.Context(), fixtureUDID, app, "location"); err == nil || !strings.Contains(err.Error(), "not verified") {
		t.Fatalf("modified bundle escaped its identity binding: %v", err)
	}
	app.BundleID, app.resolvedID = "--console", "--console"
	if err := unused.StartApp(t.Context(), fixtureUDID, app); err == nil || !strings.Contains(err.Error(), "not verified") {
		t.Fatalf("option-like app identifier was accepted: %v", err)
	}
}

func TestSimulatorAppActionsHideRuntimeOutputAndCancel(t *testing.T) {
	app := appActionFixture(t)
	failed := fakeXcrun(t, `
test "$*" = 'simctl launch `+fixtureUDID+` com.example.app'
printf 'private app output\n'
printf 'private Simulator diagnostics\n' >&2
exit 23
`)
	if err := failed.StartApp(t.Context(), fixtureUDID, app); err == nil || !strings.Contains(err.Error(), "exit status 23") || strings.Contains(err.Error(), "private") {
		t.Fatalf("unexpected runtime launch error: %v", err)
	}
	shutdown := fakeXcrun(t, `
printf 'Unable to boot-probe target with current state: Shutdown\n' >&2
exit 17
`)
	if err := shutdown.GrantPermission(t.Context(), fixtureUDID, app, "location"); err == nil || !strings.Contains(err.Error(), "must be booted") {
		t.Fatalf("shutdown device lost its actionable error: %v", err)
	}
	if err := shutdown.RevokePermission(t.Context(), fixtureUDID, app, "location"); err == nil || !strings.Contains(err.Error(), "must be booted") {
		t.Fatalf("revoke on a shutdown device lost its actionable error: %v", err)
	}
	blocked := fakeXcrun(t, `exec sleep 30`)
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if err := blocked.StopApp(ctx, fixtureUDID, app); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stop did not honor parent deadline: %v", err)
	}
}

func appActionFixture(t *testing.T) App {
	t.Helper()
	apps, err := parseApps([]byte(fixtureApps), fixtureUDID)
	if err != nil || len(apps) != 1 {
		t.Fatalf("invalid synthetic app binding: %+v, %v", apps, err)
	}
	return apps[0]
}
