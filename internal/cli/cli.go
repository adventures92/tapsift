package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/brand"
	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/preferences"
	"github.com/adventures92/tapsift/internal/simulator"
	"github.com/adventures92/tapsift/internal/themes"
	"github.com/adventures92/tapsift/internal/tui"
	"github.com/charmbracelet/x/term"
	"github.com/muesli/cancelreader"
)

var help = `TapSift — Android Logcat and iOS Simulator unified logs.

Usage:
  tapsift [tui] [--demo | --file PATH | --device SERIAL --app PACKAGE]
  tapsift targets [--adb PATH] [--emulator PATH] [--xcrun PATH]
  tapsift boot --target ID [--timeout 3m]
  tapsift wake --target ID [--timeout 15s]
  tapsift devices [--adb PATH]
  tapsift apps --device SERIAL|ios:UDID [--adb PATH] [--xcrun PATH]
  tapsift logs [--file PATH | --demo | --device SERIAL --app PACKAGE]
  tapsift query [same source/filter options]  # bounded JSON summary
  tapsift dump --device SERIAL --app PACKAGE --output PATH
  tapsift history [list] [--history-dir DIR]
  tapsift history show --id ID [--history-dir DIR]
  tapsift query --session ID [--history-dir DIR] [filter options]
  tapsift favorites
  tapsift version [--json]

TUI appearance and experimental mirror options (screen capture starts with m):
  --mirror-renderer auto|kitty|text  Pixel video for live Android, text snapshots in demo
  --ffmpeg PATH                    FFmpeg executable for pixel video (default PATH lookup)
  --mirror-quality sharp|economy   Sharp 720p (default) or economy 480p video
  --save-dialog auto|native|terminal Native macOS Save dialog or terminal path entry
  --no-animation                   Disable the brief centered startup animation
  --theme NAME                     Built-in palette (default github-dark) or terminal
  --theme-file PATH                Import an exported XML .itermcolors palette

Built-in themes:
  ` + strings.Join(themes.Names(), "\n  ") + `
  terminal (use the terminal ANSI palette)

Log options:
  --level all|V|D|I|W|E|F Minimum displayed severity (default V)
  --tag TAG              Exact tag (repeatable, OR)
  --text TEXT            Case-insensitive message/tag substring
  --regex PATTERN        Go regular expression on message/tag
  --limit N              Latest matching records returned, 1..2000 (default 100)
  --max-bytes N          Output budget, 1024..4194304 (default 16384)
  --format text|json|raw Query defaults to JSON; dump defaults to threadtime raw
  --summary              Aggregate retained matching records
  --all                  Explicitly capture all device apps
  --file -               Read stdin in logs/query/dump; TUI needs a regular file
  --save                 Save unfiltered source records in private, bounded history
  --session ID           Use saved history for TUI, logs or query
  --history-dir DIR      Override the local history directory
  --output PATH         Write a private file, refusing overwrite

Snapshots read current Android buffers or the last 5m of persisted Simulator logs.
Use --device ios:UDID with --app BUNDLE_ID or explicit --all for Simulator snapshots.
Live capture is in the TUI.
Pass --app for snapshots on AVDs remembered by name; emulator serials can change.
Filtering happens before retaining the latest 2000 matching records.
Raw dump creates PATH and PATH.meta.json; metadata reports omitted/evicted records.
No account, AI API key, or Android Studio required. SDK/MCP are planned.
`

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// Run keeps the noninteractive command contract separate from terminal rendering.
func Run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, demo []byte) error {
	if len(args) > 0 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		_, err := io.WriteString(out, brand.Banner()+"\n"+help)
		return err
	}
	command := "tui"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	if command != "tui" {
		// Interactive SIGINT belongs to the TUI's confirmation handler.
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
	}
	switch command {
	case "targets", "boot", "wake":
		return runTargets(ctx, command, args, out, errOut)
	case "history":
		return runHistory(args, out, errOut)
	case "version":
		return runVersion(args, out, errOut)
	}
	if command == "favorites" {
		if len(args) != 0 {
			return errors.New("favorites takes no arguments")
		}
		p, err := preferences.DefaultPath()
		if err != nil {
			return err
		}
		cfg, err := preferences.Load(p)
		if err != nil {
			return err
		}
		return writeJSON(out, cfg)
	}
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(errOut)
	adbPath := fs.String("adb", "", "ADB executable")
	var emulatorPath string
	var mirrorRenderer, mirrorQuality, saveDialog, ffmpegPath string
	var noAnimation bool
	var themeName, themeFile string
	xcrunPath := fs.String("xcrun", "", "xcrun executable for iOS Simulator")
	if command == "tui" {
		fs.StringVar(&emulatorPath, "emulator", "", "Android Emulator executable")
		fs.StringVar(&mirrorRenderer, "mirror-renderer", "auto", "Mirror renderer: auto, kitty, or text")
		fs.StringVar(&ffmpegPath, "ffmpeg", "", "FFmpeg executable for live video")
		fs.StringVar(&mirrorQuality, "mirror-quality", "sharp", "Mirror video quality: sharp or economy")
		fs.StringVar(&saveDialog, "save-dialog", "auto", "Save destination: auto, native, or terminal")
		fs.BoolVar(&noAnimation, "no-animation", false, "Disable startup animation")
		fs.StringVar(&themeName, "theme", "github-dark", "Built-in theme or terminal palette")
		fs.StringVar(&themeFile, "theme-file", "", "Exported .itermcolors palette")
	}
	historyDir := fs.String("history-dir", "", "Private history directory")
	sessionID := fs.String("session", "", "Saved session ID")
	save := fs.Bool("save", false, "Save unfiltered source records in local history")
	device := fs.String("device", "", "Android serial or ios:UDID")
	app := fs.String("app", "", "Application package or simulator bundle identifier")
	file := fs.String("file", "", "Offline threadtime file, or - for stdin")
	demoMode := fs.Bool("demo", false, "Synthetic offline demo")
	all := fs.Bool("all", false, "All device apps")
	level := fs.String("level", "V", "Minimum displayed severity")
	text := fs.String("text", "", "Substring filter")
	regex := fs.String("regex", "", "Regex filter")
	limitDefault, budgetDefault := 100, 16384
	formatDefault := "text"
	if command == "query" {
		formatDefault = "json"
	}
	if command == "dump" {
		limitDefault, budgetDefault, formatDefault = 2000, 4*1024*1024, "raw"
	}
	limit := fs.Int("limit", limitDefault, "Maximum records returned")
	budget := fs.Int("max-bytes", budgetDefault, "Maximum output bytes")
	format := fs.String("format", formatDefault, "text or json")
	summary := fs.Bool("summary", command == "query", "Aggregate results")
	output := fs.String("output", "", "New private output file")
	var tags stringList
	fs.Var(&tags, "tag", "Exact tag, repeatable")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	var emptySelector string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "session", "app", "device", "file":
			if f.Value.String() == "" {
				emptySelector = f.Name
			}
		}
	})
	if emptySelector != "" {
		return fmt.Errorf("--%s requires a nonempty value", emptySelector)
	}
	allowed := map[string]map[string]bool{
		"devices": {"adb": true},
		"apps":    {"adb": true, "device": true, "xcrun": true},
		"tui":     {"adb": true, "device": true, "app": true, "demo": true, "file": true, "save": true, "session": true, "history-dir": true, "emulator": true, "xcrun": true, "mirror-renderer": true, "mirror-quality": true, "save-dialog": true, "ffmpeg": true, "no-animation": true, "theme": true, "theme-file": true},
	}
	if flags, ok := allowed[command]; ok {
		var invalid string
		fs.Visit(func(f *flag.Flag) {
			if !flags[f.Name] && invalid == "" {
				invalid = f.Name
			}
		})
		if invalid != "" {
			return fmt.Errorf("--%s is not supported by %s", invalid, command)
		}
	}
	if *sessionID != "" && (*demoMode || *file != "" || *device != "" || *app != "" || *all || *save || command == "dump") {
		return errors.New("--session is a replay source for tui, logs or query and cannot be combined with another source or --save")
	}
	if (*demoMode || *file != "") && (*device != "" || *app != "" || *all) {
		return errors.New("offline input cannot be combined with device/app scope")
	}
	client := adb.New(devices.New(devices.Config{ADBPath: *adbPath}).ADBPath())
	operationCtx, cancelOperation := context.WithTimeout(ctx, 30*time.Second)
	defer cancelOperation()
	switch command {
	case "devices":
		devices, err := client.Devices(operationCtx)
		if err != nil {
			return err
		}
		return writeJSON(out, devices)
	case "apps":
		if *device == "" {
			return errors.New("apps requires --device SERIAL or --device ios:UDID")
		}
		if udid, ok := strings.CutPrefix(*device, "ios:"); ok {
			apps, err := simulator.New(*xcrunPath).Apps(operationCtx, udid)
			if err != nil {
				return err
			}
			return writeJSON(out, apps)
		}
		client, err := selectedClient(operationCtx, client, *device)
		if err != nil {
			return err
		}
		packages, err := client.Packages(operationCtx, *device)
		if err != nil {
			return err
		}
		return writeJSON(out, packages)
	case "tui":
		if *file == "-" {
			return errors.New("use logs or query for stdin; TUI requires a file path")
		}
		if *all {
			return errors.New("TUI requires app selection; use logs --all for all-device snapshots")
		}
		if *demoMode && *file != "" {
			return errors.New("choose --demo or --file")
		}
		return tui.Run(ctx, tui.Options{
			ADBPath: *adbPath, Device: *device, App: *app, File: *file, Demo: *demoMode, DemoLog: demo,
			HistoryDir: *historyDir, Session: *sessionID, Save: *save, EmulatorPath: emulatorPath, XcrunPath: *xcrunPath,
			MirrorRenderer: mirrorRenderer, FFmpegPath: ffmpegPath,
			MirrorQuality: mirrorQuality, SaveDialog: saveDialog,
			NoAnimation: noAnimation,
			Theme:       themeName, ThemeFile: themeFile,
		})
	case "logs", "query", "dump":
	default:
		return fmt.Errorf("unknown command %q; run tapsift --help", command)
	}
	if *limit < 1 || *limit > 2000 {
		return errors.New("--limit must be 1..2000")
	}
	if *budget < 1024 || *budget > 4*1024*1024 {
		return errors.New("--max-bytes must be 1024..4194304")
	}
	if *format != "json" && *format != "text" && *format != "raw" {
		return errors.New("--format must be text, json, or raw")
	}
	if *summary && *format == "raw" {
		return errors.New("--summary cannot be combined with raw format")
	}
	if *demoMode && *file != "" {
		return errors.New("choose --demo or --file")
	}
	if *all && *app != "" {
		return errors.New("choose --app or --all")
	}
	if command == "dump" && *output == "" {
		return errors.New("dump requires --output PATH")
	}
	var priority logcat.Priority
	var err error
	if !strings.EqualFold(*level, "all") {
		priority, err = logcat.ParsePriority(*level)
		if err != nil {
			return err
		}
	}
	matcher, err := (logcat.Filter{MinPriority: priority, Tags: tags, Text: *text, Regex: *regex}).Compile()
	if err != nil {
		return err
	}
	store := logcat.NewStore(2000)
	read, totalMatched, unparsed, truncated := 0, 0, 0, 0
	emit := func(event logcat.Event) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		read++
		if event.Priority == "" {
			unparsed++
		}
		if event.Truncated {
			truncated++
		}
		if matcher.Match(event) {
			totalMatched++
			store.Add(event)
		}
		return nil
	}
	source, err := openSource(ctx, operationCtx, client, sourceOptions{
		device: *device, app: *app, all: *all, file: *file, demo: *demoMode, session: *sessionID, historyDir: *historyDir, xcrun: *xcrunPath,
	}, demo, in)
	if err != nil {
		return err
	}
	if source.close != nil {
		defer source.close()
	}
	result := response{
		SchemaVersion: 1, Source: source.metadata.Source, Scope: source.metadata.Scope, Device: source.metadata.Device,
		Target: source.metadata.Target, App: source.metadata.App, UID: source.metadata.UID, Window: source.window, CompleteInput: true,
	}
	if *sessionID != "" {
		result.Source = "history"
		result.History = &source.metadata
		result.CompleteInput = source.metadata.Status == history.StatusCompleted && source.metadata.Dropped == 0 && source.metadata.LostPrefix == 0 && !source.metadata.PartialTail
	}
	if *save {
		result.History, err = saveSource(*historyDir, source, emit)
	} else {
		err = source.read(emit)
	}
	if err != nil {
		return err
	}
	retained := store.Snapshot()
	matched := retained
	result.Read, result.Retained, result.Evicted, result.Matched = read, len(retained), store.Evicted(), len(matched)
	result.TotalMatched, result.Unparsed, result.Truncated = totalMatched, unparsed, truncated
	result.RetainedBytes = store.Bytes()
	if *summary {
		s := boundedSummary(matched)
		result.Summary = &s
	} else {
		start := max(0, len(matched)-*limit)
		result.Events = matched[start:]
		result.Omitted = start
	}
	data, encoded, err := encodeResponse(result, *format, *budget)
	if err != nil {
		return err
	}
	if *output != "" {
		if *format != "raw" {
			return writePrivate(*output, data)
		}
		encoded.Events = nil
		metadata, marshalErr := marshalJSON(encoded)
		if marshalErr != nil {
			return marshalErr
		}
		if err := writePrivate(*output, data); err != nil {
			return err
		}
		if err := writePrivate(*output+".meta.json", append(metadata, '\n')); err != nil {
			_ = os.Remove(*output)
			return err
		}
		_, err = fmt.Fprintf(errOut, "Saved %s and %s.meta.json (matched=%d retained=%d evicted=%d omitted=%d truncated=%t)\n", logcat.SafeText(*output), logcat.SafeText(*output), encoded.TotalMatched, encoded.Retained, encoded.Evicted, encoded.Omitted, encoded.OutputTruncated)
		return err
	}
	if *format == "raw" {
		encoded.Events = nil
		if err := writeJSON(errOut, encoded); err != nil {
			return err
		}
	}
	_, err = out.Write(data)
	return err
}

