package tui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const chooseSaveFileScript = `on run argv
    set dialogPrompt to item 1 of argv
    set suggestedName to item 2 of argv
    set suggestedFolder to (POSIX file (item 3 of argv)) as alias
    try
        set selectedFile to choose file name with prompt dialogPrompt default name suggestedName default location suggestedFolder
        return "path:" & (POSIX path of selectedFile)
    on error number -128
        return "cancelled"
    end try
end run`

const maxSavePickerOutput = 4096

// chooseSavePath selects a destination. The caller still validates the path
// and creates the file exclusively after the user confirms the write.
func chooseSavePath(ctx context.Context, suggestedPath string, kind saveKind, pickerExecutable string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if pickerExecutable == "" {
		if runtime.GOOS != "darwin" {
			return "", false, errors.New("the native save dialog is available only on macOS")
		}
		pickerExecutable = "/usr/bin/osascript"
	}
	var prompt string
	switch kind {
	case saveLogs:
		prompt = "Export filtered logs and companion .meta.json"
	case saveImage:
		prompt = "Save whole Android display, including visible notifications"
	default:
		return "", false, errors.New("no save is ready for a destination")
	}
	if !validPickerPath(suggestedPath) {
		return "", false, errors.New("the native save dialog needs a valid suggested file path")
	}
	childCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(childCtx, pickerExecutable, "-e", chooseSaveFileScript, "--", prompt,
		filepath.Base(suggestedPath), filepath.Dir(suggestedPath))
	output := savePickerOutput{cancel: cancel}
	cmd.Stdout, cmd.Stderr = &output, io.Discard
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if output.overflow {
		return "", false, errors.New("the native save dialog returned an oversized destination")
	}
	if childCtx.Err() != nil {
		return "", false, childCtx.Err()
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return "", false, errors.New("the native save dialog executable is unavailable")
		}
		return "", false, errors.New("the native save dialog could not complete")
	}
	value := strings.TrimSuffix(output.data.String(), "\n")
	if value == "cancelled" {
		return "", true, nil
	}
	path, ok := strings.CutPrefix(value, "path:")
	if !ok || !validPickerPath(path) {
		return "", false, errors.New("the native save dialog returned an invalid destination")
	}
	return path, false, nil
}

func validPickerPath(path string) bool {
	return len(path) <= maxSavePickerOutput && filepath.IsAbs(path) &&
		!strings.HasSuffix(path, string(filepath.Separator)) && utf8.ValidString(path) &&
		!strings.ContainsFunc(path, unicode.IsControl)
}

type savePickerOutput struct {
	cancel   context.CancelFunc
	data     bytes.Buffer
	overflow bool
}

func (o *savePickerOutput) Write(p []byte) (int, error) {
	if len(p) > maxSavePickerOutput-o.data.Len() {
		o.overflow = true
		o.cancel()
		return 0, errors.New("save dialog output limit reached")
	}
	return o.data.Write(p)
}
