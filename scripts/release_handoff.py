#!/usr/bin/env python3
"""Validate release provenance or prepare a reviewed Homebrew PR; never merge it."""

import argparse
import base64
import hashlib
import json
import re
import subprocess
from pathlib import Path
from urllib.parse import quote

SOURCE = "adventures92/tapsift"
TAP = "adventures92/homebrew-tap"
TAG = re.compile(r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\Z")
SHA = re.compile(r"[a-f0-9]{40}\Z")


class APIError(RuntimeError):
    def __init__(self, message, status=None):
        super().__init__(message)
        self.status = status


def api(path, method="GET", data=None, paginate=False):
    args = ["gh", "api", "--hostname", "github.com", "--method", method, path]
    if data is not None:
        args += ["--input", "-"]
    if paginate:
        args += ["--paginate", "--slurp"]
    result = subprocess.run(args, input=json.dumps(data) if data is not None else None,
                            capture_output=True, text=True, timeout=30)
    if result.returncode:
        match = re.search(r"HTTP\s+(\d{3})", result.stderr)
        status = int(match[1]) if match else None
        raise APIError(f"GitHub {method} {path} failed" + (f" (HTTP {status})" if status else ""), status)
    return json.loads(result.stdout) if result.stdout.strip() else {}


def optional(path):
    try:
        return api(path)
    except APIError as error:
        if error.status == 404:
            return None
        raise


def validate(tag, revision):
    if not TAG.fullmatch(tag) or not SHA.fullmatch(revision):
        raise ValueError("expected a stable vMAJOR.MINOR.PATCH tag and full commit SHA")


def preflight(tag, revision, run_id):
    validate(tag, revision)
    if not re.fullmatch(r"[1-9][0-9]{0,19}", run_id):
        raise ValueError("expected a preparation workflow run ID")
    repo = api(f"repos/{SOURCE}")
    if repo.get("full_name") != SOURCE or repo.get("visibility") != "public":
        raise ValueError("publication requires the approved public product repository")
    run = api(f"repos/{SOURCE}/actions/runs/{run_id}")
    if (run.get("path") != ".github/workflows/release.yml"
            or run.get("event") != "workflow_dispatch" or run.get("head_branch") != "develop"
            or run.get("head_sha") != revision or run.get("status") != "completed"
            or run.get("conclusion") != "success"
            or run.get("repository", {}).get("full_name") != SOURCE):
        raise ValueError("preparation must be a successful release.yml dispatch on the exact candidate commit")
    environment = api(f"repos/{SOURCE}/environments/release")
    if not any(rule.get("type") == "required_reviewers" and rule.get("reviewers")
               for rule in environment.get("protection_rules", [])):
        raise ValueError("configure the release environment with required reviewers before publication")
    pages = api(f"repos/{SOURCE}/actions/runs/{run_id}/artifacts?per_page=100", paginate=True)
    artifacts = [item for page in pages for item in page.get("artifacts", [])]
    for name in ("release-assets", "npm-packages"):
        selected = [item for item in artifacts if item.get("name") == name]
        if len(selected) != 1 or selected[0].get("expired") is not False:
            raise ValueError(f"expected one unexpired {name} artifact from the preparation run")
    print(json.dumps({"revision": revision, "run_id": run_id, "tag": tag}))


def contents(branch):
    result = optional(f"repos/{TAP}/contents/Formula/tapsift.rb?ref={quote(branch, safe='')}")
    if result is None:
        return None
    if result.get("type") != "file" or result.get("encoding") != "base64":
        raise ValueError("unexpected Homebrew formula contents response")
    result["bytes"] = base64.b64decode(result["content"])
    return result


def assets_check(tag, expected, tag_object, published=False):
    if not TAG.fullmatch(tag) or not SHA.fullmatch(tag_object):
        raise ValueError("expected a stable tag and original tag object SHA")
    current = api(f"repos/{SOURCE}/git/ref/tags/{tag}")
    if current.get("object", {}).get("sha") != tag_object:
        raise ValueError("release tag object changed after approval")
    pages = api(f"repos/{SOURCE}/releases?per_page=100", paginate=True)
    matches = [release for page in pages for release in page if release.get("tag_name") == tag]
    if len(matches) != 1:
        raise ValueError("expected exactly one accessible draft/published release for the selected tag")
    release = api(f"repos/{SOURCE}/releases/{matches[0]['id']}")
    if (release.get("tag_name") != tag or release.get("prerelease") is not False
            or (published and release.get("draft") is not False)):
        raise ValueError("expected the selected regular release state")
    names = {f"tapsift_{tag[1:]}_checksums.txt": expected / f"tapsift_{tag[1:]}_checksums.txt",
             "tapsift.rb": expected / "Formula" / "tapsift.rb"}
    for target in ("darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"):
        name = f"tapsift_{tag[1:]}_{target}.tar.gz"
        names[name] = expected / name
    assets = release.get("assets", [])
    if len(assets) != 6 or {item.get("name") for item in assets} != set(names):
        raise ValueError("release asset inventory differs from the reviewed six files")
    for item in assets:
        file = names[item["name"]]
        if file.is_symlink() or not file.is_file():
            raise ValueError("reviewed assets must be regular files")
        with file.open("rb") as source:
            digest = "sha256:" + hashlib.file_digest(source, "sha256").hexdigest()
        if item.get("state") != "uploaded" or item.get("size") != file.stat().st_size or item.get("digest") != digest:
            raise ValueError(f"server digest/size/state mismatch: {item['name']}")
    print(json.dumps({"tag": tag, "assets": "verified", "published": release.get("draft") is False}))


def tap_pr(tag, revision, formula):
    validate(tag, revision)
    if formula.is_symlink() or not formula.is_file() or formula.stat().st_size > 1 << 20:
        raise ValueError("expected a bounded regular reviewed formula")
    payload = formula.read_bytes()
    if not payload.startswith(b"class Tapsift < Formula\n") or f'  version "{tag[1:]}"\n'.encode() not in payload:
        raise ValueError("reviewed formula version does not match the selected tag")
    repo = api(f"repos/{TAP}")
    if repo.get("full_name") != TAP or not repo.get("permissions", {}).get("push"):
        raise ValueError("tap credential must have write access to adventures92/homebrew-tap")
    base = repo["default_branch"]
    base_ref = api(f"repos/{TAP}/git/ref/heads/{quote(base, safe='')}")
    base_sha = base_ref["object"]["sha"]
    current = contents(base_sha)
    if current and current["bytes"] == payload:
        print(json.dumps({"state": "already-current", "repository": TAP}))
        return
    if current:
        version = re.search(rb'^  version "([0-9]+\.[0-9]+\.[0-9]+)"$', current["bytes"], re.MULTILINE)
        if not version or tuple(map(int, version[1].decode().split('.'))) >= tuple(map(int, tag[1:].split('.'))):
            raise ValueError("tap has the same/newer version or an unrecognized formula; inspect it without overwriting")
    branch = f"release/tapsift-{tag}"
    ref_path = f"repos/{TAP}/git/ref/heads/{quote(branch, safe='')}"
    existing = optional(ref_path)
    if existing is None:
        api(f"repos/{TAP}/git/refs", "POST",
            {"ref": "refs/heads/" + branch, "sha": base_sha})
    if existing is None or existing["object"]["sha"] == base_sha:
        body = {"message": f"Publish TapSift {tag} from verified release assets",
                "branch": branch, "content": base64.b64encode(payload).decode()}
        if current:
            body["sha"] = current["sha"]
        api(f"repos/{TAP}/contents/Formula/tapsift.rb", "PUT", body)
    else:
        previous = contents(branch)
        if previous is None or previous["bytes"] != payload:
            raise ValueError("existing release branch differs; inspect it without overwriting")
    head_sha = api(ref_path)["object"]["sha"]
    readback = contents(head_sha)
    if readback is None or readback["bytes"] != payload:
        raise ValueError("Homebrew branch formula readback differs from reviewed bytes")
    comparison = api(f"repos/{TAP}/compare/{base_sha}...{head_sha}")
    files = comparison.get("files", [])
    if (comparison.get("ahead_by") != 1 or comparison.get("behind_by") != 0 or len(files) != 1
            or files[0].get("filename") != "Formula/tapsift.rb"
            or files[0].get("status") not in ("added", "modified")):
        raise ValueError("release branch contains unrelated changes or differs from the current base")
    pulls = api(f"repos/{TAP}/pulls?state=all&head={quote('adventures92:'+branch, safe='')}&base={quote(base, safe='')}")
    if len(pulls) > 1:
        raise ValueError("multiple release PRs require inspection")
    result = pulls[0] if pulls else api(f"repos/{TAP}/pulls", "POST", {
        "title": f"Publish TapSift {tag}", "head": branch, "base": base,
        "body": f"Install TapSift {tag} using the reviewed release archives.\n\n"
                f"Product commit: `{revision}`. Formula bytes were verified against the release draft.\n\n"
                "After review and merge, run the product's Verify distribution workflow. "
                "This PR has not been merged by automation."})
    if (result.get("state") != "open" or result.get("head", {}).get("sha") != head_sha
            or result.get("head", {}).get("ref") != branch or result.get("base", {}).get("ref") != base
            or result.get("base", {}).get("sha") != base_sha
            or result.get("head", {}).get("repo", {}).get("full_name") != TAP):
        raise ValueError("existing/created release PR state or revisions differ; inspect before proceeding")
    print(json.dumps({"state": "pull-request", "url": result["html_url"]}))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    for name in ("preflight", "tap-pr"):
        command = commands.add_parser(name)
        command.add_argument("--tag", required=True)
        command.add_argument("--revision", required=True)
    commands.choices["preflight"].add_argument("--run-id", required=True)
    commands.choices["tap-pr"].add_argument("--formula", type=Path, required=True)
    assets = commands.add_parser("assets-check")
    assets.add_argument("--tag", required=True)
    assets.add_argument("--expected", type=Path, required=True)
    assets.add_argument("--tag-object", required=True)
    assets.add_argument("--published", action="store_true")
    args = parser.parse_args()
    try:
        if args.command == "preflight":
            preflight(args.tag, args.revision, args.run_id)
        elif args.command == "tap-pr":
            tap_pr(args.tag, args.revision, args.formula)
        else:
            assets_check(args.tag, args.expected, args.tag_object, args.published)
    except (OSError, ValueError, KeyError, TypeError, APIError, subprocess.TimeoutExpired) as error:
        parser.exit(1, f"{error}\n")


if __name__ == "__main__":
    main()
