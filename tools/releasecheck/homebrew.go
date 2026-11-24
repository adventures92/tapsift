package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var stableVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var archiveDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func homebrew(dist string) error {
	manifests, err := filepath.Glob(filepath.Join(dist, "tapsift_*_checksums.txt"))
	if err != nil || len(manifests) != 1 {
		return errors.New("expected one stable release checksum manifest")
	}
	version := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(manifests[0]), "tapsift_"), "_checksums.txt")
	if !stableVersion.MatchString(version) {
		return errors.New("Homebrew requires stable release archives; snapshots cannot be published")
	}
	if err := verify(dist); err != nil {
		return err
	}
	file, err := os.Open(manifests[0])
	if err != nil {
		return err
	}
	defer file.Close()
	checksums := map[string]string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			return errors.New("invalid checksum entry")
		}
		match := archiveName.FindStringSubmatch(fields[1])
		if match == nil {
			return errors.New("invalid archive target")
		}
		checksums[match[2]+"_"+match[3]] = fields[0]
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	formula, err := homebrewFormula(version, checksums)
	if err != nil {
		return err
	}
	directory := filepath.Join(dist, "Formula")
	if err := os.MkdirAll(directory, 0755); err != nil {
		return err
	}
	output, err := os.OpenFile(filepath.Join(directory, "tapsift.rb"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, writeErr := output.WriteString(formula)
	return errors.Join(writeErr, output.Close())
}

func homebrewFormula(version string, checksums map[string]string) (string, error) {
	if !stableVersion.MatchString(version) {
		return "", errors.New("expected stable semantic version")
	}
	for _, target := range []string{"darwin_arm64", "darwin_amd64", "linux_arm64", "linux_amd64"} {
		if !archiveDigest.MatchString(checksums[target]) {
			return "", fmt.Errorf("missing or invalid checksum for %s", target)
		}
	}
	var formula strings.Builder
	fmt.Fprintf(&formula, `class Tapsift < Formula
  desc "Inspect mobile logs and bounded debugging evidence in your terminal"
  homepage "https://github.com/adventures92/tapsift"
  version %q
  license "Apache-2.0"

`, version)
	for _, platform := range []struct{ block, target string }{{"macos", "darwin"}, {"linux", "linux"}} {
		fmt.Fprintf(&formula, "  on_%s do\n    if Hardware::CPU.arm?\n", platform.block)
		for index, arch := range []string{"arm64", "amd64"} {
			if index == 1 {
				formula.WriteString("    else\n")
			}
			target := platform.target + "_" + arch
			fmt.Fprintf(&formula, "      url \"https://github.com/adventures92/tapsift/releases/download/v%s/tapsift_%s_%s.tar.gz\"\n      sha256 %q\n", version, version, target, checksums[target])
		}
		formula.WriteString("    end\n  end\n\n")
	}
	formula.WriteString(`  def install
    bin.install "tapsift"
    pkgshare.install "README.md", "CHANGELOG.md", "LICENSE", "docs", "licenses"
  end

  test do
    require "json"
    metadata = JSON.parse(shell_output("#{bin}/tapsift version --json"))
    assert_equal "v#{version}", metadata.fetch("version")
    result = JSON.parse(shell_output("#{bin}/tapsift query --demo --summary=false"))
    assert_equal "synthetic", result.fetch("scope")
    refute_empty result.fetch("events")
  end
end
`)
	return formula.String(), nil
}
