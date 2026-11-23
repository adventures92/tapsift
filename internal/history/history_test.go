package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

func repository(t *testing.T, limits Limits) (*Repository, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "history")
	repo, err := New(dir, limits)
	if err != nil {
		t.Fatal(err)
	}
	return repo, dir
}

func demo() Metadata {
	return Metadata{Source: "demo", Scope: "synthetic"}
}

func begin(t *testing.T, repo *Repository, metadata Metadata) *Writer {
	t.Helper()
	writer, err := repo.Begin(metadata)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close(StatusInterrupted) })
	return writer
}

func TestPrivateSessionLifecycle(t *testing.T) {
	repo, dir := repository(t, Limits{})
	list, err := repo.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("missing history: %v %v", list, err)
	}
	if _, err = os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("listing created the history directory: %v", err)
	}

	uid := uint32(10042)
	first := begin(t, repo, Metadata{
		Source: "adb", Scope: "app_uid", Device: "emulator-5554",
		Target: "avd:demo", App: "com.example.app", UID: &uid,
		LostPrefix: 5, StartedAt: time.Now().Add(-time.Minute),
	})
	uid = 99
	if err := first.Close(StatusRecording); err == nil {
		t.Fatal("accepted recording as a final status")
	}
	events := []logcat.Event{
		{Timestamp: "11-18 10:00:00.000", PID: 12, TID: 15, Tag: "Network",
			Message: "Hello\nWorld", Raw: "11-18 10:00:00.000 12 15 I Network: Hello\nWorld", Buffer: "main",
			Priority: logcat.Info, Truncated: true},
		{Message: "unparsed", Raw: "unparsed"},
	}
	if err := first.AppendBatch(events); err != nil {
		t.Fatal(err)
	}
	active, err := repo.Load(first.Metadata().ID)
	if err != nil || active.Metadata.Status != StatusRecording || active.Metadata.Saved != 2 {
		t.Fatalf("active session: %+v %v", active, err)
	}
	if err := first.Close(StatusCompleted); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(StatusError); err != nil {
		t.Fatal(err)
	}
	if err := first.Append(events[0]); !errors.Is(err, ErrClosed) {
		t.Fatalf("append after close: %v", err)
	}
	second := begin(t, repo, demo())
	if err := second.Close(StatusError); err != nil {
		t.Fatal(err)
	}
	firstID, secondID := first.Metadata().ID, second.Metadata().ID
	if !validID(firstID) || !validID(secondID) || firstID == secondID {
		t.Fatalf("session IDs: %q %q", firstID, secondID)
	}

	list, err = repo.List()
	if err != nil || len(list) != 2 || list[0].ID != secondID || list[1].ID != firstID || list[0].Status != StatusError {
		t.Fatalf("history listing: %+v %v", list, err)
	}
	loaded, err := repo.Load(firstID)
	if err != nil {
		t.Fatal(err)
	}
	m := loaded.Metadata
	if m.Status != StatusCompleted || m.EndedAt.IsZero() || m.LostPrefix != 5 || m.Saved != 2 ||
		m.Dropped != 0 || m.UID == nil || *m.UID != 10042 || m.Target != "avd:demo" ||
		m.Scope != "app_uid" || m.Device != "emulator-5554" || m.App != "com.example.app" {
		t.Fatalf("saved metadata: %+v", m)
	}
	if want := []Record{{Sequence: 1, Event: events[0]}, {Sequence: 2, Event: events[1]}}; !reflect.DeepEqual(loaded.Records, want) {
		t.Fatalf("replay records: %+v", loaded.Records)
	}
	sessionDir := filepath.Join(dir, firstID)
	for _, path := range []string{dir, sessionDir, filepath.Join(sessionDir, manifestName), filepath.Join(sessionDir, recordsName)} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0o600)
		if info.IsDir() {
			want = 0o700
		}
		if info.Mode().Perm() != want {
			t.Fatalf("permissions for %s: %o", path, info.Mode().Perm())
		}
		if info.Name() == recordsName && info.Size() != m.Bytes {
			t.Fatalf("history byte count %d, want %d", m.Bytes, info.Size())
		}
	}
}

