package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

var fixtureReleaseAssets = []string{
	"tapsift_1.2.3_darwin_amd64.tar.gz",
	"tapsift_1.2.3_darwin_arm64.tar.gz",
	"tapsift_1.2.3_linux_amd64.tar.gz",
	"tapsift_1.2.3_linux_arm64.tar.gz",
	"tapsift_1.2.3_checksums.txt",
	"tapsift.rb",
}

func makeAssetLayouts(t *testing.T) (expected, downloaded string) {
	t.Helper()
	expected, downloaded = t.TempDir(), t.TempDir()
	formula := filepath.Join(expected, "Formula")
	if err := os.Mkdir(formula, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range fixtureReleaseAssets {
		parent := expected
		if name == "tapsift.rb" {
			parent = formula
		}
		content := []byte("asset fixture " + name)
		if err := os.WriteFile(filepath.Join(parent, name), content, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(downloaded, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return expected, downloaded
}

func TestCompareAssetsMatchesFlattenedLayout(t *testing.T) {
	expected, downloaded := makeAssetLayouts(t)
	if err := compareAssets(expected, downloaded); err != nil {
		t.Fatal(err)
	}
}

func TestCompareAssetsRejectsChangedBytesInEveryAsset(t *testing.T) {
	for _, name := range fixtureReleaseAssets {
		t.Run(name, func(t *testing.T) {
			expected, downloaded := makeAssetLayouts(t)
			path := filepath.Join(downloaded, name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data[0] ^= 1
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			expectAssetError(t, expected, downloaded, "asset SHA-256 mismatch: "+name)
		})
	}
}

func TestCompareAssetsRequiresExactMatrixAndPaths(t *testing.T) {
	for _, tc := range []struct {
		name            string
		inExpected      bool
		remove, replace string
		want            string
	}{
		{"missing reference archive", true, "tapsift_1.2.3_linux_arm64.tar.gz", "", "expected assets: missing"},
		{"missing download manifest", false, "tapsift_1.2.3_checksums.txt", "", "downloaded assets: missing"},
		{"mixed reference versions", true, "tapsift_1.2.3_linux_arm64.tar.gz", "tapsift_1.2.4_linux_arm64.tar.gz", "mixed archive versions"},
		{"wrong downloaded version", false, "tapsift_1.2.3_linux_arm64.tar.gz", "tapsift_1.2.4_linux_arm64.tar.gz", "downloaded assets: missing"},
		{"snapshot", true, "tapsift_1.2.3_linux_arm64.tar.gz", "tapsift_1.2.3-local_linux_arm64.tar.gz", "stable release version"},
		{"zero-prefixed version", true, "tapsift_1.2.3_linux_arm64.tar.gz", "tapsift_01.2.3_linux_arm64.tar.gz", "stable release version"},
		{"unknown target", true, "tapsift_1.2.3_linux_arm64.tar.gz", "tapsift_1.2.3_linux_riscv64.tar.gz", "expected assets: missing"},
		{"wrong reference manifest", true, "tapsift_1.2.3_checksums.txt", "tapsift_1.2.4_checksums.txt", "expected assets: missing"},
		{"extra reference file", true, "", "unexpected.txt", "expected assets: unexpected extra files"},
		{"extra download file", false, "", "unexpected.txt", "downloaded assets: unexpected extra files"},
		{"flattened reference formula", true, "Formula/tapsift.rb", "tapsift.rb", "unexpected asset path"},
		{"duplicate reference formula basename", true, "", "tapsift.rb", "duplicate asset basename"},
		{"duplicate download formula basename", false, "", "Formula/tapsift.rb", "unexpected directory Formula"},
		{"extra nested reference file", true, "", "Formula/extra.txt", "unexpected asset path"},
		{"unexpected nested directory", true, "", "Formula/Nested/extra.txt", "unexpected directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expected, downloaded := makeAssetLayouts(t)
			dir := downloaded
			if tc.inExpected {
				dir = expected
			}
			if tc.remove != "" {
				if err := os.Remove(filepath.Join(dir, tc.remove)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.replace != "" {
				path := filepath.Join(dir, tc.replace)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			expectAssetError(t, expected, downloaded, tc.want)
		})
	}
}

func TestCompareAssetsRejectsSymlinksAndNonregularFiles(t *testing.T) {
	t.Run("same directory alias", func(t *testing.T) {
		expected, _ := makeAssetLayouts(t)
		expectAssetError(t, expected, expected+string(os.PathSeparator)+".", "different directories")
	})
	t.Run("linked root", func(t *testing.T) {
		expected, downloaded := makeAssetLayouts(t)
		alias := filepath.Join(t.TempDir(), "downloaded-alias")
		if err := os.Symlink(downloaded, alias); err != nil {
			t.Fatal(err)
		}
		expectAssetError(t, expected, alias, "expected a directory")
	})
	t.Run("linked formula directory", func(t *testing.T) {
		expected, downloaded := makeAssetLayouts(t)
		formula := filepath.Join(expected, "Formula")
		external := filepath.Join(t.TempDir(), "external-formula")
		if err := os.Rename(formula, external); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(external, formula); err != nil {
			t.Fatal(err)
		}
		expectAssetError(t, expected, downloaded, "expected a regular asset file at Formula")
	})
	for _, fileType := range []string{"symlink", "FIFO"} {
		t.Run(fileType, func(t *testing.T) {
			expected, downloaded := makeAssetLayouts(t)
			name := fixtureReleaseAssets[0]
			asset := filepath.Join(downloaded, name)
			if err := os.Remove(asset); err != nil {
				t.Fatal(err)
			}
			var err error
			if fileType == "symlink" {
				err = os.Symlink(filepath.Join(expected, name), asset)
			} else {
				err = syscall.Mkfifo(asset, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			expectAssetError(t, expected, downloaded, "expected a regular asset file at "+name)
		})
	}
}

func expectAssetError(t *testing.T, expected, downloaded, want string) {
	t.Helper()
	if err := compareAssets(expected, downloaded); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected %q, got %v", want, err)
	}
}
