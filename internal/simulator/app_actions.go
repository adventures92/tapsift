package simulator

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
)

type AppPermission struct {
	ID, Label string
}

var simulatorAppPermissions = []AppPermission{
	{ID: "location", Label: "Location while using the app"},
	{ID: "microphone", Label: "Microphone"},
	{ID: "photos-add", Label: "Add photos only"},
	{ID: "photos", Label: "Photos (full access)"},
	{ID: "contacts", Label: "Contacts (full access)"},
	{ID: "calendar", Label: "Calendar"},
}

// AppPermissions lists the individual simctl privacy services TapSift can
// change for a selected app. Simulator runtimes can reject unsupported services.
func AppPermissions() []AppPermission { return slices.Clone(simulatorAppPermissions) }

// StartApp launches the selected app on its bound Simulator.
func (c Client) StartApp(ctx context.Context, udid string, app App) error {
	udid, err := boundAppActionTarget(udid, app)
	if err != nil {
		return err
	}
	return c.runAppAction(ctx, "start Simulator app", "launch", udid, app.BundleID)
}

// RestartApp replaces a running instance of the selected app, or starts it if absent.
func (c Client) RestartApp(ctx context.Context, udid string, app App) error {
	udid, err := boundAppActionTarget(udid, app)
	if err != nil {
		return err
	}
	return c.runAppAction(ctx, "restart Simulator app", "launch", "--terminate-running-process", udid, app.BundleID)
}

// StopApp terminates the selected app on its bound Simulator.
func (c Client) StopApp(ctx context.Context, udid string, app App) error {
	udid, err := boundAppActionTarget(udid, app)
	if err != nil {
		return err
	}
	return c.runAppAction(ctx, "stop Simulator app", "terminate", udid, app.BundleID)
}

// GrantPermission grants one explicit service to the selected app.
func (c Client) GrantPermission(ctx context.Context, udid string, app App, service string) error {
	return c.changePermission(ctx, udid, app, service, "grant")
}

// RevokePermission revokes one explicit service from the selected app.
func (c Client) RevokePermission(ctx context.Context, udid string, app App, service string) error {
	return c.changePermission(ctx, udid, app, service, "revoke")
}

func (c Client) changePermission(ctx context.Context, udid string, app App, service, verb string) error {
	udid, err := boundAppActionTarget(udid, app)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(simulatorAppPermissions, func(permission AppPermission) bool { return permission.ID == service }) {
		return errors.New("choose a supported Simulator app permission")
	}
	return c.runAppAction(ctx, verb+" Simulator app permission", "privacy", udid, verb, service, app.BundleID)
}

func boundAppActionTarget(udid string, app App) (string, error) {
	udid, err := CanonicalUDID(udid)
	if err != nil {
		return "", err
	}
	if !app.boundTo(udid) || !bundlePattern.MatchString(app.BundleID) || strings.HasPrefix(app.BundleID, "-") {
		return "", errors.New("app is not verified for the selected Simulator. Refresh the installed apps and select it again")
	}
	return udid, nil
}

func (c Client) runAppAction(ctx context.Context, operation string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var stderr = limitedBuffer{limit: 4096}
	cmd := command(ctx, c.xcrun, append([]string{"simctl"}, args...)...)
	cmd.Stdout, cmd.Stderr = io.Discard, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return toolError(operation, err, stderr.String())
	}
	return nil
}
