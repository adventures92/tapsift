#!/usr/bin/env python3
"""Run the built TapSift binary against synthetic acceptance fixtures."""

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import platform
import signal
import subprocess
import sys
import tempfile
import time


PROJECT = Path(__file__).resolve().parents[1]
CASES = {
    "offline": "offline_smoke.py",
    "pty": "pty_smoke.py",
    "platform": "platform_smoke.py",
}
VERSION_FIELDS = ("version", "commit", "build_date", "go_version", "goos", "goarch")
HOST_TOOLS = ("adb", "emulator", "xcrun", "osascript", "scrcpy", "ffmpeg")
BLOCKED_TOOLS_MARKER = "TAPSIFT_ACCEPTANCE_BLOCKED_TOOLS"
INTERRUPT_SIGNALS = (signal.SIGINT, signal.SIGTERM)
NATIVE_CHECKS = (
    "Physical Android and real Android Emulator behavior",
    "App controls and logs on a real iOS Simulator",
    "Native macOS Save panel and real terminal graphics or accessibility",
    "Sustained performance and battery use on physical devices",
)


def fixture_environment(scratch):
    tools = scratch / "bin"
    tools.mkdir()
    # Fixture scripts pass their platform doubles explicitly. A PATH lookup
    # outside those doubles should fail before reaching a host device tool.
    for name in HOST_TOOLS:
        sentinel = tools / name
        sentinel.write_text(
            "#!/bin/sh\n"
            f"printf '%s\\n' '{name}' >> \"${BLOCKED_TOOLS_MARKER}\"\n"
            "printf '%s\\n' 'Host platform tool blocked by synthetic acceptance runner' >&2\n"
            "exit 97\n",
            encoding="utf-8",
        )
        sentinel.chmod(0o700)
    return {
        "PATH": str(tools) + os.pathsep + os.defpath,
        "XDG_CONFIG_HOME": str(scratch / "config"),
        "XDG_STATE_HOME": str(scratch / "state"),
        "XDG_CACHE_HOME": str(scratch / "cache"),
        "TMPDIR": str(scratch),
        "LANG": "en_US.UTF-8",
        "PYTHONNOUSERSITE": "1",
    }


class StepInterrupted(Exception):
    pass


def interrupt_step(signum, _frame):
    # A distinct exception avoids Popen.communicate's KeyboardInterrupt wait,
    # which could reap the session leader before its group is signaled.
    raise StepInterrupted(signum)


def signal_group(process, signum):
    try:
        os.killpg(process.pid, signum)
    except ProcessLookupError:
        pass
    except OSError as exc:
        return f"Could not send {signum.name} to suite process group: {exc.strerror}"
    return None


def stop_step(process):
    for signum in INTERRUPT_SIGNALS:
        signal.signal(signum, signal.SIG_IGN)
    term_error = signal_group(process, signal.SIGTERM)
    time.sleep(0.25)
    # Signal descendants before communicate can reap the session leader.
    kill_error = signal_group(process, signal.SIGKILL)
    errors = [error for error in (term_error, kill_error) if error]
    try:
        _, stderr = process.communicate(timeout=2)
        return stderr, ". ".join(errors)
    except subprocess.TimeoutExpired as exc:
        # A detached writer can keep a pipe open even after the group exits.
        process.stdout.close()
        process.stderr.close()
        try:
            process.wait(timeout=2)
        except subprocess.TimeoutExpired:
            errors.append("process did not exit within the cleanup deadline")
        else:
            errors.append("process output pipes did not close during cleanup")
        return exc.stderr or b"", ". ".join(errors)


def run_step(name, command, cwd, env, timeout):
    start = time.monotonic()
    step = {"case": name, "command": command, "status": "failed", "exit_code": None}
    stdout, stderr = b"", b""
    with tempfile.NamedTemporaryFile(prefix="blocked-tools-", dir=cwd) as marker:
        child_env = dict(env, **{BLOCKED_TOOLS_MARKER: marker.name})
        handlers = {signum: signal.signal(signum, interrupt_step) for signum in INTERRUPT_SIGNALS}
        process = None
        try:
            process = subprocess.Popen(
                command, cwd=cwd, env=child_env, stdin=subprocess.DEVNULL,
                stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True,
            )
            stdout, stderr = process.communicate(timeout=timeout)
        except (subprocess.TimeoutExpired, StepInterrupted, OSError) as exc:
            if isinstance(exc, StepInterrupted):
                step["interrupted"] = int(exc.args[0])
                step["error"] = "Process interrupted by the runner"
            elif isinstance(exc, subprocess.TimeoutExpired):
                step["error"] = f"Process exceeded its {timeout}-second deadline"
            else:
                step["error"] = f"Could not run process: {exc}"
            if process is not None and process.returncode is None:
                stderr, cleanup_error = stop_step(process)
                if cleanup_error:
                    step["cleanup_error"] = cleanup_error
        finally:
            for signum, handler in handlers.items():
                signal.signal(signum, handler)
            if process is not None:
                step["exit_code"] = process.returncode
        attempts = set(marker.read().decode("utf-8", errors="replace").splitlines())

    if attempts:
        step["blocked_tools"] = sorted(attempts.intersection(HOST_TOOLS))
        step.setdefault("error", "Attempted to use a host platform tool")
    if "error" not in step:
        if step["exit_code"] != 0:
            step["error"] = f"Process exited with status {step['exit_code']}"
        else:
            try:
                payload = json.loads(stdout)
                json.dumps(payload, allow_nan=False)
                step["result"] = payload
            except (ValueError, RecursionError):
                step["error"] = "Process output is not a JSON report"
            if not valid_result(name, step.get("result")):
                step.setdefault("error", "JSON report has missing or unsuccessful checks")
    if "error" in step:
        step["stderr"] = stderr.decode("utf-8", errors="replace")
    else:
        step["status"] = "passed"
    step["elapsed_ms"] = round((time.monotonic() - start) * 1000, 1)
    return step


