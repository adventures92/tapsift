# Architecture

TapSift uses one Go command, `tapsift`, with a Bubble Tea terminal UI. It uses the Android SDK's installed `adb` executable so device authorization, USB and wireless pairing follow the developer's existing setup. The current prototype includes Android capture, iOS Simulator unified-log capture, virtual-device lifecycle controls, offline input, opt-in saved history and bounded CLI summaries. The first release targets macOS and Linux hosts. Windows, cursor queries, MCP and app instrumentation are planned extensions. [Android Debug Bridge](https://developer.android.com/tools/adb)

## Host stack

Go 1.26+, Bubble Tea v2 and Lip Gloss v2 provide the host executable and terminal UI. Dependencies are pinned in `go.mod` and `go.sum`. Capture, parsing and storage remain independent of the terminal event loop so the CLI and TUI share scope and bounded evidence behavior.

## Terminal workspace

The workspace owns one terminal program and up to four session tabs. Each tab owns a bounded store, source generation, filters, selection and optional history writer. Asynchronous results carry the originating tab ID. The selected tab receives keyboard and mouse input. Log capture and active recording continue in background tabs. Mirror workers run only for the visible tab, and suspension clears its images. Returning to an eligible tab can restart motion for the same source. A tab change waits for an app mutation or active save operation. Closing a tab cancels its workers and clears its owned terminal images.

At launch, the startup screen replaces the workspace and tab bar until it ends, while source initialization runs in the background. New session tabs skip it. The first shortcut dismisses it, and `--no-animation` disables it. It plays the logo from `internal/brand`, a pure, deterministic renderer shared by the startup screen, `tapsift help` and the README. A test keeps the README logo in sync with the renderer. Appearance applies to the whole workspace for the current run. Palette loading reads a bounded XML `.itermcolors` export and converts validated components to fixed RGB values. Layout persistence and explicit app/device favorites are separate from palette selection. [Themes](themes.md) · [Mirror lifecycle](screen-preview.md#layout-and-controls)

## Capture and query flow

```mermaid
flowchart LR
    A[Android device] --> B[ADB logcat]
    B --> C[Parse and scope events]
    X[iOS Simulator] --> Y[simctl unified logs]
    Y --> C
    C --> D[Bounded capture in memory]
    D --> E[Filter by level, tag or text]
    E --> F[Terminal session tab]
    E --> G[Export]
    E --> O[One-shot CLI query]
    D --> H[Opt-in saved session]
    H --> Q[Bounded session queries]
```

Each TUI tab retains every captured severity within its window so filters remain editable. Snapshot CLI commands filter before retaining their latest 2,000 matches. Both stores cap logical retained text at 16 MiB. The TUI replays regular log files. Snapshot commands can also read stdin. JSON queries omit duplicate raw lines and enforce a byte budget. Raw exports preserve threadtime fields and buffer markers, with a separate metadata file. Reopening the raw file reads the log content alone.

The app picker lists packages for the current Android user on the selected device. Capture uses the selected package's numeric UID. This follows ordinary process restarts and includes same-UID subprocesses. Legacy packages sharing a UID can contribute other apps' lines. Isolated processes and system services reporting a crash can have a different UID. An unavailable UID or unsupported device filter surfaces as a scope error. Sessions preserve the device, package and scope. App selection updates the remembered package for that target. Favorites change through explicit star controls. [ADB package manager](https://developer.android.com/tools/adb#pm) · [AOSP logcat options](https://android.googlesource.com/platform/system/logging/+/457e4f1c817d96c9395dcb74c3c6e25850fcb83b/logcat/logcat.cpp)

The severity selector changes the **minimum displayed level**. Reading the selected scope at verbose priority allows later filter changes to reveal retained events. Build-time removal, system properties and app logging configuration determine which events Android emits. Changing a logger inside an instrumented app would be a separate capability. [Android logcat filtering](https://developer.android.com/tools/logcat)

Every surface must handle logs as untrusted text. Escape terminal controls before rendering, cap event sizes and keep stderr separate from structured CLI output. Exports may contain secrets or personal data in arbitrary free text. Pattern-based redaction has incomplete coverage. Review exports before sharing. SDK capture can do better by omitting sensitive fields at the source.

## Saved sessions

Saved sessions own source/device/app identity, a random ID and monotonically increasing record sequences. Private JSONL storage, manifests, bounded quotas and incomplete-capture states are implemented; see [history behavior](history.md). Recording is opt-in. Queue pressure ends the saved prefix explicitly while live capture continues. Existing sessions are preserved when the store reaches quota.

Keep device timestamps for display and sequence numbers for replay: timestamps can repeat or jump. Bound memory and disk retention, account for evictions and output omissions, and preserve source errors. Pause scrolling independently of capture. An export contains only the interval still retained.

## Device lifecycle

The target picker joins connected ADB devices with configured AVDs and available iOS simulators. Stable target IDs differ from ADB transport IDs: the former identify a saved target; the latter bind current package/capture/wake commands to one connection. Source changes invalidate pending operations. Cancelling a boot wait leaves the virtual device under user control. See [device lifecycle](device-lifecycle.md). The Simulator backend resolves the selected bundle to an exact executable path, consumes bounded NDJSON unified logs and normalizes events for the shared store. It never widens unresolved app scope. Live capture, portable raw exports and saved history use the same selected UDID; finite snapshots cover the last five minutes of persisted logs. See [iOS capture and normalization limits](ios-simulator.md). Actual Simulator execution is not verified.

Explicit app actions bind to the selected target and app. Android verifies the pinned transport and numeric user/package UID before start, restart, stop, reset or a permission change. The permission panel reads an explicit runtime grant from the selected user's package report. AppOps and effective access are separate. Simulator launch, terminate and privacy commands use the resolved UDID and bundle. Simulator permission state remains unknown. Physical Android and live Simulator actions remain unverified. [App Actions](app-actions.md)
