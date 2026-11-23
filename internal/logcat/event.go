package logcat

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type Priority string

const (
	Verbose Priority = "V"
	Debug   Priority = "D"
	Info    Priority = "I"
	Warn    Priority = "W"
	Error   Priority = "E"
	Fatal   Priority = "F"
	Assert  Priority = "A"
)

type Event struct {
	Timestamp string   `json:"timestamp,omitempty"`
	PID       int      `json:"pid"`
	TID       int      `json:"tid"`
	Priority  Priority `json:"priority,omitempty"`
	Tag       string   `json:"tag,omitempty"`
	Message   string   `json:"message"`
	Raw       string   `json:"raw"`
	Buffer    string   `json:"buffer,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

func ParsePriority(value string) (Priority, error) {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "V", "VERBOSE":
		return Verbose, nil
	case "D", "DEBUG":
		return Debug, nil
	case "I", "INFO":
		return Info, nil
	case "W", "WARN", "WARNING":
		return Warn, nil
	case "E", "ERROR":
		return Error, nil
	case "F", "FATAL":
		return Fatal, nil
	case "A", "ASSERT":
		return Assert, nil
	default:
		return "", fmt.Errorf("unknown log priority %q", value)
	}
}

func (p Priority) rank() int {
	switch p {
	case Verbose:
		return 1
	case Debug:
		return 2
	case Info:
		return 3
	case Warn:
		return 4
	case Error:
		return 5
	case Fatal, Assert:
		return 6
	default:
		return 0
	}
}

// SafeText replaces terminal controls while retaining readable tabs and newlines.
func SafeText(value string) string {
	return strings.Map(func(r rune) rune {
		if unsafeTerminalRune(r) {
			return '\uFFFD'
		}
		return r
	}, value)
}

// SafeRawText sanitizes replayable records without expanding their byte length.
func SafeRawText(value string) string {
	return strings.Map(func(r rune) rune {
		if unsafeTerminalRune(r) || r == utf8.RuneError {
			return '?'
		}
		return r
	}, value)
}

func unsafeTerminalRune(r rune) bool {
	if r == '\n' || r == '\t' {
		return false
	}
	return r < 0x20 || r >= 0x7f && r <= 0x9f || r == 0x061c || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}
