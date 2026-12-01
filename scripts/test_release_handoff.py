"""Offline release metadata, integrity and tap-PR safety regressions."""

import base64
import contextlib
import copy
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import release_handoff as handoff


TAG, REVISION, BASE, HEAD = "v1.2.3", "a" * 40, "b" * 40, "c" * 40
FORMULA = b'class Tapsift < Formula\n  version "1.2.3"\nend\n'


class CandidateTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="tapsift-release-candidate-")
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.env = dict(os.environ, GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="fixture@example.invalid",
                        GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="fixture@example.invalid")
        for key in list(self.env):
            if key.startswith("GIT_") and key not in {
                "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"
            }:
                self.env.pop(key)
        self.env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")
        self.git("init", "--quiet", "-b", "develop")
        self.git("commit", "--quiet", "--allow-empty", "-m", "candidate fixture")
        self.revision = self.git("rev-parse", "HEAD")
        self.git("tag", TAG)

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.root, env=self.env,
                                       text=True, stderr=subprocess.PIPE, timeout=10).strip()

    def resolve(self, tag=TAG, revision=None):
        with contextlib.chdir(self.root):
            return handoff.candidate(tag, revision or self.revision, handoff.SOURCE, "refs/heads/develop")

    def test_lightweight_and_annotated_tags_preserve_original_object(self):
        self.assertEqual(self.resolve(), {"revision": self.revision, "tag_object": self.revision})
        self.git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                 "tag", "-a", "v1.2.4", "-m", "annotated fixture")
        self.assertEqual(self.resolve("v1.2.4"), {
            "revision": self.revision, "tag_object": self.git("rev-parse", "refs/tags/v1.2.4")})

    def test_older_ancestor_tag_fails_before_any_github_request(self):
        self.git("commit", "--quiet", "--allow-empty", "-m", "advance develop fixture")
        with patch.object(handoff, "api") as api:
            with self.assertRaisesRegex(ValueError, "exact develop dispatch commit"):
                self.resolve(revision=self.git("rev-parse", "HEAD"))
            api.assert_not_called()

    def test_missing_tag_and_wrong_checkout_are_rejected(self):
        with self.assertRaisesRegex(ValueError, "resolve"):
            self.resolve("v9.9.9")
        with self.assertRaisesRegex(ValueError, "checked-out source"):
            self.resolve(revision=BASE)

    def test_wrong_repository_branch_and_invalid_inputs_do_not_run_git(self):
        with patch.object(handoff.subprocess, "run") as run:
            for tag, revision, repository, ref in (
                (TAG, self.revision, "other/tapsift", "refs/heads/develop"),
                (TAG, self.revision, handoff.SOURCE, "refs/heads/main"),
                ("v01.2.3", self.revision, handoff.SOURCE, "refs/heads/develop"),
                (TAG, "short", handoff.SOURCE, "refs/heads/develop"),
            ):
                with self.subTest(tag=tag, revision=revision, repository=repository, ref=ref):
                    with self.assertRaises(ValueError):
                        handoff.candidate(tag, revision, repository, ref)
            run.assert_not_called()

    def test_cli_writes_only_complete_validated_workflow_outputs(self):
        args = ["python3", str(Path(handoff.__file__).resolve()), "candidate", "--tag", TAG,
                "--dispatch-sha", self.revision, "--repository", handoff.SOURCE,
                "--ref", "refs/heads/develop"]
        result = subprocess.run(args, cwd=self.root, env=self.env, capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, f"revision={self.revision}\ntag_object={self.revision}\n")
        self.git("commit", "--quiet", "--allow-empty", "-m", "later dispatch fixture")
        args[args.index("--dispatch-sha") + 1] = self.git("rev-parse", "HEAD")
        result = subprocess.run(args, cwd=self.root, env=self.env, capture_output=True, text=True, timeout=10)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(result.stdout, "")


