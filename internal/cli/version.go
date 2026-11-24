package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/adventures92/tapsift/internal/buildinfo"
)

func runVersion(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(errOut)
	jsonOutput := fs.Bool("json", false, "Print build metadata as JSON")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: tapsift version [--json]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("version takes no positional arguments; run tapsift version --help")
	}
	info := buildinfo.Current()
	if *jsonOutput {
		return writeJSON(out, info)
	}
	commit, date, state := info.Commit, info.BuildDate, "unknown"
	if commit == "" {
		commit = "unknown"
	}
	if date == "" {
		date = "unknown"
	}
	if info.Dirty != nil {
		state = "clean"
		if *info.Dirty {
			state = "dirty"
		}
	}
	_, err := fmt.Fprintf(out, "tapsift %s (%s %s/%s, commit %s, build date %s, source tree %s)\n",
		info.Version, info.GoVersion, info.GOOS, info.GOARCH, commit, date, state)
	return err
}
