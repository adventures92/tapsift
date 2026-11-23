package history

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

func (r *Repository) Begin(metadata Metadata) (writer *Writer, err error) {
	if err := metadata.validateIdentity(); err != nil {
		return nil, err
	}
	root, unlock, err := r.openStore(true)
	if err != nil {
		return nil, err
	}
	defer unlock()

	required := r.limits.MaxSessionBytes + 2*maxManifestBytes
	entries, err := entryNames(root)
	if err != nil {
		return nil, err
	}
	if len(entries) >= r.limits.MaxSessions {
		return nil, fmt.Errorf("%w: %d session directories", ErrQuota, r.limits.MaxSessions)
	}
	for _, entry := range entries {
		size, err := sessionSpace(root, entry)
		if err != nil {
			return nil, err
		}
		required += size
	}
	if required > r.limits.MaxStoreBytes {
		return nil, fmt.Errorf("%w: cannot reserve %d additional bytes", ErrQuota, r.limits.MaxSessionBytes+2*maxManifestBytes)
	}

	metadata = metadata.clone()
	metadata.ID = newID()
	if metadata.StartedAt.IsZero() {
		metadata.StartedAt = time.Now()
	}
	metadata.StartedAt = metadata.StartedAt.UTC()
	metadata.Status, metadata.EndedAt = StatusRecording, time.Time{}
	metadata.Saved, metadata.Dropped, metadata.Bytes, metadata.PartialTail = 0, 0, 0, false
	m := manifest{
		Version:         1,
		Metadata:        metadata,
		MaxSessionBytes: r.limits.MaxSessionBytes,
		MaxRecords:      r.limits.MaxRecords,
		MaxEventBytes:   r.limits.MaxEventBytes,
	}
	stage := staging + metadata.ID
	if _, err := root.Lstat(metadata.ID); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("history session ID is already in use or inaccessible")
	}
	if err := root.Mkdir(stage, 0o700); err != nil {
		return nil, fmt.Errorf("create history session: %w", err)
	}

	var dir *os.Root
	var records *os.File
	ownedPath := stage
	defer func() {
		if ownedPath == "" {
			return
		}
		if records != nil {
			_ = records.Close()
		}
		if dir != nil {
			_ = dir.Close()
		}
		if cleanupErr := root.RemoveAll(ownedPath); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("clean up failed history session: %w", cleanupErr))
		}
	}()
	dir, err = openSessionDir(root, stage)
	if err != nil {
		return nil, err
	}
	records, err = dir.OpenFile(recordsName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create history events: %w", err)
	}
	if err := flock(records, syscall.LOCK_EX); err != nil {
		return nil, fmt.Errorf("lock history events: %w", err)
	}
	if err := writeManifest(dir, m); err != nil {
		return nil, err
	}
	if err := root.Rename(stage, metadata.ID); err != nil {
		return nil, fmt.Errorf("publish history session: %w", err)
	}
	ownedPath = metadata.ID
	if err := syncDir(root); err != nil {
		return nil, fmt.Errorf("sync history directory: %w", err)
	}
	ownedPath = ""
	return &Writer{dir: dir, records: records, manifest: m}, nil
}

