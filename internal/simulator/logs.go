package simulator

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/adventures92/tapsift/internal/logcat"
)

const (
	maxJSONLine = 128 * 1024
	maxRawLine  = 64 * 1024
)

type unifiedRecord struct {
	Timestamp        string          `json:"timestamp"`
	EventType        string          `json:"eventType"`
	MessageType      string          `json:"messageType"`
	EventMessage     *string         `json:"eventMessage"`
	ProcessImagePath string          `json:"processImagePath"`
	ProcessID        uint64          `json:"processID"`
	ThreadID         uint64          `json:"threadID"`
	Subsystem        string          `json:"subsystem"`
	Category         string          `json:"category"`
	Finished         json.RawMessage `json:"finished"`
}

func readUnified(r io.Reader, scopedPath string, emit func(logcat.Event) error) (bool, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 16*1024), maxJSONLine+1)
	finished, started := false, false
	for line := 1; scanner.Scan(); line++ {
		data := bytes.TrimSpace(scanner.Bytes())
		if len(data) == 0 {
			continue
		}
		if !started && bytes.HasPrefix(data, []byte("Filtering the log data using ")) {
			continue
		}
		if finished {
			return false, errors.New("simulator returned data after the log completion record")
		}
		started = true
		var record unifiedRecord
		if data[0] != '{' || json.Unmarshal(data, &record) != nil {
			return false, fmt.Errorf("invalid simulator log JSON at line %d", line)
		}
		if len(record.Finished) != 0 {
			if record.EventType != "" || record.EventMessage != nil || record.ProcessImagePath != "" {
				return false, errors.New("invalid simulator log completion record")
			}
			finished = true
			continue
		}
		switch record.EventType {
		case "lossEvent":
			return false, errors.New("the simulator reported lost unified log events")
		case "activityCreateEvent", "activityTransitionEvent", "metricEvent", "signpostEvent", "stateEvent", "timesyncEvent", "userActionEvent":
			continue
		case "", "logEvent", "traceEvent":
		default:
			return false, fmt.Errorf("unknown simulator log event type at line %d", line)
		}
		if scopedPath != "" && record.ProcessImagePath != scopedPath {
			return false, errors.New("the simulator returned a log record outside the selected app path")
		}
		event, err := record.event()
		if err != nil {
			return false, fmt.Errorf("simulator log line %d: %w", line, err)
		}
		if err := emit(event); err != nil {
			return false, err
		}
	}
	if err := scanner.Err(); err != nil {
		return false, fmt.Errorf("read simulator log: %w", err)
	}
	return finished, nil
}

func (r unifiedRecord) event() (logcat.Event, error) {
	if r.EventMessage == nil {
		return logcat.Event{}, errors.New("unified log message is missing")
	}
	timestamp, err := unifiedTimestamp(r.Timestamp)
	if err != nil {
		return logcat.Event{}, err
	}
	var priority logcat.Priority
	switch strings.ToLower(r.MessageType) {
	case "debug":
		priority = logcat.Debug
	case "info", "default", "notice":
		priority = logcat.Info
	case "warn", "warning":
		priority = logcat.Warn
	case "error":
		priority = logcat.Error
	case "fault", "critical":
		priority = logcat.Fatal
	default:
		return logcat.Event{}, errors.New("unknown unified log message type")
	}
	name := strings.TrimSpace(strings.Join(nonempty(r.Subsystem, r.Category), "/"))
	if name == "" && r.ProcessImagePath != "" {
		name = path.Base(r.ProcessImagePath)
	}
	if name == "" {
		name = "UnifiedLog"
	}
	name = strings.Map(func(r rune) rune {
		if r == ':' || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, name)
	name, tagTruncated := boundText(name, 1024)
	message, messageTruncated := boundText(*r.EventMessage, maxRawLine)
	pid, tid := r.ProcessID, r.ThreadID
	idsTruncated := pid > math.MaxInt32 || tid > math.MaxInt32
	if pid > math.MaxInt32 {
		pid = 0
	}
	if tid > math.MaxInt32 {
		tid = 0
	}
	// Use threadtime for portable raw exports. Escape newlines so an OSLog
	// message cannot turn into a different header or buffer when replayed.
	raw := fmt.Sprintf("%s %5d %5d %s %s: %s", timestamp, pid, tid, priority, name, rawMessage.Replace(message))
	raw, rawTruncated := boundText(raw, maxRawLine)
	return logcat.Event{
		Timestamp: timestamp, PID: int(pid), TID: int(tid), Priority: priority,
		Tag: name, Message: message, Raw: raw, Buffer: "unified",
		Truncated: rawTruncated || tagTruncated || messageTruncated || idsTruncated,
	}, nil
}

var rawMessage = strings.NewReplacer(`\`, `\\`, "\r", `\r`, "\n", `\n`)

func nonempty(values ...string) []string {
	result := values[:0]
	for _, value := range values {
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

func unifiedTimestamp(value string) (string, error) {
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999-0700",
		"2006-01-02 15:04:05.999999999 -0700",
		"2006-01-02 15:04:05.999999999Z07:00",
		time.RFC3339Nano,
	} {
		if timestamp, err := time.Parse(layout, value); err == nil {
			return timestamp.UTC().Format("2006-01-02 15:04:05.000000000"), nil
		}
	}
	return "", errors.New("invalid unified log timestamp")
}

func boundText(value string, limit int) (string, bool) {
	if len(value) <= limit {
		return value, false
	}
	for !utf8.RuneStart(value[limit]) {
		limit--
	}
	return strings.Clone(value[:limit]), true
}
