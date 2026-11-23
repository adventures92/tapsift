package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/logcat"
)

func TestSaveLogsFreezesRowsAndMetadataAtDialogOpen(t *testing.T) {
	m := fixtureLiveModel()
	uid := uint32(10100)
	m.app = adb.Package{Name: "dev.example.original", UID: &uid}
	m.device = adb.Device{Serial: "synthetic-device"}
	m.query = "original"
	m.visible = []logcat.Event{{Priority: logcat.Error, Buffer: "main", Raw: "2026-11-18 11:02:03.014  1  2 E Example: original \x1b[2J"}}
	m.store.Add(m.visible[0])
	pending, err := m.beginLogSave()
	if err != nil {
		t.Fatal(err)
	}
	if pending.kind != saveLogs || pending.count != 1 || pending.capturedAt.IsZero() || !filepath.IsAbs(pending.path) || filepath.Ext(pending.path) != ".log" {
		t.Fatal("invalid pending log snapshot metadata")
	}
	m.visible[0].Raw = "later"
	m.query = "later"
	uid++
	pending.request = 12
	dir := t.TempDir()
	path := filepath.Join(dir, "explicit name.log")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("snapshot preparation unexpectedly wrote a file: %v", err)
	}
	result := pending.write(path)().(saveFinished)
	if result.err != nil || result.path != path || result.request != 12 || result.count != 1 || result.kind != saveLogs {
		t.Fatalf("wrong completed save: %+v", result)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("original ?[2J")) || bytes.Contains(data, []byte("later")) || bytes.Contains(data, []byte{0x1b}) {
		t.Fatalf("saved logs changed snapshot semantics: %q, %v", data, err)
	}
	metaBytes, err := os.ReadFile(path + ".meta.json")
	if err != nil {
		t.Fatal(err)
	}
	var meta exportMetadata
	if err := json.Unmarshal(metaBytes, &meta); err != nil || meta.UID == nil || *meta.UID != 10100 || meta.Filter.Text != "original" || !meta.CapturedAt.Equal(pending.capturedAt) {
		t.Fatalf("saved metadata did not freeze capture scope: %+v, %v", meta, err)
	}
	assertPrivateSave(t, path)
	assertPrivateSave(t, path+".meta.json")
}

func TestSaveImageCopiesActivePixelsBeforePreviewCloses(t *testing.T) {
	m := fixtureLiveModel()
	m.preview.enabled = true
	m.preview.capturedAt = time.Date(2026, 11, 18, 11, 0, 0, 0, time.UTC)
	img := image.NewNRGBA(image.Rect(0, 0, 12, 8))
	img.SetNRGBA(1, 4, color.NRGBA{R: 222, A: 255})
	data, err := encodeSaveImage(t.Context(), img, maxPreviewPNGSize)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Clone(data)
	m.pixels.frame = adb.VideoFrame{PNG: data, Width: 12, Height: 8}
	pending, err := m.beginImageSave()
	if err != nil || pending.width != 12 || pending.height != 8 || pending.capturedAt != m.preview.capturedAt {
		t.Fatalf("invalid prepared screenshot metadata: %v", err)
	}
	data[0] = 0
	m.pausePreview(true)
	path := filepath.Join(t.TempDir(), "picture.png")
	result := pending.write(path)().(saveFinished)
	if result.err != nil || result.path != path || result.kind != saveImage {
		t.Fatalf("screenshot write: %+v", result)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("screenshot was not frozen: %v", err)
	}
	assertPrivateSave(t, path)
	if _, err := os.Stat(path + ".meta.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("image save created unexpected metadata: %v", err)
	}
	if result := pending.write(path)().(saveFinished); result.err == nil || !strings.Contains(result.err.Error(), "already exists") {
		t.Fatalf("saved screenshot was overwritten: %+v", result)
	}
	got, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("conflict altered original screenshot: %v", err)
	}
}

func TestSaveRetainedTextPreviewAndRejectsTrailingPNG(t *testing.T) {
	m := fixtureLiveModel()
	m.preview.enabled = true
	m.preview.frame = image.NewNRGBA(image.Rect(0, 0, 11, 5))
	blue := color.NRGBA{B: 111, A: 255}
	m.preview.frame.SetNRGBA(2, 3, blue)
	pending, err := m.beginImageSave()
	if err != nil {
		t.Fatal(err)
	}
	m.preview.frame.SetNRGBA(2, 3, color.NRGBA{})
	frame, err := png.Decode(bytes.NewReader(pending.image))
	if err != nil || color.NRGBAModel.Convert(frame.At(2, 3)) != blue {
		t.Fatalf("retained preview was not copied: %v", err)
	}
	pending.image = append(pending.image, 'X')
	path := filepath.Join(t.TempDir(), "bad.png")
	result := pending.write(path)().(saveFinished)
	if result.err == nil || !strings.Contains(result.err.Error(), "malformed PNG") {
		t.Fatalf("could not reject malformed preview before writing: %+v", result)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("malformed PNG left a file: %v", err)
	}
}

