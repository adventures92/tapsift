package logcat

import "sync"

const DefaultHistoryBytes = 16 * 1024 * 1024

// Store retains the most recent events in arrival order within count and byte limits.
type Store struct {
	mu       sync.RWMutex
	events   []Event
	maxBytes int
	start    int
	size     int
	bytes    int
	evicted  uint64
}

func NewStore(capacity int) *Store {
	return NewBoundedStore(capacity, DefaultHistoryBytes)
}

func NewBoundedStore(capacity, maxBytes int) *Store {
	return &Store{
		events:   make([]Event, max(0, capacity)),
		maxBytes: max(0, maxBytes),
	}
}

func (s *Store) Add(event Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	size := eventBytes(event)
	if len(s.events) == 0 || size > s.maxBytes {
		s.evicted++
		return
	}
	for s.size == len(s.events) || size > s.maxBytes-s.bytes {
		s.bytes -= eventBytes(s.events[s.start])
		s.events[s.start] = Event{}
		s.start = (s.start + 1) % len(s.events)
		s.size--
		s.evicted++
	}
	position := (s.start + s.size) % len(s.events)
	s.events[position] = event
	s.bytes += size
	s.size++
}

func (s *Store) Snapshot() []Event {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]Event, s.size)
	if s.size != 0 {
		copied := copy(result, s.events[s.start:])
		copy(result[copied:], s.events[:s.start])
	}
	return result
}

func (s *Store) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.size
}

// Bytes returns the retained text size. Shared storage counts once per field.
func (s *Store) Bytes() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bytes
}

// Evicted counts records discarded to enforce either limit since the last clear.
func (s *Store) Evicted() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.evicted
}

func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.events)
	s.start = 0
	s.size = 0
	s.bytes = 0
	s.evicted = 0
}

func eventBytes(event Event) int {
	return len(event.Raw) + len(event.Message) + len(event.Tag) + len(event.Timestamp) + len(event.Buffer)
}
