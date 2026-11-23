// Package history stores explicitly saved Logcat sessions on the host.
package history

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

const (
	manifestName = "manifest.json"
	manifestTemp = ".manifest.tmp"
	recordsName  = "events.jsonl"
	staging      = ".starting-"

	maxManifestBytes = 32 * 1024
	maxIdentityBytes = 4 * 1024
)

var (
	ErrLimit  = errors.New("history session limit reached")
	ErrQuota  = errors.New("history storage quota reached")
	ErrClosed = errors.New("history session is closed")
)

type Status string

const (
	StatusRecording   Status = "recording"
	StatusCompleted   Status = "completed"
	StatusInterrupted Status = "interrupted"
	StatusError       Status = "error"
)

type Limits struct {
	MaxSessionBytes int64
	MaxRecords      uint64
	MaxEventBytes   int
	MaxStoreBytes   int64
	MaxSessions     int
}

func DefaultLimits() Limits {
	return Limits{
		MaxSessionBytes: 16 * 1024 * 1024,
		MaxRecords:      50_000,
		MaxEventBytes:   1024 * 1024,
		MaxStoreBytes:   128 * 1024 * 1024,
		MaxSessions:     50,
	}
}

type Metadata struct {
	ID          string    `json:"id"`
	Source      string    `json:"source"`
	Scope       string    `json:"scope"`
	Device      string    `json:"device,omitempty"`
	Target      string    `json:"target,omitempty"`
	App         string    `json:"app,omitempty"`
	UID         *uint32   `json:"uid,omitempty"`
	Input       string    `json:"input,omitempty"`
	StartedAt   time.Time `json:"started_at"`
	EndedAt     time.Time `json:"ended_at,omitzero"`
	Status      Status    `json:"status"`
	LostPrefix  uint64    `json:"lost_prefix,omitempty"`
	Saved       uint64    `json:"records_saved"`
	Dropped     uint64    `json:"records_dropped"`
	Bytes       int64     `json:"event_bytes"`
	PartialTail bool      `json:"partial_tail,omitempty"`
}

type Record struct {
	Sequence uint64       `json:"sequence"`
	Event    logcat.Event `json:"event"`
}

type Session struct {
	Metadata Metadata
	Records  []Record
}

type Repository struct {
	dir    string
	limits Limits
}

type manifest struct {
	Version int `json:"version"`
	Metadata
	MaxSessionBytes int64  `json:"max_session_bytes"`
	MaxRecords      uint64 `json:"max_records"`
	MaxEventBytes   int    `json:"max_event_bytes"`
}

func DefaultDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate history directory: %w", err)
	}
	return filepath.Join(dir, "tapsift", "history"), nil
}

// New configures a repository without creating any files. Zero limits use defaults.
func New(dir string, limits Limits) (*Repository, error) {
	if dir == "" {
		return nil, errors.New("history directory is required")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("locate history directory: %w", err)
	}
	defaults := DefaultLimits()
	if limits.MaxSessionBytes == 0 {
		limits.MaxSessionBytes = defaults.MaxSessionBytes
	}
	if limits.MaxRecords == 0 {
		limits.MaxRecords = defaults.MaxRecords
	}
	if limits.MaxEventBytes == 0 {
		limits.MaxEventBytes = defaults.MaxEventBytes
	}
	if limits.MaxStoreBytes == 0 {
		limits.MaxStoreBytes = defaults.MaxStoreBytes
	}
	if limits.MaxSessions == 0 {
		limits.MaxSessions = defaults.MaxSessions
	}
	if limits.MaxSessionBytes < 1 || limits.MaxSessionBytes > defaults.MaxSessionBytes ||
		limits.MaxRecords > defaults.MaxRecords ||
		limits.MaxEventBytes < 1 || limits.MaxEventBytes > defaults.MaxEventBytes ||
		limits.MaxStoreBytes < 1 || limits.MaxStoreBytes > defaults.MaxStoreBytes ||
		limits.MaxSessions < 1 || limits.MaxSessions > defaults.MaxSessions {
		return nil, errors.New("history limits must be within the supported bounds")
	}
	return &Repository{dir: absolute, limits: limits}, nil
}

func newID() string {
	var data [16]byte
	rand.Read(data[:])
	return hex.EncodeToString(data[:])
}

func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func finalStatus(status Status) bool {
	return status == StatusCompleted || status == StatusInterrupted || status == StatusError
}

func (m Metadata) validateIdentity() error {
	identityBytes := 0
	for _, field := range []string{m.Source, m.Scope, m.Device, m.App, m.Target, m.Input} {
		identityBytes += len(field)
		if identityBytes > maxIdentityBytes || !validIdentityText(field) {
			return errors.New("invalid history source identity")
		}
	}
	scoped := m.App != "" || m.UID != nil
	switch m.Source {
	case "adb":
		if strings.TrimSpace(m.Device) != "" && m.Input == "" {
			if m.Scope == "app_uid" && strings.TrimSpace(m.App) != "" && m.UID != nil ||
				m.Scope == "all_device" && !scoped {
				return nil
			}
		}
	case "simulator":
		if validSimulatorUDID(m.Device) && m.Target == "ios:"+m.Device && m.Input == "" && m.UID == nil {
			if m.Scope == "app_process_path" && strings.TrimSpace(m.App) != "" ||
				m.Scope == "all_simulator" && m.App == "" {
				return nil
			}
		}
	case "demo":
		if m.Scope == "synthetic" && m.Device == "" && m.Target == "" && !scoped && m.Input == "" {
			return nil
		}
	case "file":
		if m.Scope == "offline_unscoped" && m.Device == "" && m.Target == "" && !scoped {
			return nil
		}
	}
	return errors.New("invalid history source scope")
}

func validSimulatorUDID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index, r := range value {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			if r != '-' {
				return false
			}
		} else if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

func validIdentityText(value string) bool {
	return value == logcat.SafeText(value) &&
		!strings.ContainsAny(value, "\n\t")
}

func (m Metadata) clone() Metadata {
	if m.UID != nil {
		uid := *m.UID
		m.UID = &uid
	}
	return m
}

func (m manifest) validate(id string) error {
	defaults := DefaultLimits()
	if m.Version != 1 || m.ID != id || m.PartialTail || m.StartedAt.IsZero() ||
		m.MaxSessionBytes < 1 || m.MaxSessionBytes > defaults.MaxSessionBytes ||
		m.MaxRecords == 0 || m.MaxRecords > defaults.MaxRecords ||
		m.MaxEventBytes < 1 || m.MaxEventBytes > defaults.MaxEventBytes ||
		m.Bytes < 0 || m.Bytes > m.MaxSessionBytes || m.Saved > m.MaxRecords ||
		(m.Saved == 0) != (m.Bytes == 0) || m.Saved > uint64(m.Bytes) {
		return errors.New("invalid history manifest")
	}
	if m.Status == StatusRecording && !m.EndedAt.IsZero() ||
		m.Status != StatusRecording && (!finalStatus(m.Status) || m.EndedAt.IsZero() || m.EndedAt.Before(m.StartedAt)) {
		return errors.New("invalid history status")
	}
	return m.Metadata.validateIdentity()
}

func decodeJSON(data []byte, output any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("unexpected trailing JSON data")
	}
	return nil
}
