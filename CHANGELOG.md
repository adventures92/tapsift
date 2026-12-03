# Changelog

## Unreleased

- Show a labeled initial still while Android video warms up, avoiding false mirror startup failures on static displays without polling screenshots.
- Renew Android mirroring when a device exceeds its recording limit, draining the decoder before starting the next bounded segment.

## 0.1.0

- Capture Android Logcat for a selected app UID, filter live records, and save matching logs or opt in to bounded local session history.
- Open up to four independent terminal sessions. Replay saved sessions and query finite snapshots with structured, byte-bounded output.
- Use experimental iOS Simulator unified log capture and opt-in, view-only Android screen mirroring.
- Inspect the CLI build with `tapsift version` or `tapsift version --json`. Prepare local macOS and Linux archives with SHA-256 checksums and dependency notices.
- Prepare Homebrew, version-pinned curl/direct, Go and npm/npx installation channels. Verify curl downloads and generate npm packages from the same reviewed release archives.
- Reject named-pipe file paths promptly while keeping explicit stdin piping available.
- Cancel an open stdin pipe promptly on interrupts, preserving accepted records in interrupted session history.
- Require a verified emulator transport before app lookup or capture, and reject oversized ADB discovery responses without presenting partial results.
- Confirm before exiting or closing a running session, including background capture and pending saves. Keep running is the default.
