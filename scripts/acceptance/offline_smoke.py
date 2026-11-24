#!/usr/bin/env python3
"""Exercise the built CLI with synthetic files only; retain no capture data."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time

parser = argparse.ArgumentParser()
parser.add_argument("binary", type=Path)
args = parser.parse_args()
binary = str(args.binary.resolve())
report = []

with tempfile.TemporaryDirectory(prefix="tapsift-offline-") as directory:
    root = Path(directory)

    def run(name, args, expected=0, data=None):
        start = time.monotonic()
        result = subprocess.run([binary] + args, input=data, capture_output=True, cwd=root, timeout=30)
        assert result.returncode == expected, (name, result.returncode, result.stderr.decode())
        report.append({"case": name, "elapsed_ms": round((time.monotonic()-start)*1000, 1),
                       "output_bytes": len(result.stdout), "status": "passed"})
        return result

    fixture = root / "bulk.log"
    count = 500_000
    with fixture.open("w") as file:
        for i in range(count):
            file.write(f"2026-11-23 12:00:00.000  101  102 I Acceptance: synthetic-{i:06d}\n")
    result = run("500k records with bounded response", ["query", "--file", str(fixture), "--summary=false", "--limit", "25", "--max-bytes", "4096"])
    response = json.loads(result.stdout)
    assert response["records_read"] == count
    assert response["records_retained"] == 2000 and response["evicted_records"] == count - 2000
    assert len(result.stdout) <= 4096 and len(response["events"]) <= 25
    assert response["events"][-1]["message"] == "synthetic-499999"
    assert response["complete_input"] is True

    large = root / "large.log"
    with large.open("w") as file:
        for i in range(1000):
            file.write(f"2026-11-23 12:00:00.000  101  102 I Large: {i:04d}-" + "x"*32000 + "\n")
    result = run("logical byte retention and oversized response omissions", ["query", "--file", str(large), "--summary=false", "--limit", "25", "--max-bytes", "4096"])
    response = json.loads(result.stdout)
    assert response["records_read"] == 1000
    assert response["retained_text_bytes"] <= 16*1024*1024
    assert 0 < response["records_retained"] < 1000
    assert response["evicted_records"] == 1000-response["records_retained"]
    assert len(result.stdout) <= 4096 and response["output_truncated"] is True

    output = root / "filtered.log"
    run("filtered raw export", ["dump", "--demo", "--tag", "Network", "--output", str(output)])
    before = hashlib.sha256(output.read_bytes()).hexdigest()
    assert "Database" not in output.read_text() and "Network" in output.read_text()
    assert output.stat().st_mode & 0o777 == 0o600
    assert Path(str(output)+".meta.json").stat().st_mode & 0o777 == 0o600
    replayed = json.loads(run("replay filtered export", ["query", "--file", str(output), "--summary=false"]).stdout)
    saved_messages = [line.split(": ", 1)[1] for line in output.read_text().splitlines() if "Network: " in line]
    assert saved_messages and [event["message"] for event in replayed["events"]] == saved_messages
    assert all(event["tag"] == "Network" for event in replayed["events"])
    assert replayed["scope"] == "offline_unscoped" and replayed["complete_input"] is True
    run("refuse overwrite", ["dump", "--demo", "--output", str(output)], expected=1)
    assert hashlib.sha256(output.read_bytes()).hexdigest() == before

    history = root / "history"
    saved = json.loads(run("save synthetic history", ["query", "--demo", "--save", "--history-dir", str(history)]).stdout)
    session = saved["history"]["id"]
    replay = json.loads(run("reopen scoped history", ["query", "--session", session, "--history-dir", str(history), "--tag", "Network"]).stdout)
    assert replay["source"] == "history" and replay["scope"] == "synthetic"
    assert replay["matched_records"] == 6 and replay["complete_input"] is True
    for file in history.rglob("*"):
        if file.is_file():
            assert file.stat().st_mode & 0o777 == 0o600

    fifo = root / "no-writer"
    os.mkfifo(fifo, 0o600)
    rejected = run("reject FIFO path without waiting", ["query", "--file", str(fifo)], expected=1)
    assert b"regular log file" in rejected.stderr and not rejected.stdout
    piped = json.loads(run("stdin pipe remains usable", ["query", "--file", "-", "--summary=false"],
                           data=b"2026-11-23 12:00:00.000  101  102 I Acceptance: pipe-marker\n").stdout)
    assert piped["events"][0]["message"] == "pipe-marker"
    run("invalid regex reports error", ["query", "--demo", "--regex", "["], expected=1)

print(json.dumps({"kind": "built CLI synthetic acceptance", "results": report}, indent=2))
