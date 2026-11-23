package tui

import (
	"errors"
	"sync"
	"time"

	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
)

const recordingQueueBytes = 4 * 1024 * 1024

// Recording I/O stays off the terminal update loop. Overflow ends the saved
// prefix explicitly while the in-memory live view continues.
type recording struct {
	writer      *history.Writer
	queue       chan []logcat.Event
	done        chan struct{}
	mu          sync.Mutex
	queuedBytes int
	stopped     bool
	status      history.Status
	err         error
}

func newRecording(writer *history.Writer, seed []logcat.Event) *recording {
	r := &recording{writer: writer, queue: make(chan []logcat.Event, 16), done: make(chan struct{}), status: history.StatusInterrupted}
	go r.run(seed)
	return r
}

func (r *recording) run(seed []logcat.Event) {
	defer close(r.done)
	appendBatch := func(events []logcat.Event) bool {
		err := r.writer.AppendBatch(events)
		if err == nil || errors.Is(err, history.ErrLimit) {
			return true
		}
		r.mu.Lock()
		r.err = err
		r.status = history.StatusError
		if !r.stopped {
			r.stopped = true
			close(r.queue)
		}
		r.mu.Unlock()
		return false
	}
	ok := appendBatch(seed)
	seed = nil
	for batch := range r.queue {
		r.mu.Lock()
		r.queuedBytes -= batchBytes(batch)
		r.mu.Unlock()
		if ok {
			ok = appendBatch(batch)
		}
	}
	r.mu.Lock()
	status := r.status
	r.mu.Unlock()
	if err := r.writer.Close(status); err != nil {
		r.mu.Lock()
		r.err = errors.Join(r.err, err)
		r.mu.Unlock()
	}
}

func batchBytes(events []logcat.Event) int {
	var total int
	for _, e := range events {
		total += len(e.Raw) + len(e.Message) + len(e.Timestamp) + len(e.Tag) + len(e.Buffer)
	}
	return total
}

func (r *recording) enqueue(events []logcat.Event) bool {
	if len(events) == 0 {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return false
	}
	size := batchBytes(events)
	if size <= recordingQueueBytes-r.queuedBytes {
		select {
		case r.queue <- events:
			r.queuedBytes += size
			return true
		default:
		}
	}
	r.err = errors.New("history save queue filled; saved prefix is incomplete")
	r.status = history.StatusError
	r.stopped = true
	close(r.queue)
	return false
}

func (r *recording) stop(status history.Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	r.stopped = true
	r.status = status
	close(r.queue)
}

func (r *recording) isStopped() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.stopped }

func (m *model) finishRecordings() error {
	for _, r := range m.recordings {
		r.stop(history.StatusInterrupted)
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	var result error
	for _, r := range m.recordings {
		select {
		case <-r.done:
			r.mu.Lock()
			result = errors.Join(result, r.err)
			r.mu.Unlock()
		case <-timer.C:
			return errors.Join(result, errors.New("history flush did not finish; session may be interrupted"))
		}
	}
	return result
}
