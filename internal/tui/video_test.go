package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/mirror"
	uv "github.com/charmbracelet/ultraviolet"
)

func kittyResponse(id uint32, value string) tea.Msg {
	var parser uv.EventDecoder
	_, msg := parser.Decode([]byte(fmt.Sprintf("\x1b_Gi=%d;%s\x1b\\", id, value)))
	return msg
}

func pixelModel(t *testing.T) *model {
	t.Helper()
	m := demoPreviewModel(t)
	ctx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
	m.ctx, m.options.MirrorRenderer = ctx, "kitty"
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	t.Cleanup(func() {
		m.closePreview()
		cancel()
		if err := m.finishVideo(); err != nil {
			t.Error(err)
		}
	})
	return m
}

func startDemoPixels(t *testing.T, m *model) {
	t.Helper()
	if m.togglePreview() == nil || !m.pixels.probing || m.pixels.video != nil {
		t.Fatal("video started without a terminal capability probe")
	}
	handled, cmd := m.handlePixelReply(kittyResponse(m.pixels.probeID, "OK"))
	if !handled || cmd == nil || !m.pixels.supported {
		t.Fatal("the matching pixel response did not start video")
	}
	loaded, ok := cmd().(videoLoaded)
	if !ok || len(loaded.frame.PNG) == 0 {
		t.Fatal("synthetic video did not publish a frame")
	}
	m.applyVideo(loaded)
}

func TestPixelProbeFailureTimeoutAndTracePrivacy(t *testing.T) {
	m := pixelModel(t)
	m.togglePreview()
	wrong := m.pixels.probeID + 10
	if handled, _ := m.handlePixelReply(kittyResponse(wrong, "OK")); handled || m.pixels.video != nil {
		t.Fatal("unrelated capability response started video")
	}
	epoch, id := m.pixels.epoch, m.pixels.probeID
	m.Update(pixelProbeTimeout{epoch})
	if m.pixels.probing || m.pixels.video != nil || m.preview.problem == "" {
		t.Fatal("probe timeout did not fail explicitly")
	}
	if handled, _ := m.handlePixelReply(kittyResponse(id, "OK")); handled {
		t.Fatal("late capability result revived a timed-out request")
	}
	m.refreshPreview()
	m.handlePixelReply(kittyResponse(m.pixels.probeID, "ENOTSUPPORTED: private terminal text"))
	if m.pixels.video != nil || strings.Contains(m.preview.problem, "private terminal text") {
		t.Fatal("terminal error leaked or started capture")
	}

	t.Setenv("TEA_TRACE", "private-trace.log")
	for _, renderer := range []string{"auto", "text"} {
		live := fixtureLiveModel()
		live.options.MirrorRenderer = renderer
		live.device = adb.Device{Serial: "fixture", State: "device", TransportID: "7"}
		ctx, cancel := context.WithCancel(live.ctx)
		defer cancel()
		live.stream = &capture{ctx: ctx, cancel: cancel}
		if live.togglePreview() != nil || live.pixels.probing || live.pixels.video != nil || live.preview.busy || !strings.Contains(live.preview.problem, "TEA_TRACE") {
			t.Fatalf("real %s capture allowed terminal tracing", renderer)
		}
	}
}

func TestQueuedPixelMessagesCannotReviveClosedOrReplacedSource(t *testing.T) {
	for _, action := range []string{"dialog", "source", "small", "close", "quit"} {
		t.Run(action, func(t *testing.T) {
			m := pixelModel(t)
			startDemoPixels(t, m)
			oldID, oldEpoch, oldStream := m.pixels.imageID, m.pixels.epoch, m.pixels.video
			raw := m.pixelCommands()().(tea.RawMsg)
			if !strings.Contains(fmt.Sprint(raw.Msg), "a=T,") {
				t.Fatal("valid raw delivery did not encode pixels")
			}
			switch action {
			case "dialog":
				m.open(overlayHelp)
			case "source":
				m.resetCapture()
			case "small":
				m.Update(tea.WindowSizeMsg{Width: 79, Height: 20})
			case "close":
				m.closePreview()
			case "quit":
				finishPreviewFixtureQuit(t, m)
			}
			if out := fmt.Sprint(raw.Msg); out != "" {
				t.Fatal("stale queued raw message recreated an image")
			}
			m.applyVideo(videoLoaded{epoch: oldEpoch, video: oldStream, frame: adb.VideoFrame{PNG: []byte("late")}})
			if len(m.pixels.frame.PNG) != 0 || m.pixels.video != nil || oldStream.ctx.Err() == nil {
				t.Fatal("late source output restored retained pixels or left video running")
			}
			// A resize Update may already have consumed deletion into its command.
			if cmd := m.pixelCommands(); cmd != nil {
				deletion := cmd().(tea.RawMsg)
				if fmt.Sprint(deletion.Msg) != mirror.KittyDelete(oldID) {
					t.Fatal("cleanup did not target only the old owned image")
				}
			}
		})
	}
}

