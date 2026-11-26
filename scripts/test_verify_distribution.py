"""Offline fixtures for the installed TapSift binary verifier."""

import json
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import time
import unittest

import verify_distribution


TAG = "v1.2.3"
REVISION = "a" * 40
COMMAND = """\
import json
from pathlib import Path
import subprocess
import sys
import time

config = json.loads(Path(__file__).with_name('behavior.json').read_text())
args = sys.argv[1:]
if config.get('wrapper'):
    assert args[:4] == ['--package', '@adventures92/tapsift@1.2.3', '--', 'tapsift'], args
    args = args[4:]
if config.get('pause'):
    time.sleep(30)
if args == ['version', '--json']:
    if config.get('version_stderr'):
        sys.exit(config['version_stderr'])
    if config.get('invalid_json'):
        print('{broken JSON')
    else:
        print(json.dumps(config['version']))
elif args == ['query', '--demo', '--format', 'json', '--summary=false', '--limit', '3']:
    if config.get('try_host_tool'):
        result = subprocess.run(['adb', 'devices'], capture_output=True)
        assert result.returncode == 97, result
    print(json.dumps(config['demo']))
else:
    sys.exit('Unexpected arguments: ' + repr(args))
"""


class VerifyDistributionTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="tapsift-distribution-test-")
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        script = root / "fixture.py"
        script.write_text(COMMAND, encoding="utf-8")
        self.binary = root / "installed binary"
        self.binary.write_text(f"#!/bin/sh\nexec {shlex.quote(sys.executable)} {shlex.quote(str(script))} \"$@\"\n",
                               encoding="utf-8")
        self.binary.chmod(0o700)
        self.behavior = root / "behavior.json"
        self.version = {"version": TAG, "commit": REVISION, "build_date": "",
                        "go_version": "go1.26.0", "goos": "darwin", "goarch": "arm64", "dirty": None}
        self.demo = {"schema_version": 1, "source": "demo", "scope": "synthetic", "complete_input": True,
                     "output_truncated": False, "records_read": 10, "events": [{"message": "fixture event"}]}

    def settings(self, *, version=None, demo=None, **extra):
        payload = {"version": self.version | (version or {}), "demo": self.demo | (demo or {}), **extra}
        self.behavior.write_text(json.dumps(payload), encoding="utf-8")

    def verify(self, channel="curl", timeout=5):
        return verify_distribution.verify([str(self.binary)], channel, TAG, REVISION, "darwin", "arm64", timeout)

    def invoke(self, channel, *args):
        return subprocess.run([sys.executable, "-B", str(Path(verify_distribution.__file__)),
                               "--channel", channel, "--tag", TAG, "--revision", REVISION,
                               "--goos", "darwin", "--goarch", "arm64", "--", str(self.binary), *args],
                              capture_output=True, text=True, check=False, timeout=10)

    def test_installed_binary_and_exec_command(self):
        self.settings()
        result = self.invoke("curl")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout), {"channel": "curl", "commit": REVISION, "demo_events": 1,
                                                     "goarch": "arm64", "goos": "darwin", "status": "passed",
                                                     "version": TAG})
        self.settings(wrapper=True)
        result = self.invoke("npm-exec", "--package", "@adventures92/tapsift@1.2.3", "--", "tapsift")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout)["channel"], "npm-exec")

    def test_unknown_commit_is_allowed_only_for_go_source_install(self):
        self.settings(version={"commit": ""})
        self.assertIsNone(self.verify("go")["commit"])
        for channel in ("curl", "npm-global", "npm-exec", "homebrew"):
            with self.subTest(channel=channel), self.assertRaisesRegex(ValueError, "expected commit"):
                self.verify(channel)
        self.settings(version={"commit": "b" * 40})
        with self.assertRaisesRegex(ValueError, "expected commit"):
            self.verify("go")

    def test_wrong_version_target_or_dirty_source_fails(self):
        for override in ({"version": "v1.2.4"}, {"goarch": "amd64"}, {"goos": "linux"}, {"dirty": True}):
            with self.subTest(override=override), self.assertRaises(ValueError):
                self.settings(version=override)
                self.verify()

    def test_incomplete_unsynthetic_or_empty_demo_fails(self):
        for override in ({"schema_version": True}, {"scope": "device"}, {"source": "history"},
                         {"complete_input": False}, {"events": []}, {"events": [{"message": " "}]},
                         {"records_read": 0}, {"output_truncated": True}):
            with self.subTest(override=override), self.assertRaisesRegex(ValueError, "complete synthetic demo"):
                self.settings(demo=override)
                self.verify()

    def test_detects_attempted_host_tool_use(self):
        self.settings(try_host_tool=True)
        with self.assertRaisesRegex(ValueError, "host platform tool"):
            self.verify()

    def test_bad_json_and_command_failure_are_diagnostic(self):
        self.settings(invalid_json=True)
        result = self.invoke("curl")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("did not return valid JSON", result.stderr)
        self.settings(version_stderr="fixture failure")
        result = self.invoke("homebrew")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("fixture failure", result.stderr)

    def test_timeout_bounds_execution(self):
        self.settings(pause=True)
        started = time.monotonic()
        with self.assertRaisesRegex(RuntimeError, "exceeded its 0.25-second deadline"):
            self.verify(timeout=0.25)
        self.assertLess(time.monotonic() - started, 5)


if __name__ == "__main__":
    unittest.main()