func TestSaveDestinationValidation(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, given := range []string{"", " \t ", "bad.log\x1b", "name.txt", "name.log/", "missing/name.log"} {
		if _, err := resolveSavePath(given, ".log"); err == nil {
			t.Errorf("invalid destination accepted: %q", given)
		}
	}
	if path, err := resolveSavePath("name with spaces.LOG", ".log"); err != nil || path != filepath.Join(dir, "name with spaces.LOG") {
		t.Fatalf("relative path was not resolved: %q, %v", path, err)
	}
	if path, err := resolveSavePath("~anotheruser.log", ".log"); err != nil || path != filepath.Join(dir, "~anotheruser.log") {
		t.Fatalf("non-home tilde reference was altered: %q, %v", path, err)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if path, err := resolveSavePath("~/synthetic.log", ".log"); err != nil || path != filepath.Join(home, "synthetic.log") {
			t.Fatalf("home path was not resolved: %q, %v", path, err)
		}
	}
}

func TestPrepareDemoScreenshotCapturesIdentityWithoutADB(t *testing.T) {
	m := newModel(t.Context(), Options{Demo: true, ADBPath: "/unavailable-adb"})
	m.generation = 24
	m.activeTargetID = "demo:pixel9"
	m.device = adb.Device{Serial: "demo-emulator-5554", State: "ready", TransportID: "7"}
	cmd := m.prepareImageSave(t.Context(), 41)
	m.activeTargetID = "unrelated-target"
	m.device.TransportID = "8"
	m.generation++
	result := cmd().(imageSavePrepared)
	if result.err != nil || result.request != 41 || result.generation != 24 || result.target != "demo:pixel9" || result.transport != "7" || result.save.width != 160 || result.save.height != 320 {
		t.Fatalf("invalid demo screenshot preparation: request=%d, generation=%d, size=%dx%d, error=%v", result.request, result.generation, result.save.width, result.save.height, result.err)
	}
	broken, cancel := context.WithCancel(t.Context())
	cancel()
	if result := m.prepareImageSave(broken, 42)().(imageSavePrepared); !errors.Is(result.err, context.Canceled) {
		t.Fatalf("cancelled screenshot preparation succeeded: %v", result.err)
	}
}

func TestPrepareFreshScreenshotPreservesFullResolutionAndPinning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake Android capture uses the POSIX shell")
	}
	dir := t.TempDir()
	fixture := filepath.Join(dir, "synthetic-fixture.png")
	img := image.NewNRGBA(image.Rect(0, 0, 1080, 1920))
	data, err := encodeSaveImage(t.Context(), img, maxSavedPNGSize)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAPSIFT_TEST_SAVE_PNG_FIXTURE", fixture)
	tool := filepath.Join(dir, "adb")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nset -eu\ntest \"$*\" = '-t 7 exec-out screencap -p'\ncat \"$TAPSIFT_TEST_SAVE_PNG_FIXTURE\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := fixtureLiveModel()
	m.device = adb.Device{Serial: "synthetic-device", State: "device", TransportID: "7"}
	m.activeTargetID = "android:synthetic-device"
	m.stream = &capture{}
	m.client, err = adb.New(tool).WithTransportID("7")
	if err != nil {
		t.Fatal(err)
	}
	prepared := m.prepareImageSave(t.Context(), 48)().(imageSavePrepared)
	if prepared.err != nil || prepared.save.width != 1080 || prepared.save.height != 1920 || !filepath.IsAbs(prepared.save.path) {
		t.Fatalf("fresh capture did not preserve full resolution: %dx%d, %v", prepared.save.width, prepared.save.height, prepared.err)
	}
	path := filepath.Join(dir, "explicit.png")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh capture wrote output before confirmation: %v", err)
	}
	result := prepared.save.write(path)().(saveFinished)
	if result.err != nil || result.path != path || result.request != 48 {
		t.Fatalf("full resolution save failed: %+v", result)
	}
	assertPrivateSave(t, path)
}

func assertPrivateSave(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("file permissions = %o, want 600", info.Mode().Perm())
	}
}
