# Experimental Android screen mirror

TapSift provides an opt-in, view-only mirror beside the logs. Live Android uses H.264 video decoded by FFmpeg and displayed as PNG pixels through the Kitty graphics protocol. The target is 12 frames per second, with Sharp video bounded to 720×1280 pixels (1280×720 in landscape). Native Warp compatibility, physical-device video latency, sustained FPS and battery use remain **not verified**.

## Try it

Run from the `tapsift` project directory:

```sh
make build
# Generated pixel video; no ADB or FFmpeg required for this demo.
./bin/tapsift --demo --mirror-renderer kitty
# Authorized Android device; FFmpeg must be installed and discoverable.
./bin/tapsift
```

Select a device and app, wait for its log stream, then press `m`. Capture starts only on that explicit action. The terminal must acknowledge a Kitty PNG capability query before live video starts. Failure or a one-second query timeout produces an error; it does not silently substitute the coarse thumbnail. `--ffmpeg /absolute/path/to/ffmpeg` selects a decoder. No Android Studio or scrcpy server is required.

Warp's upstream implementation includes the graphics operations used here, but compatibility with the installed Warp version still needs a native acceptance run. A terminal capability response establishes protocol support, not smooth playback. tmux, SSH and other multiplexers remain unverified. [Kitty protocol](https://sw.kovidgoyal.net/kitty/graphics-protocol/) · [Warp implementation](https://github.com/warpdotdev/warp/blob/master/app/src/terminal/model/kitty.rs)

Use `--mirror-renderer text` for truecolor half-block screenshots. This renderer samples at most once per second and shows a coarse thumbnail. Plain `--demo` uses text mode. Add `--mirror-renderer kitty` to exercise animated pixel output. Renderer and quality changes under **Settings** → **Mirror** apply to the current session tab. Sharp uses bicubic scaling within a 720×1280 portrait or 1280×720 landscape box and requests 8 Mbit/s. Economy (`--mirror-quality economy`) uses a 480×854 box and requests 4 Mbit/s. Excess frames are dropped before scaling. Both modes preserve a source that already fits their bounds. When the terminal reports pixel cell metrics, placement also avoids enlarging a PNG beyond its pixel dimensions. Native legibility and sustained performance remain unverified.

## Layout and controls

The default wide layout is **Context | Logs | Mirror**, beneath a single app-bar row with TapSift’s brand/menu and session tabs. Context holds clickable Device/App sections; compact source controls appear when Context collapses. Context keeps its left-hand position when Mirror opens or closes. Open Settings with `,`, select **Layout**, then **Mirror pane on left** or **Mirror pane on right**. `Tab` and left/right arrows switch categories. `Enter` applies the selected option. Left placement gives **Context | Mirror | Logs**. The bracket shortcuts switch session tabs from the logs.

Live placement is stored privately in `tapsift-screen-mirror/layout.json` under the OS user configuration directory. This existing location is retained so saved pane preferences continue to work after integration. Version 2 defaults to right. Legacy unversioned/v1 files migrate to right because they cannot distinguish the old left default from an explicit left choice. Subsequent version-2 choices persist. Demo preferences are memory-only. Pane colors follow the workspace palette. Mirror width fits the frame within at most 30% of the viewport and 50 columns, while reserving 48–64 actual log content columns. Context shrinks from 27 to 24 columns before collapsing on narrow windows. The complete frame aligns below its controls. At 120 columns or wider all three panes appear. At 80–119 columns Context collapses. Mirror needs at least 80 columns by 21 terminal rows, including the session tab bar. [Workspace palettes](themes.md)

