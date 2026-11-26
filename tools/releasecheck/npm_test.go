package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNPMPackagesRejectUnverifiedRelease(t *testing.T) {
	t.Run("snapshot", func(t *testing.T) {
		dist := t.TempDir()
		writeNPMFixture(t, filepath.Join(dist, "tapsift_0.1.0-local_checksums.txt"), nil, 0644)
		out := filepath.Join(t.TempDir(), "npm")
		if err := npmPackages(dist, out); err == nil || !strings.Contains(err.Error(), "snapshots cannot be published") {
			t.Fatalf("unexpected snapshot result: %v", err)
		}
	})

	t.Run("tampered", func(t *testing.T) {
		dist := t.TempDir()
		var manifest strings.Builder
		for _, target := range npmTargets {
			name := fmt.Sprintf("tapsift_0.1.0_%s_%s.tar.gz", target.os, target.goArch)
			writeNPMFixture(t, filepath.Join(dist, name), []byte("tampered"), 0644)
			fmt.Fprintf(&manifest, "%x  %s\n", sha256.Sum256([]byte("original")), name)
		}
		writeNPMFixture(t, filepath.Join(dist, "tapsift_0.1.0_checksums.txt"), []byte(manifest.String()), 0644)
		parent := t.TempDir()
		if err := npmPackages(dist, filepath.Join(parent, "npm")); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
			t.Fatalf("unexpected checksum result: %v", err)
		}
		if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
			t.Fatalf("packaging failure left staged files: %v, %v", entries, err)
		}
	})
}

func TestNPMPackagesPreserveExistingOutput(t *testing.T) {
	dist, out := t.TempDir(), t.TempDir()
	file := filepath.Join(out, "LICENSE")
	writeNPMFixture(t, file, []byte("existing"), 0644)
	if err := npmPackages(dist, out); err == nil || !strings.Contains(err.Error(), "destination must not exist") {
		t.Fatalf("unexpected overwrite result: %v", err)
	}
	requireNPMFile(t, file, []byte("existing"), 0644)
}

func TestNPMInputMustBeBoundedRegularFile(t *testing.T) {
	source, stage := t.TempDir(), t.TempDir()
	file := filepath.Join(source, "archive.tar.gz")
	writeNPMFixture(t, file, []byte("large"), 0644)
	if err := copyNPMInput(file, stage, 4); err == nil {
		t.Fatal("copied a file larger than the input limit")
	}
	link := filepath.Join(source, "link.tar.gz")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if err := copyNPMInput(link, stage, 10); err == nil {
		t.Fatal("copied an archive symlink")
	}
	if entries, err := os.ReadDir(stage); err != nil || len(entries) != 0 {
		t.Fatalf("rejected files were copied: %v, %v", entries, err)
	}
}

func TestWriteNPMPackagesKeepsPlatformPayloads(t *testing.T) {
	const version = "1.2.3"
	dist, out := t.TempDir(), t.TempDir()
	license := []byte("TapSift license")
	notices := []byte("Combined Go and dependency notices")
	targets := []struct{ goTarget, npmTarget, platform, arch string }{
		{"darwin_amd64", "darwin-x64", "darwin", "x64"},
		{"darwin_arm64", "darwin-arm64", "darwin", "arm64"},
		{"linux_amd64", "linux-x64", "linux", "x64"},
		{"linux_arm64", "linux-arm64", "linux", "arm64"},
	}
	for _, target := range targets {
		writeNPMArchiveFixture(t, filepath.Join(dist, "tapsift_"+version+"_"+target.goTarget+".tar.gz"), map[string][]byte{
			"tapsift": []byte(target.goTarget), "LICENSE": license, "licenses/THIRD_PARTY_NOTICES.txt": notices,
			"README.md": []byte("Archive documentation"), "docs/installation.md": []byte("Archive installation"),
		})
	}
	if err := writeNPMPackages(dist, out, version); err != nil {
		t.Fatal(err)
	}
	wrapperDir := filepath.Join(out, "tapsift")
	wrapper := readNPMFixtureManifest(t, wrapperDir)
	if wrapper.Name != npmPackageName || wrapper.Version != version || wrapper.License != "Apache-2.0" ||
		wrapper.PublishConfig["access"] != "public" || wrapper.Bin["tapsift"] != "bin/tapsift.cjs" ||
		wrapper.Engines["node"] != ">=24" || len(wrapper.OptionalDependencies) != len(targets) {
		t.Fatalf("invalid wrapper manifest: %+v", wrapper)
	}
	requireNPMFile(t, filepath.Join(wrapperDir, "LICENSE"), license, 0644)
	requireNPMFile(t, filepath.Join(wrapperDir, "bin", "tapsift.cjs"), []byte(npmLauncher), 0755)
	for _, target := range targets {
		t.Run(target.npmTarget, func(t *testing.T) {
			name := "tapsift-" + target.npmTarget
			directory := filepath.Join(out, name)
			manifest := readNPMFixtureManifest(t, directory)
			if manifest.Name != "@adventures92/"+name || manifest.Version != version ||
				wrapper.OptionalDependencies[manifest.Name] != version || manifest.PublishConfig["access"] != "public" ||
				strings.Join(manifest.OS, " ") != target.platform || strings.Join(manifest.CPU, " ") != target.arch ||
				len(manifest.Bin) != 0 || len(manifest.OptionalDependencies) != 0 {
				t.Fatalf("invalid platform manifest: %+v", manifest)
			}
			requireNPMFile(t, filepath.Join(directory, "bin", "tapsift"), []byte(target.goTarget), 0755)
			requireNPMFile(t, filepath.Join(directory, "LICENSE"), license, 0644)
			requireNPMFile(t, filepath.Join(directory, "licenses", "THIRD_PARTY_NOTICES.txt"), notices, 0644)
			if _, err := os.Stat(filepath.Join(directory, "docs")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("packed extra archive files: %v", err)
			}
		})
	}
}

