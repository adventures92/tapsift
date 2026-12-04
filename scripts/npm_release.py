#!/usr/bin/env python3
"""Pack, verify, and smoke-test npm packages, or publish verified release artifacts in CI."""

import argparse
import base64
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import tarfile
import tempfile
import time


PACKAGES = ("tapsift", "tapsift-darwin-x64", "tapsift-darwin-arm64",
            "tapsift-linux-x64", "tapsift-linux-arm64")
STABLE = re.compile(r"(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\Z")
REGISTRY = "https://registry.npmjs.org"
JSON_LIMIT = 1 << 20
FILE_LIMIT = 64 << 20
TAR_LIMIT = 2 * FILE_LIMIT + 3 * JSON_LIMIT + (64 << 10)
REGISTRY_VISIBILITY_TIMEOUT = 300
REGISTRY_POLL_INTERVAL = 5
PUBLISH_AUTH = ("NODE_AUTH_TOKEN", "ACTIONS_ID_TOKEN_REQUEST_TOKEN",
                "ACTIONS_ID_TOKEN_REQUEST_URL")
PRIVATE_ENV = {key.lower() for key in PUBLISH_AUTH} | {
    "npm_token", "npm_id_token", "sigstore_id_token", "gh_token", "github_token",
    "actions_runtime_token", "node_options",
}
NPM_ERROR_CODES = {
    "E400", "E401", "E403", "E404", "E409", "E429", "E500", "E502", "E503", "E504",
    "EACCES", "EAUTH", "EBADPLATFORM", "ECONNREFUSED", "ECONNRESET", "EAI_AGAIN",
    "EINTEGRITY", "EINVALIDNPMTOKEN", "EJSONPARSE", "ENEEDAUTH", "ENOPROVENANCE",
    "ENOSPC", "ENOTFOUND", "EOTP", "EPERM", "EPRIVATE", "EPROVENANCE", "ETIMEDOUT",
    "EUSAGE", "EVALIDATION",
}


def npm_environment(scratch, *, online=False, auth=False):
    env = {key: value for key, value in os.environ.items()
           if not key.lower().startswith("npm_config_")
           and key.lower() not in PRIVATE_ENV}
    env.update(NPM_CONFIG_CACHE=str(scratch / "cache"),
               NPM_CONFIG_USERCONFIG=str(scratch / "user.npmrc"),
               NPM_CONFIG_GLOBALCONFIG=str(scratch / "global.npmrc"),
               NPM_CONFIG_OFFLINE="true", NPM_CONFIG_AUDIT="false",
               NPM_CONFIG_FUND="false", NPM_CONFIG_UPDATE_NOTIFIER="false")
    if online:
        env.update(NPM_CONFIG_OFFLINE="false", NPM_CONFIG_FETCH_RETRIES="0",
                   NPM_CONFIG_FETCH_TIMEOUT="15000")
    if auth:
        env.update({key: os.environ[key] for key in PUBLISH_AUTH if os.environ.get(key)})
        if env.get("NODE_AUTH_TOKEN"):
            Path(env["NPM_CONFIG_USERCONFIG"]).write_text(
                "//registry.npmjs.org/:_authToken=${NODE_AUTH_TOKEN}\n")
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


def read_regular(file, limit, mode=None):
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
    with os.fdopen(os.open(file, flags), "rb") as stream:
        info = os.fstat(stream.fileno())
        if (not stat.S_ISREG(info.st_mode) or info.st_size > limit
                or (mode is not None and stat.S_IMODE(info.st_mode) != mode)):
            raise ValueError(f"unexpected file type, size, or mode: {file}")
        data = stream.read(limit + 1)
        if len(data) > limit:
            raise ValueError(f"file exceeds size limit: {file}")
        return data


def read_json(data):
    def unique_pairs(pairs):
        obj = dict(pairs)
        if len(pairs) != len(obj):
            raise ValueError("duplicate key in npm metadata")
        return obj

    return json.loads(data, object_pairs_hook=unique_pairs)


def is_stable(version):
    return isinstance(version, str) and STABLE.fullmatch(version) is not None