| Action | Pixel video | Text snapshots |
| --- | --- | --- |
| `m` | Open and start, or close and clear | Open one snapshot, or close and clear |
| `p` | Retry capability/capture if stopped | Refresh once; no queued overlapping captures |
| `v` | Stop and clear, or explicitly restart | Start/stop sampling at ≤1 FPS |
| `Ctrl+S` / **^S save** | Freeze the displayed PNG and open a save destination dialog | Save the bounded displayed thumbnail |
| `,` | Settings categories include Layout and Mirror | Same settings |
| `Ctrl+K` | Choose **Inspect mirror status and failure reason** | Same command |
| Open a dialog, switch tabs or shrink below the minimum | Suspend capture and clear pixels. Previously running motion can resume for the same visible source | Clear the screenshot and suspend automatic sampling. Previously running sampling can resume |
| Change device/app/source, lose logs, or quit | Stop capture and invalidate late frames | Same behavior |
| Click or scroll the image | No device input or underlying log navigation | Same behavior |

Log filtering and scroll pause are independent of screen capture. Mirror motion resumes after a dialog closes, the terminal grows or its tab becomes active, provided capture was running and the same log source and transport are still eligible. One-shot snapshots can be refreshed with `p`. Log capture and active history recording can continue in other tabs.

At startup, pixel mode takes one bounded screenshot and labels it **Still image · waiting for video**. A static H.264 stream can wait for a later display change before its decoder emits a frame. The pane switches to **Live** only after decoded video arrives; it does not poll screenshots. Each restart or healthy segment renewal prepares one fresh still. If the startup screenshot fails, the existing video-only path remains available.

