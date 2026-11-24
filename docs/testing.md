# Testing

Run checks from the project directory with the Go version required by `go.mod`:

```sh
go test ./...
go test -race ./...
go vet ./...
go build -trimpath -o bin/tapsift ./cmd/tapsift
```

Tests use synthetic events, temporary private storage and fake ADB, emulator and Xcode executables. They must not start an ADB daemon, boot a real device, launch an app or save real logs. Run the affected package tests while developing, then the full checks for changes that cross package boundaries.

## Exit diagnostics

Run `TAPSIFT_EXIT_TRACE=1 ./bin/tapsift` to investigate a missing exit confirmation. After shutdown, TapSift prints the path to a private temporary JSONL report. It records the executable path and SHA-256, build metadata, quit keys, confirmation decisions, session-state booleans and counts, and whether the program context was canceled. It does not record app names, device identifiers, log contents, filter text or other keystrokes. Reports are bounded to 64 events plus the final result. Diagnostics are off by default and do not upload anything.

## Automated acceptance

Build TapSift, then run the Python 3 standard-library harness on macOS or Linux.

```sh
make build
python3 scripts/acceptance.py
```

`make acceptance` builds and runs the harness. `make qa` also runs the Go race suite and vet. The CI definition runs synthetic acceptance on its stable-Go macOS/Linux jobs and keeps the generated reports as artifacts; hosted execution remains a separate verification step.

The harness runs the offline CLI, synthetic PTY and fake-platform suites against `bin/tapsift`. Use `--binary PATH` for another build. Use `--case offline`, `--case pty` or `--case platform` to select a suite. Repeat `--case` to select several.

Open the printed `acceptance.md` for the result and `acceptance.json` for commands, binary version and SHA-256, host metadata, step timings and failure stderr. The harness runs in a private synthetic environment and exits nonzero if a selected suite fails. Reports use private files in a temporary directory outside the repository. Use `--report-dir PATH` to choose an external destination. Existing reports are preserved.

Live Android and Simulator behavior, the native Save panel and actual terminal rendering remain **not verified** by this harness. Fixture results and native product acceptance have separate report fields.

## Interaction checks

Use `./bin/tapsift --demo` for keyboard and mouse checks without a device. Check an 80×24 terminal and a wider terminal, then resize with a picker open. At very small sizes, the UI may ask for a larger terminal.

| Flow | Expected result |
| --- | --- |
| Open Devices with `d`; cycle with `Tab` / `Shift+Tab` | Device categories are distinct from connection state, favorite state and capture selection. |
| Highlight a device or app and press `F` (Shift+F) or click its star | The favorite changes without starting or replacing capture. Lowercase `f` remains searchable text. Selecting an app remembers it and leaves its star unchanged. |
| Open Apps with `a`, then select or cancel | Browsing and canceling preserve capture. Confirming a different device commits the device switch before its app is selected. |
| Search, scroll, change picker categories, favorite, resize and click a row | Focus tracks the same stable item while visible. Pointer actions target the rendered row. Group headings are not selectable. |
| Use `Ctrl+P` / `Ctrl+N` and `Ctrl+U` / `Ctrl+D` | Move up/down in lists and logs, and page in read-only views. `Ctrl+U` clears text in search, filters, save/theme paths and RESET confirmation. |
| Open and switch session tabs with `Ctrl+T`, `[` / `]` or mouse | Up to four tabs retain separate capture sources, filters and cursor positions. Captures and active history recordings continue behind the visible tab. Only the visible tab runs Mirror. An active save or app action blocks tab changes. `Ctrl+W` closes the tab and its workers. |
| Filter, pause, inspect details, export, and resume | Applied chips and a divider precede the log columns. Drafts are labeled. **Inspect applied filters** shows full values and **Clear log filters** resets them. Pausing freezes the view while capture continues. |
| Press `,` and switch categories with `Tab` or a click | Layout, Mirror, Logs, Files and Appearance expose their settings. Error rows retain the error color while selected. Plain mode retains severity letters. Context stays left when Mirror placement changes. |
| Switch Appearance or pass `--theme` / `--theme-file` | GitHub Dark, GitHub Light, Dracula, terminal ANSI and a valid `.itermcolors` export apply to every tab for the current run. Bad imports leave the current palette intact. |
| Start demo with and without `--no-animation` | The logo plays alone, with no workspace or tab bar showing, while source initialization runs; the workspace appears when it ends. Ctrl+T opens a new tab without it. The first keystroke dismisses it and still invokes its shortcut. `--no-animation` and reduced motion skip the screen. |
| Save with `e`, `Ctrl+S` or the Mirror button | Filtered rows or current pixels freeze before destination selection. A fresh PNG is prepared when no frame exists. Confirmed paths are private and exclusive. Cancelling writes nothing, collisions preserve existing files and success shows the full path. |
| Open `x` and select Stop. Use `L` and `Ctrl+R` from logs for Start and Restart | Demo reports simulated actions. Use the app picker to change capture scope. File and history replay disable app actions. |
| Open **Manage permissions**, select one permission, then Allow or Revoke | Selecting a permission opens controls. The fake Android path reads the current grant, changes only the requested permission, then rereads. Demo and Simulator keep the grant unknown. Keep the same target and app through the flow. |
| In Android demo, open **Clear data and restart** | Below 60×21 the action is disabled. Verify `Esc`, wrong text, resizing below the limit and a stale selection cannot confirm. Exact `RESET` plus `Enter` reports simulated success. |
| Open `--file` with a threadtime log, then try a directory or a named pipe | Both interfaces accept a regular file and promptly reject nonregular paths. CLI snapshot commands can read from stdin with `--file -`. |
| Save with `s`, open History with `h`, and replay | Recording is opt-in; saved identity, completion status and retained evidence survive reopening. |
| Close a dialog or quit | Dialog input does not affect underlying logs. The terminal is restored on exit. |
| Quit while capturing, recording, mirroring or saving | `q`, `Ctrl+C`, Commands → Quit and last-tab `Ctrl+W` open a centered confirmation. Default `Enter`, `Esc` and `Ctrl+C` keep work running; repeated `q` does not exit. Confirm via the visible Exit button or `Tab` then `Enter`. Background captures keep receiving events while the prompt is open. |
| Quit after device capture stops or disconnects | A selected device/app session still asks for confirmation, including in background tabs. Cancel preserves its retained logs. The dialog does not claim the stopped capture is running. |
| Quit an empty workspace or completed offline session | `q`, `Ctrl+C` and last-tab `Ctrl+W` still ask for confirmation. Default `Enter` keeps the workspace open. |
| Send OS interrupts to the TUI | `SIGINT` opens the same confirmation; another `SIGINT` cancels it without stopping capture. The listener remains active for subsequent interrupts. `SIGTERM` exits and cleans up without asking. Noninteractive device captures still cancel on interrupts. |
| Cancel exit from an editor, a still screenshot or an active Mirror | Draft input and source identity survive; a completed still frame and timestamp stay unchanged. Motion pauses for the dialog and resumes only for the same eligible source. |
| Close an active tab, or resize an exit prompt | Confirmation closes only the selected tab. Other tabs keep capturing. Mouse and paste input cannot reach the workspace behind the prompt. Below the button layout size, `Enter` keeps running even if Exit was selected before resize; only the advertised `y` confirms. |

