package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHomebrewFormulaPinsEveryTargetAndParses(t *testing.T) {
	checksums := map[string]string{}
	for index, target := range []string{"darwin_arm64", "darwin_amd64", "linux_arm64", "linux_amd64"} {
		checksums[target] = strings.Repeat(string(rune('a'+index)), 64)
	}
	formula, err := homebrewFormula("0.1.0", checksums)
	if err != nil {
		t.Fatal(err)
	}
	for target, sum := range checksums {
		if !strings.Contains(formula, fmt.Sprintf("tapsift_0.1.0_%s.tar.gz\"\n      sha256 %q", target, sum)) {
			t.Fatalf("formula omitted %s", target)
		}
	}
	if ruby, err := exec.LookPath("ruby"); err == nil {
		file := filepath.Join(t.TempDir(), "tapsift.rb")
		if err := os.WriteFile(file, []byte(formula), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(ruby, "-c", file).CombinedOutput(); err != nil {
			t.Fatalf("Ruby rejected formula: %s: %v", output, err)
		}
	}
	for _, version := range []string{"0.1.0-local", "v0.1.0", `0.1.0"; system("bad")`, "01.0.0"} {
		if _, err := homebrewFormula(version, checksums); err == nil {
			t.Fatalf("accepted invalid release version %q", version)
		}
	}
	checksums["linux_arm64"] = "unverified"
	if _, err := homebrewFormula("0.1.0", checksums); err == nil {
		t.Fatal("accepted an unverified checksum")
	}
}

func TestHomebrewRejectsSnapshotManifest(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "tapsift_0.1.0-local_checksums.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := homebrew(directory); err == nil || !strings.Contains(err.Error(), "snapshots cannot be published") {
		t.Fatalf("unexpected snapshot result: %v", err)
	}
}
