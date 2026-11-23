package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"

	"github.com/adventures92/tapsift/internal/logcat"
)

var errOfflineFileType = errors.New("offline capture requires a regular log file")

func readOfflineFile(ctx context.Context, path string, emit func(logcat.Event) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errOfflineFileType
	}
	// A path can change between Stat and OpenFile. Nonblocking open prevents a
	// replacement FIFO from waiting for a writer while the tab is closing.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errOfflineFileType
	}
	return logcat.Read(offlineLogReader{ctx: ctx, reader: file}, emit)
}

type offlineLogReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r offlineLogReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
