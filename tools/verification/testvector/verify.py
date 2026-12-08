# SPDX-License-Identifier: Apache-2.0
"""Independent OpenSSL verification of the intentionally public test vector.

No product imports, network calls or enrollment operations. Prints results only,
never keys, nonces or signatures. An assertion failure exits nonzero.
"""
import argparse
import base64
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile


def verify(vector_path):
    raw = Path(vector_path).read_bytes()
    vector = json.loads(raw)
    assert vector['description'] == 'TEST ONLY — PUBLIC TEST MATERIAL — NEVER USE IN PRODUCTION'
    assert vector['protocol_version'] == 2
    assert vector['device_id'] == 'dev_public_test_20261208_p256'
    assert len(base64.b64decode(vector['challenge_base64'], validate=True)) == 32
    results = []
    with tempfile.TemporaryDirectory(prefix='public-conformance-verify-') as folder:
        root = Path(folder)
        fields = {'private.der': 'private_key_pkcs8_base64', 'public.der': 'public_key_base64',
                  'nonce': 'challenge_base64', 'valid.sig': 'signature_base64',
                  'wrong.sig': 'wrong_key_signature_base64'}
        for name, field in fields.items():
            target = root/name
            target.write_bytes(base64.b64decode(vector[field], validate=True))
            target.chmod(0o600)
        (root/'modified').write_bytes((root/'nonce').read_bytes()+b'\x00')
        (root/'malformed.sig').write_bytes(bytes([0, 1, 2]))

        def command(name, args, expected):
            result = subprocess.run(['openssl', *args], cwd=root, capture_output=True, timeout=10)
            assert result.returncode == expected, name
            results.append({'case': name, 'exit_code': result.returncode, 'expected_exit': expected})

        command('derive_public', ['pkey', '-inform', 'DER', '-in', 'private.der', '-pubout', '-outform', 'DER', '-out', 'derived.der'], 0)
        assert (root/'derived.der').read_bytes() == (root/'public.der').read_bytes()
        command('convert_public', ['pkey', '-pubin', '-inform', 'DER', '-in', 'public.der', '-out', 'public.pem'], 0)
        # Independent cryptographic implementation: Go-generated signatures,
        # checked by OpenSSL, not by the product's Go devicekey helper.
        for name, signature, nonce, code in [('valid', 'valid.sig', 'nonce', 0),
                                               ('wrong_key', 'wrong.sig', 'nonce', 1),
                                               ('modified_nonce', 'valid.sig', 'modified', 1),
                                               ('malformed_signature', 'malformed.sig', 'nonce', 1)]:
            command(name, ['dgst', '-sha256', '-verify', 'public.pem', '-signature', signature, nonce], code)
    hello = json.loads(vector['hello_json'])['hello']
    authenticate = json.loads(vector['authenticate_json'])['authenticate']
    assert hello == {'device_id': vector['device_id'], 'protocol_version': 2}
    assert authenticate['device_id'] == vector['device_id']
    assert authenticate['nonce'] == vector['challenge_base64']
    assert authenticate['signature'] == vector['signature_base64']
    assert authenticate['last_acked_sequence'] == 0
    assert {case['name']: case['expected'] for case in vector['cases']} == {
        'valid': 'PASS', 'wrong_device_id': 'FAIL_CHALLENGE',
        'wrong_public_key_signature': 'FAIL_SIGNATURE', 'modified_challenge': 'FAIL_CHALLENGE',
        'malformed_signature': 'FAIL_SIGNATURE', 'replay': 'FIRST_PASS_SECOND_FAIL_CHALLENGE'}
    return {'fixture_sha256': hashlib.sha256(raw).hexdigest(), 'results': results,
            'schema_frames_cases': 'PASS', 'scope': 'public test-vector consistency; not production/security qualification'}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('vector')
    arguments = parser.parse_args()
    print(json.dumps(verify(arguments.vector), indent=2))
