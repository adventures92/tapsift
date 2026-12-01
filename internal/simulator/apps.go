package simulator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const maxAppList = 4 * 1024 * 1024

// Simulator inventories can include local development bundles with underscores.
var bundlePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*$`)

type App struct {
	BundleID    string `json:"bundle_id"`
	Name        string `json:"name,omitempty"`
	Executable  string `json:"executable,omitempty"`
	BundlePath  string `json:"bundle_path,omitempty"`
	ProcessPath string `json:"process_path,omitempty"`

	udid, resolvedID, resolvedPath string
}

func (a App) boundTo(udid string) bool {
	return a.udid == udid && a.BundleID != "" && a.BundleID == a.resolvedID &&
		a.ProcessPath != "" && a.ProcessPath == a.resolvedPath
}

// Apps lists installed bundles. An empty ProcessPath means that the bundle
// cannot be scoped to a unique, safe executable path.
func (c Client) Apps(ctx context.Context, udid string) ([]App, error) {
	udid, err := CanonicalUDID(udid)
	if err != nil {
		return nil, err
	}
	out, err := boundedOutput(ctx, "list simulator apps", c.xcrun, nil, maxAppList, "simctl", "listapps", udid)
	if err != nil {
		return nil, err
	}
	if !json.Valid(out) {
		out, err = boundedOutput(ctx, "decode simulator app list", "/usr/bin/plutil", bytes.NewReader(out), maxAppList,
			"-convert", "json", "-o", "-", "-")
		if err != nil {
			return nil, err
		}
	}
	return parseApps(out, udid)
}

// ResolveApp resolves an exact installed bundle identifier on the selected Simulator.
func (c Client) ResolveApp(ctx context.Context, udid, bundleID string) (App, error) {
	if !bundlePattern.MatchString(bundleID) || len(bundleID) > 255 {
		return App{}, errors.New("a valid simulator app bundle ID is required")
	}
	apps, err := c.Apps(ctx, udid)
	if err != nil {
		return App{}, err
	}
	for _, app := range apps {
		if app.BundleID == bundleID && app.ProcessPath != "" {
			return app, nil
		}
	}
	return App{}, fmt.Errorf("cannot resolve a unique executable path for simulator app %q", bundleID)
}

func parseApps(data []byte, udid string) ([]App, error) {
	entries, err := objectFields(data)
	if err != nil {
		return nil, fmt.Errorf("decode simulator app list: %w", err)
	}
	apps := make([]App, 0, len(entries))
	paths := make(map[string]int)
	for id, raw := range entries {
		fields, err := objectFields(raw)
		if err != nil {
			return nil, fmt.Errorf("decode simulator app metadata: %w", err)
		}
		app := App{BundleID: id, Name: stringField(fields, "CFBundleDisplayName"), Executable: stringField(fields, "CFBundleExecutable")}
		if app.Name == "" {
			app.Name = stringField(fields, "CFBundleName")
		}
		if !bundlePattern.MatchString(id) || len(id) > 255 {
			return nil, errors.New("unexpected simulator bundle ID in app list")
		}
		identifier := stringField(fields, "CFBundleIdentifier")
		app.BundlePath = resolvedBundlePath(stringField(fields, "Path"), stringField(fields, "Bundle"))
		if (identifier == "" || identifier == id) && app.BundlePath != "" && validExecutable(app.Executable) {
			processPath := path.Join(app.BundlePath, app.Executable)
			if _, err := processPredicate(processPath); err == nil {
				app.ProcessPath = processPath
				paths[processPath]++
			}
		}
		apps = append(apps, app)
	}
	for i := range apps {
		app := &apps[i]
		if paths[app.ProcessPath] != 1 {
			app.ProcessPath = ""
			continue
		}
		app.udid, app.resolvedID, app.resolvedPath = udid, app.BundleID, app.ProcessPath
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].BundleID < apps[j].BundleID })
	return apps, nil
}

func objectFields(data []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("expected a dictionary")
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, errors.New("invalid dictionary key")
		}
		if _, duplicate := fields[key]; duplicate {
			return nil, errors.New("duplicate dictionary key")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, errors.New("invalid dictionary value")
		}
		fields[key] = value
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, errors.New("unterminated dictionary")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after dictionary")
	}
	return fields, nil
}

func stringField(fields map[string]json.RawMessage, key string) string {
	var result string
	_ = json.Unmarshal(fields[key], &result)
	return result
}

func resolvedBundlePath(filePath, fileURL string) string {
	var urlPath string
	if fileURL != "" {
		parsed, err := url.Parse(fileURL)
		if err != nil || parsed.Scheme != "file" || (parsed.Host != "" && parsed.Host != "localhost") ||
			parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || !path.IsAbs(parsed.Path) {
			return ""
		}
		urlPath = path.Clean(parsed.Path)
	}
	if filePath != "" {
		if !path.IsAbs(filePath) {
			return ""
		}
		filePath = path.Clean(filePath)
		if urlPath != "" && filePath != urlPath {
			return ""
		}
	} else {
		filePath = urlPath
	}
	if !strings.HasSuffix(filePath, ".app") {
		return ""
	}
	return filePath
}

func validExecutable(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

func processPredicate(processPath string) (string, error) {
	if !path.IsAbs(processPath) || len(processPath) > 4096 || strings.ContainsRune(processPath, '\\') ||
		strings.ContainsFunc(processPath, unicode.IsControl) {
		return "", errors.New("simulator app path cannot be represented by a safe predicate")
	}
	if !strings.ContainsRune(processPath, '"') {
		return `processImagePath == "` + processPath + `"`, nil
	}
	if !strings.ContainsRune(processPath, '\'') {
		return "processImagePath == '" + processPath + "'", nil
	}
	return "", errors.New("simulator app path cannot be represented by a safe predicate")
}
