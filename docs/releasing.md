# Prepare a TapSift release

The first regular release candidate is `v0.1.0`. Its changelog entries are grouped under **0.1.0** for review; this does not mean the version is tagged or published. Further changes belong under **Unreleased**. Local snapshot builds use `0.1.0-local` for inspection and smoke testing.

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

[CI](../.github/workflows/ci.yml) tests Go 1.26.x and stable on macOS and Linux. [Prepare release draft](../.github/workflows/release.yml) accepts an existing stable tag such as `v0.1.0` through manual dispatch. The workflow must be available on the repository's default branch; select `develop` as the dispatch ref. Before building, the shared candidate validator requires the tag's peeled commit, checked-out source and dispatch SHA to match exactly. This is the same candidate identity required by publication preflight; an older ancestor tag fails before tests, packaging or draft creation. Lightweight and annotated tags are supported, and the original tag object is retained for later checks. Preparing backports or older tags from a newer `develop` dispatch requires a separately reviewed policy change; do not move an existing published tag.

After validation, CI runs, the workflow builds once, and passes those exact archives to native smoke jobs for all four targets. Only after they pass can it create a regular draft and verify its uploaded asset inventory. It then downloads all six draft assets into a fresh directory and compares their SHA-256 digests with the tested build's four archives, checksum manifest and Homebrew formula. A missing, extra or changed asset fails verification. Existing releases and drafts are preserved.

