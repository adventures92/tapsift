# Contributing

TapSift is an early prototype. Keep contributions scoped, reproducible and supported by evidence.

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

Changes are contributed under Apache-2.0. Release packaging and publication are separate from local implementation.
