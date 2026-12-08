#!/usr/bin/env python3
"""Bounded recovery host gates. Never handles historical backups or upgrades."""
if not __debug__:
    raise SystemExit('ERROR: optimized Python is unsupported for recovery gates')

import hashlib
import json
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tarfile
import pwd
import ipaddress
import os
import tempfile
import atexit

ROOT = Path('/opt/system-push-recovery')
PROJECT = 'system-push-recovery'
SERVICES = {'postgres', 'nats', 'gateway-01', 'gateway-02', 'outbox-worker', 'caddy'}
VOLUMES = {'postgres_data', 'nats_data', 'caddy_data', 'caddy_config'}
SCHEMA_SHA256 = '6ad31d23184a4aaf81ab5b6083cc04fb8a25e3f7c57daf0ecccffe4c4e9875c2'
CONTROL = Path('/opt/system-push-recovery-control')

def controlled_environment():
    # No Compose interpolation variables, Docker context selectors or injected PATH.
    return {'PATH': '/usr/local/bin:/usr/bin:/bin', 'LANG': 'C.UTF-8',
            'HOME': pwd.getpwuid(os.getuid()).pw_dir,
            'DOCKER_HOST': 'unix:///var/run/docker.sock'}

def run(*args, data=None):
    return subprocess.check_output(args, input=data, env=controlled_environment(),
                                   text=True, stderr=subprocess.PIPE, timeout=180).strip()

def diagnostic(error):
    """Bounded redacted child stderr; no argv, environment or SQL row contents."""
    if not isinstance(error, (subprocess.CalledProcessError, subprocess.TimeoutExpired)):
        return {'error': 'recovery gate failed', 'detail': 'assertion/input failure; inspect privately'}
    text = error.stderr or ''
    if isinstance(text, bytes):
        text = text.decode('utf-8', errors='replace')
    paths = [ROOT/'recovery.env']
    if _compose_snapshot is not None:
        paths.append(_compose_snapshot/'recovery.env')
    for path in paths:
        if path.is_file():
            for line in path.read_text().splitlines():
                if '=' in line:
                    key, value = line.split('=', 1)
                    if key in {'POSTGRES_PASSWORD','DATABASE_URL'} and value:
                        text = text.replace(value, '[REDACTED]')
    text = re.sub(r'postgres(?:ql)?://[^\s\x22\x27]+', '[REDACTED_DATABASE_URL]', text, flags=re.I)
    text = re.sub(r'Bearer\s+\S+', 'Bearer [REDACTED]', text, flags=re.I)
    text = re.sub(r'((?:password|secret|token|authorization|credential)[\w-]*\s*[:=]\s*)[^\r\n]+', r'\1[REDACTED]', text, flags=re.I)
    text = re.sub(r'(?im)^\s*(?:DETAIL|CONTEXT):[^\r\n]*', '[REDACTED_SQL_DETAIL]', text)
    return {'error':'child command failed', 'exit_code':getattr(error,'returncode',None),
            'timeout':isinstance(error, subprocess.TimeoutExpired), 'stderr':text[-4096:]}

def docker(*args):
    return run('docker', *args)

def sha(path):
    h = hashlib.sha256()
    with open(path, 'rb') as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b''):
            h.update(chunk)
    return h.hexdigest()

_compose_snapshot = None

def snapshot():
    global _compose_snapshot
    if _compose_snapshot is None:
        tmp = tempfile.TemporaryDirectory(prefix='system-push-compose-')
        atexit.register(tmp.cleanup)
        folder = Path(tmp.name)
        for name, original in {
            'recovery.env': ROOT/'recovery.env', 'images.env': ROOT/'images.env',
            'compose.yaml': ROOT/'deployment/server/compose.yaml',
            'compose.recovery.yaml': ROOT/'deployment/server/compose.recovery.yaml',
        }.items():
            target = folder/name
            target.write_bytes(original.read_bytes())
            target.chmod(0o600)
        _compose_snapshot = folder
    return _compose_snapshot

def compose(*args, data=None):
    frozen = snapshot()
    return run('docker', 'compose', '-p', PROJECT,
               '--project-directory', str(ROOT/'deployment/server'),
               '--env-file', str(frozen/'recovery.env'), '--env-file', str(frozen/'images.env'),
               '-f', str(frozen/'compose.yaml'), '-f', str(frozen/'compose.recovery.yaml'),
               *args, data=data)

