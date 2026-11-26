"""Offline release metadata, integrity and tap-PR safety regressions."""

import base64
import contextlib
import copy
import hashlib
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import release_handoff as handoff


TAG, REVISION, BASE, HEAD = "v1.2.3", "a" * 40, "b" * 40, "c" * 40
FORMULA = b'class Tapsift < Formula\n  version "1.2.3"\nend\n'


class MetadataTest(unittest.TestCase):
    def setUp(self):
        self.responses = {
            f"repos/{handoff.SOURCE}": {"full_name": handoff.SOURCE, "visibility": "public"},
            f"repos/{handoff.SOURCE}/actions/runs/123": {
                "path": ".github/workflows/release.yml", "event": "workflow_dispatch",
                "head_branch": "develop", "head_sha": REVISION, "status": "completed",
                "conclusion": "success", "repository": {"full_name": handoff.SOURCE}},
            f"repos/{handoff.SOURCE}/environments/release": {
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
