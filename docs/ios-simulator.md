# iOS Simulator capture

TapSift uses the selected Simulator UDID for discovery, app listing, live unified logs and bounded recent dumps. This backend requires macOS, Xcode selected through `xcrun`, an installed iOS runtime and a booted Simulator. Physical iPhones are not supported by this backend. The implementation is fixture-tested; real Simulator capture is **not verified** in the development sandbox. [Apple command-line tools](https://developer.apple.com/documentation/xcode/xcode-command-line-tool-reference) · [Unified logging](https://developer.apple.com/documentation/os/viewing-log-messages)

## Select and capture

```sh
tapsift targets
tapsift boot --target ios:YOUR-SIMULATOR-UDID
tapsift apps --device ios:YOUR-SIMULATOR-UDID
tapsift --device ios:YOUR-SIMULATOR-UDID --app com.example.app
```

Use the exact `ios:UDID` returned by `targets`. In the live TUI, select a Simulator under Devices, then an installed bundle under Apps. A stopped Simulator boots after explicit selection; an already booted target opens Apps directly. Selecting an app does not launch or relaunch it. Canceling a picker preserves capture. Confirming a different target switches the source and opens that target's apps.

App discovery uses `simctl listapps` and resolves its main executable from bundle metadata. Capture uses an exact `processImagePath` predicate, bound to that UDID and validated against returned records. Missing, conflicting or unsafe paths fail explicitly. A failed app lookup never starts an all-process capture. Refresh after reinstalling an app: its container path can change. Reselecting a refreshed app with a changed path restarts capture. `R` explicitly reconnects the original target and re-resolves its app.

Favorites and per-target remembered apps work as on Android. Simulator process activity is not probed: All/Favorites remain usable, while Running reports that activity is unknown. A main executable path identifies the capture scope; it does not mean that executable is currently running.

## Dump, query and save

```sh
# A finite snapshot of persisted unified logs from the last five minutes.
tapsift dump --device ios:YOUR-SIMULATOR-UDID --app com.example.app --output simulator.log
tapsift query --device ios:YOUR-SIMULATOR-UDID --app com.example.app --level E

# All processes require an explicit opt-in.
tapsift query --device ios:YOUR-SIMULATOR-UDID --all --max-bytes 4096

# Replay a portable text dump or retain the structured snapshot.
tapsift query --file simulator.log
tapsift query --device ios:YOUR-SIMULATOR-UDID --app com.example.app --save
tapsift history list
tapsift query --session SESSION_ID
```

Live capture uses `simctl spawn <UDID> log stream --style ndjson --level debug`. Snapshots use `log show --style ndjson --last 5m --info --debug --no-pager`. App-scoped operations add the exact executable predicate. The same query/output budgets, private export permissions, overwrite protection and opt-in history limits apply. `--xcrun PATH` overrides the Xcode launcher. A cancelled or failed command returns an explicit source error; snapshots have a 30-second deadline.

The dump is normalized text plus `.meta.json`, not an Apple `.logarchive`. Its metadata identifies `source=simulator`, the UDID, target, bundle, `scope=app_process_path` (or `all_simulator`) and snapshot window. Opening the text file alone does not restore sidecar scope. Saved JSONL history preserves the event fields and original capture identity.

## Interpretation and limits

- Unified logs are distinct from attached process stdout/stderr. Do not assume every Swift `print`, Kotlin console line, extension, XPC process, crash reporter or signpost is included. This backend does not relaunch apps to attach their console. A `.logarchive` or crash-report collection is a separate workflow.
- The main executable predicate follows that path across ordinary process restarts. It deliberately excludes extensions and unrelated system processes, even when those processes report an app failure.
- Persisted history depends on the OS's retention and logging policy. Debug/info records visible live may not be stored for later `log show`. Private fields can remain redacted by the OS. Changing a display severity cannot recover missing records.
- Timestamps normalize to UTC. Debug maps to `D`, info/default/notice to `I`, error to `E` and fault/critical to `F`. The tag combines subsystem/category, falling back to the executable name. Activity/signpost records are skipped; reported loss events end capture with an error.
- Unified records are bounded to 128 KiB per JSON line. Normalized raw output is bounded to 64 KiB and marked truncated where needed. Threadtime cannot express IDs above signed 31-bit range: those normalize to zero and set the truncated flag. Structured history preserves the parsed message, including newlines, within the source/storage limits.
- Text dumps escape newlines and backslashes to preserve one-event-per-line framing. Replayed text contains those escapes; it is not a byte-for-byte unified-log archive. Use saved history when the structured event is needed.
- Real-device behavior, supported Xcode/runtime versions and simultaneous Android/Simulator switching require the platform acceptance steps in [testing](testing.md). Simulator support does not establish physical iPhone support.
