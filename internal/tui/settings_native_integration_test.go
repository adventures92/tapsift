package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/charmbracelet/x/ansi"
)

func TestNativeSettingsSaveUsesChosenPathAndFrozenLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chosen file.log")
	m := nativeSettingsSaveModel(t, selectNativeFixturePath(t, path))
	choose := m.openLogSave()
	if choose == nil || !m.savePicking || m.canType() {
		t.Fatal("native picker did not suspend terminal path entry")
	}
	m.visible[0].Raw = "later log line"
	msg := choose().(destinationChosen)
	if msg.err != nil || msg.cancelled || msg.path != path {
		t.Fatalf("unexpected chooser result: %+v", msg)
	}
	assertNativeSaveAbsent(t, path)
	write := m.applyDestination(msg)
	if write == nil || m.savePicking || !m.save.writing || m.input != path {
		t.Fatal("native Save did not confirm the selected path")
	}
	finishNativeSettingsSave(t, m, write, path)
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "original log line\n" {
		t.Fatalf("picker did not save the frozen logs: %q, %v", data, err)
	}
	assertPrivateSave(t, path)
	assertPrivateSave(t, path+".meta.json")
}

func TestNativeSettingsSaveCancellationDropsPayload(t *testing.T) {
	m := nativeSettingsSaveModel(t, fakeSavePicker(t, `printf 'cancelled\n'`))
	choose := m.openLogSave()
	if choose == nil || len(m.save.events) == 0 {
		t.Fatal("log save did not prepare a payload before opening the picker")
	}
	suggested := m.save.path
	msg := choose().(destinationChosen)
	if msg.err != nil || !msg.cancelled || m.applyDestination(msg) != nil {
		t.Fatalf("native cancellation started a write: %+v", msg)
	}
	if m.viewOverlay != overlayNone || m.savePicking || m.save.kind != 0 || len(m.save.events) != 0 || m.input != "" {
		t.Fatal("cancellation retained save state")
	}
	assertNativeSaveAbsent(t, suggested)
}