func TestPixelAspectFitImageRejectionAndLogIsolation(t *testing.T) {
	m := pixelModel(t)
	startDemoPixels(t, m)
	r := m.pixelRect()
	panel := m.workspaceLayout().preview.inset()
	if r.width > panel.width || r.x < panel.x || r.y < panel.y || r.y+r.height > panel.y+panel.height-2 {
		t.Fatalf("portrait frame not fitted inside pixel area: frame=%+v panel=%+v", r, panel)
	}
	m.handlePixelReply(uv.CellSizeEvent{Width: 9, Height: 17})
	r = m.pixelRect()
	ratio := float64(r.width*9) / float64(r.height*17)
	if ratio < .4 || ratio > .6 {
		t.Fatalf("pixel cell dimensions distorted the device aspect ratio: %f", ratio)
	}
	if m.store.Len() != 1 || m.store.Snapshot()[0].Message != "synthetic log" || m.preview.frame != nil {
		t.Fatal("video frames entered log evidence or the legacy text image")
	}
	id := m.pixels.imageID
	m.handlePixelReply(kittyResponse(id, "EINVAL: terminal secret"))
	if m.pixels.video != nil || len(m.pixels.frame.PNG) != 0 || strings.Contains(m.preview.problem, "terminal secret") || !strings.Contains(m.preview.problem, "rejected") {
		t.Fatal("rejected image stayed live or exposed raw terminal error text")
	}
}

func TestNewerFrameSuppressesOldQueuedPixels(t *testing.T) {
	m := pixelModel(t)
	startDemoPixels(t, m)
	old := m.pixelCommands()().(tea.RawMsg)
	loaded := readVideo(m.pixels.video, m.pixels.epoch)().(videoLoaded)
	m.applyVideo(loaded)
	if fmt.Sprint(old.Msg) != "" {
		t.Fatal("old queued frame was emitted after newer evidence arrived")
	}
	if m.pixelCommands() == nil {
		t.Fatal("latest frame was not scheduled")
	}
}

func TestPixelStartupStillIsNotLabeledLive(t *testing.T) {
	m := pixelModel(t)
	startDemoPixels(t, m)
	frame := m.pixels.frame
	frame.Still = true
	m.applyVideo(videoLoaded{epoch: m.pixels.epoch, video: m.pixels.video, frame: frame})
	for _, width := range []int{20, 60} {
		content := strings.Join(m.previewPanel(terminalRect{width: width, height: 20}), "\n")
		if !strings.Contains(content, "Still") || strings.Contains(content, "12 fps target") {
			t.Fatal("initial still was presented as live video")
		}
		if width == 60 && !strings.Contains(content, "waiting for video") {
			t.Fatal("initial still omitted waiting status")
		}
	}
	if !strings.Contains(strings.Join(m.mirrorStatusLines(120), "\n"), "Still image") {
		t.Fatal("status omitted initial still state")
	}
	frame.Still = false
	m.applyVideo(videoLoaded{epoch: m.pixels.epoch, video: m.pixels.video, frame: frame})
	if !strings.Contains(strings.Join(m.previewPanel(terminalRect{width: 60, height: 20}), "\n"), "12 fps target") {
		t.Fatal("decoded frame did not transition to video")
	}
}
