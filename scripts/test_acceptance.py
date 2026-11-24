"""Regression tests for the synthetic acceptance runner itself."""

import fcntl
import errno
import os
from pathlib import Path
import signal
import stat
import sys
import tempfile
import time
import unittest
from unittest import mock

import acceptance


class AcceptanceRunnerTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="tapsift-runner-test-")
        self.addCleanup(directory.cleanup)
        self.scratch = Path(directory.name)
        self.env = acceptance.fixture_environment(self.scratch)

    def run_fixture(self, code, *args, timeout=3):
        script = self.scratch / "fixture.py"
        script.write_text(code, encoding="utf-8")
        return acceptance.run_step("offline", [sys.executable, str(script), *args], self.scratch, self.env, timeout)

    def test_timeout_terminates_descendant_and_keeps_stderr(self):
        ready, lease = self.scratch / "descendant-ready", self.scratch / "descendant-lock"
        step = self.run_fixture(
            """
from pathlib import Path
import subprocess
import sys
import time

marker = Path(sys.argv[1])
descendant = '''
import fcntl
from pathlib import Path
import signal
import sys
import time
signal.signal(signal.SIGTERM, signal.SIG_IGN)
with open(sys.argv[2], 'w') as lease:
    fcntl.flock(lease, fcntl.LOCK_EX)
    Path(sys.argv[1]).touch()
    time.sleep(8)
'''
process = subprocess.Popen([sys.executable, '-c', descendant, str(marker), sys.argv[2]],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
while not marker.exists():
    time.sleep(0.01)
print('fixture reached deadline', file=sys.stderr, flush=True)
process.wait()
""",
            str(ready), str(lease), timeout=1,
        )
        self.assertEqual(step["status"], "failed")
        self.assertIn("deadline", step["error"])
        self.assertEqual(step["stderr"], "fixture reached deadline\n")
        self.assertIsNotNone(step["exit_code"])
        self.assertNotIn("cleanup_error", step)
        until = time.monotonic() + 2
        with lease.open("r+") as file:
            while time.monotonic() < until:
                try:
                    fcntl.flock(file, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except BlockingIOError:
                    time.sleep(0.02)
            else:
                self.fail("a signal-resistant fixture descendant survived cleanup")

    def test_ignored_host_tool_attempt_fails_step(self):
        step = self.run_fixture(
            """
import json
import subprocess
assert subprocess.run(['adb', 'synthetic argument'], capture_output=True).returncode == 97
print(json.dumps({'kind': 'synthetic', 'results': [{'status': 'passed'}]}))
""",
        )
        self.assertEqual(step["exit_code"], 0)
        self.assertEqual(step["status"], "failed")
        self.assertEqual(step["blocked_tools"], ["adb"])

    def test_signal_failure_still_reaps_and_reports_stderr(self):
        killpg = os.killpg

        def deny_final_signal(group, signum):
            if signum == signal.SIGKILL:
                raise PermissionError(errno.EPERM, "denied fixture signal")
            killpg(group, signum)

        with mock.patch.object(acceptance.os, "killpg", side_effect=deny_final_signal):
            step = self.run_fixture(
                'import sys, time\nprint("fixture before cleanup", file=sys.stderr, flush=True)\ntime.sleep(8)\n',
                timeout=1,
            )
        self.assertEqual(step["status"], "failed")
        self.assertEqual(step["exit_code"], -signal.SIGTERM)
        self.assertEqual(step["stderr"], "fixture before cleanup\n")
        self.assertIn("denied fixture signal", step["cleanup_error"])

    def test_invalid_or_failed_result_fails_step(self):
        for payload in ('{"kind":"fixture","results":[{"status":"failed"}]}',
                        '{"kind":"fixture","results":[{"status":"passed","metric":NaN}]}'):
            with self.subTest(payload=payload):
                step = self.run_fixture("import sys\nprint(sys.argv[1])\n", payload)
                self.assertEqual(step["exit_code"], 0)
                self.assertEqual(step["status"], "failed")
                self.assertIn("JSON report", step["error"])

    def test_private_report_is_exclusive(self):
        path = self.scratch / "acceptance.json"
        acceptance.private_write(path, "original")
        self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
        with self.assertRaises(FileExistsError):
            acceptance.private_write(path, "replacement")
        self.assertEqual(path.read_text(encoding="utf-8"), "original")
        link = self.scratch / "acceptance.md"
        os.symlink(path, link)
        with self.assertRaises(FileExistsError):
            acceptance.private_write(link, "replacement")
        self.assertEqual(path.read_text(encoding="utf-8"), "original")


if __name__ == "__main__":
    unittest.main()
