#!/usr/bin/env python3
"""Synthetic terminal-process checks; this does not validate Warp or hardware."""
import argparse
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

from exit_smoke import exercise_exit

parser = argparse.ArgumentParser()
parser.add_argument("binary", type=Path)
args = parser.parse_args()
binary = str(args.binary.resolve())
report = []

def exercise(cols, rows, plain):
    with tempfile.TemporaryDirectory(prefix="tapsift-pty-") as directory:
        root = Path(directory)
        master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
        env = dict(os.environ, TERM="xterm-256color", COLORTERM="truecolor",
                   XDG_CONFIG_HOME=str(root / "config"), XDG_STATE_HOME=str(root / "state"))
        env.pop("TEA_TRACE", None)
        env.pop("NO_COLOR", None)
        if plain:
            env["NO_COLOR"] = "1"
        proc = subprocess.Popen([binary, "--demo", "--no-animation", "--save-dialog", "terminal",
                                 "--history-dir", str(root / "history")],
                                stdin=slave, stdout=slave, stderr=slave, cwd=root, env=env)
        os.close(slave)
        transcript = bytearray()

        def drain(seconds=0.45):
            result = bytearray()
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
                result.extend(chunk)
                # Reply only to ordinary terminal capability/cursor queries.
                if b"\x1b[6n" in chunk:
                    os.write(master, b"\x1b[1;1R")
                if b"\x1b[c" in chunk:
                    os.write(master, b"\x1b[?1;2c")
                if b"\x1b[>c" in chunk:
                    os.write(master, b"\x1b[>0;0;0c")
            transcript.extend(result)
            return bytes(result)

        def press(keys, seconds=0.45):
            os.write(master, keys)
            return drain(seconds)

        def repaint():
            # The renderer sends cell diffs, so a status word may reuse letters
            # from an older frame. Resize to request a complete current frame.
            fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols + 1, 0, 0))
            proc.send_signal(signal.SIGWINCH)
            frame = drain(0.2)
            fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
            proc.send_signal(signal.SIGWINCH)
            return frame + drain(0.3)

        try:
            first = drain(1.5)
            assert b"TapSift" in first and b"Logs" in first, "initial workspace missing"
            device = press(b"d")
            assert b"Device" in device, "device picker missing"
            fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", 18, 65, 0, 0))
            proc.send_signal(signal.SIGWINCH)
            drain()
            fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
            proc.send_signal(signal.SIGWINCH)
            drain()
            press(b"\x1b")
            press(b"t")
            press(b"Network\r")
            settings = press(b",")
            assert b"Settings" in settings, "settings dialog missing"
            press(b"\t\t\t\t")
            press(b"\x1b")
            press(b"\x14")  # New session tab.
            press(b"\x1b")
            press(b"[")
            mirror = press(b"m")
            assert b"Screen" in mirror and b"SYNTHETIC" in mirror, "synthetic screen panel missing"
            press(b"v")
            prompt = press(b"q")
            assert b"Exit TapSift?" in prompt and proc.poll() is None, "active Mirror exited without confirmation"
            press(b"\r")
            assert proc.poll() is None, "default exit action did not keep the session running"
            press(b"q")
            press(b"\x03")
            assert proc.poll() is None, "Ctrl+C in confirmation terminated the session"
            press(b"m")
            started = press(b"L")
            assert b"Started" in started, "explicit demo start missing"
            restarted = press(b"\x12")
            assert b"Restarted" in restarted, "explicit demo restart missing"
            press(b"x")
            stopped = press(b"\x1b[B\x1b[B\r")
            assert b"Stopped" in stopped + repaint(), "explicit demo stop missing"
            press(b"x")
            press(b"\x1b[B" * 3 + b"\r")
            wrong = press(b"Reset\r")
            assert b"Simulated: Cleared" not in wrong, "incorrect reset confirmation accepted"
            press(b"\x15")
            cleared = press(b"RESET\r")
            assert b"Cleared data and restarted" in cleared, "exact reset confirmation did not execute"
            press(b"e")
            output = root / "filtered.log"
            press(b"\x15" + str(output).encode() + b"\r", 0.8)
            assert output.is_file(), "confirmed export missing"
            assert output.stat().st_mode & 0o777 == 0o600, "export is not private"
            json.loads(Path(str(output) + ".meta.json").read_text())
            contents = output.read_text()
            assert "Network" in contents and "Database" not in contents, "applied filter lost across tabs/dialogs"
            press(b"\x1b")
            press(b"\x13", 0.8)
            screenshot = root / "synthetic.png"
            press(b"\x15" + str(screenshot).encode() + b"\r", 0.8)
            assert screenshot.is_file(), "confirmed synthetic screenshot missing"
            assert screenshot.read_bytes().startswith(b"\x89PNG\r\n\x1a\n"), "screenshot is not PNG"
            assert screenshot.stat().st_mode & 0o777 == 0o600, "screenshot is not private"
            press(b"\x1b")
            press(b"s", 0.9)
            history = press(b"h")
            assert b"History" in history or b"Saved" in history, "saved-history picker missing"
            press(b"\x1b")
            press(b"m")
            press(b"v")
            prompt = press(b"q")
            assert b"Exit TapSift?" in prompt and proc.poll() is None, "final active session skipped confirmation"
            press(b"\t\r", 0.5)
            proc.wait(timeout=3)
            drain(0.1)
            assert proc.returncode == 0, f"terminal process exited {proc.returncode}"
            assert b"\x1b[?1049l" in transcript, "alternate screen was not restored"
            manifests = list((root / "history").glob("**/manifest.json"))
            assert len(manifests) == 1, "expected a saved synthetic history session"
            saved = json.loads(manifests[0].read_text())
            assert saved["source"] == "demo" and saved["scope"] == "synthetic"
            assert saved["records_saved"] == 18 and saved["status"] == "completed"
            replay = subprocess.run([binary, "query", "--session", saved["id"], "--history-dir", str(root / "history"),
                                     "--summary=false"], capture_output=True, cwd=root, env=env, timeout=10)
            assert replay.returncode == 0, "recorded PTY history did not reopen"
            recovered = json.loads(replay.stdout)
            assert len(recovered["events"]) == 18 and recovered["scope"] == "synthetic" and recovered["complete_input"] is True
            report.append({"size": f"{cols}x{rows}", "plain": plain, "status": "passed",
                           "export_bytes": output.stat().st_size,
                           "screenshot_bytes": screenshot.stat().st_size,
                           "app_actions": "simulated Start, Restart, Stop, rejected Reset, confirmed RESET",
                           "exit_confirmation": "Enter and Ctrl+C keep running; Tab+Enter confirms exit",
                           "history_manifests": len(manifests), "replayed_history_records": len(recovered["events"])})
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=3)
            os.close(master)

exercise(120, 35, False)
exercise(80, 24, True)
report.extend(exercise_exit(binary))
print(json.dumps({"kind": "synthetic PTY acceptance", "results": report}, indent=2))
