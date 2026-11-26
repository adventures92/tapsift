package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

func compareAssets(expected, downloaded string) error {
	expected, downloaded = filepath.Clean(expected), filepath.Clean(downloaded)
	expectedInfo, err := assetDirectory(expected)
	if err != nil {
		return fmt.Errorf("expected assets: %w", err)
	}
	downloadedInfo, err := assetDirectory(downloaded)
	if err != nil {
		return fmt.Errorf("downloaded assets: %w", err)
	}
	if os.SameFile(expectedInfo, downloadedInfo) {
		return errors.New("expected and downloaded assets must be in different directories")
	}

	reference, err := listAssets(expected, filepath.Join("Formula", "tapsift.rb"))
	if err != nil {
		return fmt.Errorf("expected assets: %w", err)
	}
	release, err := listAssets(downloaded, "tapsift.rb")
	if err != nil {
		return fmt.Errorf("downloaded assets: %w", err)
	}
	version, err := assetVersion(reference)
	if err != nil {
		return err
	}
	names := []string{"tapsift_" + version + "_checksums.txt", "tapsift.rb"}
	for _, target := range []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"} {
		names = append(names, "tapsift_"+version+"_"+target+".tar.gz")
	}
	for _, layout := range []struct {
		label string
		files map[string]string
	}{{"expected", reference}, {"downloaded", release}} {
		for _, name := range names {
			if layout.files[name] == "" {
				return fmt.Errorf("%s assets: missing %s", layout.label, name)
			}
		}
		if len(layout.files) != len(names) {
			return fmt.Errorf("%s assets: unexpected extra files", layout.label)
		}
	}
	for _, name := range names {
		want, err := assetDigest(reference[name])
		if err != nil {
			return fmt.Errorf("read expected asset %s: %w", name, err)
		}
		got, err := assetDigest(release[name])
		if err != nil {
			return fmt.Errorf("read downloaded asset %s: %w", name, err)
		}
		if got != want {
			return fmt.Errorf("asset SHA-256 mismatch: %s", name)
		}
	}
	fmt.Printf("Verified all %d release assets for v%s\n", len(names), version)
	return nil
}

func assetDirectory(dir string) (fs.FileInfo, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("expected a directory at %s", dir)
	}
	return info, nil
}

func listAssets(dir, formulaPath string) (map[string]string, error) {
	assets := map[string]string{}
	err := filepath.WalkDir(dir, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if relative == "." || relative == filepath.Dir(formulaPath) {
				return nil
			}
			return fmt.Errorf("unexpected directory %s", relative)
		}
		if relative == "." || !entry.Type().IsRegular() {
			return fmt.Errorf("expected a regular asset file at %s", relative)
		}
		name := entry.Name()
		if _, exists := assets[name]; exists {
			return fmt.Errorf("duplicate asset basename %s", name)
		}
		if relative != formulaPath && (name == "tapsift.rb" || relative != name) {
			return fmt.Errorf("unexpected asset path %s", relative)
		}
		assets[name] = file
		return nil
	})
	return assets, err
}

func assetVersion(assets map[string]string) (string, error) {
	version := ""
	for name := range assets {
		match := archiveName.FindStringSubmatch(name)
		if match == nil {
			continue
		}
		if !stableVersion.MatchString(match[1]) {
			return "", fmt.Errorf("expected a stable release version in %s", name)
		}
		if version != "" && version != match[1] {
			return "", errors.New("expected assets have mixed archive versions")
		}
		version = match[1]
	}
	if version == "" {
		return "", errors.New("expected assets contain no stable release archives")
	}
	return version, nil
}

func assetDigest(path string) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("asset is not a regular file")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}
