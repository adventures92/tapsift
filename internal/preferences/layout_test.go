package preferences

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPreviewSidePersistenceAndLegacyDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screen-mirror", "layout.json")
	if side, err := LoadPreviewSide(path); err != nil || side != PreviewRight {
		t.Fatalf("new layout defaulted to %q: %v", side, err)
	}
	for _, expected := range []PreviewSide{PreviewRight, PreviewLeft} {
		if err := SavePreviewSide(path, expected); err != nil {
			t.Fatal(err)
		}
		side, err := LoadPreviewSide(path)
		if err != nil || side != expected {
			t.Fatalf("read side %q, want %q: %v", side, expected, err)
		}
	}
	if runtime.GOOS != "windows" {
		checkMode(t, path, 0o600)
		checkMode(t, filepath.Dir(path), 0o700)
	}
	if err := os.WriteFile(path, []byte(`{"preview_side":"top"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if side, err := LoadPreviewSide(path); err == nil || side != PreviewRight {
		t.Fatalf("invalid placement silently loaded: %q, %v", side, err)
	}
	shared, sharedErr := DefaultPath()
	layout, layoutErr := LayoutPath()
	if sharedErr != nil || layoutErr != nil || filepath.Dir(shared) == filepath.Dir(layout) {
		t.Fatalf("experiment layout is not isolated: %s, %s, %v, %v", shared, layout, sharedErr, layoutErr)
	}
}

func TestLegacyPreviewSideMigratesRightThenPreservesExplicitLeft(t *testing.T) {
	for name, legacy := range map[string]string{
		"unversioned-left":  `{"preview_side":"left"}`,
		"v1-left":           `{"version":1,"preview_side":"left"}`,
		"unversioned-right": `{"preview_side":"right"}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "layout")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "layout.json")
			if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
				t.Fatal(err)
			}
			if side, err := LoadPreviewSide(path); err != nil || side != PreviewRight {
				t.Fatalf("legacy setting did not migrate right: %q, %v", side, err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var saved layout
			if err := json.Unmarshal(data, &saved); err != nil || saved.Version != 2 || saved.PreviewSide != PreviewRight {
				t.Fatalf("migration did not persist v2 right: %+v, %v", saved, err)
			}
			if err := SavePreviewSide(path, PreviewLeft); err != nil {
				t.Fatal(err)
			}
			if side, err := LoadPreviewSide(path); err != nil || side != PreviewLeft {
				t.Fatalf("explicit v2 left was replaced: %q, %v", side, err)
			}
		})
	}
}

func TestInvalidPreviewSettingsFallbackWithoutOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "layout.json")
	for _, invalid := range []string{`{`, `null`, `{"version":2,"preview_side":"top"}`, `{"version":99,"preview_side":"left"}`} {
		if err := os.WriteFile(path, []byte(invalid), 0o600); err != nil {
			t.Fatal(err)
		}
		if side, err := LoadPreviewSide(path); err == nil || side != PreviewRight {
			t.Fatalf("invalid setting should fall back to right: %q, %v", side, err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != invalid {
			t.Fatalf("invalid setting was overwritten: %q, %v", data, err)
		}
	}
}
