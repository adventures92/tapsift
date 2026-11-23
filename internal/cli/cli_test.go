package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

const sample = "2026-11-18 12:04:11.001  8102  8120 I Lifecycle: Started\n2026-11-18 12:04:11.015  8102  8124 E Network: timeout\n2026-11-18 12:04:11.016  8102  8124 E Network: timeout\n"

func invoke(t *testing.T, args ...string) ([]byte, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := Run(context.Background(), args, strings.NewReader(sample), &out, &errOut, []byte(sample))
	return out.Bytes(), err
}

func TestQuerySummary(t *testing.T) {
	b, err := invoke(t, "query", "--demo", "--level", "E")
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Read    int           `json:"records_read"`
		Matched int           `json:"matched_records"`
		Summary summaryResult `json:"summary"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if r.Read != 3 || r.Matched != 2 || r.Summary.Total != 2 || len(r.Summary.Errors) != 1 || r.Summary.Errors[0].Count != 2 {
		t.Fatalf("wrong summary: %s", b)
	}
}

func TestDumpRoundTripAndPrivateFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.log")
	if _, err := invoke(t, "dump", "--demo", "--output", path); err != nil {
		t.Fatal(err)
	}
	b, err := invoke(t, "query", "--file", path)
	if err != nil {
		t.Fatal(err)
	}
	var r response
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if r.Read != 3 || r.Matched != 3 {
		t.Fatalf("round-trip lost records: %s", b)
	}
	for _, p := range []string{path, path + ".meta.json"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("private file mode: %v", info.Mode())
		}
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := invoke(t, "dump", "--demo", "--output", path); err == nil {
		t.Fatal("overwrote existing capture")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("existing capture changed")
	}
}

func TestMetadataConflictLeavesExistingFileAndNoPartialDump(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.log")
	if err := os.WriteFile(path+".meta.json", []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := invoke(t, "dump", "--demo", "--output", path); err == nil {
		t.Fatal("expected sidecar conflict")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left partial dump")
	}
	b, _ := os.ReadFile(path + ".meta.json")
	if string(b) != "existing" {
		t.Fatal("existing sidecar changed")
	}
}

func TestOutputBudgetAndProjection(t *testing.T) {
	var source strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&source, "2026-11-18 12:04:11.001  8102  8124 E Tag: %s\n", strings.Repeat("a", 200))
	}
	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"logs", "--file", "-", "--format", "json", "--max-bytes", "1024", "--limit", "100"}, strings.NewReader(source.String()), &out, &errOut, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Len() > 1024 {
		t.Fatalf("budget exceeded: %d", out.Len())
	}
	var r map[string]any
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r["output_truncated"] != true {
		t.Fatalf("missing truncation signal: %s", out.Bytes())
	}
	if bytes.Contains(out.Bytes(), []byte(`"raw"`)) {
		t.Fatal("duplicate raw bytes in agent output")
	}
}

func TestFilterBeforeBoundedRetention(t *testing.T) {
	var source strings.Builder
	source.WriteString("2026-11-18 12:04:11.001  8102  8124 E Network: rare error\n")
	for i := 0; i < 2100; i++ {
		source.WriteString("2026-11-18 12:04:11.002  8102  8124 I Tag: noise\n")
	}
	var out bytes.Buffer
	err := Run(context.Background(), []string{"query", "--file", "-", "--level", "E"}, strings.NewReader(source.String()), &out, &bytes.Buffer{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var r response
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.TotalMatched != 1 || r.Evicted != 0 {
		t.Fatalf("rare error lost: %s", out.Bytes())
	}
}

func TestInvalidFiltersAndAmbiguousSourceFailBeforeADB(t *testing.T) {
	for _, args := range [][]string{{"logs", "--regex", "[", "--adb", "must-not-run"}, {"query", "--demo", "--app", "example.app"}, {"logs", "--all", "--app", "example.app"}, {"query", "--limit", "2001"}, {"dump", "--demo"}} {
		if _, err := invoke(t, args...); err == nil {
			t.Fatalf("expected rejection: %v", args)
		}
	}
}

func TestTerminalControlsEscapedWithoutChangingJSONValues(t *testing.T) {
	value := "\u009b31m\u202esecret\x1b[2J"
	b, err := marshalJSON(map[string]string{"message": value})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("\u009b")) || bytes.Contains(b, []byte("\u202e")) || bytes.ContainsRune(b, '\x1b') {
		t.Fatal("terminal controls present")
	}
	var decoded map[string]string
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["message"] != value {
		t.Fatal("JSON value changed")
	}
}

func TestIdleStdinCancellation(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, []string{"query", "--file", "-"}, r, &bytes.Buffer{}, &bytes.Buffer{}, nil) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stdin ignored cancellation")
	}
}

func TestRawBudgetAndBufferRoundTrip(t *testing.T) {
	events := []logcat.Event{{Buffer: "main", Raw: strings.TrimSpace(strings.Split(sample, "\n")[0])}, {Buffer: "crash", Raw: strings.TrimSpace(strings.Split(sample, "\n")[1])}}
	b, r, err := encodeResponse(response{Events: events}, "raw", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if r.Omitted != 0 {
		t.Fatalf("unnecessary omission: %+v", r)
	}
	var buffers []string
	if err := logcat.Read(bytes.NewReader(b), func(e logcat.Event) error { buffers = append(buffers, e.Buffer); return nil }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(buffers, ",") != "main,crash" {
		t.Fatalf("buffer identities lost: %v", buffers)
	}
	one := response{Events: []logcat.Event{{Raw: strings.Repeat("a", 539)}}}
	b, r, err = encodeResponse(one, "raw", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 540 || r.Omitted != 0 {
		t.Fatalf("raw budget incorrectly reserved metadata: bytes=%d omitted=%d", len(b), r.Omitted)
	}
}

func TestControlHeavyDumpStillReplaysWithinParserBound(t *testing.T) {
	source := "2026-11-18 12:04:11.001  8102  8124 E Tag: " + strings.Repeat("\x01", 23000) + "\n"
	path := filepath.Join(t.TempDir(), "control.log")
	err := Run(context.Background(), []string{"dump", "--file", "-", "--output", path}, strings.NewReader(source), &bytes.Buffer{}, &bytes.Buffer{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := invoke(t, "query", "--file", path)
	if err != nil {
		t.Fatal(err)
	}
	var r response
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if r.TotalMatched != 1 {
		t.Fatalf("record lost: %s", b)
	}
}
