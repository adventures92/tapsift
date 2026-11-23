package preferences

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestTargetFavoritesPersistOnlyExplicitStableSelections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "preferences.json")
	const selected, emulator, simulator = "android:phone", "avd:Pixel_7", "ios:SIMULATOR-ID"
	var config Config
	config.SelectOnTarget(selected, "com.example.app")
	config.SetFavorite("com.example.app", true)
	config.SetTargetFavorite(emulator, true)
	config.SetTargetFavorite(emulator, true)
	config.SetTargetFavorite(simulator, true)
	config.SetTargetFavorite("", true)
	if err := Save(path, config); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.IsTargetFavorite(selected) || loaded.IsTargetFavorite("android:emulator-5554") || len(loaded.FavoriteTargets) != 2 || !loaded.IsTargetFavorite(emulator) || !loaded.IsTargetFavorite(simulator) {
		t.Fatalf("incorrect explicit favorites: %+v", loaded.FavoriteTargets)
	}
	loaded.SetTargetFavorite(emulator, false)
	if err := Save(path, loaded); err != nil {
		t.Fatal(err)
	}
	loaded, err = Load(path)
	if err != nil || loaded.IsTargetFavorite(emulator) || !loaded.IsTargetFavorite(simulator) || !loaded.IsFavorite("com.example.app") {
		t.Fatalf("device unstar changed another preference: %+v, %v", loaded, err)
	}
}

func TestSaveLoadRemembersSelectionAndExplicitFavorites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	path := filepath.Join(dir, "preferences.json")
	config, err := Load(path)
	if err != nil || !reflect.DeepEqual(config, Config{}) {
		t.Fatalf("missing preferences returned %#v, %v", config, err)
	}
	config.Select("com.example.first")
	config.Select("com.example.next")
	config.Select("com.example.first")
	if len(config.Favorites) != 0 {
		t.Fatalf("selection unexpectedly starred apps: %v", config.Favorites)
	}
	config.SetFavorite("com.example.next", true)
	if err := Save(path, config); err != nil {
		t.Fatal(err)
	}
	config.Select("com.example.last")
	if err := Save(path, config); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(path)
	if err != nil || !reflect.DeepEqual(saved, config) || !reflect.DeepEqual(saved.Favorites, []string{"com.example.next"}) {
		t.Fatalf("saved config lost data: %#v, %v", saved, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v, %v", entries, err)
	}
	if runtime.GOOS != "windows" {
		checkMode(t, dir, 0o700)
		checkMode(t, path, 0o600)
	}
}

func TestLoadPreservesLegacyFavoritesWithoutStarringSelectedApp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"selected_app":"com.example.last","favorites":["com.example.first","com.example.first",""]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{SelectedApp: "com.example.last", Favorites: []string{"com.example.first"}}
	if !reflect.DeepEqual(config, want) {
		t.Fatalf("got %#v, want %#v", config, want)
	}
}

func checkMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != want {
		t.Fatalf("%s permissions %o, want %o", filepath.Base(path), mode, want)
	}
}

func TestTargetSelectionsDoNotLeakAcrossDevices(t *testing.T) {
	c := Config{SelectedApp: "com.example.legacy"}
	if c.AppForTarget("android:first") != "com.example.legacy" {
		t.Fatal("legacy selection lost")
	}
	c.SelectOnTarget("avd:Pixel", "com.example.first")
	c.SelectOnTarget("android:physical", "com.example.second")
	if c.AppForTarget("avd:Pixel") != "com.example.first" || c.AppForTarget("android:physical") != "com.example.second" || c.AppForTarget("android:unknown") != "" {
		t.Fatalf("incorrect target scoping: %+v", c)
	}
	if len(c.Favorites) != 0 {
		t.Fatalf("target selection unexpectedly starred apps: %v", c.Favorites)
	}
	path := filepath.Join(t.TempDir(), "private", "preferences.json")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, c) {
		t.Fatalf("roundtrip changed targets: got=%+v want=%+v", got, c)
	}
}

func TestExplicitUnfavoriteSurvivesReloadAndSelection(t *testing.T) {
	const app = "com.example.app"
	path := filepath.Join(t.TempDir(), "private", "preferences.json")
	c := Config{}
	c.SelectOnTarget("android:first", app)
	c.SetFavorite(app, true)
	c.SetFavorite(app, false)
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	saved.SelectOnTarget("android:second", app)
	if saved.IsFavorite(app) || saved.SelectedApp != app || saved.AppForTarget("android:first") != app {
		t.Fatalf("unfavorite or target selection lost: %+v", saved)
	}
	saved.SetFavorite(app, true)
	if err := Save(path, saved); err != nil {
		t.Fatal(err)
	}
	saved, err = Load(path)
	if err != nil || !saved.IsFavorite(app) || len(saved.UnfavoritedApps) != 0 {
		t.Fatalf("explicit refavorite lost: %+v, %v", saved, err)
	}
}
