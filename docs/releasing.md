# Prepare a TapSift release

The working version is `v0.1.0`. Changes stay under **Unreleased** during preparation. Local snapshot builds use `0.1.0-local` for inspection and smoke testing.

## Local checks and snapshot

Use Go 1.26 or later and GoReleaser `v2.20.3`. Run from the TapSift checkout:

```sh
make test check
make release-check
make release-snapshot
```

Use absent `dist/` and `bin/release-licenses/` directories before building a snapshot. Move any earlier artifacts you want to retain. The target checks the config, stages notices, builds the archives and verifies them locally. It never removes earlier outputs automatically.

Inspect the four `.tar.gz` archives for `darwin` and `linux` on `amd64` and `arm64`. Each archive contains `tapsift`, `LICENSE`, `README.md`, `CHANGELOG.md`, product docs under `docs/`, and `licenses/THIRD_PARTY_NOTICES.txt`. The combined notices preserve each dependency's module, version and license text, plus the Go toolchain notices. The release output also contains `tapsift_<version>_checksums.txt` with one SHA-256 per archive. Runs, history, screenshots and planning stay outside the archives.

`make release-notices` stages a standalone notice bundle in `bin/release-licenses/`. It discovers the dependencies used by all four target builds. Snapshot verification checks the archive inventory, per-binary dependency notice coverage, target metadata and checksums. It exercises the executable that matches the build host from a fresh temporary directory, checking the embedded commit against this checkout's `HEAD` and reading synthetic demo events. To repeat verification of existing artifacts, run `make release-verify` from the matching source revision.

## Draft workflow

[CI](../.github/workflows/ci.yml) tests Go 1.26.x and stable on macOS and Linux. [Prepare release draft](../.github/workflows/release.yml) accepts an existing stable tag such as `v0.1.0` through manual dispatch. The workflow must be available on the repository's default branch; select `develop` as the dispatch ref. It checks the tag belongs to the selected develop history, runs CI, builds once, and passes those exact archives to native smoke jobs for all four targets. Only after they pass can it create a regular draft and verify its uploaded asset inventory. Existing releases and drafts are preserved.

The workflow is configured for `adventures92/tapsift`, matching the Go module. The public repository and default-branch setup still need confirmation. These workflows have been linted locally; GitHub-hosted execution is **not verified**. Creating or publishing a draft is a separate authorized external action. Nothing publishes automatically.

## Release review

The approved public owner is `adventures92`. Enable GitHub private vulnerability reporting as part of making the repository public, before publishing the first release, and verify the private reporting link in [SECURITY.md](../SECURITY.md). The GitHub app is installed for the personal account; verify access to the exact repositories rather than relying on the connector profile's login.

Review the source revision, version and archive inventory first. Record which platforms compiled and which archives passed a smoke test on the named native host. A cross-build does not verify the Linux terminal, the ADB workflow, or Simulator behavior. Keep [platform acceptance](testing.md#platform-acceptance) separate from artifact verification.

Before a publish decision, confirm the public repository and project name, establish a private security-reporting contact, finish native acceptance for the support claims, move the reviewed changelog entries under the exact release version, and review the verification results. Signing, notarization and Homebrew distribution are not configured. The CI definitions require a successful hosted run before they count as release evidence. A reviewed local snapshot is the input for a later release decision. Tagging, pushing and publication require explicit authorization.

## Homebrew tap

The installation destination is `adventures92/homebrew-tap`, with `Formula/tapsift.rb`. Prepare the formula from the same stable archives that passed verification:

```sh
make release-homebrew
```

This re-verifies the complete archive matrix and creates `dist/Formula/tapsift.rb` exclusively. It refuses local snapshots and an existing formula, uses fixed GitHub release URLs and all four archive SHA-256 values, and does not push anything. Review the generated formula and run its install, `brew test` and uninstall on each claimed native host. Publish it to the tap only after its exact matching GitHub release is public; a draft release's URLs are not a public download channel. Keep the first tap update manual and reviewed. The built-in GoReleaser draft workflow includes the reviewed formula as a release asset for the tap handoff.

The documentation website is prepared as the separate `tapsift-website` workspace project. Its proposed public home is GitHub Pages under `adventures92/tapsift-website`, with a custom domain optional later. Verify installation links before changing the site from preparation status to an available release. npm, Homebrew/core, apt/RPM and Windows packaging are later distribution decisions, not first-release requirements.