def credentials(path):
    path = Path(path)
    assert not path.is_symlink() and path.is_file() and path.stat().st_mode & 0o777 == 0o600
    parsed = dict(line.split('=', 1) for line in path.read_text().splitlines() if line and not line.startswith('#'))
    assert set(parsed) == {'POSTGRES_DB','POSTGRES_USER','POSTGRES_PASSWORD','DATABASE_URL'}
    assert parsed['POSTGRES_DB'] == 'push_service' and parsed['POSTGRES_USER'] == 'push_service'
    assert re.fullmatch(r'[0-9a-f]{64}', parsed['POSTGRES_PASSWORD'])
    assert parsed['DATABASE_URL'] == 'postgres://push_service:'+parsed['POSTGRES_PASSWORD']+'@postgres:5432/push_service?sslmode=disable'
    return parsed

def secret(path):
    assert Path(path).is_absolute()
    assert not any((parent/'.git').exists() for parent in Path(path).resolve().parents), 'secret must be outside Git worktrees'
    credentials(path)
    print('private credential format PASS')

def checked_config(app, pg, nats, caddy):
    config = json.loads(compose('config', '--format', 'json'))
    config_gate(config)
    expected = {'postgres': pg, 'nats': nats, 'caddy': caddy,
                'gateway-01': app, 'gateway-02': app, 'outbox-worker': app}
    locked = credentials(snapshot()/'recovery.env')
    for name, image in expected.items():
        assert config['services'][name]['image'] == image, 'merged image differs from release lock'
    pg_env = config['services']['postgres']['environment']
    for key in ['POSTGRES_DB','POSTGRES_USER','POSTGRES_PASSWORD']:
        assert pg_env[key] == locked[key], 'merged database credential mismatch'
    for name in ['gateway-01','gateway-02','outbox-worker']:
        env = config['services'][name]['environment']
        assert env['DATABASE_URL'] == locked['DATABASE_URL'], 'merged database target mismatch'
        assert env['NATS_URL'] == 'nats://nats:4222', 'unexpected broker target'
    return config

def resources():
    result = {}
    for kind, listing in [('container', ['ps', '-aq']), ('volume', ['volume', 'ls', '-q']),
                          ('network', ['network', 'ls', '-q'])]:
        ids = docker(*listing).splitlines()
        result[kind] = json.loads(docker(kind, 'inspect', *ids)) if ids else []
    return result

def owned(resources, existing):
    for kind, items in resources.items():
        for item in items:
            name = item.get('Name', '').lstrip('/')
            labels = item.get('Labels') or item.get('Config', {}).get('Labels') or {}
            project = labels.get('com.docker.compose.project')
            if name.startswith(PROJECT) or project == PROJECT:
                assert existing, 'unexpected existing recovery resources'
                assert project == PROJECT, 'foreign resource name collision'
                if kind == 'volume':
                    assert name in {PROJECT+'_'+v for v in VOLUMES}, 'unexpected recovery volume'
                    assert item.get('Driver') == 'local' and not item.get('Options'), 'unexpected storage driver/options'
                if kind == 'network':
                    assert name == PROJECT+'_push_private', 'unexpected recovery network'
                if kind == 'container':
                    assert labels.get('com.docker.compose.service') in SERVICES, 'unexpected recovery service'
    if existing:
        own_volumes = {x['Name'] for x in resources['volume'] if (x.get('Labels') or {}).get('com.docker.compose.project') == PROJECT}
        assert own_volumes == {PROJECT+'_'+v for v in VOLUMES}, 'missing/replaced recovery storage'
        own_networks = {x['Name'] for x in resources['network'] if (x.get('Labels') or {}).get('com.docker.compose.project') == PROJECT}
        assert own_networks == {PROJECT+'_push_private'}, 'missing recovery network'
        own_services = [x['Config']['Labels']['com.docker.compose.service'] for x in resources['container']
                        if (x.get('Config', {}).get('Labels') or {}).get('com.docker.compose.project') == PROJECT]
        assert len(own_services) == 6 and set(own_services) == SERVICES, 'missing/duplicate recovery containers'

def storage_identity(r):
    return {x['Name']: {k: x[k] for k in ['CreatedAt', 'Mountpoint', 'Driver']}
            for x in r['volume'] if (x.get('Labels') or {}).get('com.docker.compose.project') == PROJECT}

