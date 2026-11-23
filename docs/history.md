# Saved session history

History is opt-in. The TUI's `s` key saves the currently retained unfiltered window and subsequent capture batches. `--save` records from capture startup. CLI snapshot saving happens before query filters/output budgets. It is a bounded prefix of observed events, not a complete device history.

## Storage

The default store is `tapsift/history` beneath the OS user configuration directory. `--history-dir PATH` overrides it. Listing an absent store does not create files. Each private session directory contains `manifest.json` and `events.jsonl`, with a random session ID, monotonic record sequences, source/scope, target, device, app/UID, timestamps and omission counters. Directories are `0700`; files are `0600`. Unsafe paths, symlink substitutions and broad permissions fail explicitly.

| Limit | Default behavior |
| --- | --- |
| One session | 16 MiB encoded events, 50,000 records. Retain the saved prefix and count later storage omissions. |
| Encoded event | At most 1 MiB. Oversized data ends useful prefix recording and reports omission/error state. |
| Entire store | 128 MiB accounted space and 50 sessions. Active writers reserve their session maximum plus manifest overhead, so concurrent saves can be refused earlier. |
| TUI writer queue | At most 16 batches and 4 MiB queued text, beyond the initial retained snapshot. Overflow stops saving with error state while live capture continues. |
| TUI replay view | The normal 10,000-record/16 MiB text window. Evictions identify a smaller displayed suffix of a longer saved session. |

No automatic deletion occurs. At quota, new saves are refused and existing sessions remain. Stop active recordings and close TapSift before manually archiving/removing entire session directories. Do not edit an active JSONL file or separate it from its manifest. Managed deletion and age-based expiry are future work.

## Completion and recovery

Manifests distinguish `recording`, `completed`, `interrupted` and `error`. Normal offline EOF completes a session. Unexpected live EOF is interrupted even if ADB exits successfully. Cancellation, user stops and source changes finish the current segment. Capture/write failures retain error state; storage caps retain explicit dropped counts even if the source completed normally.

History I/O runs outside the terminal update loop. Pending work drains on stop, with a bounded shutdown wait. After process interruption, committed checkpoints remain readable and partial trailing data is flagged. Invalid complete records, sequences or final manifests fail rather than silently skipping evidence. Listing finalized/active metadata avoids loading replay bodies; inactive interrupted sessions may be scanned for recovery.

## Replay

```sh
tapsift history list
tapsift history show --id SESSION_ID
tapsift query --session SESSION_ID --tag Network --max-bytes 4096
tapsift --session SESSION_ID
```

The TUI `h` picker opens saved sessions without contacting ADB. Replayed exports identify `source=history` and carry original session metadata. Returning to a live device clears replay rows and requires app selection before saving.

Files can contain credentials, personal data and host/device identifiers. Permissions and terminal sanitization do not redact arbitrary text or encrypt it at rest. Redaction, shareable attachments, bookmarks, cursor queries and MCP are upcoming work.
