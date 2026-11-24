package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/preferences"
	"github.com/adventures92/tapsift/internal/simulator"
)

type snapshotSource struct {
	metadata history.Metadata
	read     func(func(logcat.Event) error) error
	close    func() error
	window   string
}

type sourceOptions struct {
	device, app, file, session, historyDir, xcrun string
	all, demo                                     bool
}

// Pin subsequent UID lookup and capture to one ADB connection when the
// server provides a transport ID. Emulator serials can be reassigned.
func selectedClient(ctx context.Context, client adb.Client, serial string) (adb.Client, error) {
	list, err := client.Devices(ctx)
	if err != nil {
		return adb.Client{}, err
	}
	var selected *adb.Device
	for i := range list {
		if list[i].Serial != serial {
			continue
		}
		if selected != nil {
			return adb.Client{}, fmt.Errorf("multiple connections report device serial %q", serial)
		}
		selected = &list[i]
	}
	if selected == nil {
		return adb.Client{}, fmt.Errorf("requested device %q is unavailable", serial)
	}
	if selected.State != "device" {
		return adb.Client{}, fmt.Errorf("requested device %q is %s", serial, selected.State)
	}
	if selected.TransportID != "" {
		return client.WithTransportID(selected.TransportID)
	}
	if strings.HasPrefix(serial, "emulator-") {
		return adb.Client{}, errors.New("emulator selection requires an ADB transport ID")
	}
	return client, nil
}

func openSource(ctx, operationCtx context.Context, client adb.Client, options sourceOptions, demo []byte, in io.Reader) (snapshotSource, error) {
	var source snapshotSource
	switch {
	case options.session != "":
		repo, err := historyRepo(options.historyDir)
		if err != nil {
			return source, err
		}
		saved, err := repo.Load(options.session)
		if err != nil {
			return source, err
		}
		source.metadata = saved.Metadata
		source.read = func(emit func(logcat.Event) error) error {
			for _, r := range saved.Records {
				if err := emit(r.Event); err != nil {
					return err
				}
			}
			return ctx.Err()
		}
	case options.demo:
		source.metadata = history.Metadata{Source: "demo", Scope: "synthetic"}
		source.read = func(emit func(logcat.Event) error) error { return readInput(ctx, bytes.NewReader(demo), emit) }
	case options.file != "":
		source.metadata = history.Metadata{Source: "file", Scope: "offline_unscoped", Input: options.file}
		if options.file != "-" {
			if err := ctx.Err(); err != nil {
				return source, err
			}
			f, err := openLogFile(options.file)
			if err != nil {
				return source, err
			}
			source.close = f.Close
			in = f
		}
		source.read = func(emit func(logcat.Event) error) error { return readInput(ctx, in, emit) }
	case strings.HasPrefix(options.device, "ios:"):
		return openSimulatorSource(operationCtx, options)
	default:
		if options.device == "" {
			return source, errors.New("live snapshots require --device SERIAL")
		}
		if !options.all && options.app == "" && strings.HasPrefix(options.device, "emulator-") {
			return source, errors.New("pass --app PACKAGE for an emulator snapshot; the serial can be reassigned to another AVD")
		}
		client, err := selectedClient(operationCtx, client, options.device)
		if err != nil {
			return source, err
		}
		source.metadata = history.Metadata{Source: "adb", Scope: "all_device", Device: options.device}
		if !options.all {
			app := options.app
			if app == "" {
				path, err := preferences.DefaultPath()
				if err != nil {
					return source, err
				}
				cfg, err := preferences.Load(path)
				if err != nil {
					return source, err
				}
				app = cfg.AppForTarget("android:" + options.device)
			}
			if app == "" {
				return source, errors.New("pass --app PACKAGE, select an app for this device in the TUI, or explicitly use --all")
			}
			packages, err := client.Packages(operationCtx, options.device)
			if err != nil {
				return source, err
			}
			for _, p := range packages {
				if p.Name == app {
					source.metadata.UID = p.UID
					break
				}
			}
			if source.metadata.UID == nil {
				return source, fmt.Errorf("cannot resolve app UID for %q; capture was not started", app)
			}
			source.metadata.Scope, source.metadata.App = "app_uid", app
		}
		uid := source.metadata.UID
		source.read = func(emit func(logcat.Event) error) error { return client.Dump(operationCtx, options.device, uid, emit) }
	}
	return source, nil
}

func openLogFile(path string) (*os.File, error) {
	invalidType := errors.New("--file requires a regular log file or - for stdin")
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, invalidType
	}
	// The path can change after Stat. A nonblocking open keeps a replacement
	// FIFO from waiting for a writer. Check the actual descriptor before reading.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err = file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, invalidType
	}
	return file, nil
}

func openSimulatorSource(ctx context.Context, options sourceOptions) (snapshotSource, error) {
	if !options.all && options.app == "" {
		return snapshotSource{}, errors.New("pass --app BUNDLE_ID or explicitly use --all for an iOS snapshot")
	}
	udid, err := simulator.CanonicalUDID(strings.TrimPrefix(options.device, "ios:"))
	if err != nil {
		return snapshotSource{}, err
	}
	client := simulator.New(options.xcrun)
	result := snapshotSource{
		metadata: history.Metadata{Source: "simulator", Scope: "all_simulator", Device: udid, Target: "ios:" + udid},
		window:   simulator.SnapshotWindow,
	}
	var app *simulator.App
	if !options.all {
		resolved, err := client.ResolveApp(ctx, udid, options.app)
		if err != nil {
			return snapshotSource{}, err
		}
		app = &resolved
		result.metadata.Scope, result.metadata.App = "app_process_path", resolved.BundleID
	}
	result.read = func(emit func(logcat.Event) error) error { return client.Dump(ctx, udid, app, emit) }
	return result, nil
}

// Save the source independently of the query window, including records subsequently filtered out.
func saveSource(dir string, source snapshotSource, emit func(logcat.Event) error) (*history.Metadata, error) {
	repo, err := historyRepo(dir)
	if err != nil {
		return nil, err
	}
	writer, err := repo.Begin(source.metadata)
	if err != nil {
		return nil, err
	}
	var batch []logcat.Event
	var batchBytes int
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := writer.AppendBatch(batch)
		clear(batch)
		batch = batch[:0]
		batchBytes = 0
		if errors.Is(err, history.ErrLimit) {
			return nil
		}
		return err
	}
	readErr := source.read(func(event logcat.Event) error {
		batch = append(batch, event)
		batchBytes += len(event.Raw) + len(event.Message) + len(event.Tag)
		if len(batch) >= 64 || batchBytes >= 256*1024 {
			if err := flush(); err != nil {
				return err
			}
		}
		return emit(event)
	})
	readErr = errors.Join(readErr, flush())
	status := history.StatusCompleted
	switch {
	case errors.Is(readErr, context.Canceled), errors.Is(readErr, context.DeadlineExceeded):
		status = history.StatusInterrupted
	case readErr != nil:
		status = history.StatusError
	}
	err = errors.Join(readErr, writer.Close(status))
	meta := writer.Metadata()
	if err != nil {
		return &meta, fmt.Errorf("history session %s: %w", meta.ID, err)
	}
	return &meta, nil
}
