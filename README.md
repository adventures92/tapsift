# TapSift

```text
╔═══════════════════════════════════╗
║ Mobile logs, sifted.              ║▒▒
║                                   ║▒▒
║    ▀█▀ █▀█ █▀█ █▀▀ ▀█▀ █▀▀ ▀█▀    ║▒▒
║     █  █▀█ █▀▀ ▀▀█  █  █▀   █     ║▒▒
║     ▀  ▀ ▀ ▀   ▀▀▀ ▀▀▀ ▀    ▀     ║▒▒
║ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ▄ ║▒▒
║ ██████████████████████████ 100%   ║▒▒
╚═══════════════════════════════════╝▒▒
  ▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒▒
```

Press `m` for the opt-in Android Mirror, `,` for Settings, and `x` for App Actions. Try synthetic pixel video with `./bin/tapsift --demo --mirror-renderer kitty`. Native Warp performance and real app actions are not verified. [Preview usage and limits](docs/screen-preview.md) · [App Actions](docs/app-actions.md)

**Mobile app logs, focused in your terminal.**

Choose an app. Find the failure. Keep the evidence small.

TapSift is a local CLI/TUI for Android Logcat and iOS Simulator unified logs. It also provides bounded, structured snapshots for debugging agents. No account or AI service is required.

Run the commands below from `tool-box-space/tapsift/`. Planning and research live outside the source tree.

**Status.** The first release, `v0.1.0`, is in preparation. Release archives and package-manager installs are not published. Android Logcat and offline workflows are the first release focus. iOS Simulator capture and Android screen mirroring are experimental. The target archives cover macOS and Linux on amd64 and arm64. See the [installation and verification notes](docs/installation.md) and [unreleased changes](CHANGELOG.md).

## Try it

