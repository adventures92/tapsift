// releasecheck prepares notices and checks the exact archives intended to ship.
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

func main() {
	args := os.Args[1:]
	if len(args) == 3 && args[0] == "npm" {
		if err := npmPackages(args[1], args[2]); err != nil {
			fail(err)
		}
		return
	}
	if len(args) == 3 && args[0] == "compare-assets" {
		if err := compareAssets(args[1], args[2]); err != nil {
			fail(err)
		}
		return
	}
	if len(args) != 2 || args[0] == "compare-assets" || args[0] == "npm" {
		fail(errors.New("usage: releasecheck notices DEST | verify DIST | homebrew DIST | compare-assets EXPECTED DOWNLOADED | npm DIST OUTPUT"))
	}
	var err error
	switch args[0] {
	case "notices":
		err = notices(args[1])
	case "verify":
		err = verify(args[1])
	case "homebrew":
		err = homebrew(args[1])
	default:
		err = errors.New("expected notices, verify, homebrew, compare-assets or npm")
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func notices(dest string) error {
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("notice destination must not exist: %s", dest)
	}
	modules, err := releaseModules()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".licenses-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	var index strings.Builder
	index.WriteString("Third-party notices\n\nPinned module licenses are reproduced below by module and version.\nGo toolchain license and notices are included under go/.\n\n")
	for _, mod := range modules {
		if mod.Replace != nil || mod.Dir == "" || mod.Version == "" || !safePath(mod.Path) {
			return fmt.Errorf("cannot package notices for module %s", mod.Path)
		}
		name := mod.Path + "@" + mod.Version
		if err := copyNotices(mod.Dir, filepath.Join(stage, filepath.FromSlash(name))); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Fprintln(&index, name)
	}
	if err := copyNotices(runtime.GOROOT(), filepath.Join(stage, "go")); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(stage, "go", "LICENSE")); errors.Is(err, os.ErrNotExist) {
		// Homebrew installs the Go license beside libexec rather than inside it.
		if filepath.Base(runtime.GOROOT()) != "libexec" {
			return errors.New("Go toolchain LICENSE is missing")
		}
		license, err := os.ReadFile(filepath.Join(filepath.Dir(runtime.GOROOT()), "LICENSE"))
		if err != nil {
			return fmt.Errorf("read Homebrew Go LICENSE: %w", err)
		}
		if err := os.WriteFile(filepath.Join(stage, "go", "LICENSE"), license, 0644); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "README.txt"), []byte(index.String()), 0644); err != nil {
		return err
	}
	var combined bytes.Buffer
	combined.WriteString(index.String())
	if err := filepath.WalkDir(stage, func(file string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(stage, file)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		fmt.Fprintf(&combined, "\n===== %s =====\n\n", filepath.ToSlash(rel))
		combined.Write(data)
		combined.WriteByte('\n')
		return nil
	}); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "THIRD_PARTY_NOTICES.txt"), combined.Bytes(), 0644); err != nil {
		return err
	}
	if err := os.Rename(stage, dest); err != nil {
		return err
	}
	fmt.Println("Prepared pinned dependency and Go toolchain notices")
	return nil
}

type module struct {
	Path, Version, Dir string
	Main               bool
	Replace            *json.RawMessage
}

func releaseModules() ([]module, error) {
	modules := map[string]module{}
	for _, target := range []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64"} {
		parts := strings.Split(target, "/")
		cmd := exec.Command("go", "list", "-mod=readonly", "-deps", "-json", "./cmd/tapsift")
		cmd.Env = append(os.Environ(), "GOOS="+parts[0], "GOARCH="+parts[1], "CGO_ENABLED=0")
		data, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("list release dependencies for %s: %w", target, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		for {
			var pkg struct{ Module *module }
			if err := decoder.Decode(&pkg); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, err
			}
			if pkg.Module != nil && !pkg.Module.Main {
				modules[pkg.Module.Path] = *pkg.Module
			}
		}
	}
	result := make([]module, 0, len(modules))
	for _, mod := range modules {
		result = append(result, mod)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, nil
}

