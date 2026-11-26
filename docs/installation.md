# Install TapSift

The first release, `v0.1.0`, is in preparation. Build from the source checkout today. Homebrew, direct/curl downloads, Go and npm/npx are the first-release distribution targets. **The release and package-manager commands below are not available until publication.**

## Planned distribution

The source and primary release downloads will live at `adventures92/tapsift` on GitHub. The maintainer-owned `adventures92/homebrew-tap` will select the matching release archive. npm packages will use the maintainer's `@adventures92` scope. All binary channels use the same verified macOS/Linux build for each architecture; Go installs build from the public versioned source.

| Channel | Host prerequisites | Update |
| --- | --- | --- |
| Homebrew | Homebrew | `brew upgrade adventures92/tap/tapsift` |
| Direct archive / curl installer | `curl`, `tar`, `sha256sum` or `shasum` for the installer | Choose the new version explicitly; installer requires `--force` to replace a regular file |
| Go | Go 1.26 or later | Run `go install` with the new version |
| npm / npx | Node.js 24 or later and npm, with optional dependencies enabled | Choose the new package version explicitly |

## Homebrew

```sh
# Available only after the release and tap are published.
brew install adventures92/tap/tapsift
brew upgrade adventures92/tap/tapsift
brew uninstall tapsift
```

The tap formula pins the archive's SHA-256. ADB and FFmpeg remain separate workflow prerequisites; offline inspection does not require them.

## Curl installer

After publication, download the installer from the exact release tag into a fresh directory before running it. It installs only the executable into `~/.local/bin` by default and never runs `sudo` or edits your shell configuration.

```sh
installer_dir=$(mktemp -d) &&
curl --fail --location --proto '=https' --proto-redir '=https' \
  https://raw.githubusercontent.com/adventures92/tapsift/v0.1.0/scripts/install.sh \
  --output "$installer_dir/install.sh" &&
sh "$installer_dir/install.sh" --version v0.1.0 &&
rm -rf "$installer_dir"
```

Add `~/.local/bin` to `PATH` if needed. Supply `--bin-dir /your/bin` to choose another destination. Re-running with `--force` replaces an existing regular file; symlinks and directories are refused. For uninstall, remove only the executable at the printed destination. The installer downloads from fixed HTTPS GitHub release URLs, verifies the selected archive against that version's checksum manifest and stages the executable before installing it. Checksums do not replace publisher signing. No Apple Developer membership is needed to publish this installer or a Homebrew formula.

## Go

Once the public tag exists:

```sh
go install github.com/adventures92/tapsift/cmd/tapsift@v0.1.0
tapsift version --json
```

Go installs into `GOBIN`, or `$(go env GOPATH)/bin` by default; ensure that directory is on `PATH`. The binary reads its version from Go's module build metadata. Commit/build-date fields can be unknown because this channel builds from a module download rather than the release archive. Go's module cache/proxy needs network access on the first install. Remove the installed executable to uninstall.

## npm and npx

Once the public npm packages exist:

```sh
# Persistent install, pinned to a release.
npm install --global @adventures92/tapsift@0.1.0
tapsift version --json
npm uninstall --global @adventures92/tapsift

# Run through npm without a persistent global install.
npx --yes @adventures92/tapsift@0.1.0 version --json
npx --yes @adventures92/tapsift@0.1.0 --demo
```

The wrapper declares four optional native packages and npm selects the host OS/CPU. Packages contain the original release executable and its notices; there are no install scripts or runtime downloads. The launcher replaces itself with the native process to preserve terminal input and signals. If optional dependencies were omitted, reinstall with `npm install --global --include=optional @adventures92/tapsift@0.1.0`. Windows and other CPU targets fail with an explicit unsupported-platform message. npm/npx can access the registry on first use and retain packages in npm's cache.

## Build from source

Install Go 1.26 or later. From the TapSift checkout, run:

```sh
mkdir -p bin
go build -trimpath -o bin/tapsift ./cmd/tapsift
./bin/tapsift version --json
./bin/tapsift query --demo
./bin/tapsift --demo
```

`make build` also builds under `bin/`. A source build may report version `dev`. The query prints a finite synthetic result. The last command opens the terminal UI. Press `q` to exit.

## Install a release archive

Once archives are available, download the matching `.tar.gz` and the same version’s `tapsift_<version>_checksums.txt` from the release page. An archive is named `tapsift_<version>_<os>_<arch>.tar.gz`.

| Host | Archive suffix |
| --- | --- |
| macOS, Apple silicon | `darwin_arm64` |
| macOS, Intel | `darwin_amd64` |
| Linux, x86-64 (`x86_64`) | `linux_amd64` |
| Linux, ARM64 (`aarch64`) | `linux_arm64` |

1. In the download directory, calculate the archive’s SHA-256 using `shasum -a 256 <archive>` on macOS or `sha256sum <archive>` on Linux. Compare it with the line for that exact filename in the downloaded checksum file. Continue only if they match.
2. Extract the archive into a fresh directory. Copy its `tapsift` executable into a directory on your `PATH`, or run it as `./tapsift` from the extraction directory.
3. Run `tapsift version --json` and `tapsift query --demo`. Use `./tapsift` in both commands if you are running from the extraction directory.

Go is needed to build from source. The archive contains an executable for the named host and architecture. The checksum verifies the archive against the supplied checksum file. Release signing and notarization are not configured.

## Platform prerequisites

| Workflow | Requirement |
| --- | --- |
| Demo, log file or saved session | A compatible macOS or Linux host. The demo and offline reads need no device tools. |
| Live Android Logcat and app actions | Android SDK Platform Tools with `adb` on `PATH`, or `--adb PATH`, and an authorized Android device or emulator. |
| Boot an Android emulator | Android SDK Emulator and an installed AVD. Use `--emulator PATH` if the executable is outside `PATH`. |
| Experimental Android Mirror | A verified Android transport. Pixel video also needs FFmpeg and a terminal that accepts Kitty graphics. Text snapshots are available without FFmpeg. |
| Experimental iOS Simulator | macOS, Xcode CLI tools and an installed Simulator runtime. Physical iPhone capture is unavailable. |

[Android Platform Tools](https://developer.android.com/tools/releases/platform-tools) · [Device lifecycle](device-lifecycle.md) · [Mirror setup](screen-preview.md) · [iOS Simulator setup](ios-simulator.md)

Archive builds establish that the target binaries compile. A demo smoke test on the build host exercises that host’s binary. Native terminal compatibility, real Simulator capture and physical-device Mirror performance require separate acceptance checks and are **not verified**. [Platform acceptance](testing.md#platform-acceptance)
