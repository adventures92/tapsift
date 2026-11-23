package logcat

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReadThreadtime(t *testing.T) {
	input := strings.Join([]string{
		"unrecognized preamble",
		"--------- beginning of main",
		"2026-11-18 09:00:00.001   12   34 E My:Network:  bad response",
		"\tat App.request(App.kt:13)",
		"",
		"Caused by: timeout",
		"11-18 99:00:00.100  12  34 E Bogus: bad time",
		"11-18 09:00:00.100 9999999999 1 W Bogus: bad ID",
		"--------- switch to crash",
		"02-29 09:00:01.234567    0   33 F Runtime : done",
	}, "\r\n")
	events := readEvents(t, input)
	if len(events) != 5 {
		t.Fatalf("got %d events, want 5", len(events))
	}
	if events[0].Priority != "" || events[2].Priority != "" || events[3].Priority != "" {
		t.Fatalf("unparsed input gained a priority: %#v", events)
	}
	first := events[1]
	if first.Timestamp != "2026-11-18 09:00:00.001" || first.Buffer != "main" ||
		first.PID != 12 || first.TID != 34 || first.Priority != Error || first.Tag != "My:Network" {
		t.Fatalf("metadata changed: %#v", first)
	}
	wantMessage := " bad response\n\tat App.request(App.kt:13)\n\nCaused by: timeout"
	if first.Message != wantMessage || !strings.HasSuffix(first.Raw, wantMessage) {
		t.Fatalf("continuations changed: %#v", first)
	}
	last := events[4]
	if last.Timestamp != "02-29 09:00:01.234567" || last.Buffer != "crash" || last.Tag != "Runtime" || last.PID != 0 {
		t.Fatalf("last event: %#v", last)
	}
}

func TestReadKeepsMultilineRecordBounded(t *testing.T) {
	const header = "11-18 09:00:00.001 12 34 W Job: x\n"
	line := strings.Repeat("é", 1000) + "\n"
	events := readEvents(t, header+strings.Repeat(line, 50)+header)
	if len(events) != 2 || !events[0].Truncated || events[1].Truncated {
		t.Fatalf("unexpected truncation flags for %d events", len(events))
	}
	if len(events[0].Raw) > maxRecordBytes || len(events[0].Message) > maxRecordBytes || !utf8.ValidString(events[0].Raw) {
		t.Fatal("truncated record exceeds the bound or cuts a UTF-8 character")
	}
	var received int
	err := Read(strings.NewReader(header+strings.Repeat("x", 2*maxRecordBytes)), func(Event) error {
		received++
		return nil
	})
	if !errors.Is(err, ErrLineTooLong) || received != 1 {
		t.Fatalf("oversized physical line must surface a read error after valid data, got %d events and %v", received, err)
	}
}

func TestReadPropagatesCallbackError(t *testing.T) {
	const row = "11-18 09:00:00.001 12 34 I Job: ready\n"
	stopped := errors.New("stopped")
	err := Read(strings.NewReader(row+row), func(Event) error { return stopped })
	if !errors.Is(err, stopped) {
		t.Fatalf("got %v, want callback error", err)
	}
}

func TestFilter(t *testing.T) {
	matcher, err := (Filter{MinPriority: Warn, Tags: []string{"Api", "Auth"}, Text: "unauthorized", Regex: `\b401\b`}).Compile()
	if err != nil {
		t.Fatal(err)
	}
	want := []bool{true, false, false, false, false, true}
	events := []Event{
		{Priority: Error, Tag: "Api", Message: "HTTP 401 Unauthorized"},
		{Priority: Info, Tag: "Api", Message: "HTTP 401 Unauthorized"},
		{Priority: Error, Tag: "api", Message: "HTTP 401 Unauthorized"},
		{Priority: Error, Tag: "Auth", Message: "HTTP 503 Unauthorized"},
		{Priority: Error, Tag: "Auth", Message: "HTTP 401 Unknown"},
		{Priority: Assert, Tag: "Auth", Message: "HTTP 401 Unauthorized"},
	}
	for i, event := range events {
		if got := matcher.Match(event); got != want[i] {
			t.Errorf("event %d match %v, want %v", i, got, want[i])
		}
	}
	if _, err := (Filter{Regex: "["}).Compile(); err == nil {
		t.Fatal("invalid regex accepted")
	}
}