func TestInterruptedWriterRecoversPrefixAndReportsTail(t *testing.T) {
	repo, dir := repository(t, Limits{})
	writer := begin(t, repo, demo())
	event := logcat.Event{Message: "Test", Raw: "Test"}
	if err := writer.Append(event); err != nil {
		t.Fatal(err)
	}
	id := writer.Metadata().ID
	line, err := json.Marshal(Record{Sequence: 2, Event: event})
	if err != nil {
		t.Fatal(err)
	}
	line = append(line, '\n')
	partial := append(append([]byte{}, line...), []byte(`{"sequence":3,"event":`)...)
	if _, err := writer.records.Write(partial); err != nil {
		t.Fatal(err)
	}
	writer.closed = true
	if err := errors.Join(writer.records.Close(), writer.dir.Close()); err != nil {
		t.Fatal(err)
	}

	session, err := repo.Load(id)
	if err != nil || session.Metadata.Status != StatusInterrupted || !session.Metadata.PartialTail ||
		session.Metadata.Saved != 2 || session.Metadata.Bytes != writer.Metadata().Bytes+int64(len(line)) ||
		!session.Metadata.EndedAt.IsZero() || len(session.Records) != 2 || session.Records[1].Sequence != 2 {
		t.Fatalf("interrupted session: %+v %v", session, err)
	}
	list, err := repo.List()
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], session.Metadata) {
		t.Fatalf("interrupted history listing: %+v %v", list, err)
	}

	// Complete invalid lines are corruption even when a previous writer stopped.
	path := filepath.Join(dir, id, recordsName)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Load(id); err == nil {
		t.Fatal("silently discarded a malformed complete line")
	}
}

func TestLimitsKeepPrefixAndCountOmissions(t *testing.T) {
	keep := logcat.Event{Message: "kept", Raw: "kept"}
	tooManyEscapes := logcat.Event{Message: strings.Repeat("\x00", 14), Raw: strings.Repeat("\x00", 14)}
	for _, tc := range []struct {
		name   string
		limits Limits
		second logcat.Event
	}{
		{name: "records", limits: Limits{MaxRecords: 1}, second: keep},
		{name: "stored bytes", limits: Limits{MaxSessionBytes: 100}, second: keep},
		{name: "encoded line with repeated raw bytes", limits: Limits{MaxEventBytes: 128}, second: tooManyEscapes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := repository(t, tc.limits)
			writer := begin(t, repo, demo())
			if err := writer.AppendBatch([]logcat.Event{keep, tc.second, keep}); !errors.Is(err, ErrLimit) {
				t.Fatalf("expected a limit error: %v", err)
			}
			if err := writer.Append(keep); !errors.Is(err, ErrLimit) {
				t.Fatalf("expected later record to be omitted: %v", err)
			}
			if err := writer.Close(StatusCompleted); err != nil {
				t.Fatal(err)
			}
			session, err := repo.Load(writer.Metadata().ID)
			if err != nil || session.Metadata.Dropped != 3 || session.Metadata.Saved != 1 ||
				!reflect.DeepEqual(session.Records, []Record{{Sequence: 1, Event: keep}}) {
				t.Fatalf("saved prefix: %+v %v", session, err)
			}
		})
	}
}

func TestQuotaReservationsAndConcurrentSessions(t *testing.T) {
	const sessionBytes = 128 * 1024
	repo, dir := repository(t, Limits{MaxSessionBytes: sessionBytes, MaxStoreBytes: 2*(sessionBytes+2*maxManifestBytes) - 1, MaxSessions: 2})
	other, err := New(dir, repo.limits)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	writers := make(chan *Writer, 2)
	errs := make(chan error, 2)
	for _, repo := range []*Repository{repo, other} {
		wg.Go(func() {
			writer, err := repo.Begin(demo())
			writers <- writer
			errs <- err
		})
	}
	wg.Wait()
	close(writers)
	close(errs)
	var active *Writer
	for writer := range writers {
		if writer != nil {
			t.Cleanup(func() { _ = writer.Close(StatusInterrupted) })
			if active != nil {
				t.Fatal("allowed two writers over the store quota")
			}
			active = writer
		}
	}
	if active == nil {
		t.Fatal("neither writer could reserve space")
	}
	for err := range errs {
		if err != nil && !errors.Is(err, ErrQuota) {
			t.Fatal(err)
		}
	}
	if err := active.Close(StatusInterrupted); err != nil {
		t.Fatal(err)
	}
	next := begin(t, other, demo())
	if err := next.Close(StatusCompleted); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Begin(demo()); !errors.Is(err, ErrQuota) {
		t.Fatalf("session quota not enforced: %v", err)
	}
}

