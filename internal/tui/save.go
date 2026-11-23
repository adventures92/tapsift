package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/mirror"
)

type saveKind uint8

const (
	saveLogs saveKind = iota + 1
	saveImage
	saveTimestamp     = "20060102-150405.000000000"
	maxPreviewPNGSize = 4 * 1024 * 1024
	maxSavedPNGSize   = 24 * 1024 * 1024
	maxSavedPNGSide   = 4096
	maxSavedPixels    = 8 * 1024 * 1024
)

type pendingSave struct {
	kind          saveKind
	path          string
	capturedAt    time.Time
	count         int
	width, height int
	request       uint64
	writing       bool
	err           error
	result        string
	notice        string

	events   []logcat.Event
	metadata exportMetadata
	image    []byte
}

type saveFinished struct {
	request uint64
	kind    saveKind
	path    string
	count   int
	err     error
}

type imageSavePrepared struct {
	request, generation uint64
	target, transport   string
	save                pendingSave
	err                 error
}

func (m *model) beginLogSave() (pendingSave, error) {
	if len(m.visible) == 0 {
		return pendingSave{}, errors.New("no matching logs to save")
	}
	now := time.Now().UTC()
	path, err := suggestSavePath("tapsift-logs", ".log", now)
	if err != nil {
		return pendingSave{}, err
	}
	events, metadata := m.logExportSnapshot(now)
	return pendingSave{kind: saveLogs, path: path, capturedAt: now, count: len(events), events: events, metadata: metadata}, nil
}

func (m *model) beginImageSave() (pendingSave, error) {
	if !m.preview.enabled || (len(m.pixels.frame.PNG) == 0 && m.preview.frame == nil) {
		return pendingSave{}, errors.New("open the screen preview and wait for a frame to save")
	}
	at := m.preview.capturedAt
	var data []byte
	if len(m.pixels.frame.PNG) != 0 {
		if len(m.pixels.frame.PNG) > maxPreviewPNGSize {
			return pendingSave{}, errors.New("preview PNG exceeds the screenshot size limit")
		}
		data = bytes.Clone(m.pixels.frame.PNG)
	} else {
		var err error
		data, err = encodeSaveImage(context.Background(), m.preview.frame, maxPreviewPNGSize)
		if err != nil {
			return pendingSave{}, err
		}
	}
	return newPendingImageSave(data, at, m.preview.notice)
}

func (m *model) prepareImageSave(ctx context.Context, request uint64) tea.Cmd {
	identity := imageSavePrepared{
		request: request, generation: m.generation, target: m.activeTargetID, transport: m.device.TransportID,
	}
	client, serial, demo, available := m.client, m.device.Serial, m.options.Demo, m.previewAvailable()
	return func() tea.Msg {
		result := identity
		if !available {
			result.err = errors.New("select a connected Android device to take a screenshot")
			return result
		}
		var img image.Image
		var notice string
		if demo {
			img = mirror.DemoImage()
		} else {
			img, notice, result.err = client.ScreenshotWithInfo(ctx, serial)
			if result.err != nil {
				return result
			}
		}
		at := time.Now().UTC()
		data, err := encodeSaveImage(ctx, img, maxSavedPNGSize)
		if err != nil {
			result.err = err
			return result
		}
		result.save, result.err = newPendingImageSave(data, at, notice)
		result.save.request = request
		return result
	}
}

func newPendingImageSave(data []byte, at time.Time, notice string) (pendingSave, error) {
	width, height, err := savedPNGDimensions(data)
	if err != nil {
		return pendingSave{}, err
	}
	nameTime := at
	if nameTime.IsZero() {
		nameTime = time.Now()
	}
	path, err := suggestSavePath("tapsift-screen", ".png", nameTime)
	if err != nil {
		return pendingSave{}, err
	}
	return pendingSave{kind: saveImage, path: path, capturedAt: at, width: width, height: height, image: data, notice: notice}, nil
}

