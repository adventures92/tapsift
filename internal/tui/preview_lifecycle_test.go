package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
)

func TestMirrorResumesAfterSameSourceDialogs(t *testing.T) {
	m := pixelModel(t)
	startDemoPixels(t, m)
	oldStream, oldID, oldEpoch := m.pixels.video, m.pixels.imageID, m.pixels.epoch
	oldFrame := m.pixels.frame
	queued := m.pixelCommands()().(tea.RawMsg)

	m.Update(tea.KeyPressMsg{Code: '?'})
	if m.viewOverlay != overlayHelp || !m.preview.resume.wanted || m.pixels.video != nil || m.pixels.imageID != 0 || oldStream.ctx.Err() == nil {
		t.Fatal("opening Help did not suspend the active mirror")
	}
	remembered := m.preview.resume
	m.open(overlaySettings)
	if m.preview.resume != remembered || fmt.Sprint(queued.Msg) != "" {
		t.Fatal("changing dialogs lost motion intent or allowed old terminal pixels")
	}
	m.Update(videoLoaded{epoch: oldEpoch, video: oldStream, frame: oldFrame})
	if len(m.pixels.frame.PNG) != 0 {
		t.Fatal("an old frame became visible during Settings")
	}

	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	current := m.pixels.video
	if cmd == nil || m.viewOverlay != overlayNone || m.preview.resume.wanted || current == nil || current == oldStream || m.pixels.imageID == oldID {
		t.Fatal("closing Settings did not restart motion for the same source")
	}
	loaded, ok := readVideo(current, m.pixels.epoch)().(videoLoaded)
	if !ok || len(loaded.frame.PNG) == 0 {
		t.Fatal("resumed synthetic pipeline did not produce a frame")
	}
	select {
	case err := <-oldStream.done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("old pipeline ended with %v, want cancellation", err)
		}
	default:
		t.Fatal("new pipeline published while the old pipeline was still running")
	}
	m.Update(loaded)
	if len(m.pixels.frame.PNG) == 0 || m.store.Len() != 1 {
		t.Fatal("resuming display lost the frame or log evidence")
	}
}

func TestTextMirrorResumesWhenViewportAndDialogAllow(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 79, Height: 20}, {Width: 80, Height: 19}} {
		t.Run(fmt.Sprintf("%dx%d", size.Width, size.Height), func(t *testing.T) {
			m := demoPreviewModel(t)
			m.Update(m.togglePreview()())
			old := m.togglePreviewAuto()().(previewLoaded)
			m.Update(old)
			m.Update(size)
			if !m.preview.enabled || !m.preview.suspendedForSize || !m.preview.resume.wanted || m.previewWidth() != 0 || m.preview.automatic || m.preview.frame != nil {
				t.Fatal("small viewport did not hide the frame while retaining motion intent")
			}
			m.Update(old)
			if m.preview.frame != nil {
				t.Fatal("late frame reached the hidden preview")
			}
			m.Update(tea.KeyPressMsg{Code: '?'})
			m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
			if m.preview.automatic || m.preview.busy || m.preview.frame != nil {
				t.Fatal("viewport growth restarted capture under an open dialog")
			}
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
			if cmd == nil || !m.preview.automatic || !m.preview.busy || m.preview.suspendedForSize || m.preview.resume.wanted || m.previewWidth() == 0 {
				t.Fatal("capture did not resume once the dialog closed in a usable viewport")
			}
			m.Update(cmd())
			if m.preview.frame == nil {
				t.Fatal("resumed text capture did not accept its current frame")
			}
		})
	}
}

func TestMirrorDoesNotResumeAfterStopSourceChangeOrQuit(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*model)
	}{
		{"reset capture", func(m *model) { m.resetCapture() }},
		{"changed generation", func(m *model) { m.generation++ }},
		{"changed target", func(m *model) { m.activeTargetID += "-replacement" }},
		{"changed serial", func(m *model) { m.device.Serial += "-replacement" }},
		{"changed transport", func(m *model) { m.device.TransportID += "-replacement" }},
		{"quit", nil},
		{"manual stop", func(*model) {}},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := demoPreviewModel(t)
			m.Update(m.togglePreview()())
			m.Update(m.togglePreviewAuto()())
			if test.name == "manual stop" {
				m.Update(tea.KeyPressMsg{Code: 'v'})
			}
			m.Update(tea.KeyPressMsg{Code: '?'})
			if test.name == "quit" {
				finishPreviewFixtureQuit(t, m)
			} else {
				test.change(m)
			}
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
			if cmd != nil || m.preview.resume.wanted || m.preview.automatic || m.preview.busy || m.preview.frame != nil || m.pixels.video != nil {
				t.Fatal("inactive or invalidated capture restarted after the dialog")
			}
		})
	}
}

func TestMirrorRenewsOnlyFullHealthyVideoSegments(t *testing.T) {
	t.Setenv("TEA_TRACE", "")
	for _, test := range []struct {
		name     string
		elapsed  time.Duration
		hasFrame bool
		err      error
		renews   bool
	}{
		{name: "full segment", elapsed: 176 * time.Second, hasFrame: true, renews: true},
		{name: "early EOF", elapsed: 15 * time.Second, hasFrame: true},
		{name: "full duration without frames", elapsed: 176 * time.Second},
		{name: "decoder error", elapsed: 176 * time.Second, hasFrame: true, err: errors.New("fixture decoder error")},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := fixtureLiveModel()
			ctx, cancel := context.WithCancel(t.Context())
			cancel() // The replacement worker must stop before it launches a tool.
			m.ctx = ctx
			m.client = adb.New(filepath.Join(t.TempDir(), "missing-adb"))
			m.options.FFmpegPath = filepath.Join(t.TempDir(), "missing-ffmpeg")
			m.width, m.height = 120, 32
			m.activeTargetID = "android:fixture"
			m.device = adb.Device{Serial: "fixture", State: "device", TransportID: "7"}
			m.stream = &capture{}
			m.preview.enabled, m.pixels.supported = true, true
			streamCtx, cancelStream := context.WithCancel(t.Context())
			defer cancelStream()
			stream := &videoCapture{ctx: streamCtx, cancel: cancelStream, startedAt: time.Now().Add(-test.elapsed)}
			m.pixels.video, m.pixels.imageID = stream, 7
			if test.hasFrame {
				m.pixels.frame = adb.VideoFrame{PNG: []byte("synthetic frame")}
			}
			t.Cleanup(func() {
				m.closePreview()
				if err := m.finishVideo(); err != nil {
					t.Error(err)
				}
			})
			cmd := m.applyVideo(videoLoaded{epoch: m.pixels.epoch, video: stream, done: true, err: test.err, elapsed: test.elapsed})
			if streamCtx.Err() == nil || len(m.pixels.frame.PNG) != 0 {
				t.Fatal("completed pipeline retained live context or pixels")
			}
			if test.renews {
				if cmd == nil || m.pixels.video == nil || m.pixels.video == stream || m.preview.problem != "" || m.pixels.imageID == 7 {
					t.Fatal("healthy full segment did not start a fresh pipeline")
				}
				return
			}
			if cmd != nil || m.pixels.video != nil || m.preview.problem == "" {
				t.Fatal("failed segment retried or did not report the failure")
			}
			if test.err != nil && !strings.Contains(m.preview.problem, test.err.Error()) {
				t.Fatalf("failure reason = %q, want %q", m.preview.problem, test.err)
			}
		})
	}
}