def preflight(host, machine, release, memory, disk, containers, services, subnet):
    assert socket.gethostname() == host, 'wrong hostname'
    assert Path('/etc/machine-id').read_text().strip() == machine, 'wrong machine identity'
    os_release = Path('/etc/os-release').read_text()
    assert 'ID=ubuntu' in os_release and 'VERSION_ID="24.04"' in os_release, 'unsupported OS'
    assert run('uname', '-m') == 'x86_64', 'unsupported architecture'
    assert shutil.which('tar') and shutil.which('ip'), 'required host utilities unavailable'
    docker('version', '--format', '{{.Server.Version}}')
    version = docker('compose', 'version', '--short').lstrip('v')
    assert tuple(map(int, version.split('.')[:3])) >= (2, 24, 4), 'Compose !override needs >=2.24.4; exact config validated before start'
    mem = int(re.search(r'MemAvailable:\s+(\d+)', Path('/proc/meminfo').read_text())[1]) // 1024
    assert mem >= int(memory), 'insufficient available memory'
    assert shutil.disk_usage('/opt').free >= int(disk), 'insufficient disk'
    marker = ROOT/'release.json'
    if ROOT.exists():
        assert not ROOT.is_symlink() and ROOT.is_dir(), 'unsafe deployment path'
        assert ROOT.stat().st_uid == pwd.getpwnam('opsadmin').pw_uid and ROOT.stat().st_mode & 0o077 == 0, 'unsafe directory ownership/mode'
        assert marker.is_file(), 'partial/unowned deployment directory; operator review required'
        assert json.loads(marker.read_text())['source_commit'] == release, 'automatic upgrade forbidden'
    r = resources()
    owned(r, marker.exists())
    if marker.exists():
        assert storage_identity(r) == json.loads((ROOT/'storage.json').read_text()), 'persistent volume identity changed'
    # On fresh initialization a listener on this port is always a conflict.
    if not marker.exists():
        with socket.socket() as s:
            s.bind(('127.0.0.1', 8088))
    candidate = ipaddress.ip_network(subnet)
    assert candidate.version == 4 and candidate.prefixlen >= 24
    assert any(candidate.subnet_of(ipaddress.ip_network(n)) for n in ['10.0.0.0/8','172.16.0.0/12','192.168.0.0/16']), 'RFC1918 subnet required'
    for net in r['network']:
        if net['Name'] != PROJECT+'_push_private':
            for entry in net.get('IPAM', {}).get('Config') or []:
                if entry.get('Subnet'):
                    other = ipaddress.ip_network(entry['Subnet'])
                    assert other.version != 4 or not candidate.overlaps(other), 'Docker subnet conflict'
    own = next((n for n in r['network'] if n['Name'] == PROJECT+'_push_private'), None)
    if own:
        assert own['Driver'] == 'bridge'
        assert own['IPAM']['Config'][0]['Subnet'] == str(candidate), 'recovery subnet changed'
    for route in json.loads(run('ip', '-j', '-4', 'route', 'show', 'table', 'all')):
        if route.get('dst', 'default') == 'default':
            continue
        network = ipaddress.ip_network(route['dst'], strict=False)
        if candidate.overlaps(network):
            assert own and route.get('dev') == 'br-'+own['Id'][:12], 'host route conflict'
    preserved = {'containers': {}, 'services': {}}
    for name in json.loads(containers):
        info = json.loads(docker('inspect', name))[0]
        assert info['State']['Running'], 'existing container not running'
        preserved['containers'][name] = {'id': info['Id'], 'image': info['Image'],
                                        'started': info['State']['StartedAt'],
                                        'ports': info['HostConfig']['PortBindings'],
                                        'configuration_sha256': hashlib.sha256(json.dumps([info['Config'], info['HostConfig']], sort_keys=True).encode()).hexdigest()}
    for name in json.loads(services):
        preserved['services'][name] = run('systemctl', 'show', name, '--property=ActiveState,MainPID,ExecMainStartTimestamp')
        assert 'ActiveState=active' in preserved['services'][name], 'existing service inactive'
    print(json.dumps({'preserved': preserved, 'docker_networks': [x['Name'] for x in r['network']]}))

def config_gate(config):
    assert config['name'] == PROJECT
    assert set(config['services']) == SERVICES
    for name, service in config['services'].items():
        assert not service.get('privileged'), 'privileged container forbidden'
        assert not service.get('network_mode'), 'network mode override forbidden'
        assert set(service.get('networks', {})) == {'push_private'}, 'unexpected service network'
        binds = {'postgres': {'/docker-entrypoint-initdb.d': str(ROOT/'migrations')},
                 'nats': {'/etc/nats/nats-server.conf': str(ROOT/'deployment/server/nats-server.conf')},
                 'caddy': {'/etc/caddy/Caddyfile': str(ROOT/'deployment/server/Caddyfile')}}.get(name, {})
        actual_binds = {}
        for mount in service.get('volumes', []):
            assert mount['type'] in {'bind','volume'}, 'unexpected mount type'
            if mount['type'] == 'bind':
                assert mount.get('read_only') is True, 'writable host bind forbidden'
                actual_binds[mount['target']] = mount['source']
        assert actual_binds == binds, 'unexpected host bind'
        assert 'build' not in service, 'remote build forbidden'
        assert re.fullmatch(r'sha256:[0-9a-f]{64}', service['image']), 'mutable image'
        assert service['pull_policy'] == 'never'
        assert not any(k.startswith('M2_ACK_DROP_') for k in service.get('environment', {}))
        ports = service.get('ports', [])
        if name == 'caddy':
            assert len(ports) == 1 and ports[0]['host_ip'] == '127.0.0.1'
            assert str(ports[0]['published']) == '8088' and ports[0]['target'] == 80
            assert service['environment']['PUSH_SITE_ADDRESS'] == 'http://localhost'
        else:
            assert not ports, 'unexpected published port'
        assert service['logging']['options'] == {'max-size': '10m', 'max-file': '3'}
        assert service.get('mem_limit') and service.get('cpus')
    for key, volume in config['volumes'].items():
        assert key in VOLUMES and not volume.get('external')
        assert volume['name'] == PROJECT+'_'+key
    assert config['networks']['push_private']['name'] == PROJECT+'_push_private'
    assert not config['networks']['push_private'].get('external')