func TestNativeSettingsSaveErrorFallsBackToEditablePath(t *testing.T) {
	m := nativeSettingsSaveModel(t, fakeSavePicker(t, `exit 17`))
	choose := m.openLogSave()
	if choose == nil {
		t.Fatal("native picker was not opened")
	}
	msg := choose().(destinationChosen)
	if msg.err == nil || m.applyDestination(msg) != nil || !m.canType() || m.viewOverlay != overlaySave || m.save.err == nil || m.savePicking {
		t.Fatal("native picker failure did not keep the snapshot available for an editable destination")
	}
	path := filepath.Join(t.TempDir(), "fallback.log")
	m.key(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.Update(tea.PasteMsg{Content: path})
	if m.input != path {
		t.Fatal("fallback path was not editable")
	}
	finishNativeSettingsSave(t, m, m.key(tea.KeyPressMsg{Code: tea.KeyEnter}), path)
}

func TestNativeSettingsSaveIgnoresLatePickerAfterEscape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "late.log")
	m := nativeSettingsSaveModel(t, selectNativeFixturePath(t, path))
	choose := m.openLogSave()
	if choose == nil {
		t.Fatal("native picker was not opened")
	}
	late := choose().(destinationChosen)
	if late.err != nil || late.path != path {
		t.Fatalf("could not prepare a valid late result: %+v", late)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.viewOverlay != overlayNone || m.savePicking || len(m.save.events) != 0 {
		t.Fatal("Escape did not clear the first dialog")
	}
	replacement := m.openLogSave()
	if replacement == nil || m.saveRequest == late.request {
		t.Fatal("replacement dialog reused the old picker request")
	}
	if cmd := m.applyDestination(late); cmd != nil || !m.savePicking || m.save.writing || m.input == path {
		t.Fatal("late result advanced a different save dialog")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	_ = replacement()
	assertNativeSaveAbsent(t, path)
}

func TestNativeSettingsCategoriesStaySeparateAndKeepFocus(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 36, Height: 7}, {Width: 80, Height: 24}, {Width: 140, Height: 32}} {
		t.Run(fmt.Sprintf("%dx%d", size.Width, size.Height), func(t *testing.T) {
			m := newModel(t.Context(), Options{Demo: true, NoAnimation: true})
			m.Update(size)
			m.open(overlayPalette)
			var opensSettings bool
			for _, choice := range m.choices() {
				opensSettings = opensSettings || actions[choice.index].id == actionSettings
				for _, setting := range settingsEntries {
					if actions[choice.index].id == setting.action {
						t.Fatalf("setting %q appeared in Commands", setting.name)
					}
				}
			}
			if !opensSettings {
				t.Fatal("Commands has no entry point to Settings")
			}
			m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
			m.key(tea.KeyPressMsg{Code: ',', Text: ","})
			if m.viewOverlay != overlaySettings || m.settingsCategory != settingsLayout {
				t.Fatal("Settings did not open on Layout")
			}
			m.key(tea.KeyPressMsg{Code: tea.KeyTab})
			if m.settingsCategory != settingsMirror {
				t.Fatal("Tab did not move to Mirror")
			}
			layout := m.modalLayout()
			tab := layout.tabRegion(int(settingsFiles))
			handled, cmd := m.modalClick(tab.x+tab.width/2, tab.y)
			if !handled || cmd != nil || m.settingsCategory != settingsFiles || m.choice != 0 {
				t.Fatal("clicking Files did not select its category")
			}
			m.key(tea.KeyPressMsg{Code: tea.KeyDown})
			m.key(tea.KeyPressMsg{Code: tea.KeyDown})
			focus := m.choice
			if choices := m.choices(); focus != 2 || len(choices) != 3 || settingsEntries[choices[focus].index].action != actionSaveTerminal {
				t.Fatal("terminal destination editor is missing from Files")
			}
			m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.viewOverlay != overlaySettings || m.settingsCategory != settingsFiles || m.choice != focus || m.options.SaveDialog != "terminal" || m.choices()[focus].label != "current" {
				t.Fatal("applying a setting lost category or focus")
			}
			for _, row := range strings.Split(m.View().Content, "\n") {
				if lipgloss.Width(ansi.Strip(row)) > size.Width {
					t.Fatal("Settings escaped the terminal width")
				}
			}
		})
	}
}

func nativeSettingsSaveModel(t *testing.T, picker string) *model {
	t.Helper()
	m := newModel(t.Context(), Options{Demo: true, SaveDialog: "native", NoAnimation: true})
	m.pickerExecutable = picker
	m.visible = []logcat.Event{{Raw: "original log line"}}
	m.store.Add(m.visible[0])
	t.Cleanup(func() {
		if err := m.finishSaves(); err != nil {
			t.Error(err)
		}
	})
	return m
}

func selectNativeFixturePath(t *testing.T, path string) string {
	t.Helper()
	t.Setenv("TAPSIFT_TEST_NATIVE_INTEGRATION_PATH", path)
	return fakeSavePicker(t, `printf 'path:%s\n' "$TAPSIFT_TEST_NATIVE_INTEGRATION_PATH"`)
}

func finishNativeSettingsSave(t *testing.T, m *model, write tea.Cmd, path string) {
	t.Helper()
	if write == nil {
		t.Fatal("save did not start a write")
	}
	result := write().(saveFinished)
	m.applySave(result)
	if result.err != nil || result.path != path || m.save.result != path || m.save.writing || len(m.save.events) != 0 {
		t.Fatalf("save confirmation missing or payload retained: %+v", result)
	}
}

func assertNativeSaveAbsent(t *testing.T, path string) {
	t.Helper()
	for _, file := range []string{path, path + ".meta.json"} {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("save wrote before confirmation: %v", err)
		}
	}
}