As checked on 1 December 2026, the source repository is public under `adventures92/tapsift`, with `develop` as the default branch and no tags or releases. [CI run 46627609052](https://github.com/adventures92/tapsift/actions/runs/46627609052) passed for commit `298b9f1`: all four macOS/Linux Go 1.26.x/stable jobs and the snapshot archive job succeeded. The stable-Go jobs include distribution fixtures and synthetic acceptance; these results do not establish native device acceptance. The tagged draft, publication and public-channel verification workflows have not yet run on GitHub. Creating or publishing a draft is a separate authorized external action. Nothing publishes automatically.

The build, native smoke jobs and final download comparison use the exact reviewed preparation revision. Record its tag, source SHA and workflow run before publication. Publication can run after `develop` advances, but its selected preparation run must still identify the exact tagged commit and retain its reviewed artifacts. The download step passes only its directory path to the comparison step, which receives no `GH_TOKEN`.

To repeat the asset comparison without network access, preserve the verified build's six assets separately and compare them with a fresh release download:

```sh
go run ./tools/releasecheck compare-assets EXPECTED DOWNLOADED
```

The expected directory uses the CI artifact layout, with `Formula/tapsift.rb`; release downloads place `tapsift.rb` at the root. The comparison checks file bytes without executing downloaded binaries. It supplements archive/native smoke checks and does not establish browser quarantine, Gatekeeper behavior or device compatibility. A failed verification can leave the newly created draft for inspection; do not publish it until the mismatch is resolved.

## Release review

The approved public owner is `adventures92`. Enable GitHub private vulnerability reporting as part of making the repository public, before publishing the first release, and verify the private reporting link in [SECURITY.md](../SECURITY.md). The GitHub app is installed for the personal account; verify access to the exact repositories rather than relying on the connector profile's login.

Review the source revision, version and archive inventory first. Record which platforms compiled and which archives passed a smoke test on the named native host. A cross-build does not verify the Linux terminal, the ADB workflow, or Simulator behavior. Keep [platform acceptance](testing.md#platform-acceptance) separate from artifact verification.

Before a publish decision, confirm the public repository and project name, establish a private security-reporting contact, finish native acceptance for the support claims, move the reviewed changelog entries under the exact release version, and review the verification results. Homebrew, curl/direct, Go and npm/npx are first-release channels. Developer ID signing/notarization is a separate optional distribution choice; it is not a prerequisite for publishing a Homebrew formula or npm package. Validate the actual installation on a clean Mac and record direct browser-download trust separately. The CI definitions require a successful hosted run before they count as release evidence. A reviewed local snapshot is the input for a later release decision. Tagging, pushing and publication require explicit authorization.

## Homebrew tap

The installation destination is `adventures92/homebrew-tap`, with `Formula/tapsift.rb`. Prepare the formula from the same stable archives that passed verification:

```sh
make release-homebrew
```

This re-verifies the complete archive matrix and creates `dist/Formula/tapsift.rb` exclusively. It refuses local snapshots and an existing formula, uses fixed GitHub release URLs and all four archive SHA-256 values, and does not push anything. Review the generated formula and run its install, `brew test` and uninstall on each claimed native host. Publish it to the tap only after its exact matching GitHub release is public; a draft release's URLs are not a public download channel. The publication workflow opens a reviewed formula PR; its merge remains a separate authorized action. The draft workflow includes the reviewed formula as a release asset for this handoff.

### Check the saved tap credential

[Check Homebrew access](../.github/workflows/check-homebrew-access.yml) is an independent manual workflow on `develop`, gated by the existing `release` environment. Before using the tap secret, it checks with the product `GITHUB_TOKEN` that required reviewers still exist and administrator bypass remains disabled. It then uses `HOMEBREW_TAP_TOKEN` to read the expected tap's metadata, default branch and PR listing. It creates no branch, file, PR or release and requires no npm credential. A successful result proves authentication/read access and the account's reported tap capability; it does not prove the token's write scopes. Actual write authorization is exercised only when an approved publication run creates the reviewed formula PR.

The tap's separate `TapSift Homebrew` workflow is prepared for matching formula/helper PRs and pushes. It checks only TapSift, leaving other packages unchanged. Before the first formula exists, it reports installation as **not verified**. Once present, native macOS/Linux x64/arm64 jobs check syntax, strict online audit, installation/checksums, `brew test` and uninstall without publishing credentials. Formula deletion from an existing base fails. The stable result is `TapSift Homebrew checks`; its path filter must be considered before making it required for every tap PR. Commit/push, hosted execution and branch-protection configuration are separate approved steps; local tests do not establish those states.

## Curl/direct and Go handoff

The stable source tag includes `scripts/install.sh`; its version-pinned raw GitHub URL is the curl entry point in the [installation guide](installation.md). The script downloads only the matching archive and checksum manifest from the corresponding GitHub release. Keep the source tag and six attached GitHub assets consistent; do not redirect installers to mutable development builds. `make distribution-check` runs installer fixtures without network or device access on macOS/Linux CI. Actual release URL/download behavior remains a separate postpublication check.

The public source tag also enables `go install github.com/adventures92/tapsift/cmd/tapsift@v0.1.0`. Check the installed version using a fresh `GOBIN`; a build from the checkout does not verify public module/proxy availability. This channel builds from source rather than downloading the precompiled executable.

## npm packages

Node.js 24 or later, npm and Python 3.11 or later are needed for maintainer packaging. From the same checkout and verified stable `dist/`, run:

```sh
make release-npm
```

This creates five source packages under `bin/npm-release/packages` and five `.tgz` packages plus `packages.json` under `bin/npm-release/tarballs`. Outputs must not already exist; preserve reviewed outputs rather than overwriting them. `NPM_OUTPUT` can select a different new destination. Packaging never publishes. The wrapper is `@adventures92/tapsift`; platform packages are `@adventures92/tapsift-darwin-x64`, `-darwin-arm64`, `-linux-x64` and `-linux-arm64`. All use the same exact version and the original verified executable bytes, with dependency/toolchain notices. The wrapper pins the four optional dependencies and has no lifecycle scripts.

The manual draft workflow builds these packages once and retains them as the separate `npm-packages` CI artifact for 14 days; the GitHub release still has its six verified assets. Download and preserve the authenticated artifact and its `packages.json` during review. The four native smoke jobs verify the local package hashes, offline local/global installation, `npm exec`, demo output and global uninstall on their own CPU. Offline smoke explicitly supplies the local native package; it does not verify registry auto-selection or an actual registry install. No npm publishing token is used by this workflow.

After explicit approval, use the publication workflow below to publish the four exact reviewed native tarballs first, then the reviewed wrapper tarball. Each public registry `dist.integrity` must match `packages.json`. Never rebuild between review and publishing or overwrite an existing version. A retry skips only packages whose public integrity already matches exactly; any conflicting version stops the workflow. The offline tests use fake registry responses and never publish.

## Publish reviewed release

[Publish reviewed release](../.github/workflows/publish.yml) is manual. It has not yet been run on GitHub. Before dispatch:

1. Finish native acceptance and obtain approval for the exact version, source commit, public visibility and destinations. Keep the workspace, planning and website source private. Make only the product source public through a separately approved action; the workflow refuses a private product repository.
2. Configure an existing `release` environment with required reviewers. Do not enable prevention of self-review for a sole maintainer unless another reviewer is available. Protection availability depends on the repository plan/visibility. The workflow checks actual protection and refuses an absent or unprotected environment.
3. Configure environment secret `NPM_TOKEN` for the first publication. It must permit publishing all five `@adventures92` packages and satisfy the account's 2FA policy; `npm whoami` must return `adventures92`. Put credentials only in GitHub secret settings, never chat or repository files. Both publication secret names were present in the protected environment on 1 December 2026; metadata does not verify npm identity, expiry or effective publishing permissions. Trusted publishing is a later configuration step after bootstrapping the packages; it is not configured by this workflow. Use the bootstrap token temporarily and migrate ongoing publishing to OIDC: npm [plans to remove direct publication through bypass-2FA tokens in January 2027](https://github.blog/changelog/2026-07-31-restricting-npm-bypass-2fa-granular-access-tokens/). The npm job currently requests an OIDC token for provenance.
4. Add environment secret `HOMEBREW_TAP_TOKEN`, a fine-grained token limited to `adventures92/homebrew-tap` with Contents and Pull requests write access. It needs no access to private workspace or website code. The workflow's own `GITHUB_TOKEN` handles product assets; no personal product token is required.
5. Dispatch **Prepare release draft** from `develop` at the exact tagged candidate commit. Review the successful run and its six release assets, five npm tarballs and `packages.json`. Both artifact sets expire after 14 days. An older successful run from a different commit is refused.
6. Dispatch **Publish reviewed release** from `develop`, entering the stable tag, that preparation run ID and the tag again as confirmation. Review the workflow revision as well as the candidate. Approve the three gated mutation jobs individually: GitHub release, npm release and Homebrew PR.

The read-only verification job rechecks prepared archives and exact npm payloads, including an offline native smoke test. It has no publishing credentials or OIDC permission. Before making the draft public, the gated job checks npm identity, tap write access, registry conflicts, unchanged tag object and all six server asset SHA-256 digests against the reviewed files. It repeats the asset check after publication. The npm job then publishes the verified tarballs with provenance and reads back public registry integrity. Only that job has OIDC write permission. The tap job proposes the exact reviewed formula in a PR; it refuses unrelated branch changes, conflicting versions and unsafe retries. It never merges the PR.

Publication spans independent services and is not atomic. A failure after GitHub publication can leave a public release with npm or Homebrew pending. Inspect the failed job and resume with the same tag, preparation run and exact bytes; do not rebuild or replace published assets to make a retry pass. Expired artifacts or a conflicting version require a new reviewed release decision. Homebrew is not available until the formula PR is reviewed and merged separately. Public source/tag availability enables Go installation; the matching public assets and tagged installer enable curl/direct installation.

The npm publication helper runs from the explicitly reviewed dispatch revision, so release-tool fixes can resume an older prepared release. Archive verification and regeneration of expected npm payloads still run from the tagged source. Publication uses the retained preparation tarballs and checks every payload byte and public integrity; it does not rebuild packages. Review and approve the new workflow/helper revision before dispatching it. npm failures expose only known error codes and fixed diagnostic categories, never raw registry output or credentials.

npm can acknowledge a publication before anonymous registry metadata becomes available. The helper submits native packages first, then waits up to five minutes for their exact public integrities before submitting the wrapper. Wrapper verification has its own five-minute deadline. Each read is capped at the remaining deadline; integrity conflicts and other lookup errors fail immediately. A successful command followed by a visibility timeout remains pending, not verified. Confirm public integrity before retrying; never replace or rebuild an accepted version.

Environment protection must also be checked in GitHub settings: disable **Allow administrators to bypass configured protection rules** when human review is required. The helper checks that a required-reviewer rule exists and administrator bypass is disabled at preflight; this does not establish that a review actually occurred. Record the observed approvals for each gated job.

## Verify public installation channels

After the Homebrew PR is merged, manually dispatch [Verify distribution channels](../.github/workflows/verify-distribution.yml) from `develop` with the published stable tag. It uses fresh directories and caches on native macOS/Linux x64/arm64 runners. It checks the actual public tagged curl script against source before executing it, installs the released archives, builds through public `go install`, and tests wrapper-only npm global installation and `npm exec`. Precompiled channels must report the exact release commit; Go source builds may have an unknown commit but must report the expected version and target. All channels exercise synthetic demo records without a device.

Homebrew install, `brew test` and uninstall run wherever Homebrew is present. Missing Homebrew fails on macOS; on Linux it is recorded as **not verified**, not a pass. Read job summaries rather than treating a green matrix as proof of every Homebrew target. Retain the per-channel reports and perform the clean second-Mac check. This workflow is prepared locally and has not yet verified a public release. It does not establish native Save dialogs, Warp mirroring, device capture or browser-download trust.

`make distribution-check` includes offline installer, npm integrity/publication, GitHub handoff and public-channel verifier fixtures. These checks do not use publication credentials or external services.

## Website handoff

The documentation website is the separate `tapsift-website` workspace project with independent private source ownership. Cloudflare Pages hosts the public site at https://tapshift.adventures92.com. Its controlled delivery pipeline passed CI, candidate preview and an explicitly approved production promotion on 27 November 2026; [production run 45989591711](https://github.com/adventures92/tapsift-website/actions/runs/45989591711) includes the successful live smoke result. This is website deployment evidence, not product publication or channel acceptance.

Keep the website's `released: false` state until all four product installation channels are verified and launch is approved. Resolve private-source edit links before enabling released mode. Product release notes, supported-platform claims and installation commands must agree with the reviewed product artifacts. Homebrew/core, apt/RPM and Windows packaging remain later distribution decisions.