class MetadataTest(unittest.TestCase):
    def setUp(self):
        self.responses = {
            f"repos/{handoff.SOURCE}": {"full_name": handoff.SOURCE, "visibility": "public"},
            f"repos/{handoff.SOURCE}/actions/runs/123": {
                "path": ".github/workflows/release.yml", "event": "workflow_dispatch",
                "head_branch": "develop", "head_sha": REVISION, "status": "completed",
                "conclusion": "success", "repository": {"full_name": handoff.SOURCE}},
            f"repos/{handoff.SOURCE}/environments/release": {
                "can_admins_bypass": False,
                "protection_rules": [{"type": "required_reviewers", "reviewers": [{"id": 1}]}]},
            f"repos/{handoff.SOURCE}/actions/runs/123/artifacts?per_page=100": [
                {"artifacts": [{"name": name, "expired": False}
                               for name in ("release-assets", "npm-packages")]}],
        }

    def preflight(self):
        with patch.object(handoff, "api", side_effect=lambda path, **kwargs: self.responses[path]), contextlib.redirect_stdout(io.StringIO()):
            handoff.preflight(TAG, REVISION, "123")

    def test_exact_successful_preparation_and_protected_environment(self):
        self.preflight()

    def test_wrong_source_run_or_approval_fails_before_writes(self):
        run_path = f"repos/{handoff.SOURCE}/actions/runs/123"
        for key, value in (("head_sha", BASE), ("event", "push"), ("path", ".github/workflows/ci.yml"),
                           ("head_branch", "main"), ("conclusion", "failure"), ("status", "in_progress")):
            with self.subTest(key=key):
                original = self.responses[run_path][key]
                self.responses[run_path][key] = value
                with self.assertRaises(ValueError):
                    self.preflight()
                self.responses[run_path][key] = original
        self.responses[f"repos/{handoff.SOURCE}"]["visibility"] = "private"
        with self.assertRaisesRegex(ValueError, "public product"):
            self.preflight()

    def test_missing_reviewers_expired_or_duplicate_artifacts_fail(self):
        env = self.responses[f"repos/{handoff.SOURCE}/environments/release"]
        for rules in ([], [{"type": "required_reviewers", "reviewers": []}]):
            env["protection_rules"] = rules
            with self.assertRaisesRegex(ValueError, "required reviewers"):
                self.preflight()
        env["protection_rules"] = [{"type": "required_reviewers", "reviewers": [{"id": 1}]}]
        items = self.responses[f"repos/{handoff.SOURCE}/actions/runs/123/artifacts?per_page=100"][0]["artifacts"]
        items[0]["expired"] = True
        with self.assertRaisesRegex(ValueError, "unexpired"):
            self.preflight()
        items[0]["expired"] = False
        items.append(copy.deepcopy(items[0]))
        with self.assertRaisesRegex(ValueError, "unexpired"):
            self.preflight()

    def test_bad_inputs_do_not_query_github(self):
        with patch.object(handoff, "api") as api:
            for tag, revision, run in (("v01.2.3", REVISION, "123"), (TAG, "short", "123"), (TAG, REVISION, "123;cmd")):
                with self.assertRaises(ValueError):
                    handoff.preflight(tag, revision, run)
            api.assert_not_called()


class ApprovalTest(unittest.TestCase):
    def test_reviewer_rule_and_disabled_bypass_are_required(self):
        environment = {"protection_rules": [{"type": "required_reviewers", "reviewers": [{"id": 1}]}],
                       "can_admins_bypass": False}
        with patch.object(handoff, "api", return_value=environment) as api:
            self.assertEqual(handoff.approval()["administrator_bypass"], False)
            api.assert_called_once_with(f"repos/{handoff.SOURCE}/environments/release")

    def test_removed_reviewers_or_reenabled_or_unknown_bypass_fails(self):
        configured = {"protection_rules": [{"type": "required_reviewers", "reviewers": [{"id": 1}]}],
                      "can_admins_bypass": False}
        for change in ({"protection_rules": []}, {"can_admins_bypass": True}, {"can_admins_bypass": None}):
            with self.subTest(change=change), patch.object(handoff, "api", return_value=configured | change):
                with self.assertRaises(ValueError):
                    handoff.approval()