def require_inventory(directory, expected):
    if (not stat.S_ISDIR(directory.lstat().st_mode)
            or {entry.name for entry in directory.iterdir()} != set(expected)):
        raise ValueError(f"unexpected inventory at {directory}")


def artifacts_index(directory):
    records = read_json(read_regular(directory / "packages.json", JSON_LIMIT))
    by_name = {}
    version = None
    if not isinstance(records, list) or len(records) != len(PACKAGES):
        raise ValueError("expected exactly five npm artifact records")
    for record in records:
        if not isinstance(record, dict) or set(record) != {"name", "version", "filename", "sha256", "integrity"}:
            raise ValueError("invalid npm artifact record")
        name, current = record["name"], record["version"]
        if not isinstance(name, str) or not name.startswith("@adventures92/"):
            raise ValueError("unexpected npm package scope")
        package = name.removeprefix("@adventures92/")
        if package not in PACKAGES or name in by_name or not is_stable(current):
            raise ValueError("invalid or duplicate npm package identity")
        if version is not None and version != current:
            raise ValueError("mixed npm artifact versions")
        version = current
        if record["filename"] != f"adventures92-{package}-{version}.tgz":
            raise ValueError("unexpected npm artifact filename")
        by_name[name] = record
    require_inventory(directory, {"packages.json", *(r["filename"] for r in records)})
    return by_name


def source_files(source, package):
    script = "tapsift.cjs" if package == PACKAGES[0] else "tapsift"
    expected = {"package.json": (0o644, JSON_LIMIT),
                "LICENSE": (0o644, JSON_LIMIT), "README.md": (0o644, JSON_LIMIT),
                f"bin/{script}": (0o755, FILE_LIMIT)}
    root = {"package.json", "LICENSE", "README.md", "bin"}
    if package != PACKAGES[0]:
        expected["licenses/THIRD_PARTY_NOTICES.txt"] = (0o644, FILE_LIMIT)
        root.add("licenses")
    require_inventory(source, root)
    require_inventory(source / "bin", {script})
    if "licenses" in root:
        require_inventory(source / "licenses", {"THIRD_PARTY_NOTICES.txt"})
    return expected