func TestStoreEvictionsAndClear(t *testing.T) {
	store := NewStore(2)
	for _, message := range []string{"oldest", "older", "previous", "latest"} {
		store.Add(Event{Message: message})
	}
	if store.Evicted() != 2 || store.Len() != 2 {
		t.Fatalf("len %d and evicted %d", store.Len(), store.Evicted())
	}
	if got := store.Snapshot(); !reflect.DeepEqual(got, []Event{{Message: "previous"}, {Message: "latest"}}) {
		t.Fatalf("snapshot not in arrival order: %#v", got)
	}
	store.Clear()
	if store.Len() != 0 || store.Bytes() != 0 || store.Evicted() != 0 {
		t.Fatalf("clear did not reset the store: %d events, %d bytes, %d evictions", store.Len(), store.Bytes(), store.Evicted())
	}
	for _, event := range store.events {
		if event != (Event{}) {
			t.Fatal("clear retained an event in the backing array")
		}
	}
}

func TestStoreEnforcesCountAndByteBounds(t *testing.T) {
	store := NewBoundedStore(3, 16)
	first := Event{Raw: "ab", Message: "é", Tag: "T", Timestamp: "x"}
	second := Event{Message: "12345"}
	third := Event{Buffer: "crash"}
	for _, event := range []Event{first, second, third} {
		store.Add(event)
	}
	if store.Bytes() != 16 || store.Len() != 3 || store.Evicted() != 0 {
		t.Fatalf("exactly full store: %d bytes, %d events, %d evictions", store.Bytes(), store.Len(), store.Evicted())
	}
	fourth := Event{Message: "123456789"}
	store.Add(fourth)
	if got := store.Snapshot(); !reflect.DeepEqual(got, []Event{third, fourth}) || store.Bytes() != 14 || store.Evicted() != 2 {
		t.Fatalf("byte eviction: %#v, %d bytes, %d evictions", got, store.Bytes(), store.Evicted())
	}
	if store.events[1] != (Event{}) {
		t.Fatal("evicted event retained in the backing array")
	}
	store.Add(Event{Raw: strings.Repeat("a", 17)})
	if got := store.Snapshot(); !reflect.DeepEqual(got, []Event{third, fourth}) || store.Bytes() != 14 || store.Evicted() != 3 {
		t.Fatalf("oversized event displaced history: %#v, %d bytes, %d evictions", got, store.Bytes(), store.Evicted())
	}
	fifth := Event{Tag: "io"}
	sixth := Event{PID: 7}
	store.Add(fifth)
	store.Add(sixth)
	if got := store.Snapshot(); !reflect.DeepEqual(got, []Event{fourth, fifth, sixth}) || store.Bytes() != 11 || store.Evicted() != 4 {
		t.Fatalf("count eviction: %#v, %d bytes, %d evictions", got, store.Bytes(), store.Evicted())
	}
}

func TestStoreDefaultLimitsLargeEvents(t *testing.T) {
	store := NewStore(10_000)
	payload := strings.Repeat("x", maxRecordBytes)
	event := Event{Raw: payload, Message: payload}
	want := DefaultHistoryBytes / (2 * maxRecordBytes)
	for range want + 2 {
		store.Add(event)
	}
	if store.Bytes() != DefaultHistoryBytes || store.Len() != want || store.Evicted() != 2 {
		t.Fatalf("default store: %d bytes, %d events, %d evictions", store.Bytes(), store.Len(), store.Evicted())
	}
}

func TestSummaryGroupsDistinctErrors(t *testing.T) {
	summary := Summarize([]Event{
		{Priority: Error, Tag: "Api", Message: "timeout", Timestamp: "first"},
		{Priority: Warn, Tag: "Api", Message: "timeout"},
		{Priority: Fatal, Tag: "Api", Message: "timeout"},
		{Priority: Error, Tag: "Api", Message: "timeout", Timestamp: "last"},
		{Message: "unknown", Truncated: true},
	})
	if summary.Total != 5 || summary.Unparsed != 1 || summary.Truncated != 1 ||
		summary.ByTag["Api"] != 4 || summary.ByPriority[Warn] != 1 {
		t.Fatalf("summary counts: %#v", summary)
	}
	if len(summary.Errors) != 2 || summary.Errors[0].Count != 2 ||
		summary.Errors[0].First != "first" || summary.Errors[0].Last != "last" || summary.Errors[1].Priority != Fatal {
		t.Fatalf("summary groups: %#v", summary.Errors)
	}
}

func TestSafeTextRemovesTerminalControls(t *testing.T) {
	got := SafeText("\x1b]52;data\a\u009b2J\r\u202e\n\ttext")
	if got != "�]52;data��2J��\n\ttext" {
		t.Fatalf("terminal controls were retained or whitespace changed: %q", got)
	}
}

func readEvents(t *testing.T, input string) []Event {
	t.Helper()
	var events []Event
	if err := Read(strings.NewReader(input), func(event Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return events
}