def valid_result(name, result):
    if not isinstance(result, dict):
        return False
    if name == "version":
        return (all(isinstance(result.get(field), str) for field in VERSION_FIELDS)
                and all(result[field] for field in ("version", "go_version", "goos", "goarch"))
                and "dirty" in result and (result["dirty"] is None or isinstance(result["dirty"], bool)))
    checks = result.get("results")
    return (isinstance(result.get("kind"), str) and bool(result["kind"])
            and isinstance(checks, list) and bool(checks)
            and all(isinstance(check, dict) and check.get("status") == "passed" for check in checks))


def binary_digest(path):
    digest = hashlib.sha256()
    with path.open("rb") as source:
        for block in iter(lambda: source.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def private_write(path, content):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as stream:
        stream.write(content)


def markdown(report):
    lines = ["# TapSift acceptance", "", f"**Synthetic acceptance {report['status']}**", "",
             f"Started {report['started_at']}", "", "## Binary and environment", ""]
    for name in ("binary", "environment"):
        lines.extend("    " + line for line in json.dumps(report[name], indent=2).splitlines())
        lines.append("")
    lines.extend(["## Automated steps", "", "| Step | Status | Elapsed |", "| --- | --- | --- |"])
    for step in report["steps"]:
        lines.append(f"| {step['case']} | {step['status']} | {step['elapsed_ms']} ms |")
    for step in report["steps"]:
        checks = step.get("result", {}).get("results") if isinstance(step.get("result"), dict) else None
        if checks or "error" in step:
            lines.extend(["", f"### {step['case']}", ""])
            detail = checks if step["status"] == "passed" else {
                name: step[name] for name in ("error", "stderr", "blocked_tools", "cleanup_error") if name in step
            }
            lines.extend("    " + line for line in json.dumps(detail, indent=2).splitlines())
    lines.extend(["", "## Native product acceptance", "", "**Not verified**", "",
                  *(f"- {check}" for check in report["native_product_acceptance"]["checks"]), "",
                  "See [acceptance.json](acceptance.json) for commands, results and failure diagnostics.", ""])
    return "\n".join(lines)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, default=PROJECT / "bin" / "tapsift", help="Built TapSift executable")
    parser.add_argument("--report-dir", type=Path, help="External report directory. Defaults to a private temporary directory")
    parser.add_argument("--case", choices=CASES, action="append", help="Suite to run. Repeat for multiple suites. Defaults to all")
    args = parser.parse_args()
    binary = args.binary.resolve()
    if not binary.is_file() or not os.access(binary, os.X_OK):
        parser.error(f"build TapSift first or pass an executable with --binary: {binary}")
    temp = Path(tempfile.gettempdir()).resolve()
    if temp == PROJECT or PROJECT in temp.parents:
        temp = Path("/tmp").resolve()
    report_dir = args.report_dir.resolve() if args.report_dir else Path(tempfile.mkdtemp(prefix="tapsift-acceptance-", dir=temp))
    if report_dir == PROJECT or PROJECT in report_dir.parents:
        parser.error("put acceptance reports outside the project directory")
    json_path, markdown_path = report_dir / "acceptance.json", report_dir / "acceptance.md"
    try:
        report_dir.mkdir(mode=0o700, parents=True, exist_ok=True)
        for path in (json_path, markdown_path):
            if os.path.lexists(path):
                parser.error(f"report already exists: {path}")
        checksum = binary_digest(binary)
    except OSError as exc:
        parser.error(str(exc))

    report = {
        "schema_version": 1,
        "started_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "environment": {"os": platform.system(), "release": platform.release(),
                        "architecture": platform.machine(), "python": platform.python_version()},
        "binary": {"path": str(binary), "sha256": checksum, "version": None},
        "native_product_acceptance": {"status": "not verified", "checks": NATIVE_CHECKS},
    }
    with tempfile.TemporaryDirectory(prefix="tapsift-fixtures-", dir=temp) as directory:
        scratch = Path(directory)
        env = fixture_environment(scratch)
        version = run_step("version", [str(binary), "version", "--json"], scratch, env, 10)
        report["steps"] = [version]
        if version["status"] == "passed":
            report["binary"]["version"] = version["result"]
        for case in dict.fromkeys(args.case or CASES):
            if report["steps"][-1].get("interrupted"):
                break
            script = PROJECT / "scripts" / "acceptance" / CASES[case]
            print(f"Running {case} fixtures", flush=True)
            step = run_step(case, [sys.executable, str(script), str(binary)], scratch, env, 180)
            report["steps"].append(step)
            print(f"{case}: {step['status']}", flush=True)

    passed = all(step["status"] == "passed" for step in report["steps"])
    report["status"] = "passed" if passed else "failed"
    try:
        private_write(json_path, json.dumps(report, indent=2, allow_nan=False) + "\n")
        print(f"JSON report: {json_path}")
        private_write(markdown_path, markdown(report))
        print(f"Markdown report: {markdown_path}")
    except OSError as exc:
        print(f"Could not write acceptance reports: {exc}", file=sys.stderr)
        return 1
    interrupted = report["steps"][-1].get("interrupted")
    return 128 + interrupted if interrupted else int(not passed)


if __name__ == "__main__":
    sys.exit(main())
