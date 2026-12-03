package tui

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"image/png"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/mirror"
	uv "github.com/charmbracelet/ultraviolet"
)

type pixelState struct {
	epoch, sequence, queuedSequence uint64
	nextID, probeID, imageID        uint32
	probing, supported              bool
	video                           *videoCapture
	frame                           adb.VideoFrame
	queuedRect                      terminalRect
	clearIDs, ownedIDs              []uint32
	cellWidth, cellHeight           int
	workers                         sync.WaitGroup
	captureLock                     sync.Mutex
}

type videoCapture struct {
	startedAt time.Time
	elapsed   time.Duration
	ctx       context.Context
	cancel    context.CancelFunc
	frames    chan adb.VideoFrame
	done      chan error
	drops     atomic.Uint64
}

type videoLoaded struct {
	epoch   uint64
	video   *videoCapture
	frame   adb.VideoFrame
	done    bool
	err     error
	elapsed time.Duration
}

type pixelProbeTimeout struct{ epoch uint64 }

func (m *model) wantsPixels() bool {
	return m.options.MirrorRenderer == "kitty" || m.options.MirrorRenderer != "text" && !m.options.Demo
}

func (m *model) nextImageID() uint32 {
	if m.imageIDAllocator != nil {
		return m.imageIDAllocator()
	}
	if m.pixels.nextID == 0 {
		m.pixels.nextID = rand.Uint32() | 1<<30
	}
	m.pixels.nextID++
	if m.pixels.nextID == 0 {
		m.pixels.nextID++
	}
	return m.pixels.nextID
}

func (m *model) stopVideo() {
	if m.pixels.video != nil {
		m.pixels.video.cancel()
		m.pixels.video = nil
	}
	if m.pixels.imageID != 0 {
		m.pixels.clearIDs = append(m.pixels.clearIDs, m.pixels.imageID)
		m.pixels.imageID = 0
	}
	m.pixels.epoch++
	m.pixels.probing, m.pixels.probeID = false, 0
	m.pixels.frame = adb.VideoFrame{}
	m.pixels.sequence, m.pixels.queuedSequence = 0, 0
	m.pixels.queuedRect = terminalRect{}
}

func (m *model) startPixelMirror() tea.Cmd {
	if m.hidden || !m.preview.enabled || !m.previewFits() || !m.previewAvailable() || m.viewOverlay != overlayNone {
		return nil
	}
	if m.blockTracedPreview() {
		return nil
	}
	if m.pixels.video != nil || m.pixels.probing {
		return nil
	}
	if m.pixels.supported {
		return m.startVideo()
	}
	m.pixels.epoch++
	m.pixels.probeID = m.nextImageID()
	m.pixels.probing, m.preview.busy, m.preview.problem = true, true, ""
	epoch := m.pixels.epoch
	return tea.Batch(tea.Raw(pixelOutput{model: m, epoch: epoch, probe: true}),
		tea.Tick(time.Second, func(time.Time) tea.Msg { return pixelProbeTimeout{epoch} }))
}

func (m *model) handlePixelReply(msg tea.Msg) (bool, tea.Cmd) {
	if metrics, ok := msg.(uv.CellSizeEvent); ok {
		if metrics.Width > 0 && metrics.Width <= 256 && metrics.Height > 0 && metrics.Height <= 512 {
			m.pixels.cellWidth, m.pixels.cellHeight = metrics.Width, metrics.Height
		}
		return true, nil
	}
	if matched, ok := mirror.KittyReply(msg, m.pixels.imageID); matched {
		if !ok {
			m.stopVideo()
			m.preview.busy = false
			m.preview.problem = "Terminal rejected a video frame. Retry with v or choose text snapshots in Settings."
		}
		return true, nil
	}
	if !m.pixels.probing {
		return false, nil
	}
	matched, ok := mirror.KittyReply(msg, m.pixels.probeID)
	if !matched {
		return false, nil
	}
	m.pixels.probing, m.preview.busy = false, false
	if !ok {
		m.preview.problem = "Terminal rejected pixel images. Use Settings: text snapshots, or a Kitty-compatible terminal."
		return true, nil
	}
	m.pixels.supported = true
	if !m.preview.enabled || m.viewOverlay != overlayNone {
		return true, nil
	}
	return true, m.startVideo()
}