Each Android video segment requests the 180-second `screenrecord` limit. The host also stops the recording source at that boundary, allowing FFmpeg up to five more seconds to drain instead of aborting both processes together. A clean segment that produced frames and ran close to that limit renews automatically while visible and eligible. An unexpected EOF or decoder failure stops video and requires `p` to retry. Use **Inspect mirror status and failure reason** to see capture state, quality, terminal capability, size and source eligibility. If the underlying log source ends, reconnect that source before reopening Mirror. Rotation during a recording requires a restart. The frame fits the available pane using reported cell metrics or a 1:2 cell approximation. [Android screen recording](https://developer.android.com/tools/adb#screenrecord)

## Save a screenshot or logs

Press **Ctrl+S**, click **^S save** in Mirror, or choose **Save screenshot** in `Ctrl+K`. A displayed frame is copied before the dialog pauses/clears the mirror. The dialog shows its actual dimensions and capture time: video PNGs are at most 720×1280 in either orientation (Economy: 480×854 box) and text thumbnails at most 128×256. When no frame is displayed (including the command palette), this explicit action prepares a fresh screenshot with the existing bounded Android capture path. Fresh PNGs allow up to 24 MiB, 4096 pixels per side and 8 Mi pixels, without silently reducing their resolution. No file is written during preparation.

On a local macOS live/offline-file session, the action opens the system Save dialog so you choose a folder and filename. Its **Save** button authorizes the write; cancellation writes nothing. The prompt identifies whole-display PNG scope or the log metadata companion. If the chooser fails, TapSift keeps the frozen content and offers its terminal destination editor with an error.

Automatic mode uses the terminal editor for demo, SSH sessions and Linux. Choose **Settings → Files** or `--save-dialog native|terminal|auto` to override the policy; native requires macOS. The terminal editor suggests an absolute path in Downloads when that folder exists, otherwise the process working directory. Edit it, use `Ctrl+U` to replace it, and press **Save** or `Enter`. `~/` expands to the current user’s home; the parent folder must exist and the filename must end in `.png`. **Cancel** or `Esc` before Save drops the prepared image. The save includes the whole display, so review other apps/notifications before sharing. Existing files are never replaced; successful files use `0600`. A confirmation dialog keeps the full path visible. A screenshot preparation or write failure produces an explicit error.

Press `e` for the equivalent **Export filtered logs** dialog. It freezes the current matching rows and scope/filter metadata, then writes the chosen `.log` plus `.log.meta.json` only after confirmation. Session recording (`s`) remains separate unfiltered evidence in History. Save jobs run off the UI loop; while a confirmed write finishes its dialog cannot be dismissed, and shutdown waits for cleanup. Native chooser integration is tested with fake processes, path arguments and cancellation; actual macOS window focus and Finder-style navigation remain **not verified** in this environment.

## Capture and privacy boundaries

Both renderers show the **whole Android display**, including other apps and notifications. App-scoped Logcat cannot scope screen pixels to that app. Images stay in memory during viewing and are excluded from log history, log exports and CLI JSON. Explicit screenshot saving is described below. Nothing is sent to an AI service. The experiment does not unlock devices, bypass protected surfaces, capture audio or send touch/keyboard input. Real capture is disabled while `TEA_TRACE` is nonempty because Bubble Tea tracing can save both pixel payloads and text-rendered screen colors. Terminal recording/sharing is outside TapSift's control.

Video binds to the selected verified ADB transport, using `adb -t ID exec-out screenrecord --output-format=h264 ... -`. The command leaves recording size unspecified so Android chooses the active display’s aspect and initial encoder size instead of forcing a 720×1280 canvas. It never detects or crops black pixels: a dark app background remains content. Android may select a fallback encoder size; folded/unfolded and rotation behavior still need device testing. FFmpeg receives the H.264 pipe directly and emits bounded PNG frames. The decoder allows at most 4 MiB encoded per frame, a 1280-pixel long side, 720-pixel short side and 921,600 pixels. With a validated startup still displayed, Android must supply encoded video data within ten seconds; an idle decoder can then wait within the bounded recording segment. Without that still, the ten-second decoded-frame deadline applies. Decoder/source errors remain explicit, and a still alone never counts as successful video completion. Bounded child lifetimes and a latest-frame queue of one mean that slow rendering drops older pending frames instead of accumulating latency. Cancellation stops both children; application shutdown waits for cleanup. Frames are base64-chunked for Kitty, and image replacement/deletion uses only owned IDs. No capture or temporary image files are written.

ADB transport IDs bind one connection within a server lifetime; they are not durable hardware identities. A disconnected/ended log source stops screen capture. Reconnect explicitly after server restart or cable loss. Devices without a verified transport, offline files, saved replays and iOS Simulator sources cannot start this Android mirror. Real server-restart behavior remains unverified.

Text mode uses `adb -t ID exec-out screencap -p`, with a four-second TUI deadline and bounded PNG validation before retaining a 128×256 thumbnail. Android can prepend a known three-line multi-display warning because raw exec-out combines remote stdout/stderr. Only the complete known LF/CRLF warning is accepted before a valid PNG; unknown prefixes, damaged images and trailing bytes fail without exposing raw output. Explicit display selection remains a follow-up. [ADB screenshots](https://developer.android.com/tools/adb#screencap) · [AOSP screencap](https://android.googlesource.com/platform/frameworks/base/+/refs/heads/main/cmds/screencap/screencap.cpp)

Native scrcpy launch remains deferred because its serial-selected setup/cleanup can race recycled serials. This prototype instead pins the direct ADB video command. Higher FPS, GPU/streaming codecs, rotation during a recording, input control and iOS mirroring need separate measurements and scoped work.

## Verification

Generated images and fake ADB/decoder executables cover PNG bounds, malformed streams, transport selection, capability failure/timeout, cancellation, child reaping, late frames, modal and resize recovery, segment renewal, unexpected EOF, log isolation, layout and trace prevention. A built-binary PTY check validates successive Kitty PNG frames and targeted deletion. The installed FFmpeg decoder processed a synthetic H.264 source through the TUI. Device FPS and Warp performance remain unverified.

Physical Android and native Warp acceptance still needs to cover full-display fit, legibility, rotation followed by restart, modal and tab recovery, two-device selection, cable loss and renewal across a complete recording segment. Record versions, frame rate, latency, CPU and battery use with synthetic app content. Keep acceptance artifacts outside the source repository. [Testing guide](testing.md)