func TestCheckpointFailureKeepsDurableEventsAndFinalizesError(t *testing.T) {
	repo, dir := repository(t, Limits{})
	writer := begin(t, repo, demo())
	id := writer.Metadata().ID
	path := filepath.Join(dir, id, manifestTemp)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	first := logcat.Event{Message: "saved before checkpoint failure"}
	second := logcat.Event{Message: "omitted after checkpoint failure"}
	if err := writer.Append(first); err == nil || errors.Is(err, ErrLimit) {
		t.Fatalf("expected checkpoint failure: %v", err)
	}
	if err := writer.Append(second); err == nil || errors.Is(err, ErrLimit) {
		t.Fatalf("expected failed writer to reject later event: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(StatusCompleted); err == nil {
		t.Fatal("close failed to report save error")
	}
	session, err := repo.Load(id)
	if err != nil || session.Metadata.Status != StatusError || session.Metadata.Dropped != 1 || session.Metadata.Saved != 1 ||
		!reflect.DeepEqual(session.Records, []Record{{Sequence: 1, Event: first}}) {
		t.Fatalf("error session: %+v %v", session, err)
	}
}

func TestReadDuringCheckpointing(t *testing.T) {
	repo, _ := repository(t, Limits{})
	writer := begin(t, repo, demo())
	id := writer.Metadata().ID
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 40 {
			if err := writer.Append(logcat.Event{Message: "sample"}); err != nil {
				t.Error(err)
				return
			}
		}
		if err := writer.Close(StatusCompleted); err != nil {
			t.Error(err)
		}
	})
	var prior uint64
	for range 60 {
		session, err := repo.Load(id)
		if err != nil {
			t.Error(err)
			break
		}
		if session.Metadata.Saved < prior || session.Metadata.Saved != uint64(len(session.Records)) {
			t.Errorf("read returned a stale or inconsistent checkpoint: %+v", session.Metadata)
			break
		}
		prior = session.Metadata.Saved
	}
	wg.Wait()
}

func TestRejectsUnsafePathsAndInvalidScope(t *testing.T) {
	repo, dir := repository(t, Limits{})
	if _, err := repo.Load("../outside"); err == nil {
		t.Fatal("accepted a traversal session ID")
	}
	if _, err := repo.Begin(Metadata{Source: "adb", Scope: "app_uid", Device: "emulator-5554", App: "com.example.test"}); err == nil {
		t.Fatal("accepted app scope without UID")
	}
	if _, err := repo.Begin(Metadata{Source: "adb", Scope: "all_device", Device: "emulator-5554", App: "com.example.test"}); err == nil {
		t.Fatal("accepted contradictory identity and scope")
	}
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Begin(demo()); err == nil {
		t.Fatal("accepted a symlink history directory")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	writer := begin(t, repo, demo())
	if err := writer.Close(StatusCompleted); err != nil {
		t.Fatal(err)
	}
	id := writer.Metadata().ID
	sessionDir := filepath.Join(dir, id)
	events := filepath.Join(sessionDir, recordsName)
	if err := os.Chmod(events, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Load(id); err == nil {
		t.Fatal("accepted non-private events")
	}
	outsidePath := filepath.Join(t.TempDir(), "outside.jsonl")
	if err := os.WriteFile(outsidePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(events); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsidePath, events); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Load(id); err == nil {
		t.Fatal("opened a symlink event stream")
	}

	moved := filepath.Join(t.TempDir(), id)
	if err := os.Rename(sessionDir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, sessionDir); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Load(id); err == nil {
		t.Fatal("opened a symlink session directory")
	}
}

func TestRejectsCorruptManifestAndReplaySequence(t *testing.T) {
	repo, dir := repository(t, Limits{})
	writer := begin(t, repo, demo())
	if err := writer.Append(logcat.Event{Message: "Test"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(StatusCompleted); err != nil {
		t.Fatal(err)
	}
	id := writer.Metadata().ID
	sessionDir := filepath.Join(dir, id)
	path := filepath.Join(sessionDir, recordsName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := strings.Replace(string(data), `"sequence":1`, `"sequence":2`, 1)
	if err := os.WriteFile(path, []byte(corrupt), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Load(id); err == nil {
		t.Fatal("accepted an invalid sequence")
	}
	if err := os.WriteFile(path, data[:len(data)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Load(id); err == nil {
		t.Fatal("accepted an incomplete finalized record")
	}
	path = filepath.Join(sessionDir, manifestName)
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"version":2,"id":%q}`, id)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.List(); err == nil {
		t.Fatal("silently skipped an invalid manifest")
	}
}
