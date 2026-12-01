# TapSift

Go CLI/TUI for mobile observability. Read README.md and docs/architecture.md before changing package boundaries. macOS/Linux first; Apache-2.0. Device lifecycle controls, Android/iOS Simulator capture and opt-in saved history are implemented; broader native platform acceptance remains open. MCP, cursors and mobile SDKs are planned.

## Implementation

- Host: Go 1.26+, Bubble Tea v2 and Lip Gloss v2. Keep imports on the v2 paths; go.mod pins tested versions.
- Core: internal/adb, internal/devices, internal/simulator, internal/history, internal/logcat, internal/preferences. Commands: internal/cli. Terminal: internal/tui.
- Preserve stable target identity and pin ADB transports where available. A recycled emulator serial must not restore or reconnect an unrelated target. Separate simulator boot support from log capture support.
- History is opt-in. Keep its writes off the UI loop, bound queue/disk usage, preserve existing sessions at quota, and distinguish complete, interrupted, failed and capped evidence. Invalidate async responses on source changes.
- Use exec.CommandContext with argument arrays. Scope app capture to a resolved UID. Never silently capture all apps as a fallback.
- Logs are untrusted. Sanitize terminal presentation, cap retained bytes and records, and report loss/truncation accurately. Keep duplicate raw content out of agent JSON.
- Persist config/export files privately and refuse to overwrite exports. Use synthetic fixtures; never store real logs or personal data here.
- Run gofmt and the narrowest affected tests. For integration changes run go test ./..., go test -race ./..., and go vet ./.... Tests must not start a real ADB daemon.
- Distinguish fixture checks, compiled targets and actual device/platform validation in reports. Do not claim token savings without a reproducible benchmark.
- Keep planning, research, review captures and marketing scratch outside this project; product usage and contributor docs belong here. Commit/push only with explicit user consent.

## Agent allocation

- Use a coding-focused model for scoped implementation and targeted tests. Reserve a higher-capability model for ambiguous research, architecture and independent review.
- Reuse the existing agent team where practical. Give each worker explicit file ownership and a bounded acceptance checklist; avoid duplicate implementations or competing edits.
- Use one focused research pass and one integration review for this kind of UI increment. Small fixes can stay with the primary agent without a swarm.
- Run affected-package checks during development, then the required full checks once the combined change is stable. Report the allocation and validation; do not claim monetary savings without usage/billing evidence.
