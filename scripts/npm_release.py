#!/usr/bin/env python3
"""Pack and smoke-test npm artifacts locally. This command never publishes."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile


PACKAGES = ("tapsift", "tapsift-darwin-x64", "tapsift-darwin-arm64",
            "tapsift-linux-x64", "tapsift-linux-arm64")
STABLE = re.compile(r"(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\Z")


def npm_environment(scratch):
    env = {key: value for key, value in os.environ.items()
           if not key.lower().startswith("npm_config_")
           and key not in ("NODE_AUTH_TOKEN", "NPM_TOKEN")}
    env.update(NPM_CONFIG_CACHE=str(scratch / "cache"),
               NPM_CONFIG_USERCONFIG=str(scratch / "user.npmrc"),
               NPM_CONFIG_GLOBALCONFIG=str(scratch / "global.npmrc"),
               NPM_CONFIG_OFFLINE="true", NPM_CONFIG_AUDIT="false",
               NPM_CONFIG_FUND="false", NPM_CONFIG_UPDATE_NOTIFIER="false")
    return env


def run(args, cwd, env):
    result = subprocess.run(args, cwd=cwd, env=env, text=True,
                            capture_output=True, timeout=180)
    if result.returncode:
        raise RuntimeError(f"{args[0]} failed ({result.returncode}): "
                           f"{result.stderr[-3000:]}")
    return result.stdout


def digest(file):
    with file.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


def pack(source, output):
    if output.exists() or output.is_symlink():
        raise ValueError(f"output already exists: {output}")
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="tapsift-npm-", dir=output.parent) as temp:
        scratch = Path(temp)
        staged = scratch / "artifacts"
        staged.mkdir()
        env = npm_environment(scratch)
        records = []
        version = None
        for name in PACKAGES:
            directory = source / name
            metadata = json.loads((directory / "package.json").read_text())
            current = metadata.get("version", "")
            if metadata.get("name") != "@adventures92/" + name or not STABLE.fullmatch(current):
                raise ValueError(f"unexpected package identity in {directory}")
            if version is not None and current != version:
                raise ValueError("mixed npm package versions")
            version = current
            result = json.loads(run(["npm", "pack", "--ignore-scripts", "--json",
                                     "--pack-destination", str(staged)], directory, env))
            if len(result) != 1:
                raise ValueError("npm pack returned an unexpected result")
            record = result[0]
            filename = f"adventures92-{name}-{version}.tgz"
            if (record.get("filename") != filename or record.get("name") != metadata["name"]
                    or record.get("version") != version):
                raise ValueError("npm pack changed the package identity")
            file = staged / filename
            records.append({"name": metadata["name"], "version": version,
                            "filename": filename, "integrity": record["integrity"],
                            "sha256": digest(file)})
        (staged / "packages.json").write_text(json.dumps(records, indent=2) + "\n")
        if output.exists() or output.is_symlink():
            raise ValueError(f"output already exists: {output}")
        staged.rename(output)
    print(f"Packed five npm artifacts in {output}; nothing published")


def smoke(directory):
    records = json.loads((directory / "packages.json").read_text())
    by_name = {record["name"]: record for record in records}
    if len(records) != 5 or set(by_name) != {"@adventures92/" + name for name in PACKAGES}:
        raise ValueError("expected exactly five npm artifacts")
    versions = {record["version"] for record in records}
    if len(versions) != 1 or not STABLE.fullmatch(next(iter(versions))):
        raise ValueError("expected one stable npm version")
    for record in records:
        filename = record["filename"]
        if filename != f"{record['name'].replace('@', '').replace('/', '-')}-{record['version']}.tgz":
            raise ValueError("unexpected npm artifact filename")
        file = directory / filename
        if file.is_symlink() or not file.is_file() or digest(file) != record["sha256"]:
            raise ValueError(f"npm artifact checksum mismatch: {filename}")
    wrapper = by_name["@adventures92/tapsift"]
    with tempfile.TemporaryDirectory(prefix="tapsift-npm-smoke-") as temp:
        scratch = Path(temp)
        env = npm_environment(scratch)
        target = run(["node", "-p", "process.platform + '-' + process.arch"], scratch, env).strip()
        if "tapsift-" + target not in PACKAGES[1:]:
            raise ValueError("npm smoke requires a supported native macOS/Linux Node.js host")
        native = by_name[f"@adventures92/tapsift-{target}"]
        files = [str(directory / record["filename"]) for record in (wrapper, native)]
        project = scratch / "project"
        project.mkdir()
        (project / "package.json").write_text('{"private":true}\n')
        # Explicit local native dependency keeps this offline, without changing
        # the published wrapper or requiring registry metadata for other CPUs.
        run(["npm", "install", "--ignore-scripts", "--omit=optional", "--package-lock=false",
             *files], project, env)
        executable = project / "node_modules" / ".bin" / "tapsift"
        for command in ([str(executable)], ["npm", "exec", "--offline", "--no", "--", "tapsift"]):
            metadata = json.loads(run([*command, "version", "--json"], project, env))
            if metadata.get("version") != "v" + wrapper["version"]:
                raise ValueError("installed npm binary has the wrong version")
            result = json.loads(run([*command, "query", "--demo", "--summary=false"], project, env))
            if result.get("scope") != "synthetic" or not result.get("events"):
                raise ValueError("installed npm binary did not return synthetic events")
        prefix = scratch / "global"
        run(["npm", "install", "--global", "--prefix", str(prefix), "--ignore-scripts",
             "--omit=optional", *files], project, env)
        run([str(prefix / "bin" / "tapsift"), "version", "--json"], project, env)
        run(["npm", "uninstall", "--global", "--prefix", str(prefix),
             "@adventures92/tapsift", native["name"], "--ignore-scripts"], project, env)
        if (prefix / "bin" / "tapsift").exists():
            raise ValueError("global npm uninstall left the executable behind")
    print(f"Passed offline local/npm exec/global install and uninstall on {target}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    prepare = commands.add_parser("pack")
    prepare.add_argument("source", type=Path)
    prepare.add_argument("output", type=Path)
    check = commands.add_parser("smoke")
    check.add_argument("directory", type=Path)
    args = parser.parse_args()
    try:
        if args.command == "pack":
            pack(args.source.resolve(), args.output.absolute())
        else:
            smoke(args.directory.resolve())
    except (OSError, ValueError, KeyError, RuntimeError, subprocess.TimeoutExpired) as error:
        parser.exit(1, f"{error}\n")


if __name__ == "__main__":
    main()
