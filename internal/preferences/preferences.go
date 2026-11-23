package preferences

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

type Config struct {
	SelectedApp     string            `json:"selected_app,omitempty"`
	Favorites       []string          `json:"favorites,omitempty"`
	UnfavoritedApps []string          `json:"unfavorited_apps,omitempty"`
	SelectedTarget  string            `json:"selected_target,omitempty"`
	FavoriteTargets []string          `json:"favorite_targets,omitempty"`
	AppByTarget     map[string]string `json:"app_by_target,omitempty"`
}

// AppForTarget only falls back to a global selection from legacy preferences.
func (c Config) AppForTarget(target string) string {
	if app := c.AppByTarget[target]; app != "" {
		return app
	}
	if len(c.AppByTarget) == 0 {
		return c.SelectedApp
	}
	return ""
}

func (c *Config) SelectOnTarget(target, app string) {
	c.SelectedTarget = target
	if target != "" && app != "" {
		if c.AppByTarget == nil {
			c.AppByTarget = make(map[string]string)
		}
		c.AppByTarget[target] = app
	}
	c.Select(app)
}

func (c *Config) Select(app string) {
	c.SelectedApp = app
	if app != "" && !slices.Contains(c.UnfavoritedApps, app) && !slices.Contains(c.Favorites, app) {
		c.Favorites = append(c.Favorites, app)
	}
}

func (c Config) IsFavorite(app string) bool {
	return slices.Contains(c.Favorites, app) && !slices.Contains(c.UnfavoritedApps, app)
}

func (c *Config) SetFavorite(app string, favorite bool) {
	if app == "" {
		return
	}
	matches := func(name string) bool { return name == app }
	if favorite {
		c.UnfavoritedApps = slices.DeleteFunc(c.UnfavoritedApps, matches)
		if !slices.Contains(c.Favorites, app) {
			c.Favorites = append(c.Favorites, app)
		}
		return
	}
	c.Favorites = slices.DeleteFunc(c.Favorites, matches)
	if !slices.Contains(c.UnfavoritedApps, app) {
		c.UnfavoritedApps = append(c.UnfavoritedApps, app)
	}
}

func (c Config) IsTargetFavorite(id string) bool {
	return id != "" && slices.Contains(c.FavoriteTargets, id)
}

func (c *Config) SetTargetFavorite(id string, favorite bool) {
	if id == "" {
		return
	}
	if !favorite {
		c.FavoriteTargets = slices.DeleteFunc(c.FavoriteTargets, func(saved string) bool { return saved == id })
	} else if !c.IsTargetFavorite(id) {
		c.FavoriteTargets = append(c.FavoriteTargets, id)
	}
}

func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate preferences: %w", err)
	}
	return filepath.Join(dir, "tapsift", "preferences.json"), nil
}

func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("load preferences: %w", err)
	}
	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return Config{}, fmt.Errorf("decode preferences: %w", err)
	}
	return config.normalized(), nil
}

func Save(path string, config Config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create preferences directory: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("inspect preferences directory: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("preferences directory must be private (0700)")
	}
	file, err := os.CreateTemp(dir, ".preferences-*")
	if err != nil {
		return fmt.Errorf("create temporary preferences: %w", err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(0o600); err != nil {
		return fmt.Errorf("set preferences permissions: %w", err)
	}
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(config.normalized()); err != nil {
		return fmt.Errorf("encode preferences: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync preferences: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close preferences: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("replace preferences: %w", err)
	}
	return nil
}

func (c Config) normalized() Config {
	normalized := Config{SelectedTarget: c.SelectedTarget}
	for _, id := range c.FavoriteTargets {
		normalized.SetTargetFavorite(id, true)
	}
	for _, app := range c.UnfavoritedApps {
		normalized.SetFavorite(app, false)
	}
	for _, app := range c.Favorites {
		if c.IsFavorite(app) {
			normalized.SetFavorite(app, true)
		}
	}
	normalized.Select(c.SelectedApp)
	for target, app := range c.AppByTarget {
		if target == "" || app == "" {
			continue
		}
		if normalized.AppByTarget == nil {
			normalized.AppByTarget = make(map[string]string)
		}
		normalized.AppByTarget[target] = app
	}
	return normalized
}
