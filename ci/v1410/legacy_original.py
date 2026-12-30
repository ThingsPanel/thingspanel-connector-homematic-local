"""Actual original stock default signed on-demand legacy monitoring, no fixture CA."""
import hashlib,json,os,pathlib,re,subprocess,sys,tempfile,urllib.request,urllib.parse
P=json.loads(pathlib.Path(__file__).with_name('legacy-original-pin.json').read_text())
I=P['entry'];PROJECT=os.environ['TP819_PROJECT'];ROOT=pathlib.Path.cwd()
def sha(p):
 h=hashlib.sha256()
 with pathlib.Path(p).open('rb') as f:
  for b in iter(lambda:f.read(1<<20),b''):h.update(b)
 return h.hexdigest()
def cmd(*args):return subprocess.check_output(args,stderr=subprocess.DEVNULL,timeout=90)
def absent():
 r=subprocess.run(['docker','image','inspect',I['image_id']],capture_output=True,text=True)
 assert r.returncode!=0 and 'No such image: '+I['image_id'] in r.stderr
def activate():
 sys.path[:0]=[str(ROOT/'config/native'),str(ROOT/'tools')]
 import update,plugin_catalog
 absent();assert update.active_plugin_directory(ROOT) is None and update.pending_plugin_directory(ROOT) is None
 m=update.prepare_optional_plugin(ROOT,allow_download=True);assert m is not None
 bundle,trust,c,pending=m;assert pending
 assert sha(trust)=='2e6b4e5f748a6145ebadf228471da257c578cff498fb0a6ea7b899eed1aeb7f3'
 assert sha(bundle/'plugins/plugin-catalog.json')==P['catalog_sha256'] and sha(bundle/'plugins/plugin-catalog.json.sig')==P['sig_sha256']
 assert plugin_catalog.load_verified(bundle/'plugins/plugin-catalog.json',trust)==c
 assert (c['release_tag'],c['version'],c['target_platform'],c.get('image_store','classic'))==(P['release_tag'],P['catalog_version'],'linux/amd64','classic')
 assert len(c['plugins'])==len({x['id'] for x in c['plugins']})==P['entries']
 assert next(x for x in c['plugins'] if x['id']==I['id'])==I and I['delivery']=='on-demand'
 assert c['agent_sha256']==sha(bundle/'bin/tp-agent')=='baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656'
 update.preload_plugin_images(bundle,c);absent()
 assert update.activate_plugin_agent(ROOT,None,m,False) and update.active_plugin_directory(ROOT)==bundle and update.pending_plugin_directory(ROOT) is None
 absent();print('PASS original stock default signed catalog Agent and target image absent before install',flush=True)
def running():
 ledger=json.loads(cmd('docker','exec','tp-agent-'+PROJECT,'cat','/run/agent/state/state.json.activation'));rec=ledger['instances'][I['id']];cid=rec['container_id']
 assert re.fullmatch('[0-9a-f]{64}',cid) and rec['started'] is True and rec['start_intent'] is True and rec.get('revoked') is False
 x=json.loads(cmd('docker','inspect',cid))[0];c=x['Config'];h=x['HostConfig']
 assert x['Image']==I['image_id'] and x['State']['Running'] and c['User']=='65534:65534' and c['Entrypoint']==['/app']
 assert h['ReadonlyRootfs'] and not h['Privileged'] and 'ALL' in h['CapDrop'] and not h.get('CapAdd')
 assert any(s.startswith('no-new-privileges') for s in h['SecurityOpt'])
 env=dict(v.split('=',1) for v in c['Env'] if '=' in v);assert all(env[k]==v for k,v in (s.split('=',1) for s in I['env']))
 assert env['HOMEMATIC_ALLOWED_CIDRS']=='172.31.219.240/32' and 'SSL_CERT_FILE' not in env and 'SSL_CERT_DIR' not in env
 assert not any(m.get('Destination','').startswith(('/app','/etc/ssl','/usr/local/share/ca-certificates')) for m in x['Mounts'])
 with tempfile.TemporaryDirectory() as td:
  p=pathlib.Path(td);(p/'licenses').mkdir();cmd('docker','cp',cid+':/app',str(p/'app'));assert sha(p/'app')==P['app_sha256']
  cmd('docker','cp',cid+':/licenses/.',str(p/'licenses'))
  assert {str(f.relative_to(p)):sha(f) for f in (p/'licenses').rglob('*') if f.is_file()}==P['license_file_sha256']
 health=json.loads(cmd('docker','exec',cid,'wget','-qO-','http://127.0.0.1:9001/health'));assert health['status']=='ok' and health['serviceIdentifier']==I['id']
 url='https://github.com/ThingsPanel/thingspanel-installer/releases/download/'+P['release_tag']+'/homematic-local-image-linux-amd64.tar'
 h=hashlib.sha256();n=0
 with urllib.request.urlopen(url,timeout=90) as r:
  assert r.status==200 and urllib.parse.urlsplit(r.url).hostname in ('github.com','release-assets.githubusercontent.com','objects.githubusercontent.com')
  for b in iter(lambda:r.read(1<<20),b''):n+=len(b);assert n<=I['image_archive_size'];h.update(b)
 assert n==I['image_archive_size'] and h.hexdigest()==I['image_archive_sha256']
 print('PASS original on-demand 1.0.2 exact image app notices archive rootless health and no CA changes',flush=True)
if __name__=='__main__':
 assert os.getuid()==0 and os.environ.get('GITHUB_ACTIONS')=='true' and os.environ.get('RUNNER_OS')=='Linux' and os.environ.get('RUNNER_ARCH')=='X64'
 assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',PROJECT) and ROOT.resolve()==pathlib.Path(os.environ['RUNNER_TEMP'])/PROJECT/'stack'
 {'activate':activate,'running':running}[sys.argv[1]]()
