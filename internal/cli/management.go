package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/history"
)

func runTargets(ctx context.Context, command string, args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(errOut)
	var cfg devices.Config
	fs.StringVar(&cfg.ADBPath, "adb", "", "ADB executable")
	fs.StringVar(&cfg.EmulatorPath, "emulator", "", "Android Emulator executable")
	fs.StringVar(&cfg.XcrunPath, "xcrun", "", "xcrun executable")
	var id string
	if command != "targets" {
		fs.StringVar(&id, "target", "", "Target ID from tapsift targets")
	}
	defaultTimeout := 30 * time.Second
	if command == "boot" {
		defaultTimeout = 3 * time.Minute
	}
	if command == "wake" {
		defaultTimeout = 15 * time.Second
	}
	timeout := fs.Duration("timeout", defaultTimeout, "Maximum time to wait for the operation")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *timeout <= 0 || *timeout > defaultTimeout {
		return fmt.Errorf("--timeout must be positive and at most %s", defaultTimeout)
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	service := devices.New(cfg)
	if command == "targets" {
		inventory := service.Discover(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writeJSON(out, inventory); err != nil {
			return err
		}
		if len(inventory.Targets) == 0 {
			for _, issue := range inventory.Issues {
				if issue.Source == "adb" {
					return errors.New("no targets available and ADB discovery failed; see inventory issues")
				}
			}
		}
		return nil
	}
	if id == "" {
		return fmt.Errorf("%s requires --target ID from tapsift targets", command)
	}
	var target devices.Target
	var err error
	if command == "boot" {
		target, err = service.Boot(ctx, id)
	} else {
		target, err = service.Wake(ctx, id)
	}
	if err != nil {
		return err
	}
	return writeJSON(out, target)
}

func historyRepo(dir string) (*history.Repository, error) {
	if dir == "" {
		var err error
		dir, err = history.DefaultDir()
		if err != nil {
			return nil, err
		}
	}
	return history.New(dir, history.Limits{})
}

func runHistory(args []string, out, errOut io.Writer) error {
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	if sub != "list" && sub != "show" {
		return errors.New("history supports list or show --id ID")
	}
	fs := flag.NewFlagSet("history "+sub, flag.ContinueOnError)
	fs.SetOutput(errOut)
	dir := fs.String("history-dir", "", "Private history directory")
	var id string
	if sub == "show" {
		fs.StringVar(&id, "id", "", "Saved session ID")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	repo, err := historyRepo(*dir)
	if err != nil {
		return err
	}
	if sub == "show" {
		if id == "" {
			return errors.New("history show requires --id ID")
		}
		meta, err := repo.ReadMetadata(id)
		if err != nil {
			return err
		}
		return writeJSON(out, meta)
	}
	list, err := repo.List()
	if err != nil {
		return err
	}
	if list == nil {
		list = []history.Metadata{}
	}
	return writeJSON(out, list)
}
