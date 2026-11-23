package preferences

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type PreviewSide string

const (
	PreviewLeft   PreviewSide = "left"
	PreviewRight  PreviewSide = "right"
	layoutVersion             = 2
)

func LayoutPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate screen mirror layout: %w", err)
	}
	return filepath.Join(dir, "tapsift-screen-mirror", "layout.json"), nil
}

type layout struct {
	Version     int         `json:"version"`
	PreviewSide PreviewSide `json:"preview_side"`
}

func LoadPreviewSide(path string) (PreviewSide, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return PreviewRight, nil
	}
	if err != nil {
		return PreviewRight, err
	}
	var saved *layout
	if err := json.Unmarshal(data, &saved); err != nil {
		return PreviewRight, err
	}
	if saved == nil {
		return PreviewRight, errors.New("missing screen layout object")
	}
	if saved.Version != 0 && saved.Version != 1 && saved.Version != layoutVersion {
		return PreviewRight, fmt.Errorf("unsupported layout version %d", saved.Version)
	}
	if saved.PreviewSide != "" && saved.PreviewSide != PreviewLeft && saved.PreviewSide != PreviewRight {
		return PreviewRight, fmt.Errorf("unknown preview side %q", saved.PreviewSide)
	}
	if saved.Version < layoutVersion {
		// The original default and explicit left choices have the same encoding.
		if err := SavePreviewSide(path, PreviewRight); err != nil {
			return PreviewRight, fmt.Errorf("migrate screen layout: %w", err)
		}
		return PreviewRight, nil
	}
	if saved.PreviewSide == PreviewLeft {
		return PreviewLeft, nil
	}
	return PreviewRight, nil
}

func SavePreviewSide(path string, side PreviewSide) error {
	if side != PreviewLeft && side != PreviewRight {
		return fmt.Errorf("unknown preview side %q", side)
	}
	return save(path, layout{Version: layoutVersion, PreviewSide: side})
}
