# Install TapSift

The first release, `v0.1.0`, is in preparation. Build from the source checkout today. Archive installation is documented for when the assets are published. Homebrew packaging is planned after published archives can be verified.

## Planned distribution

The source and primary release downloads will live at `adventures92/tapsift` on GitHub. After the verified release is public, a maintainer-owned `adventures92/homebrew-tap` will provide the macOS and Linux installation command below. **These channels are not published yet.**

```sh
# Available only after the release and tap are published.
brew install adventures92/tap/tapsift
brew upgrade adventures92/tap/tapsift
brew uninstall tapsift
```

The tap formula selects the matching versioned binary archive and pins its SHA-256. ADB and FFmpeg remain separate workflow prerequisites; offline inspection does not require them. Developers with Go can use `go install github.com/adventures92/tapsift/cmd/tapsift@v0.1.0` once that public tag exists.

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