def sql(statement):
    return compose('exec', '-T', 'postgres', 'sh', '-c',
                   'exec psql -X -v ON_ERROR_STOP=1 -At -U "$POSTGRES_USER" -d "$POSTGRES_DB"', data=statement)

def schema():
    assert 170000 <= int(sql('SHOW server_version_num;')) < 180000, 'PostgreSQL17 required'
    query = schema_path().read_text()
    assert sql(query).endswith('SCHEMA_OK'), 'schema contract failed'

def schema_path():
    # A correction bundle is a separate control-plane revision, never an app relabel.
    sibling = Path(__file__).with_name('schema-check.sql')
    if sibling.is_file() and sha(sibling)==SCHEMA_SHA256:
        return sibling
    proof_path = ROOT/'finalization.json'
    if proof_path.exists():
        proof=json.loads(proof_path.read_text())
        revision=proof['corrective_revision']
        assert re.fullmatch('[0-9a-f]{40}',revision)
        folder=CONTROL/revision
        assert not folder.is_symlink() and folder.stat().st_uid==0 and folder.stat().st_mode & 0o077==0
        assert proof['base_release']==json.loads((ROOT/'release.json').read_text())['source_commit']
        assert sha(folder/'contract.json')==proof['contract_sha256'], 'finalization contract drift'
        files=proof['control_files_sha256']
        assert set(files)=={'recovery_guard.py','schema-check.sql','finalize-existing.py'}
        assert all(not (folder/name).is_symlink() and sha(folder/name)==digest for name,digest in files.items())
        assert sha(__file__)==files['recovery_guard.py'], 'use the pinned corrective management revision'
        candidate=folder/'schema-check.sql'
        assert proof['schema_sha256']==SCHEMA_SHA256 and sha(candidate)==SCHEMA_SHA256
        return candidate
    candidate=ROOT/'deployment/ansible/schema-check.sql'
    assert sha(candidate)==SCHEMA_SHA256, 'unqualified schema validator; correction bundle required'
    return candidate

def command_matches(actual, explicit, image_default):
    # Compose null/missing command inherits image CMD; [] explicitly clears it.
    expected=image_default if explicit is None else explicit
    if any(x is not None and not isinstance(x,list) for x in [actual,expected]):return False
    return (actual or [])==(expected or [])

def memory_matches(actual, declared):
    # Compose JSON serializes UnitBytes as decimal text; Docker reports integer bytes.
    if type(actual) is not int or actual<=0:return False
    if type(declared) not in {str,int} or not re.fullmatch('[0-9]+',str(declared)):return False
    return actual==int(declared)

