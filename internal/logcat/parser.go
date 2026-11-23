package logcat

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const maxRecordBytes = 64 * 1024

var (
	ErrLineTooLong = fmt.Errorf("logcat line exceeds %d bytes", maxRecordBytes)

	threadtime = regexp.MustCompile(`^((?:[0-9]{4}-)?[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{1,9})[ \t]+([0-9]+)[ \t]+([0-9]+)[ \t]+([VDIWEFA])[ \t](.*?):(?: |$)(.*)$`)
	datePrefix = regexp.MustCompile(`^(?:[0-9]{4}-)?[0-9]{2}-[0-9]{2}[ \t]`)
	bufferLine = regexp.MustCompile(`^--------- (?:beginning of|switch to) ([a-z0-9_]+)$`)
)

// Read decodes a threadtime file or dump and retains unprefixed continuation lines.
// A record with no valid header has an empty Timestamp and Priority.
func Read(r io.Reader, emit func(Event) error) error {
	return read(r, emit, true)
}

// ReadStream emits threadtime lines as they arrive. Android adds a header to each
// line of a multiline log message, so a live line can be emitted without lookahead.
func ReadStream(r io.Reader, emit func(Event) error) error {
	return read(r, emit, false)
}

func read(r io.Reader, emit func(Event) error, joinContinuations bool) error {
	if emit == nil {
		return fmt.Errorf("log event callback is required")
	}
	scanner := bufio.NewScanner(r)
	// Reserve space for a CRLF delimiter after the largest accepted physical line.
	scanner.Buffer(make([]byte, 16*1024), maxRecordBytes+2)
	scanner.Split(splitLogLines)
	var pending *Event
	var raw, message strings.Builder
	flush := func() error {
		if pending == nil {
			return nil
		}
		if raw.Len() != 0 {
			pending.Raw = raw.String()
			pending.Message = message.String()
			raw.Reset()
			message.Reset()
		}
		event := *pending
		pending = nil
		return emit(event)
	}

	var buffer string
	for scanner.Scan() {
		line := scanner.Text()
		if marker := bufferLine.FindStringSubmatch(line); marker != nil {
			if err := flush(); err != nil {
				return err
			}
			buffer = marker[1]
			continue
		}

		event, parsed := parseLine(line)
		if joinContinuations && !parsed && pending != nil && pending.Priority != "" && !datePrefix.MatchString(line) {
			if raw.Len() == 0 {
				raw.WriteString(pending.Raw)
				message.WriteString(pending.Message)
			}
			pending.Truncated = !appendLine(&raw, line) || pending.Truncated
			pending.Truncated = !appendLine(&message, line) || pending.Truncated
			continue
		}
		if err := flush(); err != nil {
			return err
		}
		if !parsed && line == "" {
			continue
		}
		event.Buffer = buffer
		if joinContinuations {
			pending = &event
		} else if err := emit(event); err != nil {
			return err
		}
	}
	if err := flush(); err != nil {
		return err
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read logcat: %w", err)
	}
	return nil
}

func splitLogLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	advance, token, err = bufio.ScanLines(data, atEOF)
	if len(token) > maxRecordBytes || token == nil && len(data) == maxRecordBytes+2 {
		return 0, nil, ErrLineTooLong
	}
	return advance, token, err
}

func parseLine(line string) (Event, bool) {
	unknown := Event{Raw: line, Message: line}
	parts := threadtime.FindStringSubmatch(line)
	if parts == nil {
		return unknown, false
	}
	timestamp := parts[1]
	date := timestamp
	if date[4] != '-' {
		// A leap year validates month and day without guessing the source year.
		date = "2000-" + date
	}
	if _, err := time.Parse("2006-01-02 15:04:05", date); err != nil {
		return unknown, false
	}
	pid, pidErr := strconv.ParseUint(parts[2], 10, 31)
	tid, tidErr := strconv.ParseUint(parts[3], 10, 31)
	if pidErr != nil || tidErr != nil {
		return unknown, false
	}
	return Event{
		Timestamp: timestamp,
		PID:       int(pid),
		TID:       int(tid),
		Priority:  Priority(parts[4]),
		Tag:       strings.TrimSpace(parts[5]),
		Message:   parts[6],
		Raw:       line,
	}, true
}

func appendLine(b *strings.Builder, line string) bool {
	remaining := maxRecordBytes - b.Len()
	if remaining == 0 {
		return false
	}
	b.WriteByte('\n')
	remaining--
	if len(line) <= remaining {
		b.WriteString(line)
		return true
	}
	for remaining > 0 && !utf8.RuneStart(line[remaining]) {
		remaining--
	}
	b.WriteString(line[:remaining])
	return false
}
