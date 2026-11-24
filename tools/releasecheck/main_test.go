package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveAllowlist(t *testing.T) {
	for _, name := range []string{"tapsift", "LICENSE", "README.md", "CHANGELOG.md", "docs/history.md", "licenses/THIRD_PARTY_NOTICES.txt"} {
		if !allowed(name) {
			t.Errorf("rejected product file %q", name)
		}
	}
	for _, name := range []string{"../README.md", "/LICENSE", "docs/../LICENSE", "docs/secrets.log", "captures/device.log", "tapsift-private.log", ".git/config", "licenses/../../private", `licenses\escape`, "docs/superpowers/plan.md"} {
		if allowed(name) {
			t.Errorf("allowed unexpected file %q", name)
		}
	}
}

func TestArchiveRejectsUnsafeAndDuplicateEntries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers []*tar.Header
	}{
		{"private log", []*tar.Header{{Name: "captures/device.log", Mode: 0600}}},
		{"escape", []*tar.Header{{Name: "../LICENSE", Mode: 0644}}},
		{"symlink", []*tar.Header{{Name: "LICENSE", Typeflag: tar.TypeSymlink, Linkname: "/private", Mode: 0644}}},
		{"duplicate", []*tar.Header{{Name: "LICENSE", Mode: 0644}, {Name: "LICENSE", Mode: 0644}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data bytes.Buffer
			gz := gzip.NewWriter(&data)
			tarOut := tar.NewWriter(gz)
			for _, header := range tc.headers {
				if err := tarOut.WriteHeader(header); err != nil {
					t.Fatal(err)
				}
			}
			if err := tarOut.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			if err := verifyArchive(data.Bytes(), "0.1.0", "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "unexpected archive entry") {
				t.Fatalf("expected rejected entry, got %v", err)
			}
		})
	}
}

func TestVerifyRejectsTamperedArchiveBeforeExecution(t *testing.T) {
	dir := t.TempDir()
	name := "tapsift_0.1.0_linux_amd64.tar.gz"
	sum := sha256.Sum256([]byte("original"))
	if err := os.WriteFile(filepath.Join(dir, "tapsift_0.1.0_checksums.txt"), []byte(fmt.Sprintf("%x  %s\n", sum, name)), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("tampered"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := verify(dir); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum failure, got %v", err)
	}
}

func TestNoticesPreservePreviousOutput(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "LICENSE")
	if err := os.WriteFile(file, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := notices(dir); err == nil {
		t.Fatal("overwrote existing notices")
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "original" {
		t.Fatal("changed existing notices")
	}
}
