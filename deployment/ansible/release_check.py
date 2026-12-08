#!/usr/bin/env python3
"""Validate operator-created tracked-source archive before extraction. No execution."""
if not __debug__:
    raise SystemExit('ERROR: optimized Python is unsupported for recovery gates')

import hashlib
from pathlib import Path, PurePosixPath
import sys
import tarfile

REQUIRED = {
    '.dockerignore',
    'deployment/ansible/README.md',
    'deployment/ansible/ansible.cfg',
    'deployment/ansible/common.yml',
    'deployment/ansible/deploy.yml',
    'deployment/ansible/inventory.yml',
    'deployment/ansible/operator-checks.yml',
    'deployment/ansible/preflight.yml',
    'deployment/ansible/prepare-release.py',
    'deployment/ansible/recovery_guard.py',
    'deployment/ansible/release_check.py',
    'deployment/ansible/schema-check.sql',
    'deployment/ansible/vars.example.yml',
    'deployment/ansible/verify-tasks.yml',
    'deployment/ansible/verify.yml',
    'deployment/server/Caddyfile',
    'deployment/server/Dockerfile',
    'deployment/server/compose.recovery.yaml',
    'deployment/server/compose.yaml',
    'deployment/server/nats-server.conf',
}
MIGRATIONS = {
    'migrations/000001_init.sql',
    'migrations/000002_outbox_leases.sql',
    'migrations/000003_delivery_ack.sql',
    'migrations/000004_delivery_sequence.sql',
    'migrations/000005_devices.sql',
    'migrations/000006_device_sequence.sql',
    'migrations/000007_delivery_device.sql',
    'migrations/000008_device_presence.sql',
    'migrations/000009_delivery_ack_retry.sql',
    'migrations/000010_delivery_retry_identity.sql',
    'migrations/000011_delivery_sequence_scopes.sql',
}

def digest(path):
    h = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b''):
            h.update(chunk)
    return h.hexdigest()

def check(source, expected_source, images, expected_images):
    assert digest(source) == expected_source, 'source archive checksum'
    assert digest(images) == expected_images, 'image archive checksum'
    with tarfile.open(source) as archive:
        names = set()
        regular = set()
        for member in archive:
            p = PurePosixPath(member.name)
            assert not p.is_absolute() and '..' not in p.parts, 'unsafe archive path'
            assert member.isfile() or member.isdir(), 'links/special files forbidden'
            assert member.name not in names, 'duplicate archive path'
            names.add(member.name)
            if member.isfile():
                regular.add(member.name)
            assert not any(x in {'.git', 'secrets', 'backups'} for x in p.parts), 'private path'
            assert p.suffix != '.env' and p.name != '.env' and not (p.name.startswith('.env.') and p.name != '.env.example'), 'environment file'
            assert p.suffix not in {'.key', '.pem'}, 'key file'
        assert REQUIRED | MIGRATIONS <= regular, 'release missing required regular files'
        assert {n for n in names if n.startswith('migrations/') and n.endswith('.sql')} == MIGRATIONS, 'expected exact migration chain'
    print('archive checks PASS; trusted operator must attest git archive provenance')

if __name__ == '__main__':
    check(*sys.argv[1:])
