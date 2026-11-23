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
	}
	switch {
	case m.replaying:
		metadata.Source = "history"
		metadata.Session = m.replayMetadata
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
		metadata.UID = m.app.UID
	}
	if m.paused {
		metadata.Retained, metadata.Evicted = len(m.frozen), m.frozenEvicted
	}
	for _, event := range events {
		if event.Truncated {
			metadata.TruncatedRecords++
		}
	}
	return func() tea.Msg {
		path := "tapsift-" + time.Now().UTC().Format("20060102-150405.000000000") + ".log"
		if err := writeExport(path, events, metadata); err != nil {
			return exported{err: err}
		}
		return exported{path: path, count: len(events)}
	}
}

func writeExport(path string, events []logcat.Event, metadata exportMetadata) error {
	err := exportFile(path, func(w io.Writer) error {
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
	})
	if err != nil {
		return err
	}
	if err := exportFile(path+".meta.json", func(w io.Writer) error {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(metadata)
	}); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func exportFile(path string, write func(io.Writer) error) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(write(file), file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
