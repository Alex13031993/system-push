#!/usr/bin/env python3
"""Local evidence capture for trusted, predefined checks. Never executes a manifest."""
import argparse
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import selectors
import shutil
import signal
import subprocess
import sys
import time
import uuid

SCHEMA = 1
MAX_LOG = 1024 * 1024


class EvidenceError(Exception):
    pass


def digest(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def now():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def safe_root(path):
    p = Path(path).absolute()
    if ".." in p.parts:
        raise EvidenceError("parent traversal in evidence root")
    if any(x.is_symlink() for x in [p, *p.parents]):
        raise EvidenceError("symlink evidence root")
    if not p.is_dir() or p.stat().st_mode & 0o077:
        raise EvidenceError("evidence root must already exist and be private (0700)")
    return p


def predefined(repo):
    return {
        "git-diff-check": [shutil.which("git") or "/usr/bin/git", "diff", "--check"],
        "tool-qualification": [sys.executable, "-B", "-m", "unittest", "discover",
                               "-s", "tools/verification", "-p", "test_*.py", "-v"],
    }


def stop_group(proc):
    # Checks are cooperative trusted programs. Deliberately detached descendants
    # are outside this runner's containment guarantee.
    for sig in (signal.SIGTERM, signal.SIGKILL):
        try:
            os.killpg(proc.pid, sig)
        except ProcessLookupError:
            pass
        if sig == signal.SIGTERM:
            time.sleep(0.05)
    proc.wait(timeout=2)


def capture(argv, cwd, out, err, timeout):
    env = {k: os.environ[k] for k in ("PATH", "LANG", "LC_ALL") if k in os.environ}
    env.update(PYTHONDONTWRITEBYTECODE="1", PYTHONNOUSERSITE="1", GIT_TERMINAL_PROMPT="0")
    proc = None
    status, reason, code = "ERROR", "launch", None
    start = time.monotonic()
    try:
        proc = subprocess.Popen(argv, cwd=cwd, env=env, stdin=subprocess.DEVNULL,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                start_new_session=True)
        with selectors.DefaultSelector() as sel:
            sel.register(proc.stdout, selectors.EVENT_READ, out)
            sel.register(proc.stderr, selectors.EVENT_READ, err)
            sizes = {out: 0, err: 0}
            while sel.get_map():
                if time.monotonic() - start >= timeout:
                    reason = "timeout"
                    break
                for key, _ in sel.select(min(0.05, timeout)):
                    data = os.read(key.fd, 65536)
                    if not data:
                        sel.unregister(key.fileobj)
                        continue
                    f = key.data
                    if sizes[f] + len(data) > MAX_LOG:
                        reason = "output_limit"
                        break
                    f.write(data)
                    sizes[f] += len(data)
                else:
                    continue
                break
            else:
                try:
                    code = proc.wait(timeout=max(0.001, timeout - (time.monotonic() - start)))
                    status, reason = ("PASS", "exit_zero") if code == 0 else ("FAIL", "exit_nonzero")
                except subprocess.TimeoutExpired:
                    reason = "timeout"
    except OSError:
        reason = "launch_error"
    finally:
        if proc is not None:
            stop_group(proc)
            code = proc.returncode
            proc.stdout.close()
            proc.stderr.close()
    return status, reason, code


def run(check, argv, repo, evidence_root, requirements, timeout=30, record_status=None):
    """argv is trusted code configuration, not input from evidence manifests."""
    root = safe_root(evidence_root)
    repo = Path(repo).resolve()
    if root == repo or repo in root.parents:
        raise EvidenceError("evidence must be outside source repository")
    if not 0 < timeout <= 300:
        raise EvidenceError("timeout outside (0,300]")
    if not requirements or any(not re.fullmatch(r"[A-Z][A-Z0-9.-]{1,79}", x) for x in requirements):
        raise EvidenceError("invalid requirement identity")
    if record_status not in (None, "BLOCKED", "NOT RUN"):
        raise EvidenceError("invalid non-execution status")
    folder = root / ("run-" + uuid.uuid4().hex)
    folder.mkdir(mode=0o700)
    started = now()
    git = shutil.which("git") or "/usr/bin/git"
    head = subprocess.check_output([git, "rev-parse", "HEAD"], cwd=repo, timeout=5).decode().strip()
    dirty = subprocess.check_output([git, "status", "--porcelain"], cwd=repo, timeout=5).decode()
    with (folder / "stdout.log").open("xb") as out, (folder / "stderr.log").open("xb") as err:
        result = (record_status, "not_executed", None) if record_status else capture(argv, repo, out, err, timeout)
    status, reason, code = result
    manifest = {
        "schema": SCHEMA, "check": check, "requirements": requirements,
        "command": argv, "cwd": str(repo), "started_utc": started, "ended_utc": now(),
        "source_head": head, "source_status": dirty,
        "runner_sha256": digest(__file__), "python_version": sys.version.split()[0],
        "timeout_seconds": timeout, "max_log_bytes_per_stream": MAX_LOG,
        "execution": status, "reason": reason, "exit_code": code,
        "acceptance": "NOT VERIFIED",
        "artifacts": {n: digest(folder / n) for n in ("stdout.log", "stderr.log")},
    }
    try:
        temp = folder / "manifest.tmp"
        temp.write_text(json.dumps(manifest, indent=2) + "\n")
        os.replace(temp, folder / "manifest.json")
        (folder / "manifest.sha256").write_text(digest(folder / "manifest.json") + "\n")
    except OSError as exc:
        raise EvidenceError("manifest persistence failed; result is ERROR, never PASS") from exc
    return folder, manifest


def verify(folder):
    p = safe_root(folder)
    for n in ("manifest.json", "manifest.sha256", "stdout.log", "stderr.log"):
        if (p / n).is_symlink() or not (p / n).is_file():
            raise EvidenceError("missing or symlink evidence artifact")
    if digest(p / "manifest.json") != (p / "manifest.sha256").read_text().strip():
        raise EvidenceError("manifest hash mismatch")
    m = json.loads((p / "manifest.json").read_text())
    if not isinstance(m, dict):
        raise EvidenceError("manifest must be a JSON object")
    artifacts = m.get("artifacts")
    if type(m.get("schema")) is not int or m["schema"] != SCHEMA or not isinstance(artifacts, dict):
        raise EvidenceError("invalid schema/artifact inventory")
    if set(artifacts) != {"stdout.log", "stderr.log"} or any(
        not isinstance(h, str) or re.fullmatch(r"[0-9a-f]{64}", h) is None
        for h in artifacts.values()
    ):
        raise EvidenceError("invalid artifact hashes")
    if not isinstance(m.get("execution"), str) or m["execution"] not in {"PASS", "FAIL", "ERROR", "BLOCKED", "NOT RUN"} or m.get("acceptance") != "NOT VERIFIED":
        raise EvidenceError("invalid result state")
    if any(digest(p / n) != h for n, h in m["artifacts"].items()):
        raise EvidenceError("artifact hash mismatch")
    return m


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    r = sub.add_parser("run")
    r.add_argument("check", choices=["git-diff-check", "tool-qualification"])
    r.add_argument("--repo", type=Path, required=True)
    r.add_argument("--evidence-root", type=Path, required=True)
    r.add_argument("--requirement", action="append", required=True)
    r.add_argument("--timeout", type=float, default=30)
    r.add_argument("--record-status", choices=["BLOCKED", "NOT RUN"])
    v = sub.add_parser("verify")
    v.add_argument("folder", type=Path)
    args = parser.parse_args()
    try:
        if args.action == "verify":
            m = verify(args.folder)
            print(json.dumps({"integrity": "PASS", "execution": m["execution"], "acceptance": m["acceptance"]}))
            return 0
        folder, m = run(args.check, predefined(args.repo)[args.check], args.repo,
                        args.evidence_root, args.requirement, args.timeout, args.record_status)
        print(json.dumps({"folder": str(folder), "execution": m["execution"], "acceptance": m["acceptance"]}))
        return {"PASS": 0, "FAIL": 1}.get(m["execution"], 2)
    except (EvidenceError, OSError, ValueError, subprocess.SubprocessError) as exc:
        print("ERROR: " + str(exc), file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
