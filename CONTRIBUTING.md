# Contributing

TapSift's first public release is in preparation. Keep contributions scoped, reproducible and supported by evidence.

## Before starting

Open a bug report with a synthetic reproduction, or a feature request describing the developer workflow and expected result. Discuss substantial changes before implementing them. Report vulnerabilities privately through the route in [SECURITY.md](SECURITY.md), rather than a public issue.

Create a focused branch from `develop` and target `develop` in your pull request. Product code and usage documentation belong in this repository; planning scratch, generated captures and release artifacts do not. The documentation website is maintained separately.

## Local checks

Use Go 1.26 or newer. Run `gofmt` on changed Go files, then the affected package tests. Before proposing a change across packages, run:

```sh
go test ./...
go test -race ./...
go vet ./...
```

The unit suite must work without a phone or ADB daemon. Inject fixtures or a fake executable for capture tests. A successful unit suite does not establish real-device compatibility.

## Architecture

Keep device processes, parsing and storage independent of the TUI. Preserve scope across changes: missing Android app UIDs or unresolved Simulator executable paths must never become all-device capture. Account for evictions and truncation in every new export/query surface. Keep terminal controls out of rendered untrusted text, and retain the output byte budget in structured commands.

Use synthetic logs in tests and issue reports. Never include real tokens, customer data, private device identifiers or production request bodies. The debug SDK and remote transport are planned; new listeners require an explicit authentication and pairing design first.

## Pull requests

Explain the problem, behavior after the change and checks run. For TUI changes include terminal dimensions and keyboard steps. For capture changes identify host OS, platform/runtime and tool versions, and whether the result came from a fixture, Android emulator/device or iOS Simulator. See the [testing guide](docs/testing.md) for interaction and platform acceptance.

Mark checks you could not run as **not verified**. Passing synthetic tests or compiling for another OS is separate from validating the native device, terminal and Save-panel workflows. Maintainers review the diff and checks before merging; release tagging and publication follow the separate [release procedure](docs/releasing.md).

Changes are contributed under Apache-2.0. Release packaging and publication are separate from local implementation.
