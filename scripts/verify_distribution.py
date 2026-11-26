#!/usr/bin/env python3
"""Check the identity and synthetic query of an installed TapSift command."""

import argparse
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile

from acceptance import BLOCKED_TOOLS_MARKER, fixture_environment, valid_result


CHANNELS = ("curl", "go", "npm-global", "npm-exec", "homebrew")
STABLE_TAG = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
REVISION = re.compile(r"[0-9a-f]{40}")
DEMO_LIMIT = 3


def run_json(command, args, cwd, env, timeout):
    label = " ".join(args)
    with subprocess.Popen(
        [*command, *args], cwd=cwd, env=env, stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True,
    ) as process:
        try:
            output, stderr = process.communicate(timeout=timeout)
        except subprocess.TimeoutExpired as exc:
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            raise RuntimeError(f"{label} exceeded its {timeout}-second deadline") from exc
    if process.returncode != 0:
        diagnostic = stderr[-1000:].decode("utf-8", errors="replace").strip()
        raise RuntimeError(f"{label} exited with status {process.returncode}: {diagnostic!r}")
    try:
        payload = json.loads(output)
    except (ValueError, RecursionError) as exc:
        raise ValueError(f"{label} did not return valid JSON") from exc
    if not isinstance(payload, dict):
        raise ValueError(f"{label} did not return a JSON object")
    return payload


def verify(command, channel, tag, revision, goos, goarch, timeout):
    if "/" in command[0]:
        command = [str(Path(command[0]).absolute()), *command[1:]]
    with tempfile.TemporaryDirectory(prefix="tapsift-distribution-check-") as directory:
        scratch = Path(directory)
        env = os.environ | fixture_environment(scratch)
        env["PATH"] = os.pathsep.join((str(scratch / "bin"), os.environ.get("PATH", os.defpath)))
        env["HOME"] = str(scratch / "home")
        Path(env["HOME"]).mkdir()
        blocked_tools = scratch / "blocked-tools"
        env[BLOCKED_TOOLS_MARKER] = str(blocked_tools)

        version = run_json(command, ["version", "--json"], scratch, env, timeout)
        if not valid_result("version", version):
            raise ValueError("version JSON did not match the build metadata schema")
        if (version["version"], version["goos"], version["goarch"]) != (tag, goos, goarch):
            raise ValueError(f"expected {tag} for {goos}/{goarch}, received "
                             f"{version['version']!r} for {version['goos']!r}/{version['goarch']!r}")
        if version["dirty"] is True:
            raise ValueError("the installed binary reports a dirty source tree")
        acceptable_commits = {revision, ""} if channel == "go" else {revision}
        if version["commit"] not in acceptable_commits:
            raise ValueError(f"expected commit {revision}, received {version['commit'] or 'unknown'!r}")

        demo = run_json(command, ["query", "--demo", "--format", "json", "--summary=false",
                                 "--limit", str(DEMO_LIMIT)], scratch, env, timeout)
        if blocked_tools.exists():
            raise ValueError("the installed command attempted to use a host platform tool")
        events = demo.get("events")
        if (type(demo.get("schema_version")) is not int or demo["schema_version"] != 1
                or demo.get("source") != "demo" or demo.get("scope") != "synthetic"
                or demo.get("complete_input") is not True or demo.get("output_truncated") is not False
                or not isinstance(events, list) or not 1 <= len(events) <= DEMO_LIMIT
                or type(demo.get("records_read")) is not int or demo["records_read"] < len(events)
                or any(not isinstance(event, dict) or not isinstance(event.get("message"), str)
                       or not event["message"].strip() for event in events)):
            raise ValueError("query JSON did not contain a complete synthetic demo with events")

    return {"channel": channel, "status": "passed", "version": tag, "goos": goos, "goarch": goarch,
            "commit": version["commit"] or None, "demo_events": len(events)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--channel", choices=CHANNELS, required=True)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--revision", required=True)
    parser.add_argument("--goos", choices=("darwin", "linux"), required=True)
    parser.add_argument("--goarch", choices=("amd64", "arm64"), required=True)
    parser.add_argument("command", nargs=argparse.REMAINDER, help="The installed command after --")
    args = parser.parse_args()
    if not STABLE_TAG.fullmatch(args.tag) or not REVISION.fullmatch(args.revision):
        parser.error("expected a stable vMAJOR.MINOR.PATCH tag and a full Git commit SHA")
    command = args.command[1:] if args.command[:1] == ["--"] else args.command
    if not command:
        parser.error("supply an installed command after --")
    timeout = 90 if args.channel == "npm-exec" else 15
    try:
        result = verify(command, args.channel, args.tag, args.revision, args.goos, args.goarch, timeout)
    except (OSError, RuntimeError, ValueError) as exc:
        print(f"TapSift {args.channel} verification failed: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(result, sort_keys=True))
    return 0


if __name__ == "__main__":
    sys.exit(main())
