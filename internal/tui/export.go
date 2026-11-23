package tui

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
)

type exportMetadata struct {
	SchemaVersion    int               `json:"schema_version"`
	Source           string            `json:"source"`
	Scope            string            `json:"scope,omitempty"`
	Target           string            `json:"target,omitempty"`
	File             string            `json:"file,omitempty"`
	Device           string            `json:"device,omitempty"`
	App              string            `json:"app,omitempty"`
	UID              *uint32           `json:"uid,omitempty"`
	PausedSnapshot   bool              `json:"paused_snapshot"`
	Visible          int               `json:"visible"`
	Retained         int               `json:"retained"`
	Evicted          uint64            `json:"evicted"`
	TruncatedRecords int               `json:"truncated_records"`
	Filter           exportFilter      `json:"filter"`
	SanitizedText    bool              `json:"sanitized_text"`
	CapturedAt       time.Time         `json:"captured_at"`
	Session          *history.Metadata `json:"session,omitempty"`
}

type exportFilter struct {
	Text        string          `json:"text,omitempty"`
	Tag         string          `json:"tag,omitempty"`
	Regex       string          `json:"regex,omitempty"`
	MinPriority logcat.Priority `json:"min_priority,omitempty"`
}

type exported struct {
	path  string
	count int
	err   error
}

func (m *model) exportSnapshot() tea.Cmd {
	events, metadata := m.logExportSnapshot(time.Now())
	return func() tea.Msg {
		path := "tapsift-" + metadata.CapturedAt.UTC().Format(saveTimestamp) + ".log"
		if err := writeExport(path, events, metadata); err != nil {
			return exported{err: err}
		}
		return exported{path: path, count: len(events)}
	}
}

func (m *model) logExportSnapshot(capturedAt time.Time) ([]logcat.Event, exportMetadata) {
	events := slices.Clone(m.visible)
	metadata := exportMetadata{
		SchemaVersion:  1,
		Source:         "adb",
		PausedSnapshot: m.paused,
		Visible:        len(events),
		Retained:       m.store.Len(),
		Evicted:        m.store.Evicted(),
		Filter:         exportFilter{Text: m.query, Tag: m.tag, Regex: m.regex, MinPriority: m.minPriority},
		SanitizedText:  true,
		CapturedAt:     capturedAt,
	}
	switch {
	case m.replaying:
		metadata.Source = "history"
		if m.replayMetadata != nil {
			copy := *m.replayMetadata
			if copy.UID != nil {
				uid := *copy.UID
				copy.UID = &uid
			}
			metadata.Session = &copy
		}
	case m.options.Demo:
		metadata.Source = "demo"
	case m.options.File != "":
		metadata.Source = "file"
		metadata.File = m.options.File
	case m.isIOS():
		metadata.Source, metadata.Scope = "simulator", "app_process_path"
		metadata.Target, metadata.Device, metadata.App = m.activeTargetID, m.device.Serial, m.app.Name
	default:
		metadata.Device = m.device.Serial
		metadata.App = m.app.Name
		if m.app.UID != nil {
			uid := *m.app.UID
			metadata.UID = &uid
		}
	}
	if m.paused {
		metadata.Retained, metadata.Evicted = len(m.frozen), m.frozenEvicted
	}
	for _, event := range events {
		if event.Truncated {
			metadata.TruncatedRecords++
		}
	}
	return events, metadata
}

func writeExport(path string, events []logcat.Event, metadata exportMetadata) error {
	logs, err := openExportFile(path)
	if err != nil {
		return err
	}
	sidecar, err := openExportFile(path + ".meta.json")
	if err != nil {
		return errors.Join(err, logs.file.Close(), logs.remove())
	}
	writeErr := writeExportRows(logs.file, events)
	if writeErr == nil {
		encoder := json.NewEncoder(sidecar.file)
		encoder.SetIndent("", "  ")
		writeErr = encoder.Encode(metadata)
	}
	if err := errors.Join(writeErr, logs.file.Close(), sidecar.file.Close()); err != nil {
		return errors.Join(err, logs.remove(), sidecar.remove())
	}
	return nil
}

func writeExportRows(w io.Writer, events []logcat.Event) error {
	var lastBuffer string
	for _, event := range events {
		if event.Buffer != "" && event.Buffer != lastBuffer {
			if _, err := io.WriteString(w, "--------- beginning of "+logcat.SafeText(event.Buffer)+"\n"); err != nil {
				return err
			}
			lastBuffer = event.Buffer
		}
		if _, err := io.WriteString(w, logcat.SafeRawText(event.Raw)+"\n"); err != nil {
			return err
		}
	}
	return nil
}

func exportFile(path string, write func(io.Writer) error) error {
	entry, err := openExportFile(path)
	if err != nil {
		return err
	}
	if err := errors.Join(write(entry.file), entry.file.Close()); err != nil {
		return errors.Join(err, entry.remove())
	}
	return nil
}

type exportEntry struct {
	file *os.File
	info os.FileInfo
}

func openExportFile(path string) (exportEntry, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return exportEntry{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return exportEntry{}, errors.Join(err, file.Close())
	}
	entry := exportEntry{file: file, info: info}
	if err := file.Chmod(0o600); err != nil {
		return exportEntry{}, errors.Join(err, file.Close(), entry.remove())
	}
	return entry, nil
}

func (e exportEntry) remove() error {
	path := e.file.Name()
	current, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if os.SameFile(e.info, current) {
		return os.Remove(path)
	}
	return nil
}
