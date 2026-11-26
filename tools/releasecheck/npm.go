package main

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const npmPackageName = "@adventures92/tapsift"

var npmTargets = []struct{ os, goArch, npmArch string }{
	{"darwin", "amd64", "x64"},
	{"darwin", "arm64", "arm64"},
	{"linux", "amd64", "x64"},
	{"linux", "arm64", "arm64"},
}

const npmLauncher = `#!/usr/bin/env node
'use strict';

const { accessSync, constants, lstatSync } = require('node:fs');
const { dirname, join } = require('node:path');
const wrapper = require('../package.json');

function run() {
  const name = wrapper.name + '-' + process.platform + '-' + process.arch;
  if (!Object.hasOwn(wrapper.optionalDependencies, name)) {
    throw new Error('Unsupported platform ' + process.platform + '/' + process.arch +
      '. TapSift npm packages support macOS and Linux on x64 and arm64.');
  }
  if (Number(process.versions.node.split('.')[0]) < 24 || typeof process.execve !== 'function') {
    throw new Error('The TapSift npm launcher requires Node.js 24 or later.');
  }

  let binary;
  try {
    const manifestPath = require.resolve(name + '/package.json');
    const installed = require(manifestPath);
    if (installed.name !== name || installed.version !== wrapper.optionalDependencies[name]) {
      throw new Error('unexpected package version');
    }
    binary = join(dirname(manifestPath), 'bin', 'tapsift');
    if (!lstatSync(binary).isFile()) {
      throw new Error('native executable is not a regular file');
    }
    accessSync(binary, constants.X_OK);
  } catch {
    throw new Error('Missing or invalid ' + name + '@' + wrapper.optionalDependencies[name] +
      '. Reinstall ' + wrapper.name + '@' + wrapper.version + ' with npm --include=optional.');
  }

  // Replace the launcher in its foreground process group and keep its stdio.
  process.execve(binary, [binary, ...process.argv.slice(2)], process.env);
}

try {
  run();
} catch (error) {
  console.error('tapsift: ' + error.message);
  process.exitCode = 1;
}
`

const npmReadme = `# TapSift

TapSift inspects mobile logs and bounded debugging evidence in your terminal.
This package runs the matching macOS or Linux build on x64 or arm64.
It requires Node.js 24 or later and npm optional dependencies.

    npx @adventures92/tapsift version --json
    npx @adventures92/tapsift query --demo

See the [TapSift repository](https://github.com/adventures92/tapsift) for usage and support.
`

type npmManifest struct {
	Name                 string            `json:"name"`
	Version              string            `json:"version"`
	Description          string            `json:"description"`
	License              string            `json:"license"`
	Repository           map[string]string `json:"repository"`
	PublishConfig        map[string]string `json:"publishConfig"`
	Files                []string          `json:"files"`
	Bin                  map[string]string `json:"bin,omitempty"`
	Engines              map[string]string `json:"engines,omitempty"`
	OS                   []string          `json:"os,omitempty"`
	CPU                  []string          `json:"cpu,omitempty"`
	OptionalDependencies map[string]string `json:"optionalDependencies,omitempty"`
}

func npmPackages(dist, output string) error {
	output = filepath.Clean(output)
	if err := requireAbsentNPMOutput(output); err != nil {
		return err
	}
	manifests, err := filepath.Glob(filepath.Join(dist, "tapsift_*_checksums.txt"))
	if err != nil || len(manifests) != 1 {
		return errors.New("expected one stable release checksum manifest")
	}
	version := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(manifests[0]), "tapsift_"), "_checksums.txt")
	if !stableVersion.MatchString(version) {
		return errors.New("npm requires stable release archives; snapshots cannot be published")
	}
	archives, err := filepath.Glob(filepath.Join(dist, "*.tar.gz"))
	if err != nil || len(archives) != len(npmTargets) {
		return errors.New("expected the complete four-target archive matrix")
	}

	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(output), ".npm-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	// Snapshot the inputs so verification and extraction use the same bytes.
	release := filepath.Join(stage, "release")
	if err := os.Mkdir(release, 0700); err != nil {
		return err
	}
	if err := copyNPMInput(manifests[0], release, 1<<20); err != nil {
		return err
	}
	for _, archive := range archives {
		if err := copyNPMInput(archive, release, 256<<20); err != nil {
			return err
		}
	}
	if err := verify(release); err != nil {
		return err
	}

	packages := filepath.Join(stage, "packages")
	if err := writeNPMPackages(release, packages, version); err != nil {
		return err
	}
	if err := requireAbsentNPMOutput(output); err != nil {
		return err
	}
	if err := os.Rename(packages, output); err != nil {
		return err
	}
	fmt.Printf("Prepared five npm packages for v%s in %s\n", version, output)
	return nil
}