func (s pendingSave) write(path string) tea.Cmd {
	return func() tea.Msg {
		result := saveFinished{request: s.request, kind: s.kind, count: s.count}
		var extension string
		switch s.kind {
		case saveLogs:
			extension = ".log"
		case saveImage:
			extension = ".png"
		default:
			result.err = errors.New("there is no prepared save")
			return result
		}
		result.path, result.err = resolveSavePath(path, extension)
		if result.err != nil {
			return result
		}
		if s.kind == saveLogs {
			result.err = writeExport(result.path, s.events, s.metadata)
		} else {
			result.err = writeSavedImage(result.path, s.image)
		}
		if errors.Is(result.err, os.ErrExist) {
			if s.kind == saveLogs {
				result.err = errors.New("the log or metadata file already exists. Choose a new file name")
			} else {
				result.err = errors.New("the screenshot file already exists. Choose a new file name")
			}
		}
		return result
	}
}

func suggestSavePath(prefix, extension string, at time.Time) (string, error) {
	name := prefix + "-" + at.UTC().Format(saveTimestamp) + extension
	if home, err := os.UserHomeDir(); err == nil {
		downloads := filepath.Join(home, "Downloads")
		if info, err := os.Stat(downloads); err == nil && info.IsDir() {
			return filepath.Abs(filepath.Join(downloads, name))
		}
	}
	return filepath.Abs(name)
}

func resolveSavePath(path, extension string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("enter a file destination")
	}
	if strings.ContainsFunc(path, unicode.IsControl) {
		return "", errors.New("the destination contains a control character")
	}
	if strings.HasSuffix(path, string(filepath.Separator)) {
		return "", fmt.Errorf("choose a file ending in %s", extension)
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("cannot expand the home directory. Enter an absolute destination")
		}
		if path == "~" {
			path = home
		} else {
			path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}
	full, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve the destination: %w", err)
	}
	if strings.ContainsFunc(full, unicode.IsControl) {
		return "", errors.New("the absolute destination contains a control character")
	}
	if !strings.EqualFold(filepath.Ext(full), extension) {
		return "", fmt.Errorf("choose a file ending in %s", extension)
	}
	parent, err := os.Stat(filepath.Dir(full))
	if errors.Is(err, os.ErrNotExist) || (err == nil && !parent.IsDir()) {
		return "", errors.New("the destination folder does not exist. Choose an existing folder")
	}
	if err != nil {
		return "", fmt.Errorf("check the destination folder: %w", err)
	}
	return full, nil
}

func savedPNGDimensions(data []byte) (width, height int, err error) {
	if len(data) == 0 || len(data) > maxSavedPNGSize {
		return 0, 0, errors.New("preview PNG exceeds the screenshot size limit")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, errors.New("current preview contains an invalid PNG")
	}
	if !validSaveImageBounds(config.Width, config.Height) {
		return 0, 0, errors.New("preview dimensions exceed the screenshot limit")
	}
	return config.Width, config.Height, nil
}

func validSaveImageBounds(width, height int) bool {
	return width > 0 && height > 0 && width <= maxSavedPNGSide && height <= maxSavedPNGSide && width*height <= maxSavedPixels
}

func encodeSaveImage(ctx context.Context, img image.Image, limit int) ([]byte, error) {
	if img == nil {
		return nil, errors.New("no screenshot frame is available")
	}
	bounds := img.Bounds()
	if !validSaveImageBounds(bounds.Dx(), bounds.Dy()) {
		return nil, errors.New("preview dimensions exceed the screenshot limit")
	}
	output := savePNGBuffer{ctx: ctx, limit: limit}
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&output, img); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return output.data.Bytes(), nil
}

type savePNGBuffer struct {
	ctx   context.Context
	data  bytes.Buffer
	limit int
}

func (b *savePNGBuffer) Write(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > b.limit-b.data.Len() {
		return 0, errors.New("encoded screenshot exceeds the size limit")
	}
	return b.data.Write(p)
}

func writeSavedImage(path string, data []byte) error {
	if _, _, err := savedPNGDimensions(data); err != nil {
		return err
	}
	input := bytes.NewReader(data)
	if _, err := png.Decode(input); err != nil || input.Len() != 0 {
		return errors.New("current preview contains an incomplete or malformed PNG")
	}
	return exportFile(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}