def inspect_runtime(release, app, pg, nats, caddy):
    r = resources()
    owned(r, True)
    expected = {'postgres': pg, 'nats': nats, 'caddy': caddy,
                'gateway-01': app, 'gateway-02': app, 'outbox-worker': app}
    config = checked_config(app, pg, nats, caddy)
    ids = compose('ps', '-aq').splitlines()
    assert len(ids) == 6, 'missing/extra containers'
    items = json.loads(docker('inspect', *ids))
    assert {x['Config']['Labels']['com.docker.compose.service'] for x in items} == SERVICES
    locked = credentials(snapshot()/'recovery.env')
    for item in items:
        name = item['Config']['Labels']['com.docker.compose.service']
        assert item['Image'] == expected[name] and item['State']['Running']
        if name in {'postgres', 'gateway-01', 'gateway-02'}:
            assert item['State'].get('Health', {}).get('Status') == 'healthy'
        assert set(item['NetworkSettings']['Networks']) == {PROJECT+'_push_private'}, 'unexpected container network'
        expected_mounts = {'postgres': {'/var/lib/postgresql/data': 'postgres_data'},
                           'nats': {'/data': 'nats_data'},
                           'caddy': {'/data': 'caddy_data', '/config': 'caddy_config'}}.get(name, {})
        actual_mounts = {m['Destination']: m['Name'] for m in item['Mounts'] if m['Type'] == 'volume'}
        assert actual_mounts == {path: PROJECT+'_'+volume for path, volume in expected_mounts.items()}, 'unexpected volume attachment'
        image_info=json.loads(docker('image','inspect',expected[name]))[0]
        assert image_info['Os']=='linux' and image_info['Architecture']=='amd64'
        actual_env = dict(x.split('=',1) for x in item['Config'].get('Env',[]) if '=' in x)
        expected_env=dict(x.split('=',1) for x in image_info['Config'].get('Env',[]) if '=' in x)
        expected_env.update(config['services'][name].get('environment',{}))
        assert actual_env==expected_env, 'running environment differs from approved config/image'
        assert not item['HostConfig']['Privileged'] and item['HostConfig']['NetworkMode']!='host'
        assert item['Config'].get('User','')==image_info['Config'].get('User',''), 'running user drift'
        assert (item['Config'].get('Entrypoint') or [])==(image_info['Config'].get('Entrypoint') or []), 'entrypoint drift'
        assert item['HostConfig']['RestartPolicy']['Name']==config['services'][name]['restart'], 'restart policy drift'
        assert item['HostConfig']['LogConfig']=={'Type':config['services'][name]['logging']['driver'],'Config':config['services'][name]['logging']['options']}, 'logging drift'
        assert command_matches(item['Config'].get('Cmd'),config['services'][name].get('command'),image_info['Config'].get('Cmd')), 'running command differs from explicit Compose command or pinned image CMD'
        expected_binds={'postgres':{'/docker-entrypoint-initdb.d':str(ROOT/'migrations')},'nats':{'/etc/nats/nats-server.conf':str(ROOT/'deployment/server/nats-server.conf')},'caddy':{'/etc/caddy/Caddyfile':str(ROOT/'deployment/server/Caddyfile')}}.get(name,{})
        binds={m['Destination']:m['Source'] for m in item['Mounts'] if m['Type']=='bind'}
        assert binds==expected_binds and all(not m['RW'] for m in item['Mounts'] if m['Type']=='bind'), 'running host bind mismatch'
        keys = ['POSTGRES_DB','POSTGRES_USER','POSTGRES_PASSWORD'] if name=='postgres' else (['DATABASE_URL'] if name in {'gateway-01','gateway-02','outbox-worker'} else [])
        assert all(actual_env.get(key)==locked[key] for key in keys), 'running database contract mismatch'
        assert memory_matches(item['HostConfig']['Memory'],config['services'][name]['mem_limit']), 'memory limit drift'
        assert item['HostConfig']['NanoCpus']==int(float(config['services'][name]['cpus'])*1e9), 'CPU limit drift'
        ports = item['HostConfig']['PortBindings'] or {}
        assert ports == ({'80/tcp': [{'HostIp': '127.0.0.1', 'HostPort': '8088'}]} if name == 'caddy' else {})
    schema()
    import urllib.request
    assert json.load(urllib.request.urlopen(urllib.request.Request('http://127.0.0.1:8088/healthz', headers={'Host':'localhost'}), timeout=5))=={'status':'ok'}
    for gateway in ['gateway-01','gateway-02']:
        info=json.loads(compose('exec','-T',gateway,'curl','-fsS','--max-time','5','http://nats:8222/jsz?streams=true'))
        assert info.get('streams',0)>=1
    labels=json.loads(docker('image','inspect',app))[0]['Config'].get('Labels') or {}
    assert labels.get('org.opencontainers.image.revision')==release
    routing=routing_evidence(items)
    return {'configuration_sha256':hashlib.sha256(json.dumps(config,sort_keys=True).encode()).hexdigest(),
            'storage':storage_identity(r),'resources':resource_identity(r),'routing':routing}

def verify(release, app, pg, nats, caddy):
    marker=json.loads((ROOT/'release.json').read_text())
    assert marker['source_commit']==release and marker['images']==[app,pg,nats,caddy]
    source_contract(marker)
    result=inspect_runtime(release,app,pg,nats,caddy)
    assert result['storage']==json.loads((ROOT/'storage.json').read_text())
    assert result['configuration_sha256']==(ROOT/'configuration.sha256').read_text().strip()
    print('runtime/schema/proxy-routing/marker verification PASS; synthetic NOT RUN')
    return result