func requireAbsentNPMOutput(output string) error {
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("npm package destination must not exist: %s", output)
	}
	return nil
}

func copyNPMInput(source, directory string, limit int64) error {
	input, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return fmt.Errorf("expected a bounded regular release file: %s", source)
	}
	output, err := os.OpenFile(filepath.Join(directory, filepath.Base(source)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(output, io.LimitReader(input, limit+1))
	if err := errors.Join(copyErr, output.Close()); err != nil {
		return err
	}
	if written > limit {
		return fmt.Errorf("release file exceeds packaging limit: %s", source)
	}
	return nil
}

func writeNPMPackages(release, directory, version string) error {
	common := npmManifest{
		Name:          npmPackageName,
		Version:       version,
		Description:   "Inspect mobile logs and bounded debugging evidence in your terminal",
		License:       "Apache-2.0",
		Repository:    map[string]string{"type": "git", "url": "git+https://github.com/adventures92/tapsift.git"},
		PublishConfig: map[string]string{"access": "public"},
	}
	wrapper := filepath.Join(directory, "tapsift")
	if err := os.MkdirAll(filepath.Join(wrapper, "bin"), 0755); err != nil {
		return err
	}
	dependencies := make(map[string]string, len(npmTargets))
	for index, target := range npmTargets {
		suffix := "-" + target.os + "-" + target.npmArch
		platform := common
		platform.Name += suffix
		platform.OS = []string{target.os}
		platform.CPU = []string{target.npmArch}
		platform.Files = []string{"bin/tapsift", "licenses/THIRD_PARTY_NOTICES.txt"}
		dependencies[platform.Name] = version
		dest := filepath.Join(directory, "tapsift"+suffix)
		if err := os.MkdirAll(filepath.Join(dest, "bin"), 0755); err != nil {
			return err
		}
		if err := os.Mkdir(filepath.Join(dest, "licenses"), 0755); err != nil {
			return err
		}
		archive := fmt.Sprintf("tapsift_%s_%s_%s.tar.gz", version, target.os, target.goArch)
		if err := extractNPMFiles(filepath.Join(release, archive), dest); err != nil {
			return fmt.Errorf("extract npm package from %s: %w", archive, err)
		}
		readme := "# TapSift for " + target.os + "/" + target.npmArch +
			"\n\nThis package provides the native executable used by `" + npmPackageName + "`.\n"
		if err := writeNPMMetadata(dest, platform, readme); err != nil {
			return err
		}
		if index == 0 {
			license, err := os.ReadFile(filepath.Join(dest, "LICENSE"))
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(wrapper, "LICENSE"), license, 0644); err != nil {
				return err
			}
		}
	}
	common.Files = []string{"bin/tapsift.cjs"}
	common.Bin = map[string]string{"tapsift": "bin/tapsift.cjs"}
	common.Engines = map[string]string{"node": ">=24"}
	common.OptionalDependencies = dependencies
	if err := os.WriteFile(filepath.Join(wrapper, "bin", "tapsift.cjs"), []byte(npmLauncher), 0755); err != nil {
		return err
	}
	return writeNPMMetadata(wrapper, common, npmReadme)
}

func writeNPMMetadata(directory string, manifest npmManifest, readme string) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, "package.json"), append(data, '\n'), 0644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "README.md"), []byte(readme), 0644)
}

func extractNPMFiles(archive, directory string) error {
	input, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer input.Close()
	gz, err := gzip.NewReader(input)
	if err != nil {
		return err
	}
	defer gz.Close()

	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		destination := header.Name
		mode := os.FileMode(0644)
		switch header.Name {
		case "tapsift":
			destination = "bin/tapsift"
			mode = 0755
		case "LICENSE", "licenses/THIRD_PARTY_NOTICES.txt":
		default:
			continue
		}
		output, err := os.OpenFile(filepath.Join(directory, destination), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(output, reader)
		if err := errors.Join(copyErr, output.Close()); err != nil {
			return err
		}
	}
}
