#!/usr/bin/env python3
"""Package tracked source and already-built local images. Never builds or pulls."""
import argparse
if not __debug__:
    raise SystemExit('ERROR: optimized Python is unsupported for recovery gates')

import hashlib
import json
from pathlib import Path
import re
import subprocess
import tarfile


def run(*args):
    return subprocess.check_output(args, text=True, timeout=300).strip()


def digest(path):
    h = hashlib.sha256()
    with open(path, 'rb') as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b''):
            h.update(chunk)
    return h.hexdigest()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--commit', required=True)
    p.add_argument('--lock', required=True, help='private JSON: app/postgres/nats/caddy image IDs and two base digest refs')
    p.add_argument('--output', required=True, help='new private directory outside repository')
    args = p.parse_args()
    assert re.fullmatch('[0-9a-f]{40}', args.commit)
    assert run('git', 'rev-parse', args.commit+'^{commit}') == args.commit
    repo = Path(run('git', 'rev-parse', '--show-toplevel')).resolve()
    output = Path(args.output).absolute()
    assert output != repo and repo not in output.parents and not output.exists()
    assert not any(x.is_symlink() for x in output.parents)
    lock = json.loads(Path(args.lock).read_text())
    ids = [lock[k] for k in ['app_image','postgres_image','nats_image','caddy_image']]
    assert all(re.fullmatch('sha256:[0-9a-f]{64}', x) for x in ids)
    bases = lock['base_image_identities']
    assert len(bases) == 2 and all(re.fullmatch('.+@sha256:[0-9a-f]{64}', x) for x in bases)
    for image in ids:
        assert json.loads(run('docker','image','inspect',image))[0]['Id'] == image
    app = json.loads(run('docker','image','inspect',ids[0]))[0]
    assert app['Config']['Labels']['org.opencontainers.image.revision'] == args.commit
    assert app['Architecture'] == 'amd64' and app['Os'] == 'linux'
    output.mkdir(mode=0o700)
    subprocess.run(['git','archive','--format=tar','-o',str(output/'source.tar'),args.commit],check=True)
    with tarfile.open(output/'source.tar') as t:
        assert 'deployment/server/compose.recovery.yaml' in t.getnames(), 'commit must contain accepted recovery package'
    subprocess.run(['docker','image','save','-o',str(output/'images.tar'),*ids],check=True,timeout=300)
    record = dict(lock, source_commit=args.commit,
        source_archive_sha256=digest(output/'source.tar'), image_archive_sha256=digest(output/'images.tar'))
    (output/'release.json').write_text(json.dumps(record,indent=2)+'\n')
    for f in output.iterdir(): f.chmod(0o600)
    print('Private release packaged; build provenance and policy acceptance remain operator-reviewed')

if __name__ == '__main__': main()