func TestNPMLauncherPreservesProcessBehavior(t *testing.T) {
	node := npmTestNode(t)
	root := filepath.Join(t.TempDir(), "node_modules", "@adventures92")
	wrapper := filepath.Join(root, "tapsift")
	launcher := filepath.Join(wrapper, "bin", "tapsift.cjs")
	writeNPMFixture(t, launcher, []byte(npmLauncher), 0755)
	output, err := exec.Command(node, "-p", "process.platform + '-' + process.arch").Output()
	if err != nil {
		t.Fatal(err)
	}
	platform := "tapsift-" + strings.TrimSpace(string(output))
	name := "@adventures92/" + platform
	binaryPackage := filepath.Join(root, platform)
	const version = "1.2.3"
	if err := writeNPMMetadata(wrapper, npmManifest{
		Name: npmPackageName, Version: version, OptionalDependencies: map[string]string{name: version},
	}, npmReadme); err != nil {
		t.Fatal(err)
	}

	t.Run("missing optional dependency", func(t *testing.T) {
		out, err := exec.Command(node, launcher).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 ||
			!strings.Contains(string(out), name+"@"+version) || !strings.Contains(string(out), "--include=optional") {
			t.Fatalf("expected an actionable error, got %s: %v", out, err)
		}
	})
	t.Run("unsupported platform", func(t *testing.T) {
		out, err := exec.Command(node, "-e", `Object.defineProperty(process, 'arch', { value: 'ppc64' }); require(process.argv[1]);`, launcher).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), "Unsupported platform") {
			t.Fatalf("expected an unsupported platform error, got %s: %v", out, err)
		}
	})

	binary := filepath.Join(binaryPackage, "bin", "tapsift")
	writeNPMFixture(t, binary, []byte(`#!/bin/sh
if [ "$1" = "signal" ]; then
  printf '%s\n' "$$"
  read -r line
  exit 0
fi
read -r line
printf '%s\n' "$TAPSIFT_TEST_VALUE" "$line" "$@"
printf 'native stderr\n' >&2
exit 47
`), 0755)
	t.Run("wrong version", func(t *testing.T) {
		if err := writeNPMMetadata(binaryPackage, npmManifest{Name: name, Version: "1.2.2"}, ""); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(node, launcher).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), name+"@"+version) {
			t.Fatalf("expected rejection of the mismatched native version, got %s: %v", out, err)
		}
	})
	if err := writeNPMMetadata(binaryPackage, npmManifest{Name: name, Version: version}, ""); err != nil {
		t.Fatal(err)
	}
	t.Run("stdio environment arguments and exit", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, node, launcher, "arg with spaces", "$literal;*", "--")
		command.Stdin = strings.NewReader("native stdin\n")
		command.Env = append(os.Environ(), "TAPSIFT_TEST_VALUE=native env")
		var stderr bytes.Buffer
		command.Stderr = &stderr
		out, err := command.Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 47 {
			t.Fatalf("launcher lost the native exit status: %v", err)
		}
		if string(out) != "native env\nnative stdin\narg with spaces\n$literal;*\n--\n" || stderr.String() != "native stderr\n" {
			t.Fatalf("launcher changed arguments or stdio: stdout=%q stderr=%q", out, stderr.String())
		}
	})

	for _, tc := range []struct {
		name   string
		signal syscall.Signal
		group  bool
	}{{"direct SIGTERM", syscall.SIGTERM, false}, {"group SIGINT", syscall.SIGINT, true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, node, launcher, "signal")
			command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			input, err := command.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			stdout, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				command.Process.Kill()
				command.Wait()
			}()
			pid, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil || strings.TrimSpace(pid) != fmt.Sprint(command.Process.Pid) {
				t.Fatalf("launcher failed to preserve the PID: %q: %v", pid, err)
			}
			destination := command.Process.Pid
			if tc.group {
				destination = -destination
			}
			if err := syscall.Kill(destination, tc.signal); err != nil {
				t.Fatal(err)
			}
			var exit *exec.ExitError
			if err := command.Wait(); !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != tc.signal {
				t.Fatalf("launcher lost the native termination signal: %v", err)
			}
		})
	}
}

