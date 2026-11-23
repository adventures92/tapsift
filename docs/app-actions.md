# App Actions

Select a device and app, then press `x` from the logs. App selection starts scoped capture. Use `L` (Shift+L) to start the selected app or `Ctrl+R` to restart it directly from the logs. Use `Esc` to close App Actions or cancel a pending clear-data confirmation. Tab changes wait for a running app action to finish.

| Action | Android | iOS Simulator |
| --- | --- | --- |
| Start | Start the selected package’s resolved launcher activity. | Launch the selected bundle on the exact booted Simulator. |
| Restart | Resolve the launcher, force-stop the package, then start the activity. | Replace a running instance of the selected bundle or launch it if absent. |
| Stop | Force-stop the selected package for the verified Android user. Works without a launcher activity. | Terminate the selected bundle on the booted Simulator. |
| Clear data and restart | Delete the selected package’s local app data, including sessions and settings, then start its launcher. Requires typed confirmation. | Unavailable. |
| Manage permissions | Allow or revoke Camera, Microphone, Approximate location, Precise location, Notifications or Read contacts. | Allow or revoke Location while using the app, Microphone, Add photos only, Photos (full access), Contacts (full access) or Calendar. Camera and Notifications are unavailable. |

### Clear app data on Android

1. Open `x` → **Clear data and restart** in a terminal at least 60 columns by 21 rows, including the session tab bar.
2. Review the package and target in the dialog. Losing this app’s local data is irreversible.
3. Type `RESET` and press `Enter` to proceed, or press `Esc` to cancel. If clear succeeds and launch fails, TapSift reports both outcomes.

Android actions require a connected, verified ADB transport and the selected package UID. TapSift verifies the transport’s serial, rechecks a known emulator’s AVD name with a read-only console query, then rechecks the pinned serial. Unidentified emulators must be refreshed before app actions. It rechecks the UID against the package on that transport and uses the numeric Android user encoded in the UID. Start, restart and clear resolve a launcher that belongs to the selected package before changing app state. Reselect the app if UID verification fails.

### Manage a permission

Open `x` → **Manage permissions**, select one permission, then choose **Allow** or **Revoke**. On Android, the panel reads the runtime grant for the exact package and Android user. It marks the verified state as **current** and rereads after a successful change. Use `Ctrl+R` to check again. A failed or ambiguous read leaves the state unknown. AppOps, foreground requirements and device policy can still affect effective access. Packages with a shared UID may share the grant.

Simulator permission state is unknown in TapSift. Either action sends one explicit change for the selected bundle and service. A supported installed Xcode runtime and a booted Simulator are required. The OS can reject a change based on the app’s declared permissions, runtime support or policy. A privacy change can stop the app. [iOS Simulator setup and capture](ios-simulator.md)

File and saved history replay disable App Actions. `--demo` simulates action results. The automated suite uses fake platform tools. Physical Android and real Simulator app actions remain **not verified**. [Platform acceptance](testing.md#platform-acceptance)

App mutations are serialized across the workspace, including while a cancelled worker finishes. A conflicting action is refused with a retry message; it is never queued to run later. Cancellation cannot undo a change the device already accepted.