func (m *model) startVideo() tea.Cmd {
	if !m.previewAvailable() || !m.previewFits() || m.viewOverlay != overlayNone {
		return nil
	}
	if m.blockTracedPreview() {
		return nil
	}
	m.pixels.epoch++
	epoch := m.pixels.epoch
	ctx, cancel := context.WithCancel(m.ctx)
	stream := &videoCapture{ctx: ctx, cancel: cancel, frames: make(chan adb.VideoFrame, 1), done: make(chan error, 1)}
	stream.startedAt = time.Now()
	m.pixels.video, m.pixels.imageID = stream, m.nextImageID()
	m.pixels.ownedIDs = append(m.pixels.ownedIDs, m.pixels.imageID)
	m.preview.busy, m.preview.problem = true, ""
	m.preview.stateReason = ""
	m.preview.frame, m.preview.rendered, m.preview.notice = nil, nil, ""
	client, serial, decoder, demo, quality := m.client, m.device.Serial, m.options.FFmpegPath, m.options.Demo, m.options.MirrorQuality
	gate := &m.pixels.captureLock
	if m.captureGate != nil {
		gate = m.captureGate
	}
	avd, _ := strings.CutPrefix(m.activeTargetID, "avd:")
	if avd == m.activeTargetID {
		avd = ""
	}
	m.pixels.workers.Add(1)
	go func() {
		defer m.pixels.workers.Done()
		gate.Lock()
		defer gate.Unlock()
		emit := func(frame adb.VideoFrame) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			select {
			case stream.frames <- frame:
			default:
				select {
				case <-stream.frames:
					stream.drops.Add(1)
				default:
				}
				select {
				case stream.frames <- frame:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
		var err error
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if demo {
			started := time.Now()
			err = demoVideo(ctx, emit)
			stream.elapsed = time.Since(started)
		} else {
			err = client.VerifyAppDevice(ctx, serial, avd)
			if err == nil {
				initial, stillErr := initialVideoPreview(ctx, client, serial, quality)
				started := time.Now()
				if stillErr == nil {
					err = client.VideoWithPreview(ctx, serial, decoder, quality, initial, emit)
				} else {
					err = client.VideoWithQuality(ctx, serial, decoder, quality, emit)
				}
				stream.elapsed = time.Since(started)
			}
		}
		stream.done <- err
		close(stream.frames)
	}()
	return readVideo(stream, epoch)
}

func initialVideoPreview(ctx context.Context, client adb.Client, serial, quality string) (adb.VideoFrame, error) {
	screen, _, err := client.ScreenshotWithInfo(ctx, serial)
	if err != nil {
		return adb.VideoFrame{}, err
	}
	width, height := 720, 1280
	if screen.Bounds().Dx() > screen.Bounds().Dy() {
		width, height = height, width
	}
	if quality == "economy" {
		width, height = 480, 854
	}
	frame := mirror.NewFrame(screen, width, height)
	var encoded bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&encoded, frame); err != nil {
		return adb.VideoFrame{}, err
	}
	return adb.VideoFrame{PNG: encoded.Bytes(), Width: frame.Bounds().Dx(), Height: frame.Bounds().Dy(), Still: true}, nil
}

func (m *model) finishVideo() error {
	done := make(chan struct{})
	go func() {
		m.pixels.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(3 * time.Second):
		return fmt.Errorf("video processes did not finish cleanup within 3 seconds")
	}
}

func readVideo(stream *videoCapture, epoch uint64) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-stream.ctx.Done():
			return nil
		case frame, ok := <-stream.frames:
			if !ok {
				return videoLoaded{epoch: epoch, video: stream, done: true, err: <-stream.done, elapsed: stream.elapsed}
			}
			return videoLoaded{epoch: epoch, video: stream, frame: frame}
		}
	}
}

func (m *model) applyVideo(msg videoLoaded) tea.Cmd {
	if msg.epoch != m.pixels.epoch || msg.video != m.pixels.video || !m.preview.enabled || m.viewOverlay != overlayNone {
		return nil
	}
	if msg.done {
		renew := msg.err == nil && !m.options.Demo && msg.elapsed >= 175*time.Second && len(m.pixels.frame.PNG) > 0
		m.stopVideo()
		m.preview.busy = false
		if renew && m.previewAvailable() && m.previewFits() {
			m.preview.stateReason = "Starting next recording segment"
			return m.startPixelMirror()
		}
		m.preview.problem = "Video stream ended unexpectedly before a full recording segment. Press p to retry."
		if msg.err != nil {
			m.preview.problem = "Video ended: " + msg.err.Error()
		}
		return nil
	}
	m.pixels.frame = msg.frame
	m.pixels.sequence++
	m.preview.busy, m.preview.problem = false, ""
	m.preview.capturedAt = time.Now()
	return readVideo(msg.video, msg.epoch)
}

