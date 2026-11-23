# TapSift

**Mobile app logs, focused in your terminal.**

Choose an app. Find the failure. Keep the evidence small.

TapSift is a local CLI/TUI for Android Logcat and iOS Simulator unified logs. It also provides bounded, structured snapshots for debugging agents. No account or AI service is required.

This project lives in `tool-box-space/tapsift/`. Run the commands below from this project directory. The documentation here covers supported behavior and contributor workflows; planning and research stay outside the source tree.

**Status: local prototype.** Device lifecycle controls, Android capture, iOS Simulator capture/dumps and opt-in saved sessions are implemented. macOS and Linux are the first release targets; Simulator requires macOS and Xcode. Tests use fixtures; actual Simulator capture, runtime/device compatibility and sustained-load performance are **not verified**. Windows, physical iPhone capture, cursors, MCP and mobile SDKs are not implemented. Name/registry/domain/trademark availability is not verified.

## Try it

Requires Go 1.26+ to build. Live capture additionally requires Android SDK Platform Tools (`adb` on `PATH`) and an authorized device. Offline mode needs neither ADB nor Android Studio. [Install Platform Tools](https://developer.android.com/tools/releases/platform-tools)

```sh
go build -trimpath -o bin/tapsift ./cmd/tapsift
./bin/tapsift --demo
```

The embedded demo uses synthetic logs and works from any directory. It includes Android devices/emulators, booted/stopped simulator examples and per-device Android apps. Simulator boot actions in demo only change simulated state; Android fixture capture stays selected. Click the Device/App bar or use `d`/`a` without ADB. Demo favorites stay in memory and do not change your real preferences. To use a device:

```sh
./bin/tapsift
./bin/tapsift devices
./bin/tapsift apps --device emulator-5554
./bin/tapsift --device emulator-5554 --app com.example.app
```

The TUI restores an available remembered target or selects a single identifiable connected Android target. Apps are remembered per target and initially added to favorites; an explicit unstar survives reselection and reload. A missing remembered target opens the picker instead of choosing a replacement. Offline and unauthorized devices remain visible. ADB's `device` state means connected, not necessarily OS boot-ready.

## Devices, emulators and simulators

```sh
./bin/tapsift targets
./bin/tapsift boot --target 'avd:Pixel_8_API_35'
./bin/tapsift wake --target 'android:emulator-5554'
./bin/tapsift boot --target 'ios:YOUR-SIMULATOR-UDID'
```

Use an exact ID returned by `targets`. Discovery reports errors per source and supports `--adb`, `--emulator`, `--xcrun` overrides. In the TUI, `d` opens devices grouped by Android device, Android emulator and iOS Simulator. `Tab` cycles All / Active / Emulators / Simulators / Favorites. Active means an Android transport is connected or a Simulator reports booted; it does not establish Android OS readiness. The focused row exposes its exact target ID where space permits. `F` (Shift+F) or the star toggles a target favorite without switching capture; unidentified emulator aliases cannot be favorited because their serial can be reused.

`Enter` selects a connected target or starts the chosen stopped virtual device, then opens its apps. Boot waits for readiness under a deadline. `Esc` stops waiting; a launched device may continue booting. `w` sends the Android wake key without unlocking. See [device lifecycle](docs/device-lifecycle.md) and [iOS capture](docs/ios-simulator.md).

## Keyboard and mouse

| Key | Action |
| --- | --- |
| `d` / `a` | Search devices / installed apps |
| `Tab` / `Shift+Tab` in Devices | Cycle All / Active / Emulators / Simulators / Favorites |
| `Tab` / `Shift+Tab` in Apps | Cycle All / Running / Favorites |
| `F` (Shift+F) or click a star | Favorite/unfavorite the highlighted device or app; lowercase `f` types into search |
| `Ctrl+B` / `Alt+Left` in Apps | Return to the device picker |
| `w` / `R` | Send Android wake key / explicitly reconnect the original target and app |
| `/` / `t` / `r` | Text / exact tag / regular expression filters |
| `l` | Cycle minimum displayed severity |
| `↑` `↓` / `j` `k` / mouse wheel | Browse records |
| `PgUp` / `PgDown`, `Home` / `End` | Page, oldest, resume following |
| `Space` | Freeze the view while capture continues |
| `Enter` | Read the selected record in detail |
| `e` | Export the visible filtered snapshot and metadata |
| `s` / `h` | Start/stop private session recording / reopen saved history |
| `Ctrl+R` in a picker | Refresh targets, apps or history |
| `Ctrl+K` / `:` | Search commands |
| `?` / `Esc` / `q` | Help / close editor or details / quit |

Pickers, filters, shortcuts and details open in centered dialogs over the dimmed log view. The Device/App bar remains above the logs; a divider separates the capture status and notices below. Filter editors preview changes. `Enter` applies; `Esc` restores the previous filter or closes a picker. `Ctrl+U` clears an editor. Tag matching is exact; text is case-insensitive; regular expressions use Go syntax. Mouse wheel and row clicks select records. Clicking an active picker row again opens it; clicking a star changes the favorite without switching capture. Screen-reader usability is not verified.

The Android app picker shows installed packages separately from observed process activity. Running is a selected-device UID snapshot, including background processes; it does not mean foreground activity. Shared UIDs are labeled explicitly. Simulator process activity is unknown: use All/Favorites; Running displays the unsupported state. A failed or unsupported process probe reports unknown activity while the All/Favorites views remain usable. Refresh with `Ctrl+R`. Confirming a different device commits that device switch and opens Apps; opening/cancelling a picker alone preserves the current capture.

## iOS Simulator logs

On macOS with an installed Xcode Simulator runtime, select an `ios:UDID` target and an installed app in the TUI, or specify them directly. App selection does not launch the app. The source is unified logging for the main executable; it does not promise every stdout print or extension's logs.

```sh
./bin/tapsift --device ios:YOUR-SIMULATOR-UDID --app com.example.app
./bin/tapsift apps --device ios:YOUR-SIMULATOR-UDID
./bin/tapsift dump --device ios:YOUR-SIMULATOR-UDID --app com.example.app --output simulator.log
./bin/tapsift query --file simulator.log
```

Snapshots read the last five minutes of persisted unified logs. Pass `--all` explicitly for all Simulator processes. Dumps use normalized UTC threadtime plus a scope sidecar; saved sessions preserve the structured event. This is a portable text dump, not an Apple `.logarchive`. [Capture details and limits](docs/ios-simulator.md)

## Saved session history

Saving is opt-in. `s` records the retained unfiltered window and subsequent capture batches; press it again to stop. `--save` starts recording at capture startup. `h` opens saved sessions without contacting a device.

```sh
./bin/tapsift --device emulator-5554 --app com.example.app --save
./bin/tapsift query --demo --save
./bin/tapsift history list
./bin/tapsift history show --id SESSION_ID
./bin/tapsift query --session SESSION_ID --level E --max-bytes 4096
./bin/tapsift --session SESSION_ID
```

Use `--history-dir PATH` to choose storage. Saved source identity and incomplete-capture metadata survive restarts. Recording is independent of display filters and query output budgets. Limits are 16 MiB/50,000 records per session and 128 MiB/50 sessions per store, with private directories/files. Active writers reserve maximum space. Existing history is preserved at quota; automatic expiry/deletion is not implemented. A replay view keeps the normal in-memory window and shows evictions if the saved session is longer. See [history behavior and housekeeping](docs/history.md).

## CLI and agent snapshots

```sh
# Compact JSON summary: counts, top tags and recurring exact error messages.
./bin/tapsift query --demo
./bin/tapsift query --device emulator-5554 --app com.example.app --level E

# Query an existing threadtime file, or pipe one through stdin.
./bin/tapsift query --file capture.log --tag Network
adb -s emulator-5554 logcat -d -v threadtime | ./bin/tapsift query --file -

# Bounded records: JSON omits duplicate raw text and reports omissions.
./bin/tapsift logs --demo --format json --text timeout --limit 20 --max-bytes 8192

# Save a replayable raw snapshot with capture metadata.
./bin/tapsift dump --device emulator-5554 --app com.example.app --output capture.log
./bin/tapsift query --file capture.log
```

`logs` and `query` read finite snapshots (current Android buffers or the last five minutes of persisted Simulator unified logs). Use the TUI for live capture. Source errors return a nonzero exit code and diagnostics on stderr. Live-source snapshot operations have a 30-second deadline. Cancelled stdin closes the input stream so an idle pipe can terminate.

CLI filters run **before** retention: at most 2,000 matching records and 16 MiB of logical text are retained. The default record output returns the latest 100 records within 16 KiB. Summaries cover the retained matches, with at most 10 tags and 10 error groups, using bounded message previews. Counts identify records read, matched, retained, evicted, unparsed, truncated and omitted. A small budget can omit an entire large record. This is deterministic data reduction; token savings have not been benchmarked.

Raw `dump` defaults to a 4 MiB output budget and up to 2,000 matching records. It writes `capture.log` and `capture.log.meta.json`, refusing to overwrite either. The sidecar records the original source, app UID scope, retention and output omissions. Reopening the log queries the file alone; it does not import or revalidate the sidecar identity. `--format json` and `--format text` exports are single files intended for consumption, rather than threadtime replay.

The TUI retains up to 10,000 records under the same 16 MiB logical-text budget. A paused view holds a separate snapshot while capture continues. Its exports use the active visible filters and include a metadata sidecar. Terminal controls are replaced in raw/text exports and escaped in CLI JSON. Export files have mode `0600` on the initial target platforms.

## Capture boundaries

- App selection captures the package's UID for the current Android user. It survives ordinary app process restarts and includes same-UID subprocesses. Legacy shared-UID apps can contribute logs; isolated processes and system crash reporters can have other UIDs.
- An unresolved UID or unsupported device filter fails explicitly. All-device snapshots require `--all`; an app-scoped capture never silently widens.
- Package lookup/capture use the selected ADB transport where available. Unidentified emulator aliases are not automatically restored. CLI emulator snapshots require explicit `--app` or `--all`. Transport IDs belong to the current ADB server; refresh/reconnect after a server restart. Real server restart behavior is not verified.
- A severity filter changes what you see. It cannot recover logs removed at build time or suppressed by the app or OS. [Android logging filters](https://developer.android.com/tools/logcat)
- A snapshot contains what is available in Android's current default log buffers. Retention, disconnects and producer-side loss mean it is not a complete history. `R` rediscovers the original target and re-resolves the current app UID, refusing replacement targets. Automatic reconnect and detailed gap markers remain planned.
- A physical line over 64 KiB fails capture. Joined continuation records are capped at 64 KiB and marked truncated. Use `--level all` to include unparsed records in CLI results.
- Log content can contain credentials or personal data. This prototype does not redact arbitrary log text. Private permissions and terminal sanitization do not remove secrets; review exports before sharing.

## Stack

The host is **Go + Bubble Tea v2 + Lip Gloss v2**, with external platform tools and UI-independent capture, filtering, bounded storage and summaries. Dependencies are pinned in `go.mod` and `go.sum`.

See the [architecture](docs/architecture.md) and [testing guide](docs/testing.md). OpenCode, Kimchi, Codex and Antigravity inform interaction design. TapSift's implementation is original; no upstream app code was copied.

## Develop

```sh
go test ./...
go test -race ./...
go vet ./...
```

Tests use fixtures and a fake ADB executable. They do not authorize devices, start the real ADB daemon or require an emulator. Device and platform acceptance tests remain separate from unit checks. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[Apache-2.0](LICENSE).