def synthetic():
    # This fixture has no private key and cannot authenticate a real device.
    import base64
    import urllib.request
    state = ROOT/'synthetic.json'
    def request(path, payload=None, key=None):
        headers = {'Content-Type': 'application/json', 'Host': 'localhost'}
        if key:
            headers['Idempotency-Key'] = key
        req = urllib.request.Request('http://127.0.0.1:8088'+path,
            data=json.dumps(payload).encode() if payload is not None else None, headers=headers)
        with urllib.request.urlopen(req, timeout=10) as response:
            return json.load(response)
    if state.exists():
        old = json.loads(state.read_text())
        assert re.fullmatch(r'msg_[0-9a-f]{32}', old['message_id'])
        assert re.fullmatch(r'ins_[0-9a-f]{32}', old['installation_id'])
        received = request('/v1/messages/'+old['message_id'])
        assert received['message_id'] == old['message_id'] and received['installation_id'] == old['installation_id']
        assert sql("SELECT count(*) FROM outbox WHERE aggregate_id='"+old['message_id']+"';") == '1'
        print('synthetic persistence fixture readback PASS')
        return
    project = 'infra1-synthetic'
    sql("INSERT INTO projects(id) VALUES ('infra1-synthetic') ON CONFLICT DO NOTHING;")
    # X.509 SPKI containing the public NIST P-256 base point; not a credential.
    public = base64.b64encode(bytes.fromhex(
        '3059301306072a8648ce3d020106082a8648ce3d03010703420004'
        '6b17d1f2e12c4247f8bce6e563a440f277037d812deb33a0f4a13945d898c296'
        '4fe342e2fe1a7f9b8ee7eb4a7c0f9e162bce33576b315ececbb6406837bf51f5')).decode()
    installation = request('/v1/installations', {'project_id': project,
        'application_id': 'infra1.synthetic', 'public_key': public})['installation_id']
    payload = {'project_id': project, 'target': {'installation_id': installation},
               'notification': {'title': 'INFRA-1 synthetic'}, 'data': {'scope': 'deployment'},
               'ttl_seconds': 60, 'priority': 'normal'}
    key = 'infra1-'+installation
    first = request('/v1/messages:send', payload, key)
    second = request('/v1/messages:send', payload, key)
    assert first['message_id'] == second['message_id']
    assert request('/v1/messages/'+first['message_id'])['installation_id'] == installation
    import time
    deadline = time.monotonic() + 20
    while sql("SELECT count(*) FROM outbox WHERE aggregate_id='"+first['message_id']+"' AND published_at IS NOT NULL;") != '1':
        assert time.monotonic() < deadline, 'worker publication timeout'
        time.sleep(1)
    state.write_text(json.dumps({'message_id': first['message_id'], 'installation_id': installation})+'\n')
    state.chmod(0o600)
    print('CREATED synthetic HTTP registration/send/idempotency/readback; no device E2E')

def identity(release, source_sha, images_sha, app, pg, nats, caddy):
    expected = {'source_commit': release, 'source_archive_sha256': source_sha,
                'image_archive_sha256': images_sha, 'images': [app, pg, nats, caddy]}
    marker = ROOT/'release.json'
    if marker.exists():
        assert json.loads(marker.read_text()) == expected, 'release identity changed'
    print('release identity gate PASS')

def deploy(release, source_sha, images_sha, app, pg, nats, caddy):
    marker = ROOT/'release.json'
    identity = {'source_commit': release, 'source_archive_sha256': source_sha,
                'image_archive_sha256': images_sha, 'images': [app, pg, nats, caddy]}
    assert sha(ROOT/'source.tar') == source_sha and sha(ROOT/'images.tar') == images_sha
    if marker.exists():
        assert json.loads(marker.read_text()) == identity, 'release mismatch'
        # Schema checked after the actual merged configuration is locked below.
    else:
        owned(resources(), False)
    with tarfile.open(ROOT/'source.tar') as archive:
        for member in archive:
            if member.isfile():
                assert sha(ROOT/member.name) == hashlib.sha256(archive.extractfile(member).read()).hexdigest(), 'extracted source drift'
    config = checked_config(app, pg, nats, caddy)
    if marker.exists():
        verify(release,app,pg,nats,caddy)
        print('SAME_RELEASE: verified no-op; no up/load/recreate')
        return
    docker('load', '-i', str(ROOT/'images.tar'))
    for image in [app, pg, nats, caddy]:
        info = json.loads(docker('image', 'inspect', image))[0]
        assert info['Id'] == image and info['Architecture'] == 'amd64' and info['Os'] == 'linux', 'image platform mismatch'
    labels = json.loads(docker('image', 'inspect', app))[0]['Config'].get('Labels') or {}
    assert labels.get('org.opencontainers.image.revision') == release, 'application source label mismatch'
    # All following Compose calls reuse the same private input snapshots/environment.
    assert checked_config(app, pg, nats, caddy) == config
    config_sha = hashlib.sha256(json.dumps(config, sort_keys=True).encode()).hexdigest()
    if marker.exists():
        assert (ROOT/'configuration.sha256').read_text().strip() == config_sha, 'configuration drift'
    compose('up', '-d', '--no-build', '--pull', 'never', '--wait', '--wait-timeout', '150')
    schema()
    if not marker.exists():
        publish_markers({'storage.json':(json.dumps(storage_identity(resources()),indent=2)+'\n').encode(),
                         'configuration.sha256':(config_sha+'\n').encode(),
                         'release.json':(json.dumps(identity,indent=2)+'\n').encode()})
        print('CREATED')
    else:
        print('SAME_RELEASE')