func (m *model) pixelRect() terminalRect {
	panel := m.workspaceLayout().preview
	if panel.width == 0 || panel.height == 0 {
		return terminalRect{}
	}
	pane := panel.inset()
	notes := len(m.previewNotes(pane.width))
	r := terminalRect{pane.x, pane.y + 1 + notes, pane.width, max(0, pane.height-notes-3)}
	frame := m.pixels.frame
	if frame.Width < 1 || frame.Height < 1 || r.width < 1 || r.height < 1 {
		return r
	}
	cw, ch := m.previewCellSize()
	scale := min(float64(r.width*cw)/float64(frame.Width), float64(r.height*ch)/float64(frame.Height))
	if m.pixels.cellWidth > 0 && m.pixels.cellHeight > 0 {
		scale = min(1, scale)
	}
	cols := min(r.width, max(1, int(float64(frame.Width)*scale/float64(cw))))
	rows := min(r.height, max(1, int(float64(frame.Height)*scale/float64(ch))))
	return terminalRect{r.x + (r.width-cols)/2, r.y, cols, rows}
}

// String is evaluated by Bubble Tea on raw-message delivery, not by the
// asynchronous command. Invalidated frames therefore never reach the terminal.
type pixelOutput struct {
	model           *model
	epoch, sequence uint64
	probe           bool
}

func (p pixelOutput) String() string {
	m := p.model
	if m.hidden || p.epoch != m.pixels.epoch || !m.preview.enabled || !m.previewAvailable() || m.viewOverlay != overlayNone || !m.previewFits() {
		return ""
	}
	if p.probe {
		if !m.pixels.probing {
			return ""
		}
		return mirror.KittyProbe(m.pixels.probeID) + "\x1b[16t"
	}
	if p.sequence != m.pixels.sequence || m.pixels.video == nil {
		return ""
	}
	r := m.pixelRect()
	output, err := mirror.KittyFrame(m.pixels.imageID, m.pixels.frame.PNG, r.x, r.y+m.originY, r.width, r.height)
	if err != nil {
		return ""
	}
	return output
}

func (m *model) pixelCommands() tea.Cmd {
	var deletion strings.Builder
	if len(m.pixels.clearIDs) > 0 {
		var output strings.Builder
		for _, id := range m.pixels.clearIDs {
			output.WriteString(mirror.KittyDelete(id))
		}
		m.pixels.clearIDs = nil
		deletion.WriteString(output.String())
	}
	r := m.pixelRect()
	var frame *pixelOutput
	if !m.hidden && m.wantsPixels() && m.preview.enabled && m.viewOverlay == overlayNone && m.pixels.video != nil &&
		len(m.pixels.frame.PNG) > 0 && (m.pixels.sequence != m.pixels.queuedSequence || r != m.pixels.queuedRect) {
		m.pixels.queuedSequence, m.pixels.queuedRect = m.pixels.sequence, r
		frame = &pixelOutput{model: m, epoch: m.pixels.epoch, sequence: m.pixels.sequence}
	}
	if deletion.Len() == 0 && frame == nil {
		return nil
	}
	return tea.Raw(pixelUpdateOutput{deletion.String(), frame})
}

type pixelUpdateOutput struct {
	deletion string
	frame    *pixelOutput
}

func (p pixelUpdateOutput) String() string {
	if p.frame != nil {
		return p.deletion + p.frame.String()
	}
	return p.deletion
}

func (m *model) setMirrorRenderer(renderer string) {
	m.pausePreview(true)
	m.options.MirrorRenderer = renderer
	m.preview.problem = ""
	m.status = fmt.Sprintf("Mirror renderer: %s; open mirror or press v to start", renderer)
}

func demoVideo(ctx context.Context, emit func(adb.VideoFrame) error) error {
	ticker := time.NewTicker(time.Second / 12)
	defer ticker.Stop()
	for sequence := 0; ; sequence++ {
		img := mirror.DemoImage()
		for x := range img.Bounds().Dx() {
			img.SetNRGBA(x, sequence%img.Bounds().Dy(), color.NRGBA{R: 240, G: 150, B: 80, A: 255})
		}
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, img); err != nil {
			return err
		}
		if err := emit(adb.VideoFrame{PNG: encoded.Bytes(), Width: img.Bounds().Dx(), Height: img.Bounds().Dy()}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