func (r *Repository) List() ([]Metadata, error) {
	root, unlock, err := r.openStore(false)
	if errors.Is(err, os.ErrNotExist) {
		return []Metadata{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer unlock()

	names, err := entryNames(root)
	if err != nil {
		return nil, err
	}
	history := make([]Metadata, 0, len(names))
	for _, id := range names {
		if strings.HasPrefix(id, staging) {
			continue
		}
		session, err := load(root, id, false)
		if err != nil {
			return nil, fmt.Errorf("history session %s: %w", id, err)
		}
		history = append(history, session.Metadata)
	}
	slices.SortFunc(history, func(a, b Metadata) int {
		if order := b.StartedAt.Compare(a.StartedAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return history, nil
}

func (r *Repository) Load(id string) (Session, error) {
	return r.load(id, true)
}

func (r *Repository) ReadMetadata(id string) (Metadata, error) {
	session, err := r.load(id, false)
	return session.Metadata, err
}

func (r *Repository) load(id string, replay bool) (Session, error) {
	if !validID(id) {
		return Session{}, errors.New("invalid history session ID")
	}
	root, unlock, err := r.openStore(false)
	if err != nil {
		return Session{}, err
	}
	defer unlock()
	session, err := load(root, id, replay)
	if err != nil {
		return Session{}, fmt.Errorf("history session %s: %w", id, err)
	}
	return session, nil
}

func load(root *os.Root, id string, replay bool) (Session, error) {
	dir, err := openSessionDir(root, id)
	if err != nil {
		return Session{}, err
	}
	defer dir.Close()
	records, active, err := openRecords(dir)
	if err != nil {
		return Session{}, err
	}
	defer records.Close()
	m, _, err := readManifest(dir, id)
	if err != nil {
		return Session{}, err
	}
	info, err := records.Stat()
	if err != nil {
		return Session{}, err
	}
	physical := info.Size()
	if physical < m.Bytes || physical > m.MaxSessionBytes ||
		m.Status != StatusRecording && physical != m.Bytes {
		return Session{}, errors.New("history events size disagrees with manifest")
	}
	if !replay && (m.Status != StatusRecording || active) {
		return Session{Metadata: m.Metadata}, nil
	}
	if active && m.Status == StatusRecording {
		// Replay only the committed checkpoint while this writer can still roll
		// back a partial batch. An interrupted writer cannot change its tail.
		physical = m.Bytes
	}
	r := bufio.NewReaderSize(io.NewSectionReader(records, 0, physical), m.MaxEventBytes)
	session := Session{Metadata: m.Metadata}
	var count uint64
	var size int64
	for {
		line, err := r.ReadSlice('\n')
		if len(line) > m.MaxEventBytes || errors.Is(err, bufio.ErrBufferFull) {
			return Session{}, errors.New("history event exceeds its encoded size limit")
		}
		if errors.Is(err, io.EOF) {
			if len(line) > 0 {
				if m.Status != StatusRecording || m.Dropped > 0 || count == m.MaxRecords {
					return Session{}, errors.New("unexpected partial history event")
				}
				session.Metadata.PartialTail = true
			}
			break
		}
		if err != nil {
			return Session{}, fmt.Errorf("read history events: %w", err)
		}
		count++
		size += int64(len(line))
		if count > m.MaxRecords || count == m.Saved && size != m.Bytes {
			return Session{}, errors.New("history event counts disagree with manifest")
		}
		var decoded struct {
			Sequence uint64 `json:"sequence"`
			Event    struct {
				logcat.Event
				PID     *int    `json:"pid"`
				TID     *int    `json:"tid"`
				Message *string `json:"message"`
				Raw     *string `json:"raw"`
			} `json:"event"`
		}
		if err := decodeJSON(line, &decoded); err != nil || decoded.Sequence != count ||
			decoded.Event.PID == nil || decoded.Event.TID == nil || decoded.Event.Message == nil || decoded.Event.Raw == nil {
			return Session{}, fmt.Errorf("invalid history event at sequence %d", count)
		}
		if replay {
			event := decoded.Event.Event
			event.PID, event.TID = *decoded.Event.PID, *decoded.Event.TID
			event.Message, event.Raw = *decoded.Event.Message, *decoded.Event.Raw
			session.Records = append(session.Records, Record{Sequence: count, Event: event})
		}
	}
	if count < m.Saved || m.Status != StatusRecording && count != m.Saved || m.Dropped > 0 && count != m.Saved {
		return Session{}, errors.New("history event counts disagree with manifest")
	}
	if m.Status == StatusRecording && !active {
		session.Metadata.Status = StatusInterrupted
	}
	session.Metadata.Saved, session.Metadata.Bytes = count, size
	return session, nil
}

func entryNames(root *os.Root) ([]string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(DefaultLimits().MaxSessions + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("list history directory: %w", err)
	}
	if len(entries) > DefaultLimits().MaxSessions {
		return nil, fmt.Errorf("%w: too many session directories", ErrQuota)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !validID(strings.TrimPrefix(name, staging)) {
			return nil, errors.New("unexpected entry in history directory")
		}
		names = append(names, name)
	}
	return names, nil
}

func sessionSpace(root *os.Root, id string) (int64, error) {
	dir, err := openSessionDir(root, id)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	if strings.HasPrefix(id, staging) {
		// A process stopped before publishing its session. No events could have
		// been accepted, but the abandoned files still occupy store quota.
		return int64(2 * maxManifestBytes), nil
	}
	records, active, err := openRecords(dir)
	if err != nil {
		return 0, err
	}
	defer records.Close()
	m, manifestSize, err := readManifest(dir, id)
	if err != nil {
		return 0, err
	}
	if active {
		return m.MaxSessionBytes + 2*maxManifestBytes, nil
	}
	info, err := records.Stat()
	if err != nil {
		return 0, err
	}
	if info.Size() < m.Bytes || info.Size() > m.MaxSessionBytes ||
		m.Status != StatusRecording && info.Size() != m.Bytes {
		return 0, errors.New("history events size disagrees with manifest")
	}
	tempSize, err := abandonedManifestSize(dir)
	if err != nil {
		return 0, err
	}
	return info.Size() + manifestSize + tempSize, nil
}

func readManifest(dir *os.Root, id string) (manifest, int64, error) {
	file, err := openPrivateFile(dir, manifestName)
	if err != nil {
		return manifest{}, 0, fmt.Errorf("open history manifest: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxManifestBytes+1))
	if err != nil {
		return manifest{}, 0, fmt.Errorf("read history manifest: %w", err)
	}
	var m manifest
	if len(data) > maxManifestBytes || decodeJSON(data, &m) != nil {
		return manifest{}, 0, errors.New("invalid history manifest")
	}
	if err := m.validate(id); err != nil {
		return manifest{}, 0, err
	}
	return m, int64(len(data)), nil
}

func abandonedManifestSize(dir *os.Root) (int64, error) {
	file, err := openPrivateFile(dir, manifestTemp)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	if info.Size() > maxManifestBytes {
		return 0, errors.New("invalid unfinished history manifest")
	}
	return info.Size(), nil
}

func writeManifest(dir *os.Root, m manifest) error {
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode history manifest: %w", err)
	}
	data = append(data, '\n')
	if len(data) > maxManifestBytes {
		return errors.New("history manifest exceeds its encoded size limit")
	}
	file, err := dir.OpenFile(manifestTemp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create history manifest: %w", err)
	}
	defer dir.Remove(manifestTemp)
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return fmt.Errorf("write history manifest: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync history manifest: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close history manifest: %w", err)
	}
	if err := dir.Rename(manifestTemp, manifestName); err != nil {
		return fmt.Errorf("publish history manifest: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("sync history session directory: %w", err)
	}
	return nil
}

func (r *Repository) openStore(create bool) (*os.Root, func(), error) {
	if create {
		if err := os.MkdirAll(r.dir, 0o700); err != nil {
			return nil, nil, fmt.Errorf("create history directory: %w", err)
		}
	}
	info, err := os.Lstat(r.dir)
	if err != nil {
		return nil, nil, fmt.Errorf("inspect history directory: %w", err)
	}
	if !info.IsDir() || !privateOwner(info) {
		return nil, nil, errors.New("history directory must be a private directory (0700)")
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return nil, nil, fmt.Errorf("open history directory: %w", err)
	}
	dir, err := root.Open(".")
	if err != nil {
		_ = root.Close()
		return nil, nil, err
	}
	closeStore := func() {
		_ = dir.Close()
		_ = root.Close()
	}
	actual, err := dir.Stat()
	if err != nil || !os.SameFile(info, actual) || !privateOwner(actual) {
		closeStore()
		return nil, nil, errors.New("history directory changed while opening it")
	}
	mode := syscall.LOCK_SH
	if create {
		mode = syscall.LOCK_EX
	}
	if err := flock(dir, mode); err != nil {
		closeStore()
		return nil, nil, fmt.Errorf("lock history directory: %w", err)
	}
	return root, closeStore, nil
}

func openSessionDir(root *os.Root, id string) (*os.Root, error) {
	info, err := root.Lstat(id)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !privateOwner(info) {
		return nil, errors.New("history session must be a private directory (0700)")
	}
	dir, err := root.OpenRoot(id)
	if err != nil {
		return nil, err
	}
	actual, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, actual) || !privateOwner(actual) {
		_ = dir.Close()
		return nil, errors.New("history session directory changed while opening it")
	}
	return dir, nil
}

func openPrivateFile(dir *os.Root, name string) (*os.File, error) {
	file, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !privateOwner(info) || stat.Nlink > 1 {
		_ = file.Close()
		return nil, errors.New("history file must be a private regular file (0600)")
	}
	return file, nil
}

func privateOwner(info os.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return info.Mode().Perm()&0o077 == 0 && int(stat.Uid) == os.Geteuid()
}

func openRecords(dir *os.Root) (file *os.File, active bool, err error) {
	file, err = openPrivateFile(dir, recordsName)
	if err != nil {
		return nil, false, fmt.Errorf("open history events: %w", err)
	}
	err = flock(file, syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return file, true, nil
	}
	if err != nil {
		_ = file.Close()
		return nil, false, fmt.Errorf("lock history events: %w", err)
	}
	return file, false, nil
}

func flock(file *os.File, flags int) error {
	for {
		err := syscall.Flock(int(file.Fd()), flags)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

func syncDir(dir *os.Root) error {
	file, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