Demo device operations are simulated and demo preferences are memory-only. Explicit recording/export still writes the synthetic evidence requested by the user.

## Platform acceptance

Fixtures and cross-compilation do not establish device compatibility. Use a debug sample app with a unique synthetic marker, record the tool/runtime versions and verify the marker belongs to the selected device and app. Never use customer logs or credentials as test data.

| Platform | Checks requiring a real environment |
| --- | --- |
| Android on macOS and Linux | Authorized/offline/unauthorized devices, two connected targets, current user and shared UID, AVD cold/warm start, wake without unlock, cable removal and explicit reconnect, ADB server restart and recycled emulator serial. Use a disposable app to test Start, Restart, Stop, one Allow/Revoke cycle and confirmed reset. Where profiles are available, check that the other user’s app data stays intact. |
| iOS Simulator on macOS | Two UDIDs including duplicate device names, stopped and booted states, app discovery, selected executable’s unified-log marker, bounded recent dump, shutdown during capture, export and replay. Use a disposable sample to verify Start, Restart, Stop and each listed privacy change on the selected UDID. Check unsupported actions, console prints and app extensions separately. |
| Terminals and Save panels | Keyboard-only and mouse use, color and monochrome, narrow/resized windows, Unicode widths, screen reader, tmux and SSH. On local macOS check the real Save panel, selection, cancellation, fallback and return to the terminal. On SSH, Linux and default demo check terminal path entry. Rendered-cell tests and fake picker checks do not establish native behavior. |
| Sustained capture | Feed a published synthetic corpus beyond retention while filtering, pausing, exporting and saving. Measure input latency, memory, CPU, disk use and observed loss; distinguish upstream loss from local evictions and output omissions. |

Physical-device accuracy, native visual/accessibility acceptance and sustained-load budgets remain **not verified** by the fixture suite. A successful Linux cross-build confirms compilation only. Keep actual outcomes and environment-specific diagnostics outside the source repository; update supported behavior here only when evidence warrants it.

## Screen-preview experiment

Use `--demo --mirror-renderer kitty` and `m` / `p` / `v` for generated pixel frames. Plain `--demo` exercises the text thumbnail. Check capability rejection and timeout, chunked PNGs, aspect fit, owned-image deletion, cancellation and child reaping. With synthetic portrait and landscape input, verify the `sharp` and `economy` bounds and that small frames are left at their source size. Verify the Mirror cap, readable logs, stable left Context and separate status, notice and shortcut lines. Test both placements and persistence. Resize below 80×21, switch tabs and open dialogs during capture. Confirm that previously running motion resumes only for the same eligible source. Check that a stopped Mirror stays stopped. At 119/120 columns, check that source controls move between the compact top bar and the left Context sections. Click both Device and App at the smallest Context height; the former top source row over Logs must not open a picker. With portrait and landscape frames on either side, verify the border ends just below the frame/status, log columns stay aligned below it, and blank space ignores clicks and scrolling. Check reported cell dimensions and wrapped display warnings as well as text snapshots.

On an authorized Android target with FFmpeg, check the pinned transport, display fit, folded/unfolded states where applicable, rotation followed by restart, cable loss, source switches, dialogs, tabs, resize and quit. Keep the stream open across a complete 180-second segment and verify healthy renewal. Verify that an early exit stops capture with a reason and an explicit retry. Compare clarity and performance in both quality modes. Record displayed fps, first-frame time, log-navigation latency, terminal throughput, CPU and battery impact. Real capture must be blocked with nonempty `TEA_TRACE`. Verify that image clicks send no device input and screenshots stay separate from history and log exports. Use only synthetic fixture images. [Mirror usage and limits](screen-preview.md)