func copyNotices(src, dest string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	count := 0
	for _, entry := range entries {
		name := strings.ToUpper(entry.Name())
		if !strings.HasPrefix(name, "LICENSE") && !strings.HasPrefix(name, "COPYING") && name != "NOTICE" && name != "AUTHORS" && name != "PATENTS" && name != "COPYRIGHT" {
			continue
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("notice is not a regular file: %s", entry.Name())
		}
		data, err := os.ReadFile(filepath.Join(src, entry.Name()))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dest, 0755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dest, entry.Name()), data, 0644); err != nil {
			return err
		}
		count++
	}
	if count == 0 {
		return fmt.Errorf("no license/notice found in %s", src)
	}
	return nil
}

var archiveName = regexp.MustCompile(`^tapsift_([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?)_(darwin|linux)_(amd64|arm64)\.tar\.gz$`)

func safePath(name string) bool {
	return name != "." && !strings.Contains(name, "\\") && !strings.HasPrefix(name, "/") && path.Clean(name) == name && name != ".." && !strings.HasPrefix(name, "../")
}

func allowed(name string) bool {
	if !safePath(name) {
		return false
	}
	switch name {
	case "tapsift", "LICENSE", "README.md", "CHANGELOG.md", "SECURITY.md":
		return true
	}
	return name == "licenses/THIRD_PARTY_NOTICES.txt" || (path.Dir(name) == "docs" && strings.HasSuffix(name, ".md"))
}

func verify(dist string) error {
	manifests, err := filepath.Glob(filepath.Join(dist, "tapsift_*_checksums.txt"))
	if err != nil || len(manifests) != 1 {
		return errors.New("expected exactly one checksum manifest")
	}
	f, err := os.Open(manifests[0])
	if err != nil {
		return err
	}
	defer f.Close()
	seen := map[string]bool{}
	targets := map[string]bool{}
	version := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 || len(fields[0]) != 64 {
			return errors.New("invalid checksum entry")
		}
		name := fields[1]
		match := archiveName.FindStringSubmatch(name)
		if match == nil || seen[name] {
			return fmt.Errorf("unexpected or repeated archive: %s", name)
		}
		if version != "" && version != match[1] {
			return errors.New("mixed archive versions")
		}
		version = match[1]
		seen[name] = true
		targets[match[2]+"/"+match[3]] = true
		data, err := os.ReadFile(filepath.Join(dist, name))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		if fields[0] != hex.EncodeToString(sum[:]) {
			return fmt.Errorf("checksum mismatch: %s", name)
		}
		if err := verifyArchive(data, match[1], match[2], match[3]); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Println("Verified", name)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if len(targets) != 4 || filepath.Base(manifests[0]) != "tapsift_"+version+"_checksums.txt" {
		return errors.New("expected the complete four-target matrix and matching manifest")
	}
	archives, err := filepath.Glob(filepath.Join(dist, "*.tar.gz"))
	if err != nil || len(archives) != len(seen) {
		return errors.New("extra archive outside checksum manifest")
	}
	return nil
}