class TapAccessTest(unittest.TestCase):
    def setUp(self):
        self.responses = {
            f"repos/{handoff.TAP}": {"full_name": handoff.TAP, "permissions": {"push": True},
                                     "default_branch": "main"},
            f"repos/{handoff.TAP}/git/ref/heads/main": {"object": {"sha": BASE}},
            f"repos/{handoff.TAP}/pulls?state=open&per_page=1": [],
        }

    def check(self):
        with patch.object(handoff, "api", side_effect=lambda path: self.responses[path]) as api:
            result = handoff.tap_access()
            self.assertEqual(len(api.call_args_list), 3)
            self.assertTrue(all(not call.kwargs for call in api.call_args_list))
            return result

    def test_authenticated_reads_do_not_claim_write_scope_verification(self):
        result = self.check()
        self.assertEqual(result["repository"], handoff.TAP)
        self.assertIn("no write was attempted", result["token_write_permissions"])

    def test_wrong_account_capability_or_repository_is_rejected(self):
        repo = self.responses[f"repos/{handoff.TAP}"]
        for key, value in (("full_name", "other/tap"), ("permissions", {"push": False}),
                           ("permissions", {}), ("default_branch", "")):
            with self.subTest(key=key, value=value):
                original = repo[key]
                repo[key] = value
                with patch.object(handoff, "api", side_effect=lambda path: self.responses[path]):
                    with self.assertRaises(ValueError):
                        handoff.tap_access()
                repo[key] = original

    def test_missing_branch_or_unreadable_pull_request_metadata_is_rejected(self):
        self.responses[f"repos/{handoff.TAP}/git/ref/heads/main"] = {"object": {"sha": "invalid"}}
        with patch.object(handoff, "api", side_effect=lambda path: self.responses[path]):
            with self.assertRaises(ValueError):
                handoff.tap_access()
        self.responses[f"repos/{handoff.TAP}/git/ref/heads/main"] = {"object": {"sha": BASE}}
        self.responses[f"repos/{handoff.TAP}/pulls?state=open&per_page=1"] = {}
        with patch.object(handoff, "api", side_effect=lambda path: self.responses[path]):
            with self.assertRaises(ValueError):
                handoff.tap_access()


class AssetsTest(unittest.TestCase):
    def test_server_digest_and_tag_readback(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / "Formula").mkdir()
            files = {"tapsift.rb": root / "Formula/tapsift.rb",
                     "tapsift_1.2.3_checksums.txt": root / "tapsift_1.2.3_checksums.txt"}
            for target in ("darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"):
                name = f"tapsift_1.2.3_{target}.tar.gz"
                files[name] = root / name
            assets = []
            for name, file in files.items():
                file.write_bytes(name.encode())
                assets.append({"name": name, "size": len(name), "state": "uploaded",
                               "digest": "sha256:" + hashlib.sha256(name.encode()).hexdigest()})
            release = {"tag_name": TAG, "prerelease": False, "draft": False, "assets": assets}
            def api(path, **kwargs):
                if "/git/ref/" in path:
                    return {"object": {"sha": REVISION}}
                if "?per_page" in path:
                    return [[{"tag_name": TAG, "id": 7}]]
                return release
            with patch.object(handoff, "api", side_effect=api), contextlib.redirect_stdout(io.StringIO()):
                handoff.assets_check(TAG, root, REVISION, True)
                for index in range(6):
                    old = assets[index]["digest"]
                    assets[index]["digest"] = "sha256:" + "0" * 64
                    with self.assertRaisesRegex(ValueError, "digest/size/state"):
                        handoff.assets_check(TAG, root, REVISION, True)
                    assets[index]["digest"] = old
                release["draft"] = True
                with self.assertRaisesRegex(ValueError, "regular release state"):
                    handoff.assets_check(TAG, root, REVISION, True)
                release["draft"] = False
                with self.assertRaisesRegex(ValueError, "tag object changed"):
                    handoff.assets_check(TAG, root, BASE, True)
                assets.append(copy.deepcopy(assets[0]))
                with self.assertRaisesRegex(ValueError, "inventory"):
                    handoff.assets_check(TAG, root, REVISION)


