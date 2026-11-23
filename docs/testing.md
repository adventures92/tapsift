# Testing

Run checks from the project directory with the Go version required by `go.mod`:

```sh
go test ./...
go test -race ./...
go vet ./...
go build -trimpath -o bin/tapsift ./cmd/tapsift
```

Tests use synthetic events, temporary private storage and fake ADB, emulator and Xcode executables. They must not start an ADB daemon, boot a real device, launch an app or save real logs. Run the affected package tests while developing, then the full checks for changes that cross package boundaries.

## Interaction checks

Use `./bin/tapsift --demo` for keyboard and mouse checks without a device. Check an 80×24 terminal and a wider terminal, then resize with a picker open. At very small sizes, the UI may ask for a larger terminal.

| Flow | Expected result |
| --- | --- |
| Open Devices with `d`; cycle with `Tab` / `Shift+Tab` | Device categories are distinct from connection state, favorite state and capture selection. |
| Highlight a device or app; press `F` (Shift+F) or click its favorite marker | The favorite changes without starting or replacing capture. Lowercase `f` remains searchable text. |
| Open Apps with `a`; select or cancel | Browsing and canceling preserve capture. Confirming a different device commits the device switch before its app is selected. |
| Search, scroll, change tabs, favorite, resize, and click a row | Focus tracks the same stable item while visible; pointer actions target the rendered row. Group headings are not selectable. |
| Filter, pause, inspect details, export, and resume | Pausing freezes the view while capture continues; exports describe the visible snapshot and omissions. |
| Save with `s`, open History with `h`, and replay | Recording is opt-in; saved identity, completion status and retained evidence survive reopening. |
| Close a dialog or quit | Dialog input does not affect underlying logs. The terminal is restored on exit. |

Demo device operations are simulated and demo preferences are memory-only. Explicit recording/export still writes the synthetic evidence requested by the user.

## Platform acceptance

Fixtures and cross-compilation do not establish device compatibility. Use a debug sample app with a unique synthetic marker, record the tool/runtime versions and verify the marker belongs to the selected device and app. Never use customer logs or credentials as test data.

| Platform | Checks requiring a real environment |
| --- | --- |
| Android on macOS and Linux | Authorized/offline/unauthorized devices; two connected targets; current user and shared UID; app/process restart; AVD cold/warm start; wake without unlock; cable removal and explicit reconnect; ADB server restart and recycled emulator serial. |
| iOS Simulator on macOS | Two UDIDs, including duplicate device names; stopped and already booted states; app discovery; selected executable's unified-log marker; app relaunch; bounded recent dump; cancellation and shutdown during capture; export/replay and saved identity. Check console prints and app extensions separately from the main executable. |
| Terminals | Keyboard-only and mouse use, color and monochrome, narrow/resized windows, Unicode widths, screen reader, tmux and SSH. Native screenshots and real assistive-technology checks are separate from rendered-cell assertions. |
| Sustained capture | Feed a published synthetic corpus beyond retention while filtering, pausing, exporting and saving. Measure input latency, memory, CPU, disk use and observed loss; distinguish upstream loss from local evictions and output omissions. |

Physical-device accuracy, native visual/accessibility acceptance and sustained-load budgets remain **not verified** by the fixture suite. A successful Linux cross-build confirms compilation only. Keep actual outcomes and environment-specific diagnostics outside the source repository; update supported behavior here only when evidence warrants it.
