"""Exercise real keyboard input and OS signals without using host mobile tools."""
import fcntl
import json
import os
from pathlib import Path
import pty
import select
import signal
import struct
import subprocess
import tempfile
import termios
import time


def exercise_exit(binary):
    results = []
    for source in ("completed-demo", "live-device", "ended-device"):
        with tempfile.TemporaryDirectory(prefix="tapsift-exit-smoke-") as directory:
            root = Path(directory)
            adb = root / "adb"
            adb.write_text("""#!/bin/sh
case "$*" in
  'devices -l') printf 'List of devices attached\\nsynthetic-usb device model:Synthetic transport_id:7\\n' ;;
  *'shell pm list packages'*) printf 'package:com.example.synthetic uid:10101\\n' ;;
  *'shell ps '*) printf 'UID PID S\\n10101 101 R\\n' ;;
  *'logcat '*)
    printf '2026-11-24 12:00:00.000 101 102 I Synthetic: EXIT_FIXTURE\\n'
    if [ "$TAPSIFT_TEST_SOURCE" = live-device ]; then
      while :; do sleep 0.1; printf '2026-11-24 12:00:00.001 101 102 I Synthetic: EXIT_FIXTURE\\n'; done
    fi ;;
  *) exit 0 ;;
esac
""")
            (root / "emulator").write_text("#!/bin/sh\nexit 0\n")
            (root / "xcrun").write_text("#!/bin/sh\nprintf '{\"devices\":{}}'\n")
            for name in ("adb", "emulator", "xcrun"):
                (root / name).chmod(0o700)
            env = dict(os.environ, PATH=f"{root}:/usr/bin:/bin", TERM="xterm-256color",
                       TMPDIR=str(root), XDG_CONFIG_HOME=str(root / "config"),
                       XDG_STATE_HOME=str(root / "state"), TAPSIFT_EXIT_TRACE="1",
                       TAPSIFT_TEST_SOURCE=source)
            # macOS ignores XDG_CONFIG_HOME; omit HOME to avoid user preferences.
            for name in ("HOME", "ANDROID_HOME", "ANDROID_SDK_ROOT", "TEA_TRACE"):
                env.pop(name, None)
            master, slave = pty.openpty()
            fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 80, 0, 0))
            args = [binary]
            if source == "completed-demo":
                args += ["--demo", "--history-dir", str(root / "history")]
            proc = subprocess.Popen(args, stdin=slave, stdout=slave, stderr=slave,
                                    cwd=root, env=env, start_new_session=True)
            os.close(slave)

            def drain(seconds=0.4):
                output = bytearray()
                until = time.monotonic() + seconds
                while time.monotonic() < until:
                    ready, _, _ = select.select([master], [], [], min(0.05, max(0, until-time.monotonic())))
                    if not ready:
                        continue
                    try:
                        chunk = os.read(master, 65536)
                    except OSError:
                        break
                    if not chunk:
                        break
                    output.extend(chunk)
                    for query, reply in ((b"\x1b[6n", b"\x1b[1;1R"), (b"\x1b[c", b"\x1b[?1;2c"),
                                         (b"\x1b[>c", b"\x1b[>0;0;0c")):
                        if query in chunk:
                            os.write(master, reply)
                return bytes(output)

            def press(keys):
                os.write(master, keys)
                return drain()

            try:
                initial = drain(3.5)  # Keep the production startup animation enabled.
                if source != "completed-demo":
                    assert b"com.example.synthetic" in initial, f"{source}: app picker missing"
                    selected = press(b"\r")
                    assert b"EXIT_FIXTURE" in selected, f"{source}: capture missing"
                for trigger in ("q", "ctrl+c", "SIGINT"):
                    if trigger == "SIGINT":
                        proc.send_signal(signal.SIGINT)
                        prompt = drain()
                    else:
                        prompt = press(b"q" if trigger == "q" else b"\x03")
                    assert b"Exit TapSift?" in prompt and proc.poll() is None, f"{source}: {trigger} bypassed confirmation"
                    press(b"\r")
                    assert proc.poll() is None, f"{source}: default Enter terminated session"
                proc.send_signal(signal.SIGINT)
                drain()
                proc.send_signal(signal.SIGINT)
                drain()
                assert proc.poll() is None, f"{source}: second SIGINT killed confirmation"
                press(b"q")
                if source == "completed-demo":
                    proc.send_signal(signal.SIGTERM)
                    drain()
                else:
                    press(b"\ty")
                proc.wait(timeout=5)
                drain(0.1)
                assert proc.returncode == 0, f"{source}: confirmed exit failed"
                records = [json.loads(line) for line in next(root.glob("tapsift-exit-*.jsonl")).read_text().splitlines()]
                assert not any(record["event"] == "exit_without_confirmation" for record in records), f"{source}: silent exit path"
                assert records[-1]["workspace_quitting"] and not records[-1]["context_canceled"], f"{source}: premature context cancellation"
                if source == "completed-demo":
                    assert any(record["event"] == "signal_SIGTERM" for record in records), "SIGTERM did not reach cleanup"
                results.append({"source": source, "status": "passed", "exit_confirmation": "q, Ctrl+C and SIGINT; default Enter keeps open"})
            finally:
                if proc.poll() is None:
                    try:
                        os.killpg(proc.pid, signal.SIGKILL)
                    except ProcessLookupError:
                        pass
                    except PermissionError:
                        proc.kill()
                proc.wait(timeout=5)
                os.close(master)
    results.extend(exercise_cli_interrupts(binary))
    results.extend(exercise_stdin_interrupts(binary))
    return results