func verifyArchive(data []byte, version, goos, goarch string) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	unpacked, err := io.ReadAll(io.LimitReader(gz, (256<<20)+1))
	if err != nil {
		return err
	}
	if len(unpacked) > 256<<20 {
		return errors.New("unpacked archive exceeds verification limit")
	}
	reader := tar.NewReader(bytes.NewReader(unpacked))
	seen := map[string]bool{}
	var binary, notices []byte
	for {
		hdr, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if !allowed(hdr.Name) || seen[hdr.Name] || hdr.Typeflag != tar.TypeReg || hdr.Size > 64<<20 {
			return fmt.Errorf("unexpected archive entry: %s", hdr.Name)
		}
		seen[hdr.Name] = true
		if hdr.Name == "tapsift" {
			if hdr.Mode&0111 == 0 {
				return errors.New("binary is not executable")
			}
			binary, err = io.ReadAll(reader)
			if err != nil {
				return err
			}
		} else if hdr.Name == "licenses/THIRD_PARTY_NOTICES.txt" {
			notices, err = io.ReadAll(reader)
			if err != nil {
				return err
			}
		}
	}
	for _, required := range []string{"tapsift", "LICENSE", "README.md", "CHANGELOG.md", "docs/installation.md", "licenses/THIRD_PARTY_NOTICES.txt"} {
		if !seen[required] {
			return fmt.Errorf("missing archive entry: %s", required)
		}
	}
	info, err := buildinfo.Read(bytes.NewReader(binary))
	if err != nil {
		return err
	}
	if !bytes.Contains(notices, []byte("===== go/LICENSE =====\n")) {
		return errors.New("missing Go toolchain license")
	}
	for _, dependency := range info.Deps {
		if dependency.Replace != nil {
			return errors.New("release binary contains a replaced module")
		}
		prefix := []byte("===== " + dependency.Path + "@" + dependency.Version + "/LICENSE")
		copying := []byte("===== " + dependency.Path + "@" + dependency.Version + "/COPYING")
		if !bytes.Contains(notices, prefix) && !bytes.Contains(notices, copying) {
			return fmt.Errorf("missing third-party license: %s@%s", dependency.Path, dependency.Version)
		}
	}
	settings := map[string]string{}
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if settings["GOOS"] != goos || settings["GOARCH"] != goarch || settings["CGO_ENABLED"] != "0" || info.Path != "github.com/adventures92/tapsift/cmd/tapsift" {
		return errors.New("binary build metadata does not match archive target")
	}
	if goos == runtime.GOOS && goarch == runtime.GOARCH {
		return smoke(binary, version)
	}
	return nil
}

func smoke(binary []byte, version string) error {
	dir, err := os.MkdirTemp("", "tapsift-release-smoke-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "tapsift")
	if err := os.WriteFile(file, binary, 0755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var metadata struct {
		Version, Commit, BuildDate, GOOS, GOARCH string
	}
	// Use explicit JSON names because build_date contains an underscore.
	var fields map[string]json.RawMessage
	cmd := exec.CommandContext(ctx, file, "version", "--json")
	cmd.Dir = dir
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("native version smoke: %w", err)
	}
	if err := json.Unmarshal(output, &fields); err != nil {
		return err
	}
	for key, dest := range map[string]*string{"version": &metadata.Version, "commit": &metadata.Commit, "build_date": &metadata.BuildDate, "goos": &metadata.GOOS, "goarch": &metadata.GOARCH} {
		if err := json.Unmarshal(fields[key], dest); err != nil {
			return fmt.Errorf("missing version field %s", key)
		}
	}
	revision, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return fmt.Errorf("read expected source revision: %w", err)
	}
	if metadata.Version != "v"+version || metadata.Commit != strings.TrimSpace(string(revision)) || metadata.GOOS != runtime.GOOS || metadata.GOARCH != runtime.GOARCH {
		return errors.New("native version metadata does not match release")
	}
	if !strings.HasSuffix(version, "-local") && string(fields["dirty"]) != "false" {
		return errors.New("regular release must report a verified clean source tree")
	}
	if _, err := time.Parse(time.RFC3339, metadata.BuildDate); err != nil {
		return fmt.Errorf("invalid build date: %w", err)
	}
	cmd = exec.CommandContext(ctx, file, "query", "--demo", "--format", "json", "--summary=false")
	cmd.Dir = dir
	output, err = cmd.Output()
	if err != nil || !json.Valid(output) {
		return fmt.Errorf("native offline query smoke failed (error: %v)", err)
	}
	var result struct {
		Source string            `json:"source"`
		Scope  string            `json:"scope"`
		Events []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(output, &result); err != nil || len(result.Events) == 0 || result.Source != "demo" || result.Scope != "synthetic" {
		return errors.New("native offline query returned no synthetic records")
	}
	fmt.Println("Passed native version and offline query smoke on", runtime.GOOS+"/"+runtime.GOARCH)
	return nil
}
