import base64
import contextlib
import gzip
import hashlib
import io
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest import mock

import npm_release


class NpmReleaseTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.source = self.root / "source"
        self.artifacts = self.root / "artifacts"
        self.artifacts.mkdir()
        self.records = {}
        self.files = {}
        for package in npm_release.PACKAGES:
            name = "@adventures92/" + package
            files = {
                "package.json": (json.dumps({"name": name, "version": "1.2.3"}).encode(), 0o644),
                "LICENSE": (b"TapSift license\n", 0o644),
                "README.md": (b"TapSift readme\n", 0o644),
            }
            if package == "tapsift":
                files["bin/tapsift.cjs"] = (b"#!/usr/bin/env node\n", 0o755)
            else:
                files["bin/tapsift"] = (f"fixture for {package}\n".encode(), 0o755)
                files["licenses/THIRD_PARTY_NOTICES.txt"] = (b"Dependency notices\n", 0o644)
            self.files[package] = files
            for path, (payload, mode) in files.items():
                file = self.source / package / path
                file.parent.mkdir(parents=True, exist_ok=True)
                file.write_bytes(payload)
                file.chmod(mode)
            self.records[package] = {
                "name": name, "version": "1.2.3", "filename": f"adventures92-{package}-1.2.3.tgz",
            }
            self.write_package(package)

    def write_index(self):
        (self.artifacts / "packages.json").write_text(json.dumps(list(self.records.values())))

    def write_package(self, package, changed=None, extra=(), trailer=b""):
        files = dict(self.files[package])
        files.update(changed or {})
        archive_bytes = io.BytesIO()
        with tarfile.open(fileobj=archive_bytes, mode="w:") as archive:
            for name, (payload, mode) in files.items():
                info = tarfile.TarInfo("package/" + name)
                info.size = len(payload)
                info.mode = mode
                archive.addfile(info, io.BytesIO(payload))
            for info, payload in extra:
                archive.addfile(info, io.BytesIO(payload))
        compressed = gzip.compress(archive_bytes.getvalue() + trailer, mtime=0)
        record = self.records[package]
        (self.artifacts / record["filename"]).write_bytes(compressed)
        record["sha256"] = hashlib.sha256(compressed).hexdigest()
        record["integrity"] = "sha512-" + base64.b64encode(hashlib.sha512(compressed).digest()).decode()
        self.write_index()

    def test_exact_package_matrix_verifies(self):
        records = npm_release.verify(self.source, self.artifacts)
        self.assertEqual(set(records), {record["name"] for record in self.records.values()})

    def test_rejects_extra_files_and_duplicate_identities(self):
        extra = self.artifacts / "extra.tgz"
        extra.touch()
        with self.assertRaisesRegex(ValueError, "inventory"):
            npm_release.verify(self.source, self.artifacts)
        extra.unlink()
        self.records["tapsift-linux-arm64"] = self.records["tapsift-linux-x64"]
        self.write_index()
        with self.assertRaisesRegex(ValueError, "duplicate"):
            npm_release.verify(self.source, self.artifacts)

    def test_rejects_bad_artifact_checksums(self):
        record = self.records["tapsift"]
        record["integrity"] = "sha512-invalid"
        self.write_index()
        with self.assertRaisesRegex(ValueError, "checksum or integrity mismatch"):
            npm_release.verify(self.source, self.artifacts)
        self.write_package("tapsift")
        with (self.artifacts / record["filename"]).open("ab") as stream:
            stream.write(b"bad")
        with self.assertRaisesRegex(ValueError, "checksum or integrity mismatch"):
            npm_release.verify(self.source, self.artifacts)

    def test_recomputed_index_does_not_hide_changed_payload(self):
        for package, relative in (("tapsift", "package.json"),
                                  ("tapsift-linux-arm64", "bin/tapsift"),
                                  ("tapsift-darwin-arm64", "LICENSE"),
                                  ("tapsift-darwin-x64", "licenses/THIRD_PARTY_NOTICES.txt")):
            with self.subTest(package=package, path=relative):
                _, mode = self.files[package][relative]
                self.write_package(package, {relative: (b"altered", mode)})
                with self.assertRaisesRegex(ValueError, "payload differs"):
                    npm_release.verify(self.source, self.artifacts)
                self.write_package(package)

    def test_matching_altered_manifest_with_wrong_release_identity_fails(self):
        relative = "package.json"
        data = b'{"name":"@adventures92/tapsift","version":"9.9.9"}'
        (self.source / "tapsift" / relative).write_bytes(data)
        self.write_package("tapsift", {relative: (data, 0o644)})
        with self.assertRaisesRegex(ValueError, "unexpected npm source package identity"):
            npm_release.verify(self.source, self.artifacts)

    def test_rejects_links_duplicate_paths_traversal_and_extended_headers(self):
        for member in ("link", "hardlink", "duplicate", "traversal", "pax"):
            with self.subTest(member=member):
                info = tarfile.TarInfo("package/LICENSE" if member == "duplicate" else "package/bad")
                if member in ("link", "hardlink"):
                    info.type = tarfile.SYMTYPE if member == "link" else tarfile.LNKTYPE
                    info.linkname = "package/LICENSE"
                elif member == "traversal":
                    info.name = "package/bin/../README.md"
                elif member == "pax":
                    info.pax_headers = {"path": "package/README.md"}
                self.write_package("tapsift", extra=((info, b""),))
                with self.assertRaisesRegex(ValueError, "unexpected npm tar entry"):
                    npm_release.verify(self.source, self.artifacts)

    def test_rejects_trailing_archive_payload(self):
        self.write_package("tapsift", trailer=b"appended content")
        with self.assertRaisesRegex(ValueError, "invalid padding"):
            npm_release.verify(self.source, self.artifacts)

    def test_rejects_wrong_mode_and_oversized_archive(self):
        self.write_package("tapsift", {"bin/tapsift.cjs": (b"#!/usr/bin/env node\n", 0o644)})
        with self.assertRaisesRegex(ValueError, "entry mode or size"):
            npm_release.verify(self.source, self.artifacts)
        self.write_package("tapsift")
        with mock.patch.object(npm_release, "TAR_LIMIT", 1024):
            with self.assertRaisesRegex(ValueError, "unpacked npm tarball exceeds size limit"):
                npm_release.verify(self.source, self.artifacts)

    def test_rejects_symlinks_in_source_and_artifact_directories(self):
        for path in (self.source / "tapsift" / "LICENSE",
                     self.artifacts / self.records["tapsift"]["filename"]):
            with self.subTest(path=path):
                original = self.root / "original"
                path.rename(original)
                path.symlink_to(original)
                with self.assertRaises(OSError):
                    npm_release.verify(self.source, self.artifacts)
                path.unlink()
                original.rename(path)

    def test_registry_check_cli_allows_missing_versions_and_reads_anonymously(self):
        expected = {npm_release.package_spec(record) for record in self.records.values()}
        checked = set()

        def npm(args, **options):
            self.assertEqual(args[:2], ["npm", "view"])
            self.assertEqual(args[3:], ["dist.integrity", "--prefer-online",
                                        "--registry", "https://registry.npmjs.org", "--json"])
            for key in (*npm_release.PUBLISH_AUTH, "NPM_TOKEN", "NPM_CONFIG_REGISTRY"):
                self.assertNotIn(key, options["env"])
            self.assertNotEqual(options["env"]["NPM_CONFIG_USERCONFIG"], "/private/npmrc")
            self.assertFalse(Path(options["env"]["NPM_CONFIG_USERCONFIG"]).exists())
            checked.add(args[2])
            if args[2] == "@adventures92/tapsift@1.2.3":
                data = json.dumps(self.records["tapsift"]["integrity"])
                return subprocess.CompletedProcess(args, 0, data, "")
            return subprocess.CompletedProcess(args, 1, '{"error":{"code":"E404"}}', "")

        environment = {key: "synthetic" for key in npm_release.PUBLISH_AUTH}
        environment.update(NPM_TOKEN="unused", NPM_CONFIG_USERCONFIG="/private/npmrc",
                           NPM_CONFIG_REGISTRY="https://invalid.example/")
        command = ["npm_release.py", "registry-check", str(self.source), str(self.artifacts)]
        with (mock.patch.dict(npm_release.os.environ, environment, clear=True),
              mock.patch.object(npm_release.subprocess, "run", side_effect=npm) as run,
              mock.patch.object(sys, "argv", command),
              contextlib.redirect_stdout(io.StringIO()) as output):
            npm_release.main()
        self.assertEqual(checked, expected)
        self.assertEqual(run.call_count, 5)
        self.assertIn("1 matched, 4 absent", output.getvalue())

    def test_registry_check_rejects_conflicts_and_unverified_local_packages(self):
        result = subprocess.CompletedProcess([], 0, '"sha512-conflicting"', "")
        with mock.patch.object(npm_release.subprocess, "run", return_value=result) as npm:
            with self.assertRaisesRegex(ValueError, "registry integrity mismatch"):
                npm_release.registry_check(self.source, self.artifacts)
            npm.assert_called_once()
            npm.reset_mock()
            self.write_package("tapsift-linux-arm64", {"bin/tapsift": (b"wrong payload", 0o755)})
            with self.assertRaisesRegex(ValueError, "payload differs"):
                npm_release.registry_check(self.source, self.artifacts)
            npm.assert_not_called()

    def test_publish_orders_artifacts_and_retries_readback_idempotently(self):
        environment = {
            "GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "workflow_dispatch",
            "NODE_AUTH_TOKEN": "synthetic-publish-token", "NPM_TOKEN": "unused-token",
            "ACTIONS_ID_TOKEN_REQUEST_TOKEN": "synthetic-oidc-request",
            "ACTIONS_ID_TOKEN_REQUEST_URL": "https://invalid.example/",
            "GH_TOKEN": "unused-github-token",
            "NPM_CONFIG_REGISTRY": "https://invalid.example/",
        }
        ordered = [*npm_release.PACKAGES[1:], npm_release.PACKAGES[0]]
        by_filename = {record["filename"]: record for record in self.records.values()}
        original = {filename: (self.artifacts / filename).read_bytes() for filename in by_filename}
        expected = {npm_release.package_spec(record): record["integrity"]
                    for record in self.records.values()}
        first = "@adventures92/" + ordered[0] + "@1.2.3"
        registry = {first: expected[first]}
        delayed = set()
        observed = set()
        calls = []
        published = []

        def npm(args, **options):
            self.assertEqual(args[-3:], ["--registry", "https://registry.npmjs.org", "--json"])
            self.assertEqual(options["stdin"], subprocess.DEVNULL)
            for key in ("GH_TOKEN", "NPM_TOKEN", "NPM_CONFIG_REGISTRY"):
                self.assertNotIn(key, options["env"])
            config = Path(options["env"]["NPM_CONFIG_USERCONFIG"])
            calls.append(args[1])
            if args[1] == "view":
                for key in npm_release.PUBLISH_AUTH:
                    self.assertNotIn(key, options["env"])
                self.assertFalse(config.exists())
                spec = args[2]
                self.assertEqual(args[3:5], ["dist.integrity", "--prefer-online"])
                if spec in delayed:
                    delayed.remove(spec)
                elif spec in registry:
                    observed.add(spec)
                    return subprocess.CompletedProcess(args, 0, json.dumps(registry[spec]), "")
                return subprocess.CompletedProcess(args, 1, '{"error":{"code":"E404"}}', "")

            self.assertEqual(args[1], "publish")
            self.assertEqual(options["env"]["NODE_AUTH_TOKEN"], "synthetic-publish-token")
            self.assertEqual(options["env"]["ACTIONS_ID_TOKEN_REQUEST_TOKEN"], "synthetic-oidc-request")
            self.assertEqual(config.read_text(), "//registry.npmjs.org/:_authToken=${NODE_AUTH_TOKEN}\n")
            file = Path(args[2])
            self.assertEqual(file.parent, options["cwd"] / "verified")
            self.assertEqual(args[3:7], ["--ignore-scripts", "--access", "public", "--provenance"])
            self.assertEqual(file.read_bytes(), original[file.name])
            record = by_filename[file.name]
            spec = npm_release.package_spec(record)
            if record["name"] == "@adventures92/tapsift":
                self.assertTrue({"@adventures92/" + name + "@1.2.3"
                                 for name in npm_release.PACKAGES[1:]} <= observed)
            published.append(spec)
            registry[spec] = record["integrity"]
            delayed.add(spec)
            return subprocess.CompletedProcess(args, 0, "", "")

        with (mock.patch.dict(npm_release.os.environ, environment, clear=True),
              mock.patch.object(npm_release.subprocess, "run", side_effect=npm),
              mock.patch.object(npm_release.time, "sleep") as sleep,
              contextlib.redirect_stdout(io.StringIO())):
            npm_release.publish(self.source, self.artifacts, "v1.2.3")
            self.assertEqual(calls[:5], ["view"] * 5)
            self.assertEqual(published, ["@adventures92/" + name + "@1.2.3" for name in ordered[1:]])
            self.assertEqual(sleep.call_count, 2)
            npm_release.publish(self.source, self.artifacts, "v1.2.3")
            self.assertEqual(len(published), 4)
            self.assertEqual(registry, expected)

    def test_publish_rejects_unverified_payload_and_wrong_confirmation_before_registry(self):
        environment = {"GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "workflow_dispatch"}
        with (mock.patch.dict(npm_release.os.environ, environment, clear=True),
              mock.patch.object(npm_release.subprocess, "run") as npm):
            with self.assertRaisesRegex(ValueError, "exact confirmation tag v1.2.3"):
                npm_release.publish(self.source, self.artifacts, "1.2.3")
            self.write_package("tapsift", {"bin/tapsift.cjs": (b"wrong payload", 0o755)})
            with self.assertRaisesRegex(ValueError, "payload differs"):
                npm_release.publish(self.source, self.artifacts, "v1.2.3")
            npm.assert_not_called()

    def test_publish_preflight_rejects_conflicting_wrapper_before_any_writes(self):
        def npm(args, **_):
            self.assertEqual(args[1], "view")
            if args[2] == "@adventures92/tapsift@1.2.3":
                return subprocess.CompletedProcess(args, 0, '"sha512-different"', "")
            return subprocess.CompletedProcess(args, 1, '{"error":{"code":"E404"}}', "")

        environment = {"GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "workflow_dispatch"}
        with (mock.patch.dict(npm_release.os.environ, environment, clear=True),
              mock.patch.object(npm_release.subprocess, "run", side_effect=npm) as run):
            with self.assertRaisesRegex(ValueError, "registry integrity mismatch"):
                npm_release.publish(self.source, self.artifacts, "v1.2.3")
            self.assertEqual(run.call_count, 5)

    def test_private_version_cannot_count_as_publicly_verified(self):
        private = self.records["tapsift-darwin-x64"]
        spec = npm_release.package_spec(private)
        writes = []

        def npm(args, **options):
            if args[1] == "view":
                if args[2] == spec and options["env"].get("NODE_AUTH_TOKEN"):
                    return subprocess.CompletedProcess(args, 0, json.dumps(private["integrity"]), "")
                return subprocess.CompletedProcess(args, 1, '{"error":{"code":"E404"}}', "")
            writes.append(Path(args[2]).name)
            return subprocess.CompletedProcess(args, 1, "", "Version already exists")

        environment = {"GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "workflow_dispatch",
                       "NODE_AUTH_TOKEN": "synthetic-publish-token"}
        with (mock.patch.dict(npm_release.os.environ, environment, clear=True),
              mock.patch.object(npm_release.subprocess, "run", side_effect=npm)):
            with self.assertRaisesRegex(RuntimeError, "npm publish failed for " + spec):
                npm_release.publish(self.source, self.artifacts, "v1.2.3")
        self.assertEqual(writes, [private["filename"]])

    def test_publish_readback_is_bounded(self):
        clock = [0.0]
        writes = []

        def advance(seconds):
            clock[0] += seconds

        def npm(args, **_):
            if args[1] == "view":
                return subprocess.CompletedProcess(args, 1, '{"error":{"code":"E404"}}', "")
            writes.append(Path(args[2]).name)
            return subprocess.CompletedProcess(args, 0, "", "")

        environment = {"GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "workflow_dispatch"}
        with (mock.patch.dict(npm_release.os.environ, environment, clear=True),
              mock.patch.object(npm_release.subprocess, "run", side_effect=npm) as run,
              mock.patch.object(npm_release, "REGISTRY_VISIBILITY_TIMEOUT", 10),
              mock.patch.object(npm_release.time, "monotonic", side_effect=lambda: clock[0]),
              mock.patch.object(npm_release.time, "sleep", side_effect=advance) as sleep,
              contextlib.redirect_stdout(io.StringIO())):
            with self.assertRaisesRegex(RuntimeError, "verification is still pending"):
                npm_release.publish(self.source, self.artifacts, "v1.2.3")
            self.assertEqual(writes, [self.records[name]["filename"] for name in npm_release.PACKAGES[1:]])
            # Five preflight lookups, four native writes, and two public checks per native package.
            self.assertEqual(run.call_count, 17)
            self.assertEqual(sleep.call_count, 2)
            self.assertEqual(clock[0], 10)

    def test_public_readback_caps_requests_at_remaining_deadline(self):
        clock = [0.0]
        record = self.records["tapsift"]

        def advance(seconds):
            clock[0] += seconds

        with (mock.patch.object(npm_release, "REGISTRY_VISIBILITY_TIMEOUT", 2),
              mock.patch.object(npm_release.time, "monotonic", side_effect=lambda: clock[0]),
              mock.patch.object(npm_release.time, "sleep", side_effect=advance),
              mock.patch.object(npm_release, "registry_integrity", return_value=None) as lookup):
            with self.assertRaisesRegex(RuntimeError, "confirm visibility before retrying"):
                npm_release.wait_for_registry([record], self.root, {})
            lookup.assert_called_once_with(record, self.root, {}, timeout=2)

    def test_public_readback_accepts_visibility_after_the_old_ten_second_window(self):
        clock = [0.0]
        record = self.records["tapsift"]

        def advance(seconds):
            clock[0] += seconds

        def lookup(*_, **__):
            return record["integrity"] if clock[0] >= 20 else None

        with (mock.patch.object(npm_release.time, "monotonic", side_effect=lambda: clock[0]),
              mock.patch.object(npm_release.time, "sleep", side_effect=advance),
              mock.patch.object(npm_release, "registry_integrity", side_effect=lookup) as readback,
              contextlib.redirect_stdout(io.StringIO())):
            npm_release.wait_for_registry([record], self.root, {})
            self.assertEqual(clock[0], 20)
            self.assertEqual(readback.call_count, 5)

    def test_public_readback_does_not_retry_mismatches_or_lookup_failures(self):
        for error in (ValueError("registry integrity mismatch"), RuntimeError("registry lookup failed")):
            with (self.subTest(error=str(error)),
                  mock.patch.object(npm_release, "registry_integrity", side_effect=error) as lookup,
                  mock.patch.object(npm_release.time, "sleep") as sleep):
                with self.assertRaises(type(error)):
                    npm_release.wait_for_registry([self.records["tapsift"]], self.root, {})
                lookup.assert_called_once()
                sleep.assert_not_called()

    def test_publish_failure_does_not_include_subprocess_output(self):
        def npm(args, **_):
            if args[1] == "view":
                return subprocess.CompletedProcess(args, 1, '{"error":{"code":"E404"}}', "")
            return subprocess.CompletedProcess(args, 1, "synthetic secret", "synthetic secret")

        environment = {"GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "workflow_dispatch"}
        with (mock.patch.dict(npm_release.os.environ, environment, clear=True),
              mock.patch.object(npm_release.subprocess, "run", side_effect=npm)):
            with self.assertRaisesRegex(RuntimeError, "npm publish failed") as error:
                npm_release.publish(self.source, self.artifacts, "v1.2.3")
            self.assertNotIn("synthetic secret", str(error.exception))

    def test_registry_failure_reports_codes_and_categories_without_raw_output(self):
        secret = "synthetic-secret-\x1b[31m"
        cases = (
            (json.dumps({"error": {"code": "E403", "summary": "Two-factor authentication required " + secret,
                                    "detail": "Insufficient scope permission " + secret}}),
             "npm notice Publishing with provenance\n" + secret,
             "exit 1; npm E403; error categories: 2FA policy, package permissions"),
            ("", "npm error code EUSAGE\nnpm error provenance failure " + secret,
             "exit 1; npm EUSAGE; error categories: provenance"),
            (json.dumps({"error": {"code": "E401", "summary": "Token has expired " + secret}}),
             "", "exit 1; npm E401; error categories: token expiry"),
            (json.dumps({"error": {"code": "E403", "summary": "Verify your email " + secret}}),
             "", "exit 1; npm E403; error categories: email verification"),
            (json.dumps({"error": {"code": secret, "summary": secret}}), secret, "exit 1"),
            ("[1, 2, 3]", "npm error code UNSAFE_SECRET\n" + secret, "exit 1"),
        )
        for stdout, stderr, expected in cases:
            with self.subTest(expected=expected):
                result = subprocess.CompletedProcess([], 1, stdout, stderr)
                self.assertEqual(npm_release.registry_failure(result), expected)
                self.assertNotIn(secret, npm_release.registry_failure(result))

    def test_publish_failure_exposes_safe_registry_diagnostic(self):
        def npm(args, **_):
            if args[1] == "view":
                return subprocess.CompletedProcess(args, 1, '{"error":{"code":"E404"}}', "")
            return subprocess.CompletedProcess(args, 1, json.dumps({"error": {
                "code": "E403", "summary": "Two-factor authentication required; synthetic-secret",
            }}), "synthetic-secret")

        environment = {"GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "workflow_dispatch"}
        with (mock.patch.dict(npm_release.os.environ, environment, clear=True),
              mock.patch.object(npm_release.subprocess, "run", side_effect=npm)):
            with self.assertRaisesRegex(RuntimeError, "npm E403; error categories: 2FA policy") as error:
                npm_release.publish(self.source, self.artifacts, "v1.2.3")
            self.assertNotIn("synthetic-secret", str(error.exception))

    def test_non_ci_publication_is_disabled_and_offline_environment_omits_auth(self):
        environment = {"NODE_AUTH_TOKEN": "synthetic-token",
                       "ACTIONS_ID_TOKEN_REQUEST_URL": "synthetic-url",
                       "ACTIONS_ID_TOKEN_REQUEST_TOKEN": "synthetic-request"}
        with mock.patch.dict(npm_release.os.environ, environment, clear=True):
            offline = npm_release.npm_environment(self.root)
            self.assertEqual(offline["NPM_CONFIG_OFFLINE"], "true")
            for key in environment:
                self.assertNotIn(key, offline)
            with self.assertRaisesRegex(ValueError, "manually dispatched GitHub Actions"):
                npm_release.publish(self.source, self.artifacts, "v1.2.3")


if __name__ == "__main__":
    unittest.main()