def verify_tarball(data, package_source, files, name):
    with gzip.GzipFile(fileobj=io.BytesIO(data)) as compressed:
        payload = compressed.read(TAR_LIMIT + 1)
    if len(payload) > TAR_LIMIT:
        raise ValueError(f"unpacked npm tarball exceeds size limit: {name}")
    seen = set()
    offset = 0
    with tarfile.open(fileobj=io.BytesIO(payload), mode="r:") as archive:
        for member in archive:
            relative = member.name.removeprefix("package/")
            if (member.name != "package/" + relative or relative not in files or relative in seen
                    or member.type not in (tarfile.REGTYPE, tarfile.AREGTYPE)
                    or member.pax_headers or member.offset != offset
                    or member.offset_data != offset + tarfile.BLOCKSIZE):
                raise ValueError(f"unexpected npm tar entry in {name}")
            mode, limit = files[relative]
            if member.mode != mode or member.size > limit:
                raise ValueError(f"unexpected npm tar entry mode or size: {name}/{relative}")
            with archive.extractfile(member) as content:
                original = read_regular(package_source / relative, limit, mode)
                if content.read() != original:
                    raise ValueError(f"npm payload differs from source: {name}/{relative}")
            seen.add(relative)
            offset = member.offset_data + ((member.size + tarfile.BLOCKSIZE - 1)
                                           // tarfile.BLOCKSIZE * tarfile.BLOCKSIZE)
    padding = payload[offset:]
    if (seen != set(files) or len(padding) < 2 * tarfile.BLOCKSIZE
            or len(padding) % tarfile.BLOCKSIZE or padding.strip(b"\0")):
        raise ValueError(f"incomplete npm tar inventory or invalid padding: {name}")


def verify(source, directory, snapshot=None):
    require_inventory(source, PACKAGES)
    records = artifacts_index(directory)
    for package in PACKAGES:
        name = "@adventures92/" + package
        record = records[name]
        package_source = source / package
        files = source_files(package_source, package)
        metadata = read_json(read_regular(package_source / "package.json", JSON_LIMIT, 0o644))
        if (not isinstance(metadata, dict) or metadata.get("name") != name
                or metadata.get("version") != record["version"]):
            raise ValueError(f"unexpected npm source package identity: {name}")
        filename = record["filename"]
        data = read_regular(directory / filename, TAR_LIMIT + JSON_LIMIT)
        integrity = "sha512-" + base64.b64encode(hashlib.sha512(data).digest()).decode("ascii")
        if hashlib.sha256(data).hexdigest() != record["sha256"] or integrity != record["integrity"]:
            raise ValueError(f"npm artifact checksum or integrity mismatch: {filename}")
        verify_tarball(data, package_source, files, name)
        if snapshot is not None:
            (snapshot / filename).write_bytes(data)
    return records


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
            if metadata.get("name") != "@adventures92/" + name or not is_stable(current):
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
        verify(source, staged)
        if output.exists() or output.is_symlink():
            raise ValueError(f"output already exists: {output}")
        staged.rename(output)
    print(f"Packed five npm artifacts in {output}; nothing published")


def smoke(directory):
    by_name = artifacts_index(directory)
    for record in by_name.values():
        filename = record["filename"]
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


def registry_npm(command, args, scratch, env, *, timeout=180):
    return subprocess.run(
        ["npm", command, *args, "--registry", REGISTRY, "--json"],
        cwd=scratch, env=env, stdin=subprocess.DEVNULL,
        text=True, capture_output=True, timeout=timeout,
    )


def registry_failure(result):
    codes = set()
    descriptions = []
    for output in (result.stdout, result.stderr):
        if not isinstance(output, str):
            continue
        output = output[:JSON_LIMIT]
        try:
            error = json.loads(output).get("error")
        except (ValueError, AttributeError):
            error = None
        if isinstance(error, dict):
            code = error.get("code")
            if isinstance(code, str) and code in NPM_ERROR_CODES:
                codes.add(code)
            descriptions.extend(value for key in ("summary", "detail")
                                if isinstance(value := error.get(key), str))
        codes.update(code for code in re.findall(r"(?m)^npm (?:ERR!|error) code ([A-Z0-9_]+)\s*$", output)
                     if code in NPM_ERROR_CODES)
        descriptions.extend(re.findall(r"(?m)^npm (?:ERR!|error) (.*)$", output))
    details = "\n".join(descriptions).lower()
    categories = [label for label, terms in (
        ("2FA policy", ("two-factor", "two factor", "2fa", "one-time password")),
        ("package permissions", ("permission", "not authorized", "access denied", "insufficient scope")),
        ("email verification", ("verify your email", "email verification", "unverified email")),
        ("provenance", ("provenance", "sigstore", "fulcio", "rekor")),
        ("token expiry", ("token expired", "token has expired", "expired token", "revoked token")),
    ) if any(term in details for term in terms)]
    diagnostic = [f"exit {result.returncode}"]
    if codes:
        diagnostic.append("npm " + ", ".join(sorted(codes)))
    if categories:
        diagnostic.append("error categories: " + ", ".join(categories))
    return "; ".join(diagnostic)


def package_spec(record):
    return f"{record['name']}@{record['version']}"


def registry_integrity(record, scratch, env, *, timeout=180):
    spec = package_spec(record)
    result = registry_npm("view", [spec, "dist.integrity", "--prefer-online"], scratch, env,
                          timeout=timeout)
    try:
        output = json.loads(result.stdout)
    except ValueError:
        output = None
    if result.returncode:
        if isinstance(output, dict) and isinstance(output.get("error"), dict):
            if output["error"].get("code") == "E404":
                return None
        raise RuntimeError(f"npm registry lookup failed for {spec} ({registry_failure(result)})")
    if not isinstance(output, str) or not output:
        raise RuntimeError(f"npm registry returned no integrity for {spec}")
    if output != record["integrity"]:
        raise ValueError(f"npm registry integrity mismatch for {spec}")
    return output


def wait_for_registry(records, scratch, env):
    pending = {package_spec(record): record for record in records}
    deadline = time.monotonic() + REGISTRY_VISIBILITY_TIMEOUT
    while pending:
        for spec, record in list(pending.items()):
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise RuntimeError("npm public registry verification is still pending for "
                                   + ", ".join(pending)
                                   + "; publication may have completed, confirm visibility before retrying")
            if registry_integrity(record, scratch, env, timeout=min(20, remaining)) is not None:
                del pending[spec]
                print(f"Verified public npm integrity for {spec}", flush=True)
        if pending:
            remaining = deadline - time.monotonic()
            if remaining > 0:
                time.sleep(min(REGISTRY_POLL_INTERVAL, remaining))


def registry_check(source, directory):
    records = verify(source, directory)
    with tempfile.TemporaryDirectory(prefix="tapsift-npm-registry-check-") as temp:
        scratch = Path(temp)
        env = npm_environment(scratch, online=True)
        existing = sum(registry_integrity(record, scratch, env) is not None
                       for record in records.values())
    version = records["@adventures92/tapsift"]["version"]
    print(f"Checked public npm versions for v{version}: {existing} matched, {len(records) - existing} absent")


def publish(source, directory, confirm_tag):
    if os.environ.get("GITHUB_ACTIONS") != "true" or os.environ.get("GITHUB_EVENT_NAME") != "workflow_dispatch":
        raise ValueError("npm publication requires a manually dispatched GitHub Actions run")
    with tempfile.TemporaryDirectory(prefix="tapsift-npm-publish-") as temp:
        scratch = Path(temp)
        snapshots = scratch / "verified"
        snapshots.mkdir()
        records = verify(source, directory, snapshot=snapshots)
        release_tag = "v" + records["@adventures92/tapsift"]["version"]
        if confirm_tag != release_tag:
            raise ValueError(f"npm publication requires the exact confirmation tag {release_tag}")

        public_config = scratch / "public"
        publisher_config = scratch / "publisher"
        public_config.mkdir()
        publisher_config.mkdir()
        public_env = npm_environment(public_config, online=True)
        publisher_env = npm_environment(publisher_config, online=True, auth=True)
        ordered = [records["@adventures92/" + name] for name in (*PACKAGES[1:], PACKAGES[0])]
        already_published = {package_spec(record) for record in ordered
                             if registry_integrity(record, scratch, public_env) is not None}
        for batch in (ordered[:-1], ordered[-1:]):
            for record in batch:
                spec = package_spec(record)
                if spec in already_published:
                    print(f"Verified existing npm package {spec}")
                    continue
                archive = snapshots / record["filename"]
                args = [str(archive), "--ignore-scripts", "--access", "public", "--provenance"]
                result = registry_npm("publish", args, scratch, publisher_env)
                if result.returncode:
                    raise RuntimeError(f"npm publish failed for {spec} ({registry_failure(result)})")
                print(f"npm publish completed for {spec}; awaiting public integrity", flush=True)
            wait_for_registry(batch, scratch, public_env)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    prepare = commands.add_parser("pack")
    prepare.add_argument("source", type=Path)
    prepare.add_argument("output", type=Path)
    check = commands.add_parser("smoke")
    check.add_argument("directory", type=Path)
    compare = commands.add_parser("verify")
    compare.add_argument("source", type=Path)
    compare.add_argument("directory", type=Path)
    registry = commands.add_parser("registry-check", help="Check verified artifacts against existing public versions")
    registry.add_argument("source", type=Path)
    registry.add_argument("directory", type=Path)
    upload = commands.add_parser("publish")
    upload.add_argument("source", type=Path)
    upload.add_argument("directory", type=Path)
    upload.add_argument("--confirm-tag", required=True)
    args = parser.parse_args()
    try:
        if args.command == "pack":
            pack(args.source.resolve(), args.output.absolute())
        elif args.command == "smoke":
            smoke(args.directory.resolve())
        elif args.command == "verify":
            records = verify(args.source.absolute(), args.directory.absolute())
            print(f"Verified five npm artifacts for v{records['@adventures92/tapsift']['version']}")
        elif args.command == "registry-check":
            registry_check(args.source.absolute(), args.directory.absolute())
        else:
            publish(args.source.absolute(), args.directory.absolute(), args.confirm_tag)
    except (OSError, ValueError, KeyError, RuntimeError, EOFError, tarfile.TarError,
            subprocess.TimeoutExpired) as error:
        parser.exit(1, f"{error}\n")


if __name__ == "__main__":
    main()
