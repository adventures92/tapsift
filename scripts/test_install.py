"""Exercise the curl installer with local archives and a fake curl."""

import hashlib
import io
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import unittest


INSTALLER = Path(__file__).resolve().with_name("install.sh")
RELEASE_URL = "https://github.com/adventures92/tapsift/releases/download/v1.2.3/"
MANIFEST = "tapsift_1.2.3_checksums.txt"
ARCHIVE = "tapsift_1.2.3_darwin_arm64.tar.gz"
BINARY = b'#!/bin/sh\ntouch "$TAPSIFT_EXECUTION_MARKER"\nexit 99\n'

FAKE_CURL = """\
import os
from pathlib import Path
import shutil
import sys

args = sys.argv[1:]
prefix = 'https://github.com/adventures92/tapsift/releases/download/v1.2.3/'
assert args[:15] == [
    '-q', '--fail', '--silent', '--show-error', '--location', '--max-redirs', '5',
    '--proto', '=https', '--proto-redir', '=https', '--connect-timeout', '15',
    '--max-time', '120',
], args
assert args[15] == '--max-filesize', args
assert args[17] == '--output' and len(args) == 20, args
target, url = args[-2:]
assert url.startswith(prefix), url
name = url[len(prefix):]
assert name == Path(target).name and '/' not in name, (url, target)
assert 0 < int(args[16]) <= 64 * 1024 * 1024, args
assert Path(target).parent.stat().st_mode & 0o777 == 0o700
with Path(os.environ['TAPSIFT_FIXTURE_DOWNLOADS']).open('a') as calls:
    calls.write(url + '\\n')
asset = Path(os.environ['TAPSIFT_FIXTURE_ASSETS']) / name
if not asset.is_file():
    sys.exit(22)
shutil.copyfile(asset, target)
"""


def member(name, data=BINARY, mode=0o755, kind=tarfile.REGTYPE, link=""):
    entry = tarfile.TarInfo(name)
    entry.mode = mode
    entry.type = kind
    entry.linkname = link
    entry.size = len(data) if entry.isreg() else 0
    return entry, io.BytesIO(data) if entry.isreg() else None


class InstallerTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="tapsift-installer-test-")
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        self.tools = self.root / "tools"
        self.assets = self.root / "assets"
        self.temp = self.root / "private temp"
        self.home = self.root / "home with spaces"
        self.bin = self.root / "bin with spaces"
        self.destination = self.bin / "tapsift"
        self.download_log = self.root / "downloads"
        self.marker = self.root / "executed"
        for path in (self.tools, self.assets, self.temp, self.home):
            path.mkdir()
        curl = self.root / "fake_curl.py"
        curl.write_text(FAKE_CURL, encoding="utf-8")
        self.env = {
            "HOME": str(self.home),
            "PATH": f"{self.tools}:/usr/bin:/bin",
            "TMPDIR": str(self.temp),
            "TAPSIFT_FIXTURE_OS": "Darwin",
            "TAPSIFT_FIXTURE_ARCH": "arm64",
            "TAPSIFT_FIXTURE_PYTHON": sys.executable,
            "TAPSIFT_FIXTURE_CURL": str(curl),
            "TAPSIFT_FIXTURE_ASSETS": str(self.assets),
            "TAPSIFT_FIXTURE_DOWNLOADS": str(self.download_log),
            "TAPSIFT_EXECUTION_MARKER": str(self.marker),
        }
        self.tool("curl", 'exec "$TAPSIFT_FIXTURE_PYTHON" "$TAPSIFT_FIXTURE_CURL" "$@"\n')
        self.tool("uname", 'case "$1" in\n'
                  '-s) echo "$TAPSIFT_FIXTURE_OS" ;;\n'
                  '-m) echo "$TAPSIFT_FIXTURE_ARCH" ;;\n'
                  '*) exit 1 ;;\nesac\n')

    def tool(self, name, body):
        path = self.tools / name
        path.write_text(f"#!/bin/sh\n{body}", encoding="utf-8")
        path.chmod(0o755)

    def archive(self, name=ARCHIVE, members=None):
        if members is None:
            members = [member("LICENSE", b"fixture license", 0o644), member("tapsift"),
                       member("licenses/THIRD_PARTY_NOTICES.txt", b"fixture notices", 0o644)]
        path = self.assets / name
        with tarfile.open(path, "w:gz") as archive:
            for entry, data in members:
                archive.addfile(entry, data)
        self.manifest(self.checksum_line(name))

    def checksum_line(self, name=ARCHIVE):
        digest = hashlib.sha256((self.assets / name).read_bytes()).hexdigest()
        return f"{digest}  {name}\n"

    def manifest(self, contents):
        (self.assets / MANIFEST).write_text(contents, encoding="utf-8")

    def run_installer(self, *args):
        result = subprocess.run(["sh", str(INSTALLER), *args], cwd=self.root, env=self.env,
                                capture_output=True, text=True, check=False, timeout=10)
        self.assertFalse(self.marker.exists(), "the installer must not execute the binary")
        self.assertEqual(list(self.temp.iterdir()), [], "download directory was not cleaned up")
        self.assertFalse(list(self.bin.glob(".tapsift-install.*")), "staging directory was not cleaned up")
        return result

    def install(self, *options):
        return self.run_installer("--version", "v1.2.3", "--bin-dir", str(self.bin), *options)

    def assert_fail(self, result, message):
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn(message, result.stderr)

    def assert_installed(self, result, destination):
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(f"Installed TapSift v1.2.3 at {destination}", result.stdout)
        self.assertEqual(destination.read_bytes(), BINARY)
        self.assertEqual(stat.S_IMODE(destination.stat().st_mode), 0o755)

    def test_four_release_targets_and_spaced_bin_directory(self):
        for os_name, arch, target in [("Darwin", "x86_64", "darwin_amd64"),
                                      ("Darwin", "arm64", "darwin_arm64"),
                                      ("Linux", "x86_64", "linux_amd64"),
                                      ("Linux", "aarch64", "linux_arm64")]:
            with self.subTest(target=target):
                self.env.update(TAPSIFT_FIXTURE_OS=os_name, TAPSIFT_FIXTURE_ARCH=arch)
                archive_name = f"tapsift_1.2.3_{target}.tar.gz"
                self.archive(archive_name)
                self.download_log.write_text("", encoding="utf-8")
                result = self.install()
                self.assert_installed(result, self.destination)
                self.assertIn(f"Add {self.bin} to PATH", result.stdout)
                self.assertEqual(self.download_log.read_text(encoding="utf-8").splitlines(),
                                 [RELEASE_URL + MANIFEST, RELEASE_URL + archive_name])
                self.destination.unlink()

    def test_default_home_directory_and_path_hint(self):
        self.archive()
        default_bin = self.home / ".local/bin"
        self.env["PATH"] = f"{self.env['PATH']}:{default_bin}"
        result = self.run_installer("--version", "v1.2.3")
        self.assert_installed(result, default_bin / "tapsift")
        self.assertNotIn("to PATH", result.stdout)

    @unittest.skipUnless(shutil.which("shasum"), "shasum is unavailable")
    def test_shasum_fallback(self):
        for command in ("awk", "chmod", "cp", "gzip", "ln", "mkdir", "mktemp", "rm", "sh", "shasum", "tar", "wc"):
            (self.tools / command).symlink_to(shutil.which(command))
        self.env["PATH"] = str(self.tools)
        self.archive()
        self.assert_installed(self.install(), self.destination)

    def test_help_invalid_version_and_unknown_option(self):
        result = self.run_installer("--help")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Usage:", result.stdout)
        invalid_args = [(), ("--version",), ("--version", "1.2.3"), ("--version", "v01.2.3"),
                        ("--version", "v1.2.3-rc.1"), ("--version", "v1.2.3\n/v2.3.4"),
                        ("--version", "v1.2.3", "--bin-dir"),
                        ("--version", "v1.2.3", "--bin-dir", "--force"), ("--bogus",)]
        for args in invalid_args:
            with self.subTest(args=args):
                self.assertNotEqual(self.run_installer(*args).returncode, 0)
        self.assertFalse(self.download_log.exists())

    def test_unsupported_host_fails_before_download(self):
        self.env["TAPSIFT_FIXTURE_OS"] = "FreeBSD"
        self.assert_fail(self.install(), "Unsupported operating system")
        self.env.update(TAPSIFT_FIXTURE_OS="Linux", TAPSIFT_FIXTURE_ARCH="armv7l")
        self.assert_fail(self.install(), "Unsupported processor architecture")
        self.assertFalse(self.download_log.exists())

    def test_missing_duplicate_and_invalid_checksum_entries(self):
        self.archive()
        line = self.checksum_line()
        for contents in (line.replace(ARCHIVE, f"{ARCHIVE}.other"), line + line,
                         line + line.replace(f"  {ARCHIVE}", f" *{ARCHIVE}"),
                         f"{'z' * 64}  {ARCHIVE}\n", line.rstrip() + " extra\n"):
            with self.subTest(contents=contents):
                self.manifest(contents)
                self.assert_fail(self.install(), "Expected exactly one valid checksum")
                self.assertFalse(self.bin.exists())
        self.assertEqual(set(self.download_log.read_text(encoding="utf-8").splitlines()),
                         {RELEASE_URL + MANIFEST})

    def test_checksum_mismatch_and_failed_download_preserve_existing(self):
        self.archive()
        self.bin.mkdir()
        self.destination.write_bytes(b"original")
        self.manifest(f"{'0' * 64}  {ARCHIVE}\n")
        self.assert_fail(self.install("--force"), "Checksum mismatch")
        self.assertEqual(self.destination.read_bytes(), b"original")
        (self.assets / ARCHIVE).unlink()
        self.assert_fail(self.install("--force"), "Could not download")
        self.assertEqual(list(self.bin.iterdir()), [self.destination])
        self.assertEqual(self.destination.read_bytes(), b"original")

    def test_corrupt_and_unsafe_archives_do_not_create_bin_directory(self):
        (self.assets / ARCHIVE).write_bytes(b"not a compressed tar file")
        self.manifest(self.checksum_line())
        self.assert_fail(self.install(), "Could not inspect")
        self.assertFalse(self.bin.exists())
        invalid_members = {
            "missing binary": [member("LICENSE")],
            "duplicate binary": [member("tapsift"), member("tapsift")],
            "path alias": [member("tapsift"), member("./tapsift")],
            "absolute path": [member("tapsift"), member(str(self.root / "escaped"))],
            "parent traversal": [member("tapsift"), member("../escaped")],
            "binary prefix alias": [member("tapsift"), member("tapsift/child")],
            "symbolic link": [member("tapsift", kind=tarfile.SYMTYPE, link="README.md")],
            "hard link": [member("README.md"), member("tapsift", kind=tarfile.LNKTYPE, link="README.md")],
            "directory": [member("tapsift", kind=tarfile.DIRTYPE)],
            "non executable": [member("tapsift", mode=0o644)],
            "empty executable": [member("tapsift", data=b"")],
        }
        for reason, members in invalid_members.items():
            with self.subTest(reason=reason):
                self.archive(members=members)
                self.assert_fail(self.install(), "archive" if reason != "empty executable" else "is empty")
                self.assertFalse(self.bin.exists())
                self.assertFalse((self.root / "escaped").exists())

    def test_refuses_existing_regular_file_without_force(self):
        self.archive()
        self.bin.mkdir()
        self.destination.write_bytes(b"original")
        self.assert_fail(self.install(), "already exists")
        self.assertEqual(self.destination.read_bytes(), b"original")
        self.assertFalse(self.download_log.exists())
        self.assert_installed(self.install("--force"), self.destination)

    def test_force_refuses_symlinks_and_directory(self):
        self.archive()
        self.bin.mkdir()
        target = self.root / "target"
        for broken_link in (True, False):
            with self.subTest(broken_link=broken_link):
                if not broken_link:
                    target.write_bytes(b"keep")
                self.destination.symlink_to(target)
                self.assert_fail(self.install("--force"), "Expected a regular file")
                self.assertEqual(self.destination.readlink(), target)
                self.destination.unlink()
        self.assertEqual(target.read_bytes(), b"keep")
        self.destination.mkdir()
        self.assert_fail(self.install("--force"), "Expected a regular file")
        self.assertEqual(list(self.destination.iterdir()), [])
        self.assertFalse(self.download_log.exists())

    def test_late_destination_collision_is_preserved(self):
        self.archive()
        self.env["TAPSIFT_FIXTURE_LN"] = shutil.which("ln")
        self.tool("ln", 'printf competing > "$2/tapsift"\nexec "$TAPSIFT_FIXTURE_LN" "$@"\n')
        self.assert_fail(self.install(), "Could not install")
        self.assertEqual(list(self.bin.iterdir()), [self.destination])
        self.assertEqual(self.destination.read_bytes(), b"competing")


if __name__ == "__main__":
    unittest.main()