def exercise_cli_interrupts(binary):
    results = []
    for termination in (signal.SIGINT, signal.SIGTERM):
        with tempfile.TemporaryDirectory(prefix="tapsift-cli-interrupt-") as directory:
            root = Path(directory)
            history = root / "history"
            adb = root / "adb"
            adb.write_text("""#!/bin/sh
case "$*" in
  'devices -l') printf 'List of devices attached\\nsynthetic-usb device model:Synthetic transport_id:7\\n' ;;
  *'shell pm list packages'*) printf 'package:com.example.synthetic uid:10101\\n' ;;
  *'logcat '*) exec sleep 60 ;;
  *) exit 0 ;;
esac
""")
            adb.chmod(0o700)
            proc = subprocess.Popen([binary, "query", "--adb", str(adb), "--device", "synthetic-usb",
                                     "--app", "com.example.synthetic", "--save", "--history-dir", str(history)],
                                    stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, cwd=root)
            try:
                until = time.monotonic() + 5
                manifests = []
                while time.monotonic() < until and not manifests and proc.poll() is None:
                    manifests = [path for path in history.glob("**/manifest.json") if not path.parent.name.startswith(".")]
                    time.sleep(0.01)
                assert manifests and proc.poll() is None, "query did not start recording before interrupt"
                proc.send_signal(termination)
                proc.wait(timeout=5)
                stdout, stderr = proc.communicate(timeout=5)
                manifests = [path for path in history.glob("**/manifest.json") if not path.parent.name.startswith(".")]
                assert len(manifests) == 1, "query history was not finalized"
                saved = json.loads(manifests[0].read_text())
                assert proc.returncode == 1 and b"context canceled" in stderr and not stdout, "query interrupt did not cancel cleanly"
                assert saved["status"] == "interrupted", "query interrupt did not finalize saved history"
                results.append({"source": f"query-{termination.name}", "status": "passed",
                                "cancellation": "interrupted history finalized without a dialog"})
            finally:
                if proc.poll() is None:
                    proc.kill()
                proc.communicate(timeout=5)
    return results


def exercise_stdin_interrupts(binary):
    results = []
    for termination in (signal.SIGINT, signal.SIGTERM):
        for prefix in (False, True):
            with tempfile.TemporaryDirectory(prefix="tapsift-stdin-interrupt-") as directory:
                root = Path(directory)
                history = root / "history"
                proc = subprocess.Popen([binary, "query", "--file", "-", "--save", "--history-dir", str(history)],
                                        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, cwd=root)
                try:
                    if prefix:
                        proc.stdin.write(b"2026-11-24 12:00:00.000 101 102 I Synthetic: STDIN_FIXTURE\n" * 65)
                        proc.stdin.flush()
                    until = time.monotonic() + 5
                    ready = False
                    while time.monotonic() < until and proc.poll() is None:
                        manifests = [path for path in history.glob("**/manifest.json") if not path.parent.name.startswith(".")]
                        if manifests:
                            metadata = json.loads(manifests[0].read_text())
                            ready = not prefix or metadata["records_saved"] >= 64
                            if ready:
                                break
                        time.sleep(0.01)
                    assert ready, "stdin did not reach the blocked-read fixture"
                    proc.send_signal(termination)
                    proc.wait(timeout=5)  # stdin deliberately stays open.
                    stdout, stderr = proc.communicate(timeout=5)
                    saved = json.loads(manifests[0].read_text())
                    assert proc.returncode == 1 and b"context canceled" in stderr and not stdout, "stdin ignored cancellation"
                    assert saved["status"] == "interrupted", "stdin history was not finalized as interrupted"
                    assert (64 <= saved["records_saved"] <= 65) if prefix else saved["records_saved"] == 0, "stdin cancellation lost the accepted prefix"
                    replay = subprocess.run([binary, "query", "--session", saved["id"], "--history-dir", str(history),
                                             "--summary=false"], capture_output=True, cwd=root, timeout=5)
                    assert replay.returncode == 0, "interrupted stdin history did not reopen"
                    assert len(json.loads(replay.stdout).get("events", [])) == saved["records_saved"], "stdin history replay lost evidence"
                    results.append({"source": f"stdin-{'prefix' if prefix else 'idle'}-{termination.name}", "status": "passed",
                                    "cancellation": "open OS pipe interrupted; accepted history preserved"})
                finally:
                    if proc.poll() is None:
                        proc.kill()
                    proc.communicate(timeout=5)
    return results


if __name__ == "__main__":
    import sys
    print(json.dumps(exercise_exit(str(Path(sys.argv[1]).resolve())), indent=2))