def resource_identity(r):
    own=lambda x:(x.get('Labels') or x.get('Config',{}).get('Labels') or {}).get('com.docker.compose.project')==PROJECT
    return {'containers':{x['Config']['Labels']['com.docker.compose.service']:{'id':x['Id'],'started':x['State']['StartedAt'],'restart_count':x['RestartCount'],'image':x['Image'],'configuration_sha256':hashlib.sha256(json.dumps([x['Config'],x['HostConfig']],sort_keys=True).encode()).hexdigest()} for x in r['container'] if own(x)},
            'volumes':storage_identity(r),
            'networks':{x['Name']:{'id':x['Id'],'driver':x['Driver'],'ipam':x['IPAM']} for x in r['network'] if own(x)}}

def assert_preserved(baseline):
    for name,old in baseline['containers'].items():
        x=json.loads(docker('inspect',name))[0]
        current={'id':x['Id'],'image':x['Image'],'started':x['State']['StartedAt'],'ports':x['HostConfig']['PortBindings'],
                 'configuration_sha256':hashlib.sha256(json.dumps([x['Config'],x['HostConfig']],sort_keys=True).encode()).hexdigest()}
        assert current==old and x['State']['Running'], 'existing service identity changed'
    for name,old in baseline['services'].items():
        assert run('systemctl','show',name,'--property=ActiveState,MainPID,ExecMainStartTimestamp')==old, 'existing unit identity changed'

def routing_body(status, body):
    assert status==404 and body, f'expected nonempty application 404; status={status}, body_length={len(body)}'
    payload=json.loads(body)
    assert payload=={'error':{'code':'not_found','message':'resource not found'}}, 'unexpected application response'
    return payload

def routing_log(entry, uri):
    return (entry.get('request',{}).get('uri')==uri and entry.get('status')==404
            and entry.get('size',0)>0 and entry.get('msg')!='NOP')

def routing_evidence(items):
    import urllib.request, urllib.error, uuid, datetime, time
    uri='/v1/messages/infra3-route-'+uuid.uuid4().hex
    start=datetime.datetime.now(datetime.timezone.utc).isoformat()
    direct={}
    for gateway in ['gateway-01','gateway-02']:
        response=compose('exec','-T','gateway-01','curl','--silent','--show-error','--max-time','5',
                         '--write-out','\n%{http_code}','http://'+gateway+':8080'+uri)
        body,status=response.rsplit('\n',1);routing_body(int(status),body);direct[gateway]=int(status)
    request=urllib.request.Request('http://127.0.0.1:8088'+uri,headers={'Host':'localhost'})
    try:
        response=urllib.request.urlopen(request,timeout=5)
    except urllib.error.HTTPError as error:
        response=error
    with response:
        body=response.read();status=response.getcode()
    routing_body(status,body)
    # Inspect live config, not just the file supplied at startup.
    active=json.loads(compose('exec','-T','caddy','wget','-qO-','http://127.0.0.1:2019/config/'))
    adapted=json.loads(compose('exec','-T','caddy','caddy','adapt','--config','/etc/caddy/Caddyfile','--adapter','caddyfile'))
    assert active==adapted, 'live Caddy configuration differs from approved mounted file'
    upstreams=[]
    def walk(value):
        if isinstance(value,dict):
            if value.get('handler')=='reverse_proxy':upstreams.extend(x['dial'] for x in value.get('upstreams',[]))
            for child in value.values():walk(child)
        elif isinstance(value,list):
            for child in value:walk(child)
    walk(active)
    assert sorted(upstreams)==['gateway-01:8080','gateway-02:8080'], 'live Caddy upstream mismatch'
    caddy=next(x['Id'] for x in items if x['Config']['Labels']['com.docker.compose.service']=='caddy')
    matched=None
    for attempt in range(10):
        p=subprocess.run(['docker','logs','--since',start,'--tail','200',caddy],env=controlled_environment(),capture_output=True,text=True,timeout=10)
        if p.returncode:raise subprocess.CalledProcessError(p.returncode,p.args,stderr=p.stderr)
        for line in (p.stdout+'\n'+p.stderr).splitlines():
            try:entry=json.loads(line)
            except json.JSONDecodeError:continue
            if routing_log(entry,uri):matched={k:entry.get(k) for k in ['status','size','msg','logger']}
        if matched:break
        time.sleep(0.1)
    assert matched, 'missing correlated non-NOP proxy access record'
    return {'uri':uri,'host':'localhost','direct_status':direct,'proxy_status':status,'body_sha256':hashlib.sha256(body).hexdigest(),'access':matched,'live_upstreams':upstreams}

