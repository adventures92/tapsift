# Device lifecycle

TapSift lists connected Android devices, configured Android Virtual Devices and available iOS simulators. Boot and wake operate on a target selected by the user. Android records the serial and uses the selected ADB transport where available. iOS Simulator support includes listing, booting and app-scoped unified logs; see [iOS capture](ios-simulator.md).

| Target | ID | Source | Action |
| --- | --- | --- | --- |
| Android connection | `android:<serial>` | `adb devices -l` | Wake an authorized, booted device |
| Android Virtual Device | `avd:<name>` | `emulator -list-avds` | Start the AVD or wait for its OS, then resolve its current serial |
| iOS simulator | `ios:<UDID>` | `xcrun simctl list devices available --json` | Start or wait for the selected simulator, then select its app |

## Android

TapSift uses the installed SDK executables. Discovery checks explicit paths, `ANDROID_HOME`, `ANDROID_SDK_ROOT`, `PATH` and the conventional macOS or Linux SDK location. If no AVD is configured, create one with Android CLI or `avdmanager`; Android Studio does not need to run. [Android SDK environment variables](https://developer.android.com/tools/variables) · [Emulator command-line reference](https://developer.android.com/studio/run/emulator-commandline) · [Android CLI emulator commands](https://developer.android.com/tools/agents/android-cli/commands/emulator)

ADB tracks emulator instances by port-derived serial. TapSift queries each instance with `adb -s <serial> emu avd name` and joins it to the configured AVD by exact name. A duplicate name keeps the individual serials visible for explicit selection. When a running emulator cannot be identified, TapSift waits for its identity before starting an AVD that might already be running. Manage AVDs with a local ADB server and local emulator console. [ADB device discovery](https://developer.android.com/tools/adb) · [Emulator console reference](https://developer.android.com/studio/run/emulator-console)

After `emulator -avd <name>`, TapSift waits for the selected emulator's ADB transport and `sys.boot_completed=1`, then rechecks the AVD identity. A transport can report `device` before Android finishes booting. Updated Platform Tools supply a transport ID so package lookup, capture and wake use the selected connection even when another emulator reuses its serial. TapSift waits on an existing instance through its `offline` state. For an unauthorized connection, authorize this computer on the Android device before using it. [ADB connection states](https://developer.android.com/tools/adb) · [ADB command reference](https://android.googlesource.com/platform/packages/modules/adb/+/refs/heads/main/docs/user/adb.1.md) · [Android boot completion source](https://android.googlesource.com/platform/frameworks/base/+/fadda8f399b76bfb0d259654fef217315ba6708e/services/core/java/com/android/server/am/ActivityManagerService.java)

Wake checks Android boot completion and sends `adb -t <transport-id> shell input keyevent 224`. Older ADB versions can use an explicitly selected physical-device serial. Emulator selection requires a usable transport ID even when the AVD name is unavailable; refresh discovery or update Platform Tools when the transport is missing. Android handles the dedicated wake key idempotently. Unlock through the device if needed. [Android KeyEvent reference](https://developer.android.com/reference/android/view/KeyEvent#KEYCODE_WAKEUP)

## iOS

Use macOS with Xcode selected as the active developer directory. Install an iOS simulator runtime in Xcode and create a device if the available list is empty. TapSift uses the simulator UDID, which stays distinct from other simulators with the same name. [Apple Xcode command-line tools](https://developer.apple.com/documentation/xcode/xcode-command-line-tool-reference) · [Install Xcode components](https://developer.apple.com/documentation/xcode/downloading-and-installing-additional-xcode-components)

The boot action runs `xcrun simctl bootstatus <UDID> -b`. The installed tool describes `-b` as booting the simulator if needed. Successful exit confirms the startup wait. Listing and boot use the Xcode selected by `xcrun` and work independently of the Android SDK. [Apple's simctl walkthrough](https://developer.apple.com/videos/play/wwdc2019/418/)

## Timeouts and diagnostics

The boot wait is bounded to three minutes or the caller's earlier deadline. A cancelled or timed-out request ends the wait. Emulator and simulator startup can continue, so refresh the list and retry against the same target ID. TapSift reaps emulator child processes and leaves their lifetime under the user's control. If the Android emulator exits during startup, run the same `emulator -avd <name>` command directly for its full startup diagnostics.

Target discovery reports errors per source so another source can still supply targets. Offline and unauthorized Android connections stay visible. The available-only iOS inventory omits simulators with unavailable runtimes. Refresh the inventory after installing a runtime or reconnecting a device.

Fake-executable tests cover startup readiness and target identity, boot races, unavailable tools, and wake command scoping. Live Android startup and iOS simulator startup are still unverified. The installed Android emulator listed its AVD without starting it. The installed simctl binary exposed its help strings, but CoreSimulator requests failed inside the development sandbox.

Transport IDs belong to the current ADB server. A real server restart, remote ADB server and prolonged USB/Wi-Fi reconnect behavior remain not verified. Refresh and explicitly reconnect after restarting ADB. TapSift does not kill/restart the server, erase AVDs or unlock devices.
