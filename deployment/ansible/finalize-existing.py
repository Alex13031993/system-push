#!/usr/bin/python3 -B
"""Scoped control-plane correction for an identity-pinned existing partial release."""
import sys
sys.dont_write_bytecode=True
import pathlib,json,hashlib,importlib.util,os,socket,re,traceback


def main():
    folder=pathlib.Path(__file__).resolve().parent
    contract=json.loads((folder/'contract.json').read_text())
    revision=contract['corrective_revision']
    assert re.fullmatch('[0-9a-f]{40}',revision)
    assert folder==pathlib.Path('/opt/system-push-recovery-control')/revision
    assert folder.stat().st_uid==0 and folder.stat().st_mode & 0o077==0
    assert set(contract['files'])=={'recovery_guard.py','schema-check.sql','finalize-existing.py'}
    for name,digest in contract['files'].items():
        path=folder/name
        assert not path.is_symlink() and path.is_file()
        assert hashlib.sha256(path.read_bytes()).hexdigest()==digest, 'correction bundle drift'
    assert socket.gethostname()==contract['expected_hostname']
    assert pathlib.Path('/etc/machine-id').read_text().strip()==contract['expected_machine_id']
    spec=importlib.util.spec_from_file_location('guard',folder/'recovery_guard.py');g=importlib.util.module_from_spec(spec);spec.loader.exec_module(g)
    base=contract['base_release']
    identity={k:base[k] for k in ['source_commit','source_archive_sha256','image_archive_sha256']}
    identity['images']=[base[k] for k in ['app_image','postgres_image','nats_image','caddy_image']]
    proof={'base_release':base['source_commit'],'corrective_revision':revision,
           'schema_sha256':contract['files']['schema-check.sql'],'control_files_sha256':contract['files'],
           'contract_sha256':hashlib.sha256((folder/'contract.json').read_bytes()).hexdigest()}
    try:
        result=g.finalize_existing(identity,proof,contract['preservation'],contract['expected_container_ids'],sys.argv[1])
    except Exception as error:
        details=g.diagnostic(error)
        if isinstance(error,AssertionError):
            # This entrypoint invokes only pinned guards with static/count/status assertions.
            details['assertion']=str(error) or 'assertion failed'
            frame=traceback.extract_tb(error.__traceback__)[-1]
            details['location']=pathlib.Path(frame.filename).name+':'+str(frame.lineno)
        print('ERROR: '+json.dumps(details),file=sys.stderr)
        raise SystemExit(2)
    print('INFRA3_RESULT '+json.dumps(result,sort_keys=True))

if __name__=='__main__':main()