Build from this checkout with Go 1.26 or later. The embedded demo needs no Android or Xcode tools. Live Android needs `adb` and an authorized device. [Platform prerequisites](docs/installation.md#platform-prerequisites)

```sh
make build
./bin/tapsift version --json
./bin/tapsift --demo
```

The embedded demo uses synthetic logs and works from any directory. It includes Android devices/emulators, booted/stopped simulator examples and per-device Android apps. Simulator boot actions in demo only change simulated state; Android fixture capture stays selected. Click the Device/App sections on the left, or use `d`/`a`, without ADB. Narrow windows show a compact source bar instead. Demo favorites stay in memory and do not change your real preferences. To use a device:

```sh
./bin/tapsift
./bin/tapsift devices
./bin/tapsift apps --device emulator-5554
./bin/tapsift --device emulator-5554 --app com.example.app
```

The TUI restores an available remembered target or selects a single identifiable connected Android target. It remembers the selected app per target. Use `F` (Shift+F) or click a star to add or remove a favorite. Existing favorites survive reload. A missing remembered target opens the picker. Offline and unauthorized devices remain visible. ADB's `device` state means the transport is connected. Boot readiness is checked separately.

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
| `x` / `L` / `Ctrl+R` in logs | Open App Actions / start the selected app / restart it |
| `Ctrl+T` / `[` / `]` / `Ctrl+W` | Open, switch to previous, switch to next, or close a session tab. You can also click a tab or **+** |
| `/` / `t` / `r` | Text / exact tag / regular expression filters |
| `l` | Cycle minimum displayed severity |
| `↑` / `↓`, `Ctrl+P` / `Ctrl+N` | Move up or down in logs and lists. In logs, `k` / `j` and the mouse wheel also work |
| `PgUp` / `PgDown`, `Ctrl+U` / `Ctrl+D` | Page through logs and read-only views. In a text field, `Ctrl+U` clears the draft |
| `Home` / `End`, `g` / `G` | Jump to the oldest record or resume following |
| `Space` | Freeze the view while capture continues |
| `Enter` | Read the selected record in detail |
| `e` | Choose a destination, then save the filtered snapshot and metadata |
| `Ctrl+S` | Prepare a PNG screenshot and choose its save destination |
| `s` / `h` | Start/stop private session recording / reopen saved history |
| `Ctrl+R` in a picker | Refresh targets, apps or history. In a permission panel, reread the Android grant |
| `,` | Open Settings. Use `Tab` / `Shift+Tab` or click a category |
| `Ctrl+K` / `:` | Search commands |
| `?` / `Esc` / `q` | Help / close editor or details / quit |

Pickers, filters, terminal save destinations, settings, shortcuts and details open in centered dialogs over the dimmed log view. A divider separates the footer from the workspace. At 12 or more rows, capture status, notices and highlighted shortcuts each have their own line. Shorter windows use a compact footer. Filter editors preview changes. `Enter` applies them and `Esc` restores the previous filter. `Ctrl+U` clears an editor. Tag matching is exact, text is case-insensitive and regular expressions use Go syntax. Mouse wheel and row clicks select records. Clicking an active picker row again opens it. Clicking a star changes the favorite without switching capture. Screen-reader usability is not verified.

The top app bar keeps TapSift’s branding beside the session tabs. Click the brand to open Commands, or use `Ctrl+K`. Empty tabs show **New session**. The logo pulses only during the brief startup animation, then remains still. Wide windows keep Device/App controls in the left Context pane; narrow windows show compact source controls.

The workspace supports up to four session tabs. Each tab has its own source, filters, scroll position and recording. New live tabs open Devices. When started with a file or saved session, new tabs reopen that input. Captures and active recordings continue in background tabs. Only the visible tab runs Mirror. Tab changes wait for an app action or active save operation. Closing the last tab exits TapSift. The bracket shortcuts switch tabs from the log view and remain available as text in editors.

Quitting with `q`, `Ctrl+C`, Commands → Quit, or the last tab’s `Ctrl+W` always asks for confirmation, including empty workspaces and completed offline sessions. OS interrupts (`SIGINT`) use the same dialog. **Keep running** is selected by default; `Enter` keeps the session open, `Tab` selects Exit, and `Esc` or another `Ctrl+C` cancels. Capture and recording continue in background tabs until you confirm. Closing a device/app tab among several tabs also asks for confirmation, even after capture stops or disconnects. `SIGTERM`, forced process termination and closing the terminal itself do not ask for confirmation.

Applied severity, tag, text and regex appear above a divider and the log column headings. Drafts have a separate label. Use `Ctrl+K` → **Inspect applied filters** for the full values or **Clear log filters** to reset them. Settings has **Layout**, **Mirror**, **Logs**, **Files** and **Appearance** categories. Layout remembers the Mirror side and keeps Context left where space allows. Mirror takes at most 30% of terminal width and 50 columns. Mirror quality, log colors and save dialog mode are session settings. Log colors default to highlighting error rows.

At launch, the logo plays on its own screen for about 2.4 seconds: log pieces fall into place to spell TapSift while noise drains through a sieve. Logs load in the background, and the workspace appears when the logo ends. New session tabs open without it. The first keystroke dismisses it and still works as a shortcut. Use `--no-animation` or `TAPSIFT_REDUCED_MOTION=1` to skip it. GitHub Dark is the default palette. Choose from 14 built-in palettes, including GitHub Light, Dracula, Catppuccin, Nord, Tokyo Night, Solarized and Gruvbox, under **Appearance**. Terminal ANSI and exported `.itermcolors` imports remain available. The palette applies to the workspace for this run. [Themes and iTerm import](docs/themes.md)

Use `v` to stop or restart Mirror motion and `p` to retry video or refresh a text snapshot. Pixel video requires FFmpeg, a Kitty-compatible terminal and an 80×21 or larger window. Sharp defaults to a 720×1280 portrait or 1280×720 landscape bound. Economy fits within 480×854. Set it in **Settings** → **Mirror** or with `--mirror-quality economy`. Both target 12 fps and preserve the frame aspect. Healthy recording segments renew automatically. Open **Inspect mirror status and failure reason** in `Ctrl+K` to see why a stream paused or stopped. [Mirror requirements and limits](docs/screen-preview.md)

`e` freezes the current filtered rows for a log file and metadata sidecar. `Ctrl+S` or the Mirror’s **^S save** control prepares a whole-display PNG from the visible frame or a fresh Android screenshot. Choose a destination and confirm **Save** to write. By default, local macOS runs use the native Save panel, while demo, SSH and Linux use the terminal path editor. A failed native panel opens the terminal editor. Use **Settings** → **Files** or `--save-dialog auto|native|terminal` to choose the mode. Files use `0600` and refuse to overwrite existing files. Cancelling writes nothing. [Mirror and screenshot details](docs/screen-preview.md)

The Android app picker shows installed packages separately from observed process activity. Running is a selected-device UID snapshot, including background processes; it does not mean foreground activity. Shared UIDs are labeled explicitly. Simulator process activity is unknown: use All/Favorites; Running displays the unsupported state. A failed or unsupported process probe reports unknown activity while the All/Favorites views remain usable. Refresh with `Ctrl+R`. Confirming a different device commits that device switch and opens Apps; opening/cancelling a picker alone preserves the current capture.

Selecting an app scopes log capture. Press `x`, `L` or `Ctrl+R` in the log view to act on the selection. Android and iOS Simulator support start, restart, stop and individual permission changes. Under **Manage permissions**, choose one permission and then **Allow** or **Revoke**. Android reads the current runtime grant. Simulator displays the grant as unknown. Android clear-and-restart requires a separate typed confirmation. File and history replay have no app controls. Demo actions are simulated. [App Actions and platform limits](docs/app-actions.md)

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

`logs` and `query` read finite snapshots (current Android buffers or the last five minutes of persisted Simulator unified logs). Use the TUI for live capture. `--file PATH` accepts a regular threadtime log file in both interfaces; directories and named-pipe paths are rejected promptly. Use a CLI snapshot command to read `--file -` from stdin. Source errors return a nonzero exit code and diagnostics on stderr. Live-source snapshot operations have a 30-second deadline. Cancelled stdin closes the input stream so an idle pipe can terminate.

CLI filters run **before** retention: at most 2,000 matching records and 16 MiB of logical text are retained. The default record output returns the latest 100 records within 16 KiB. Summaries cover the retained matches, with at most 10 tags and 10 error groups, using bounded message previews. Counts identify records read, matched, retained, evicted, unparsed, truncated and omitted. A small budget can omit an entire large record. This is deterministic data reduction; token savings have not been benchmarked.

Raw `dump` defaults to a 4 MiB output budget and up to 2,000 matching records. It writes `capture.log` and `capture.log.meta.json`, refusing to overwrite either. The sidecar records the original source, app UID scope, retention and output omissions. Reopening the log queries the file alone; it does not import or revalidate the sidecar identity. `--format json` and `--format text` exports are single files intended for consumption, rather than threadtime replay.

Each TUI tab retains up to 10,000 records under the same 16 MiB logical-text budget. A paused view holds a separate snapshot while capture continues. Its exports use the active visible filters and include a metadata sidecar. Terminal controls are replaced in raw/text exports and escaped in CLI JSON. Export files have mode `0600` on the initial target platforms.

## Capture boundaries

- App selection captures the package's UID for the current Android user. It survives ordinary app process restarts and includes same-UID subprocesses. Legacy shared-UID apps can contribute logs; isolated processes and system crash reporters can have other UIDs.
- An unresolved UID or unsupported device filter fails explicitly. All-device snapshots require `--all`; an app-scoped capture never silently widens.
- Package lookup/capture use the selected ADB transport where available. Emulator selection requires a usable transport ID, including manually selected serial aliases, so a reused serial cannot silently change capture scope. Unidentified emulator aliases are not automatically restored. CLI emulator snapshots also require explicit `--app` or `--all`. Transport IDs belong to the current ADB server; refresh/reconnect after a server restart. Real server restart behavior is not verified.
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

Run `make qa` for the Go race suite, vet, build and synthetic acceptance. Acceptance requires Python 3 and writes a Markdown/JSON report outside the repository. [Automated acceptance](docs/testing.md#automated-acceptance)

Tests use fixtures and fake platform tools. Device and platform acceptance tests remain separate from unit checks. See [CONTRIBUTING.md](CONTRIBUTING.md) and the [local release procedure](docs/releasing.md).

## License

[Apache-2.0](LICENSE).
