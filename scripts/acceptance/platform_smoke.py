#!/usr/bin/env python3
"""Black-box platform command routing with fake ADB; never touches a device."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time

parser = argparse.ArgumentParser()
parser.add_argument("binary", type=Path)
binary = str(parser.parse_args().binary.resolve())
results = []

FAKE_ADB = r'''#!/usr/bin/env python3
import json, os, sys
args = sys.argv[1:]
with os.fdopen(os.open(os.environ["TAPSIFT_ACCEPTANCE_CALLS"], os.O_WRONLY | os.O_APPEND | os.O_CREAT, 0o600), "a") as file:
    file.write(json.dumps(args) + "\n")
mode = os.environ.get("TAPSIFT_ACCEPTANCE_MODE", "normal")
if args == ["devices", "-l"]:
    state = "unauthorized" if mode == "unauthorized" else "device"
    pin = "" if mode == "missing_transport" else " transport_id:7"
    print("List of devices attached")
    print("fixture-phone " + state + " model:Fixture_Phone" + pin)
    print("emulator-5554 device model:Fixture_AVD" + pin.replace(":7", ":8"))
    sys.exit(0)
if len(args) < 3 or args[0] not in ("-t", "-s"):
    sys.exit(77)
selector, target, command = args[0], args[1], args[2:]
if command[:3] == ["shell", "pm", "list"]:
    uid = "" if mode == "missing_uid" else " uid:10101"
    print("package:dev.tapsift.fixture" + uid)
    sys.exit(0)
if command[0] == "logcat":
    if mode == "uid_unsupported":
        print("logcat: unrecognized option '--uid=10101'", file=sys.stderr)
        sys.exit(1)
    if mode == "disconnect":
        print("error: device offline", file=sys.stderr)
        sys.exit(1)
    if command != ["logcat", "-v", "threadtime", "-v", "year", "-d", "--uid=10101", "*:V"]:
        sys.exit(78)
    if selector == "-t" and target in ("7", "8"):
        marker = "phone-marker" if target == "7" else "emulator-marker"
        print("2026-11-23 12:00:00.000  101  102 I Acceptance: " + marker)
        sys.exit(0)
sys.exit(79)
'''

with tempfile.TemporaryDirectory(prefix="tapsift-platform-") as directory:
    root = Path(directory)
    fake = root / "fake-adb"
    fake.write_text(FAKE_ADB)
    fake.chmod(0o700)
    calls = root / "calls.jsonl"

    def run(name, arguments, mode="normal", success=True):
        calls.write_text("")
        calls.chmod(0o600)
        env = dict(os.environ, TAPSIFT_ACCEPTANCE_CALLS=str(calls), TAPSIFT_ACCEPTANCE_MODE=mode)
        start = time.monotonic()
        result = subprocess.run([binary] + arguments + ["--adb", str(fake)], env=env,
                                cwd=root, capture_output=True, timeout=10)
        assert (result.returncode == 0) == success, (name, result.returncode, result.stderr.decode())
        trace = [json.loads(line) for line in calls.read_text().splitlines()]
        results.append({"case": name, "status": "passed", "elapsed_ms": round((time.monotonic()-start)*1000, 1),
                        "fake_adb_calls": len(trace)})
        return result, trace

    devices, trace = run("discover two fake targets", ["devices"])
    assert len(json.loads(devices.stdout)) == 2
    assert trace == [["devices", "-l"]]

    packages, trace = run("selected-phone package lookup uses transport", ["apps", "--device", "fixture-phone"])
    assert json.loads(packages.stdout)[0]["name"] == "dev.tapsift.fixture"
    assert trace[-1] == ["-t", "7", "shell", "pm", "list", "packages", "-U", "--user", "current"]

    for serial, transport, marker in [("fixture-phone", "7", "phone-marker"), ("emulator-5554", "8", "emulator-marker")]:
        reply, trace = run("UID-scoped snapshot on " + serial,
                           ["query", "--device", serial, "--app", "dev.tapsift.fixture", "--summary=false"])
        payload = json.loads(reply.stdout)
        assert payload["scope"] == "app_uid" and payload["uid"] == 10101
        assert payload["app"] == "dev.tapsift.fixture" and payload["device"] == serial
        assert payload["events"][0]["message"] == marker
        assert all(call[:2] == ["-t", transport] for call in trace[1:])
        assert all("--uid=10101" in call for call in trace if "logcat" in call)

    for serial, mode, reason in [("emulator-5554", "missing_transport", b"transport ID"),
                                 ("fixture-phone", "unauthorized", b"unauthorized")]:
        reply, trace = run("reject unsafe target: " + mode,
                           ["query", "--device", serial, "--app", "dev.tapsift.fixture"], mode, False)
        assert trace == [["devices", "-l"]] and reason in reply.stderr and not reply.stdout

    reply, trace = run("unresolved app UID never widens capture",
                       ["query", "--device", "fixture-phone", "--app", "dev.tapsift.fixture"], "missing_uid", False)
    assert not any("logcat" in call for call in trace) and not reply.stdout

    for mode in ["uid_unsupported", "disconnect"]:
        reply, trace = run("capture failure does not retry unscoped: " + mode,
                           ["query", "--device", "fixture-phone", "--app", "dev.tapsift.fixture"], mode, False)
        captures = [call for call in trace if "logcat" in call]
        assert len(captures) == 1 and "--uid=10101" in captures[0] and not reply.stdout

print(json.dumps({"kind": "fake-platform black-box acceptance (no hardware)", "results": results}, indent=2))