func TestNPMPackArtifactsInstallOffline(t *testing.T) {
	npmTestNode(t)
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm is needed to test packing and offline installation")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3.11 or later is needed to run the npm packaging script")
	}
	probe, err := exec.Command(python, "-c", "import sys; print(sys.version_info >= (3, 11))").Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(probe)) != "True" {
		t.Skip("Python 3.11 or later is needed to run the npm packaging script")
	}

	root := t.TempDir()
	dist := filepath.Join(root, "release")
	source := filepath.Join(root, "packages")
	artifacts := filepath.Join(root, "artifacts")
	const version = "1.2.3"
	native := []byte(`#!/bin/sh
case "$1" in
  version) echo '{"version":"v1.2.3"}' ;;
  query) echo '{"scope":"synthetic","events":[{}]}' ;;
  *) exit 2 ;;
esac
`)
	license, notices := []byte("Sample Apache-2.0 license"), []byte("Sample dependency notices")
	for _, target := range npmTargets {
		writeNPMArchiveFixture(t, filepath.Join(dist, fmt.Sprintf("tapsift_%s_%s_%s.tar.gz", version, target.os, target.goArch)), map[string][]byte{
			"tapsift": native, "LICENSE": license, "licenses/THIRD_PARTY_NOTICES.txt": notices,
		})
	}
	if err := writeNPMPackages(dist, source, version); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		command := exec.CommandContext(ctx, python, append([]string{"scripts/npm_release.py"}, args...)...)
		command.Dir = filepath.Join("..", "..")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("npm_release.py %s failed: %s: %v", args[0], output, err)
		}
	}
	run("pack", source, artifacts)
	manifest, err := os.ReadFile(filepath.Join(artifacts, "packages.json"))
	if err != nil {
		t.Fatal(err)
	}
	var records []struct{ Name, Version, Filename, Integrity, SHA256 string }
	if err := json.Unmarshal(manifest, &records); err != nil || len(records) != len(npmTargets)+1 {
		t.Fatalf("expected five artifact metadata records: %v, %v", records, err)
	}
	for _, record := range records {
		data, err := os.ReadFile(filepath.Join(artifacts, record.Filename))
		if err != nil {
			t.Fatal(err)
		}
		if record.Version != version || record.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) ||
			!strings.HasPrefix(record.Integrity, "sha512-") {
			t.Fatalf("invalid packed artifact metadata: %+v", record)
		}
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		expected := map[string][]byte{"package/LICENSE": license}
		if record.Name == npmPackageName {
			expected["package/bin/tapsift.cjs"] = []byte(npmLauncher)
		} else {
			expected["package/bin/tapsift"] = native
			expected["package/licenses/THIRD_PARTY_NOTICES.txt"] = notices
		}
		reader := tar.NewReader(gz)
		for {
			header, err := reader.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if want, ok := expected[header.Name]; ok {
				actual, err := io.ReadAll(reader)
				if err != nil || !bytes.Equal(actual, want) || header.Typeflag != tar.TypeReg {
					t.Fatalf("npm pack changed %s in %s: %v", header.Name, record.Filename, err)
				}
				if strings.HasPrefix(header.Name, "package/bin/") && header.Mode&0111 == 0 {
					t.Fatalf("npm pack removed executable mode from %s in %s", header.Name, record.Filename)
				}
				delete(expected, header.Name)
			}
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if len(expected) != 0 {
			t.Fatalf("npm pack omitted entries in %s: %v", record.Filename, expected)
		}
	}
	run("smoke", artifacts)
}

func npmTestNode(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js 24 or later is needed to test the npm launcher")
	}
	probe, err := exec.Command(node, "-p", `Number(process.versions.node.split('.')[0]) >= 24 && typeof process.execve === 'function'`).Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(probe)) != "true" {
		t.Skip("Node.js 24 or later with process.execve is needed to test the npm launcher")
	}
	return node
}

func writeNPMFixture(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func writeNPMArchiveFixture(t *testing.T, file string, entries map[string][]byte) {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	archive := tar.NewWriter(gz)
	for name, contents := range entries {
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(contents))}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write(contents); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	writeNPMFixture(t, file, data.Bytes(), 0644)
}

func readNPMFixtureManifest(t *testing.T, directory string) npmManifest {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(directory, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var manifest npmManifest
	if err := decoder.Decode(&manifest); err != nil {
		t.Fatal(err)
	}
	return manifest
}

func requireNPMFile(t *testing.T, path string, expected []byte, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, expected) {
		t.Fatalf("unexpected content in %s: %q: %v", path, data, err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != mode {
		t.Fatalf("expected regular file %s with mode %v, got %v: %v", path, mode, info, err)
	}
}
