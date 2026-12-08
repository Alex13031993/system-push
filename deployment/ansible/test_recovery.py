"""Offline negative gates, no Docker daemon, SSH, SQL or containers."""
import copy
import importlib.util
import io
import json
import os
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest import mock
import shutil
import subprocess

HERE = Path(__file__).parent

def load(name):
    spec = importlib.util.spec_from_file_location(name, HERE/(name+'.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module

gate = load('recovery_guard')
release = load('release_check')

class RecoveryTests(unittest.TestCase):
    def config(self):
        gate.ROOT = HERE.parents[1]
        return json.loads(Path(os.environ['INFRA1_MERGED_CONFIG']).read_text())

    def test_merged_config_pass(self):
        gate.config_gate(self.config())

    def test_unsafe_configs_rejected(self):
        for mutation in ['wildcard', 'extra-port', 'build', 'tag', 'fault', 'external', 'volume-name', 'logging', 'missing-service', 'privileged', 'host-network', 'host-bind']:
            with self.subTest(mutation=mutation):
                c = self.config()
                if mutation == 'privileged': c['services']['gateway-01']['privileged'] = True
                if mutation == 'host-network': c['services']['gateway-01']['network_mode'] = 'host'
                if mutation == 'host-bind': c['services']['gateway-01']['volumes'] = [{'type':'bind','source':'/','target':'/host','read_only':False}]
                if mutation == 'wildcard': c['services']['caddy']['ports'][0]['host_ip'] = '0.0.0.0'
                if mutation == 'extra-port': c['services']['postgres']['ports'] = [{'target': 5432}]
                if mutation == 'build': c['services']['gateway-01']['build'] = {}
                if mutation == 'tag': c['services']['nats']['image'] = 'nats:latest'
                if mutation == 'fault': c['services']['gateway-01']['environment']['M2_ACK_DROP_MESSAGE_ID'] = 'x'
                if mutation == 'external': c['volumes']['postgres_data']['external'] = True
                if mutation == 'volume-name': c['volumes']['postgres_data']['name'] = 'foreign'
                if mutation == 'logging': c['services']['caddy']['logging']['options'] = {}
                if mutation == 'missing-service': del c['services']['outbox-worker']
                with self.assertRaises(AssertionError): gate.config_gate(c)

    def test_resource_ownership(self):
        foreign = {'container': [], 'network': [], 'volume': [{'Name': gate.PROJECT+'_postgres_data', 'Labels': {}}]}
        with self.assertRaises(AssertionError): gate.owned(foreign, True)
        foreign['volume'][0]['Driver'] = 'local'
        foreign['volume'][0]['Labels'] = {'com.docker.compose.project': gate.PROJECT}
        with self.assertRaises(AssertionError): gate.owned(foreign, False)
        with self.assertRaises(AssertionError): gate.owned(foreign, True)

    def test_complete_storage_ownership(self):
        labels = {'com.docker.compose.project': gate.PROJECT}
        r = {'volume': [{'Name': gate.PROJECT+'_'+v, 'Labels': labels, 'Driver': 'local',
                         'CreatedAt': 'synthetic', 'Mountpoint': '/synthetic/'+v} for v in gate.VOLUMES],
             'network': [{'Name': gate.PROJECT+'_push_private', 'Labels': labels}],
             'container': [{'Name': gate.PROJECT+'-'+v+'-1', 'Config': {'Labels': dict(labels, **{'com.docker.compose.service': v})}} for v in gate.SERVICES]}
        gate.owned(r, True)
        before = gate.storage_identity(r)
        changed = copy.deepcopy(r)
        changed['volume'][0]['CreatedAt'] = 'replacement'
        self.assertNotEqual(before, gate.storage_identity(changed))
        r['volume'].pop()
        with self.assertRaises(AssertionError): gate.owned(r, True)

    def test_release_identity_no_upgrade(self):
        with tempfile.TemporaryDirectory() as tmp:
            oldroot = gate.ROOT
            try:
                gate.ROOT = Path(tmp)
                gate.identity('a', 'b', 'c', 'd', 'e', 'f', 'g')
                (gate.ROOT/'release.json').write_text(json.dumps({'source_commit':'other'}))
                with self.assertRaises(AssertionError): gate.identity('a','b','c','d','e','f','g')
            finally: gate.ROOT = oldroot

    def test_archive_boundaries(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); images = root/'images.tar'; images.write_bytes(b'synthetic')
            for bad in [None, '../escape', '/absolute', '.env', 'recovery.env', 'secrets/value', 'private.key', 'link']:
                archive = root/'source.tar'
                with tarfile.open(archive, 'w') as t:
                    names = sorted(release.REQUIRED | release.MIGRATIONS)
                    if bad: names += [bad]
                    for name in names:
                        item = tarfile.TarInfo(name)
                        if name == 'link': item.type = tarfile.SYMTYPE; item.linkname='/etc/passwd'
                        else: item.size = 1
                        t.addfile(item, io.BytesIO(b'x') if item.isfile() else None)
                args = (archive, release.digest(archive), images, release.digest(images))
                if bad:
                    with self.assertRaises(AssertionError): release.check(*args)
                else:
                    release.check(*args)
                    with self.assertRaises(AssertionError): release.check(archive, '0'*64, images, release.digest(images))

    def test_missing_schema_file_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            archive = Path(tmp)/'source.tar'; images = Path(tmp)/'images.tar'
            images.write_bytes(b'synthetic')
            with tarfile.open(archive, 'w') as t:
                for name in sorted((release.REQUIRED | release.MIGRATIONS)-{'deployment/ansible/schema-check.sql'}):
                    item=tarfile.TarInfo(name);item.size=1;t.addfile(item,io.BytesIO(b'x'))
            with self.assertRaises(AssertionError):
                release.check(archive,release.digest(archive),images,release.digest(images))

    def test_ambient_override_and_frozen_inputs(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp); server=root/'deployment/server'; server.mkdir(parents=True)
            for name in ['compose.yaml','compose.recovery.yaml']:
                shutil.copyfile(HERE.parent/'server'/name,server/name)
            secret=root/'recovery.env'
            secret.write_text('POSTGRES_DB=push_service\nPOSTGRES_USER=push_service\nPOSTGRES_PASSWORD='+'a'*64+'\nDATABASE_URL=postgres://push_service:'+'a'*64+'@postgres:5432/push_service?sslmode=disable\n');secret.chmod(0o600)
            ids=['sha256:'+str(i)*64 for i in range(1,5)]
            (root/'images.env').write_text('RECOVERY_SUBNET=10.231.240.0/24\n'+''.join('RECOVERY_'+k+'_IMAGE='+v+'\n' for k,v in zip(['APP','POSTGRES','NATS','CADDY'],ids)))
            with mock.patch.object(gate,'ROOT',root), mock.patch.object(gate,'_compose_snapshot',None), mock.patch.dict(os.environ,{'DATABASE_URL':'postgres://other@other-db/other','RECOVERY_APP_IMAGE':'sha256:'+'5'*64,'COMPOSE_FILE':'/not-approved','DOCKER_CONTEXT':'not-approved'}):
                config=gate.checked_config(*ids)
                self.assertEqual(config['services']['gateway-01']['image'],ids[0])
                self.assertIn('@postgres:5432/push_service',config['services']['gateway-01']['environment']['DATABASE_URL'])
                (root/'images.env').write_text('broken')
                self.assertEqual(gate.checked_config(*ids),config)
                with self.assertRaises(AssertionError):gate.checked_config('sha256:'+'5'*64,*ids[1:])
                altered=copy.deepcopy(config);altered['services']['gateway-01']['environment']['DATABASE_URL']='other'
                with mock.patch.object(gate,'compose',return_value=json.dumps(altered)):
                    with self.assertRaises(AssertionError):gate.checked_config(*ids)
                altered=copy.deepcopy(config);altered['services']['postgres']['environment']['POSTGRES_PASSWORD']='b'*64
                with mock.patch.object(gate,'compose',return_value=json.dumps(altered)):
                    with self.assertRaises(AssertionError):gate.checked_config(*ids)

    def test_secret_format_permissions_and_merged_password(self):
        with tempfile.TemporaryDirectory() as tmp:
            path=Path(tmp)/'recovery.env'
            value='POSTGRES_DB=push_service\nPOSTGRES_USER=push_service\nPOSTGRES_PASSWORD='+'a'*64+'\nDATABASE_URL=postgres://push_service:'+'a'*64+'@postgres:5432/push_service?sslmode=disable\n'
            path.write_text(value);path.chmod(0o600)
            self.assertEqual(gate.credentials(path)['POSTGRES_DB'],'push_service')
            path.chmod(0o644)
            with self.assertRaises(AssertionError):gate.credentials(path)
            path.chmod(0o600);path.write_text(value.replace('POSTGRES_PASSWORD='+'a'*64,'POSTGRES_PASSWORD=special$character'))
            with self.assertRaises(AssertionError):gate.credentials(path)

    def test_child_stderr_is_preserved_and_redacted(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp); password='a'*64
            url='postgres://push_service:'+password+'@postgres/push_service'
            (root/'recovery.env').write_text('POSTGRES_PASSWORD='+password+'\nDATABASE_URL='+url+'\n')
            text='permission denied while trying to connect to docker API\n'+password+'\n'+url+'\npassword=unknown\nAuthorization: Bearer hidden\nDETAIL: private row\n'
            error=subprocess.CalledProcessError(1,['docker','ps'],stderr=text)
            with mock.patch.object(gate,'ROOT',root), mock.patch.object(gate,'_compose_snapshot',None):
                result=gate.diagnostic(error)
            self.assertEqual(result['exit_code'],1)
            self.assertIn('permission denied',result['stderr'])
            for secret in [password,url,'unknown','hidden','private row']:
                self.assertNotIn(secret,result['stderr'])
            self.assertNotIn('argv',result)

    def test_routing_requires_application_body_and_non_nop_log(self):
        body=json.dumps({'error':{'code':'not_found','message':'resource not found'}})
        gate.routing_body(404,body)
        for status,payload in [(200,''),(200,body),(404,''),(404,'not-json')]:
            with self.assertRaises((AssertionError,ValueError)):gate.routing_body(status,payload)
        self.assertTrue(gate.routing_log({'request':{'uri':'/probe'},'status':404,'size':70,'msg':'handled request'},'/probe'))
        for entry in [{'request':{'uri':'/probe'},'status':0,'size':0,'msg':'NOP'}, {'request':{'uri':'/probe'},'status':404,'size':70,'msg':'NOP'}, {'request':{'uri':'/other'},'status':404,'size':70}]:
            self.assertFalse(gate.routing_log(entry,'/probe'))

    def test_atomic_marker_publication_is_idempotent_and_rejects_conflicts(self):
        with tempfile.TemporaryDirectory() as tmp, mock.patch.object(gate,'ROOT',Path(tmp)):
            values={'release.json':b'base','storage.json':b'storage','configuration.sha256':b'digest','finalization.json':b'proof'}
            self.assertEqual(gate.publish_markers(values),4)
            self.assertEqual(gate.publish_markers(values),0)
            wrong=dict(values, **{'release.json':b'other'})
            with self.assertRaises(AssertionError):gate.publish_markers(wrong)
            self.assertEqual((gate.ROOT/'release.json').read_bytes(),b'base')
        with tempfile.TemporaryDirectory() as tmp, mock.patch.object(gate,'ROOT',Path(tmp)):
            (gate.ROOT/'configuration.sha256').write_bytes(b'foreign')
            with self.assertRaises(AssertionError):gate.publish_markers(values)
            self.assertFalse((gate.ROOT/'release.json').exists())

    def test_same_release_deploy_never_loads_or_calls_up(self):
        with tempfile.TemporaryDirectory() as tmp, mock.patch.object(gate,'ROOT',Path(tmp)):
            with tarfile.open(gate.ROOT/'source.tar','w'):pass
            (gate.ROOT/'images.tar').write_bytes(b'images')
            source=gate.sha(gate.ROOT/'source.tar');images=gate.sha(gate.ROOT/'images.tar')
            identity={'source_commit':'base','source_archive_sha256':source,'image_archive_sha256':images,'images':['app','pg','nats','caddy']}
            (gate.ROOT/'release.json').write_text(json.dumps(identity))
            with mock.patch.object(gate,'checked_config',return_value={}), mock.patch.object(gate,'verify') as verify, mock.patch.object(gate,'docker',side_effect=AssertionError('docker modification forbidden')), mock.patch.object(gate,'compose',side_effect=AssertionError('compose up forbidden')):
                gate.deploy('base',source,images,'app','pg','nats','caddy')
                verify.assert_called_once_with('base','app','pg','nats','caddy')

    def test_corrective_schema_pin_matches_qualified_sql(self):
        self.assertEqual(gate.sha(HERE/'schema-check.sql'),gate.SCHEMA_SHA256)

    def test_compose_null_command_inherits_image_without_accepting_drift(self):
        self.assertTrue(gate.command_matches(['postgres'],None,['postgres']))
        self.assertTrue(gate.command_matches(['caddy','run'],None,['caddy','run']))
        self.assertTrue(gate.command_matches(['override'],['override'],['image-default']))
        self.assertTrue(gate.command_matches([],[],['image-default']))
        self.assertFalse(gate.command_matches(['wrong'],None,['postgres']))
        self.assertFalse(gate.command_matches(['image-default'],[],['image-default']))
        self.assertFalse(gate.command_matches(None,None,['postgres']))

    def test_memory_contract_compares_exact_bytes_across_json_types(self):
        self.assertTrue(gate.memory_matches(134217728,'134217728'))
        self.assertTrue(gate.memory_matches(134217728,134217728))
        for actual,declared in [(0,'134217728'),(134217727,'134217728'),(134217729,'134217728'),(True,True),(134217728,'128m'),(134217728,134217728.0)]:
            self.assertFalse(gate.memory_matches(actual,declared))

    def test_runtime_metadata_integration_uses_compose_defaults_and_byte_strings(self):
        c=self.config();images={n:s['image'] for n,s in c['services'].items()}
        pg_env=c['services']['postgres']['environment'];locked={k:pg_env[k] for k in ['POSTGRES_DB','POSTGRES_USER','POSTGRES_PASSWORD']};locked['DATABASE_URL']=c['services']['gateway-01']['environment']['DATABASE_URL']
        image_config={'Env':['PATH=/image'],'Cmd':['image-default'],'Entrypoint':None,'User':'image-user'}
        items=[]
        for name,service in c['services'].items():
            env={'PATH':'/image'};env.update(service.get('environment',{}))
            mounts=[]
            for m in service.get('volumes',[]):
                if m['type']=='bind':mounts.append({'Type':'bind','Destination':m['target'],'Source':m['source'],'RW':False})
                else:mounts.append({'Type':'volume','Destination':m['target'],'Name':gate.PROJECT+'_'+m['source']})
            items.append({'Id':name,'Image':images[name],'RestartCount':0,'Config':{'Labels':{'com.docker.compose.project':gate.PROJECT,'com.docker.compose.service':name},'Env':[k+'='+v for k,v in env.items()],'User':'image-user','Entrypoint':None,'Cmd':service.get('command') if service.get('command') is not None else ['image-default']},
                'State':{'Running':True,'StartedAt':'synthetic','Health':{'Status':'healthy'}},'NetworkSettings':{'Networks':{gate.PROJECT+'_push_private':{}}},'Mounts':mounts,
                'HostConfig':{'Privileged':False,'NetworkMode':gate.PROJECT+'_push_private','RestartPolicy':{'Name':service['restart']},'LogConfig':{'Type':'json-file','Config':{'max-size':'10m','max-file':'3'}},'Memory':int(service['mem_limit']),'NanoCpus':int(float(service['cpus'])*1e9),'PortBindings':({'80/tcp':[{'HostIp':'127.0.0.1','HostPort':'8088'}]} if name=='caddy' else {})}})
        labels={'com.docker.compose.project':gate.PROJECT}
        resources={'container':items,'volume':[{'Name':gate.PROJECT+'_'+v,'Labels':labels,'Driver':'local','Options':None,'CreatedAt':'synthetic','Mountpoint':'/synthetic/'+v} for v in gate.VOLUMES],
                   'network':[{'Name':gate.PROJECT+'_push_private','Labels':labels,'Id':'network','Driver':'bridge','IPAM':{}}]}
        def docker(*args):
            if args[0]=='inspect':return json.dumps(items)
            if args[:2]==('image','inspect'):return json.dumps([{'Os':'linux','Architecture':'amd64','Config':dict(image_config,Labels={'org.opencontainers.image.revision':'base'})}])
            raise AssertionError(args)
        def compose(*args,**kwargs):
            if args[:2]==('ps','-aq'):return '\n'.join(x['Id'] for x in items)
            if args[0]=='exec':return json.dumps({'streams':1})
            raise AssertionError(args)
        with mock.patch.object(gate,'resources',return_value=resources),mock.patch.object(gate,'checked_config',return_value=c),mock.patch.object(gate,'credentials',return_value=locked),mock.patch.object(gate,'snapshot',return_value=Path('/synthetic')),mock.patch.object(gate,'schema'),mock.patch.object(gate,'docker',side_effect=docker),mock.patch.object(gate,'compose',side_effect=compose),mock.patch.object(gate,'routing_evidence',return_value={'proxy_status':404}),mock.patch('urllib.request.urlopen',return_value=io.BytesIO(b'{"status":"ok"}')):
            result=gate.inspect_runtime('base',images['gateway-01'],images['postgres'],images['nats'],images['caddy'])
            self.assertEqual(len(result['resources']['containers']),6)

if __name__ == '__main__': unittest.main()
