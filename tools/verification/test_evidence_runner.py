import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock

import evidence_runner as runner

REPO = Path(__file__).resolve().parents[2]


class Qualification(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="spvt-fixture-")
        configured = os.environ.get("SPVT_QUALIFICATION_ROOT")
        self.root = Path(configured) if configured else Path(self.temp.name)
        self.root.mkdir(exist_ok=True, mode=0o700)

    def tearDown(self):
        self.temp.cleanup()

    def execute(self, code="pass", timeout=3, status=None, argv=None):
        return runner.run(self.id(), argv or [sys.executable, "-B", "-c", code],
                          REPO, self.root, ["REQ-VER-010"], timeout, status)

    def test_success_and_no_automatic_acceptance(self):
        folder, m = self.execute("print('synthetic success')")
        self.assertEqual((m["execution"], m["exit_code"], m["acceptance"]), ("PASS", 0, "NOT VERIFIED"))
        self.assertEqual(runner.verify(folder)["execution"], "PASS")

    def test_known_assertion_failure(self):
        _, m = self.execute("assert False, 'synthetic expected failure'")
        self.assertEqual((m["execution"], m["exit_code"]), ("FAIL", 1))

    def test_nonzero_exit(self):
        _, m = self.execute("raise SystemExit(7)")
        self.assertEqual((m["execution"], m["exit_code"]), ("FAIL", 7))

    def test_missing_executable(self):
        _, m = self.execute(argv=["/nonexistent/spvt-synthetic-executable"])
        self.assertEqual((m["execution"], m["reason"], m["exit_code"]), ("ERROR", "launch_error", None))

    def test_timeout_and_child_group_cleanup(self):
        code = "import subprocess,sys,time; p=subprocess.Popen([sys.executable,'-c','import time; time.sleep(30)']); print(p.pid,flush=True); time.sleep(30)"
        started = time.monotonic()
        folder, m = self.execute(code, timeout=0.3)
        self.assertEqual((m["execution"], m["reason"]), ("ERROR", "timeout"))
        self.assertLess(time.monotonic() - started, 4)
        pid = int((folder / "stdout.log").read_text().strip())
        proc = Path("/proc") / str(pid) / "stat"
        if proc.exists():
            self.assertEqual(proc.read_text().split()[2], "Z", "child still executing")

    def test_stdout_exact(self):
        folder, _ = self.execute("import sys;sys.stdout.buffer.write(b'out\\x00\\n')")
        self.assertEqual((folder / "stdout.log").read_bytes(), b"out\x00\n")

    def test_stderr_exact(self):
        folder, _ = self.execute("import sys;sys.stderr.buffer.write(b'err\\n')")
        self.assertEqual((folder / "stderr.log").read_bytes(), b"err\n")

    def test_sha256_known_vector(self):
        folder, m = self.execute("print('abc',end='')")
        self.assertEqual(m["artifacts"]["stdout.log"], "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
        self.assertEqual(runner.digest(folder / "stdout.log"), hashlib.sha256(b"abc").hexdigest())

    def test_artifact_tamper_detected(self):
        folder, _ = self.execute()
        (folder / "stdout.log").write_text("tampered")
        with self.assertRaises(runner.EvidenceError):
            runner.verify(folder)

    def test_manifest_write_error_never_returns_pass(self):
        with mock.patch.object(runner.os, "replace", side_effect=OSError("synthetic write failure")):
            with self.assertRaises(runner.EvidenceError):
                self.execute()

    def test_corrupt_manifest_never_verifies_pass(self):
        folder, _ = self.execute()
        (folder / "manifest.json").write_text("{}")
        with self.assertRaises(runner.EvidenceError):
            runner.verify(folder)

    def test_invalid_manifest_structure_is_controlled_cli_error(self):
        folder, original = self.execute()
        variants = [[], None, "scalar", 1, True]
        for field, value in [("schema", True), ("artifacts", []),
                             ("artifacts", None), ("execution", [])]:
            item = dict(original)
            item[field] = value
            variants.append(item)
        item = dict(original)
        item["artifacts"] = dict(original["artifacts"], **{"stdout.log": []})
        variants.append(item)
        for index, item in enumerate(variants):
            with self.subTest(case=index):
                (folder / "manifest.json").write_text(json.dumps(item) + "\n")
                (folder / "manifest.sha256").write_text(runner.digest(folder / "manifest.json") + "\n")
                with self.assertRaises(runner.EvidenceError):
                    runner.verify(folder)
                result = subprocess.run(
                    [sys.executable, "-B", runner.__file__, "verify", str(folder)],
                    capture_output=True, timeout=5,
                )
                self.assertEqual(result.returncode, 2)
                self.assertEqual(result.stdout, b"")
                self.assertTrue(result.stderr.startswith(b"ERROR: "))
                self.assertNotIn(b"Traceback", result.stderr)

    def test_reproducibility_semantic_fields(self):
        _, a = self.execute("print('stable')")
        _, b = self.execute("print('stable')")
        for key in ["command", "cwd", "source_head", "execution", "exit_code", "artifacts", "requirements"]:
            self.assertEqual(a[key], b[key])

    def test_filesystem_boundary_and_symlinks(self):
        alias = Path(self.temp.name) / "alias"
        alias.symlink_to(self.root, target_is_directory=True)
        with self.assertRaises(runner.EvidenceError):
            runner.run("test", [sys.executable, "-c", "pass"], REPO, alias, ["REQ-VER-010"])
        with self.assertRaises(runner.EvidenceError):
            runner.run("test", [], REPO, REPO, ["REQ-VER-010"])
        with self.assertRaises(runner.EvidenceError):
            runner.safe_root(REPO / ".." / REPO.name)
        folder, _ = self.execute()
        target = Path(self.temp.name) / "outside.txt"
        target.write_text("outside remains untouched")
        (folder / "stdout.log").unlink()
        (folder / "stdout.log").symlink_to(target)
        with self.assertRaises(runner.EvidenceError):
            runner.verify(folder)
        self.assertEqual(target.read_text(), "outside remains untouched")
        self.assertEqual(set(p.name for p in folder.iterdir()), {"stdout.log", "stderr.log", "manifest.json", "manifest.sha256"})

    def test_blocked_and_not_run_do_not_execute(self):
        for status in ["BLOCKED", "NOT RUN"]:
            folder, m = self.execute("raise Exception('must not run')", status=status)
            self.assertEqual((m["execution"], m["exit_code"]), (status, None))
            self.assertEqual((folder / "stdout.log").read_bytes(), b"")

    def test_output_limit_is_error(self):
        _, m = self.execute("import sys;sys.stdout.buffer.write(b'x'*(2*1024*1024))")
        self.assertEqual((m["execution"], m["reason"]), ("ERROR", "output_limit"))

    def test_cli_rejects_unregistered_command(self):
        p = subprocess.run([sys.executable, "-B", str(Path(runner.__file__)), "run", "arbitrary-shell"],
                           capture_output=True, timeout=5)
        self.assertNotEqual(p.returncode, 0)


if __name__ == "__main__":
    unittest.main()