class TapAPI:
    def __init__(self):
        self.branch = None
        self.payload = None
        self.base_payload = None
        self.put_fail = False
        self.writes = []
        self.pr = None
        self.files = [{"filename": "Formula/tapsift.rb", "status": "added"}]

    def __call__(self, path, method="GET", data=None, **kwargs):
        prefix = f"repos/{handoff.TAP}"
        if method != "GET":
            self.writes.append((method, path))
        if path == prefix:
            return {"full_name": handoff.TAP, "permissions": {"push": True}, "default_branch": "main"}
        if path == prefix + "/git/ref/heads/main":
            return {"object": {"sha": BASE}}
        if path.startswith(prefix + "/git/ref/heads/release"):
            if self.branch is None:
                raise handoff.APIError("not found", 404)
            return {"object": {"sha": self.branch}}
        if path == prefix + "/git/refs":
            self.branch = data["sha"]
            return {}
        if path.startswith(prefix + "/contents/"):
            if method == "PUT":
                if self.put_fail:
                    self.put_fail = False
                    raise handoff.APIError("interrupted write", 500)
                self.payload = base64.b64decode(data["content"])
                self.branch = HEAD
                return {}
            payload = self.base_payload if path.endswith(BASE) or self.branch == BASE else self.payload
            if payload is None:
                raise handoff.APIError("not found", 404)
            return {"type": "file", "encoding": "base64", "content": base64.b64encode(payload).decode(), "sha": "blob"}
        if "/compare/" in path:
            return {"ahead_by": 1, "behind_by": 0, "files": self.files}
        if "/pulls?" in path:
            return [self.pr] if self.pr else []
        if path == prefix + "/pulls":
            self.pr = {"html_url": "https://github.com/adventures92/homebrew-tap/pull/1", "state": "open",
                       "head": {"sha": HEAD, "ref": f"release/tapsift-{TAG}", "repo": {"full_name": handoff.TAP}},
                       "base": {"ref": "main", "sha": BASE}}
            return self.pr
        raise AssertionError((path, method))


class TapTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.formula = Path(self.temp.name) / "tapsift.rb"
        self.formula.write_bytes(FORMULA)
        self.api = TapAPI()

    def run_pr(self):
        with patch.object(handoff, "api", side_effect=self.api), contextlib.redirect_stdout(io.StringIO()):
            handoff.tap_pr(TAG, REVISION, self.formula)

    def test_create_reuse_and_already_merged_do_not_duplicate_writes(self):
        self.run_pr()
        writes = list(self.api.writes)
        self.run_pr()
        self.assertEqual(self.api.writes, writes)
        self.api.base_payload = FORMULA
        self.run_pr()
        self.assertEqual(self.api.writes, writes)

    def test_resume_branch_created_before_interrupted_formula_update(self):
        self.api.put_fail = True
        with self.assertRaises(handoff.APIError):
            self.run_pr()
        self.assertEqual(self.api.branch, BASE)
        self.run_pr()
        self.assertEqual(self.api.payload, FORMULA)
        self.assertEqual(sum(path.endswith("/git/refs") for _, path in self.api.writes), 1)

    def test_divergent_or_unrelated_changes_never_create_a_pr(self):
        self.api.branch, self.api.payload = HEAD, b"unrelated formula"
        with self.assertRaisesRegex(ValueError, "existing release branch differs"):
            self.run_pr()
        self.assertEqual(self.api.writes, [])
        self.api.payload = FORMULA
        self.api.files.append({"filename": "unrelated.rb", "status": "added"})
        with self.assertRaisesRegex(ValueError, "unrelated changes"):
            self.run_pr()
        self.assertEqual(self.api.writes, [])

    def test_closed_pr_and_downgrade_require_inspection(self):
        self.run_pr()
        self.api.pr["state"] = "closed"
        with self.assertRaisesRegex(ValueError, "PR state"):
            self.run_pr()
        self.api.base_payload = FORMULA.replace(b"1.2.3", b"1.2.4")
        with self.assertRaisesRegex(ValueError, "same/newer"):
            self.run_pr()


if __name__ == "__main__":
    unittest.main()