def source_contract(identity):
    assert sha(ROOT/'source.tar')==identity['source_archive_sha256']
    assert sha(ROOT/'images.tar')==identity['image_archive_sha256']
    with tarfile.open(ROOT/'source.tar') as archive:
        for member in archive:
            path=Path(member.name)
            assert not path.is_absolute() and '..' not in path.parts
            if member.isfile():assert sha(ROOT/path)==hashlib.sha256(archive.extractfile(member).read()).hexdigest(), 'original source drift'
            else:assert member.isdir(), 'unexpected source link'

def publish_markers(payloads):
    # Exclusive atomic publication, release.json last as the success commit point.
    for name,content in payloads.items():
        assert name in {'storage.json','configuration.sha256','finalization.json','release.json'}
        target=ROOT/name
        assert not target.is_symlink()
        if target.exists():assert target.read_bytes()==content, 'existing marker mismatch'
    changed=0
    with tempfile.TemporaryDirectory(prefix='.finalization-',dir=ROOT) as folder:
        for name in sorted(payloads,key=lambda n:n=='release.json'):
            target=ROOT/name
            if target.exists():continue
            stage=Path(folder)/name
            with stage.open('xb') as f:
                f.write(payloads[name]);f.flush();os.fsync(f.fileno())
            stage.chmod(0o600)
            os.link(stage,target);changed+=1
        fd=os.open(ROOT,os.O_RDONLY)
        try:os.fsync(fd)
        finally:os.close(fd)
    return changed

def finalize_existing(identity, proof, baseline, expected_ids, mode):
    assert mode in {'check','finalize','verify','repeat'}
    source_contract(identity)
    images=identity['images'];release=identity['source_commit']
    before=inspect_runtime(release,*images)
    assert {name:x['id'] for name,x in before['resources']['containers'].items()}==expected_ids, 'partial container identity mismatch'
    assert_preserved(baseline)
    marker=ROOT/'release.json'
    if marker.exists():
        assert json.loads(marker.read_text())==identity
        assert json.loads((ROOT/'finalization.json').read_text())==proof
        verify(release,*images)
    elif mode in {'verify','repeat'}:
        raise AssertionError('finalization marker required')
    changed=0
    if mode=='finalize':
        payloads={'release.json':(json.dumps(identity,sort_keys=True,indent=2)+'\n').encode(),
                  'storage.json':(json.dumps(before['storage'],sort_keys=True,indent=2)+'\n').encode(),
                  'configuration.sha256':(before['configuration_sha256']+'\n').encode(),
                  'finalization.json':(json.dumps(proof,sort_keys=True,indent=2)+'\n').encode()}
        # Last preservation/resource checks occur before the first marker publication.
        assert resource_identity(resources())==before['resources'], 'resources changed during validation'
        assert_preserved(baseline)
        changed=publish_markers(payloads)
        verify(release,*images)
    elif mode=='repeat':
        deploy(release,identity['source_archive_sha256'],identity['image_archive_sha256'],*images)
    assert resource_identity(resources())==before['resources'], 'resource identities changed'
    assert_preserved(baseline)
    return {'mode':mode,'changed_markers':changed,'source_release':release,'proof':proof,
            'configuration_sha256':before['configuration_sha256'],'resources':before['resources'],'routing':before['routing'],
            'preservation':'PASS','synthetic':'NOT RUN',
            'markers':{name:(sha(ROOT/name) if (ROOT/name).is_file() else None) for name in ['release.json','storage.json','configuration.sha256','finalization.json']}}

if __name__ == '__main__':
    try:
        {'preflight': preflight, 'identity': identity, 'secret': secret, 'synthetic': synthetic, 'deploy': deploy, 'verify': verify}[sys.argv[1]](*sys.argv[2:])
    except Exception as error:
        try:
            details = diagnostic(error)
        except Exception:
            details = {'error':'recovery gate failed; diagnostic unavailable'}
        print('ERROR: '+json.dumps(details), file=sys.stderr)
        sys.exit(2)