type response struct {
	History         *history.Metadata `json:"history,omitempty"`
	SchemaVersion   int               `json:"schema_version"`
	Source          string            `json:"source"`
	Scope           string            `json:"scope"`
	Device          string            `json:"device,omitempty"`
	Target          string            `json:"target,omitempty"`
	App             string            `json:"app,omitempty"`
	UID             *uint32           `json:"uid,omitempty"`
	Window          string            `json:"snapshot_window,omitempty"`
	CompleteInput   bool              `json:"complete_input"`
	Read            int               `json:"records_read"`
	Retained        int               `json:"records_retained"`
	RetainedBytes   int               `json:"retained_text_bytes"`
	Evicted         uint64            `json:"evicted_records"`
	Matched         int               `json:"matched_retained_records"`
	TotalMatched    int               `json:"matched_records"`
	Unparsed        int               `json:"unparsed_records"`
	Truncated       int               `json:"truncated_records"`
	Omitted         int               `json:"omitted_records"`
	OutputTruncated bool              `json:"output_truncated"`
	Summary         *summaryResult    `json:"summary,omitempty"`
	Events          []logcat.Event    `json:"-"`
}

type wireEvent struct {
	Timestamp string          `json:"timestamp,omitempty"`
	PID       int             `json:"pid"`
	TID       int             `json:"tid"`
	Priority  logcat.Priority `json:"priority,omitempty"`
	Tag       string          `json:"tag,omitempty"`
	Message   string          `json:"message"`
	Buffer    string          `json:"buffer,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
}

func projectEvent(e logcat.Event) wireEvent {
	return wireEvent{e.Timestamp, e.PID, e.TID, e.Priority, e.Tag, e.Message, e.Buffer, e.Truncated}
}

type tagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}
type summaryResult struct {
	Total           int                     `json:"total"`
	Unparsed        int                     `json:"unparsed"`
	Truncated       int                     `json:"truncated"`
	ByPriority      map[logcat.Priority]int `json:"by_priority"`
	TopTags         []tagCount              `json:"top_tags"`
	Errors          []logcat.ErrorGroup     `json:"error_groups"`
	OmittedTags     int                     `json:"omitted_tags"`
	OmittedGroups   int                     `json:"omitted_error_groups"`
	MessagePreviews bool                    `json:"message_previews"`
}

func boundedSummary(events []logcat.Event) summaryResult {
	s := logcat.Summarize(events)
	r := summaryResult{Total: s.Total, Unparsed: s.Unparsed, Truncated: s.Truncated, ByPriority: s.ByPriority, MessagePreviews: true}
	for tag, count := range s.ByTag {
		r.TopTags = append(r.TopTags, tagCount{preview(tag, 120), count})
	}
	sort.Slice(r.TopTags, func(i, j int) bool {
		if r.TopTags[i].Count == r.TopTags[j].Count {
			return r.TopTags[i].Tag < r.TopTags[j].Tag
		}
		return r.TopTags[i].Count > r.TopTags[j].Count
	})
	if len(r.TopTags) > 10 {
		r.OmittedTags = len(r.TopTags) - 10
		r.TopTags = r.TopTags[:10]
	}
	r.Errors = s.Errors
	if len(r.Errors) > 10 {
		r.OmittedGroups = len(r.Errors) - 10
		r.Errors = r.Errors[:10]
	}
	for i := range r.Errors {
		r.Errors[i].Message = preview(r.Errors[i].Message, 400)
		r.Errors[i].Tag = preview(r.Errors[i].Tag, 120)
	}
	return r
}

func preview(s string, n int) string {
	r := []rune(logcat.SafeText(s))
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}

func encodeResponse(r response, format string, budget int) ([]byte, response, error) {
	// Admit a contiguous suffix using per-record encoding before serializing the
	// envelope. This bounds allocations even when a large input has a tiny budget.
	remaining := budget
	if format != "raw" {
		base := r
		base.Events = nil
		base.Omitted += len(r.Events)
		base.OutputTruncated = true
		if format == "json" {
			metadata, err := marshalJSON(base)
			if err != nil {
				return nil, r, err
			}
			remaining -= len(metadata) + len(`,"events":[]`) + 4
		} else {
			remaining -= len(textHeader(base)) + 1
		}
	}
	first := len(r.Events)
	for i := len(r.Events) - 1; i >= 0; i-- {
		b, err := encodeEvent(r.Events[i], format)
		if err != nil {
			return nil, r, err
		}
		cost := len(b) + 1
		if format == "raw" {
			cost = len(b)
			if r.Events[i].Buffer != "" && (i == len(r.Events)-1 || r.Events[i].Buffer != r.Events[i+1].Buffer) {
				cost += len(bufferMarker(r.Events[i].Buffer))
			}
		}
		if cost > remaining {
			break
		}
		remaining -= cost
		first = i
	}
	if first > 0 {
		r.Omitted += first
		r.OutputTruncated = true
		r.Events = r.Events[first:]
	}
	for {
		var b []byte
		var err error
		if format == "json" {
			b, err = marshalJSON(r)
			b = append(b, '\n')
		} else if format == "raw" {
			var buf bytes.Buffer
			previousBuffer := ""
			for _, e := range r.Events {
				if e.Buffer != "" && e.Buffer != previousBuffer {
					buf.WriteString(bufferMarker(e.Buffer))
				}
				previousBuffer = e.Buffer
				line, encodeErr := encodeEvent(e, format)
				if encodeErr != nil {
					return nil, r, encodeErr
				}
				buf.Write(line)
			}
			b = buf.Bytes()
		} else {
			var buf bytes.Buffer
			buf.WriteString(textHeader(r))
			if r.Summary != nil {
				b, err = marshalJSON(r.Summary)
				buf.Write(b)
				buf.WriteByte('\n')
			} else {
				for _, e := range r.Events {
					fmt.Fprintf(&buf, "%s %s %-20s %s\n", preview(e.Timestamp, 40), e.Priority, preview(e.Tag, 40), logcat.SafeText(e.Message))
				}
			}
			b = buf.Bytes()
		}
		if err != nil {
			return nil, r, err
		}
		if len(b) <= budget {
			return b, r, nil
		}
		r.OutputTruncated = true
		if len(r.Events) > 0 {
			r.Events = r.Events[1:]
			r.Omitted++
			continue
		}
		if r.Summary != nil && len(r.Summary.Errors) > 0 {
			r.Summary.Errors = r.Summary.Errors[:len(r.Summary.Errors)-1]
			r.Summary.OmittedGroups++
			continue
		}
		if r.Summary != nil && len(r.Summary.TopTags) > 0 {
			r.Summary.TopTags = r.Summary.TopTags[:len(r.Summary.TopTags)-1]
			r.Summary.OmittedTags++
			continue
		}
		return nil, r, errors.New("output metadata exceeds --max-bytes budget")
	}
}

func textHeader(r response) string {
	session := ""
	if r.History != nil {
		session = fmt.Sprintf(" session=%s status=%s saved=%d dropped=%d lost_prefix=%d", r.History.ID, r.History.Status, r.History.Saved, r.History.Dropped, r.History.LostPrefix)
	}
	return fmt.Sprintf("source=%s scope=%s%s read=%d retained=%d evicted=%d matched=%d omitted=%d output_truncated=%t\n", r.Source, r.Scope, session, r.Read, r.Retained, r.Evicted, r.Matched, r.Omitted, r.OutputTruncated)
}

func bufferMarker(buffer string) string {
	return "--------- beginning of " + logcat.SafeText(buffer) + "\n"
}

func readInput(ctx context.Context, r io.Reader, emit func(logcat.Event) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if file, ok := r.(*os.File); ok {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.Mode()&(os.ModeNamedPipe|os.ModeSocket) != 0 || term.IsTerminal(file.Fd()) {
			return readCancelableFile(ctx, file, emit)
		}
	}
	if closer, ok := r.(io.ReadCloser); ok {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}
	err := logcat.Read(r, emit)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func readCancelableFile(ctx context.Context, file *os.File, emit func(logcat.Event) error) (result error) {
	reader, err := cancelreader.NewReader(file)
	if err != nil {
		return fmt.Errorf("prepare cancelable input: %w", err)
	}
	finished := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		reader.Cancel()
		close(finished)
	})
	defer func() {
		if !stop() {
			<-finished
		}
		result = errors.Join(result, reader.Close())
	}()
	result = logcat.Read(reader, emit)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return result
}

func encodeEvent(e logcat.Event, format string) ([]byte, error) {
	if format == "json" {
		return marshalJSON(projectEvent(e))
	}
	if format == "raw" {
		return []byte(logcat.SafeRawText(e.Raw) + "\n"), nil
	}
	return []byte(fmt.Sprintf("%s %s %-20s %s\n", preview(e.Timestamp, 40), e.Priority, preview(e.Tag, 40), logcat.SafeText(e.Message))), nil
}

func marshalJSON(v any) ([]byte, error) {
	if r, ok := v.(response); ok {
		type envelope response
		events := make([]wireEvent, 0, len(r.Events))
		for _, e := range r.Events {
			events = append(events, projectEvent(e))
		}
		v = struct {
			envelope
			Events []wireEvent `json:"events,omitempty"`
		}{envelope(r), events}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	// Escape C1 and direction controls too: JSON's usual C0 escaping is not
	// sufficient when agents or people print structured output in a terminal.
	var safe bytes.Buffer
	for _, r := range string(b) {
		if r >= 0x7f && r <= 0x9f || r == 0x061c || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			fmt.Fprintf(&safe, "\\u%04x", r)
		} else {
			safe.WriteRune(r)
		}
	}
	return safe.Bytes(), nil
}

func writeJSON(out io.Writer, v any) error {
	b, err := marshalJSON(v)
	if err != nil {
		return err
	}
	_, err = out.Write(append(b, '\n'))
	return err
}

func writePrivate(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(path)
		return writeErr
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return closeErr
	}
	return nil
}
