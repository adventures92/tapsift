package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

// Writer keeps the earliest events accepted after recording starts. Once a
// limit is reached, later batches count toward Dropped and remain live.
type Writer struct {
	mu          sync.Mutex
	dir         *os.Root
	records     *os.File
	manifest    manifest
	failure     error
	invalidFile bool
	closed      bool
	closeErr    error
}

func (w *Writer) Metadata() Metadata {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.manifest.Metadata.clone()
}

func (w *Writer) Append(event logcat.Event) error {
	return w.AppendBatch([]logcat.Event{event})
}

func (w *Writer) AppendBatch(events []logcat.Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrClosed
	}
	if len(events) == 0 {
		return w.failure
	}
	if w.failure != nil {
		w.manifest.Dropped += uint64(len(events))
		return w.failure
	}

	var batch bytes.Buffer
	var saved int
	if w.manifest.Dropped == 0 {
		for _, event := range events {
			sequence := w.manifest.Saved + uint64(saved) + 1
			if sequence > w.manifest.MaxRecords || !eventTextFits(event, w.manifest.MaxEventBytes) {
				break
			}
			line, err := json.Marshal(Record{Sequence: sequence, Event: event})
			if err != nil {
				w.manifest.Dropped += uint64(len(events))
				w.failure = fmt.Errorf("encode history event: %w", err)
				return w.failure
			}
			size := len(line) + 1
			if size > w.manifest.MaxEventBytes ||
				w.manifest.Bytes+int64(batch.Len()+size) > w.manifest.MaxSessionBytes {
				break
			}
			batch.Write(line)
			batch.WriteByte('\n')
			saved++
		}
	}
	written := int64(batch.Len())
	if written > 0 {
		_, err := batch.WriteTo(w.records)
		if err == nil {
			err = w.records.Sync()
		}
		if err != nil {
			w.manifest.Dropped += uint64(len(events))
			w.failure = fmt.Errorf("save history events: %w", err)
			if rollbackErr := w.restorePrefix(); rollbackErr != nil {
				w.invalidFile = true
				w.failure = errors.Join(w.failure, rollbackErr)
			}
			return w.failure
		}
		w.manifest.Saved += uint64(saved)
		w.manifest.Bytes += written
	}
	w.manifest.Dropped += uint64(len(events) - saved)
	if err := writeManifest(w.dir, w.manifest); err != nil {
		w.failure = err
		return err
	}
	if saved < len(events) {
		return ErrLimit
	}
	return nil
}

func (w *Writer) Close(status Status) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.closeErr
	}
	if !finalStatus(status) {
		return errors.New("history session requires a final status")
	}

	if w.failure != nil {
		status = StatusError
	}
	var manifestErr error
	if !w.invalidFile {
		m := w.manifest
		m.Status = status
		m.EndedAt = time.Now().UTC()
		if m.EndedAt.Before(m.StartedAt) {
			m.EndedAt = m.StartedAt
		}
		manifestErr = writeManifest(w.dir, m)
		if manifestErr == nil {
			w.manifest = m
		}
	}
	w.closed = true
	w.closeErr = errors.Join(w.failure, manifestErr, w.records.Close(), w.dir.Close())
	if w.invalidFile || manifestErr != nil {
		w.manifest.Status = StatusInterrupted
	}
	return w.closeErr
}

func (w *Writer) restorePrefix() error {
	if err := w.records.Truncate(w.manifest.Bytes); err != nil {
		return fmt.Errorf("restore history event prefix: %w", err)
	}
	if err := w.records.Sync(); err != nil {
		return fmt.Errorf("sync restored history event prefix: %w", err)
	}
	return nil
}

func eventTextFits(event logcat.Event, limit int) bool {
	for _, field := range []string{event.Timestamp, string(event.Priority), event.Tag, event.Message, event.Raw, event.Buffer} {
		if len(field) > limit {
			return false
		}
		limit -= len(field)
	}
	return true
}
