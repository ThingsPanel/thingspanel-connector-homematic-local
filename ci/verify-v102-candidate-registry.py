#!/usr/bin/env python3
"""Verify actual immutable registry index/children/config and files, no device execution."""
import hashlib,json,os,pathlib,re,subprocess,tempfile,urllib.parse,urllib.request,struct

REPO='thingspanel/thingspanel-connector-homematic-local'
registry='ghcr.io/'+REPO
source=os.environ['GITHUB_SHA']
digest=os.environ['DIGEST']
tag=os.environ['CANDIDATE_TAG']
version=os.environ.get('CANDIDATE_VERSION','1.0.2')
assert version=='1.0.2' and json.loads(pathlib.Path('ci/v1410/catalog-entry.json').read_text())['version']==version
expected_tag=f'{registry}:candidate-{version}-{source}-{os.environ["GITHUB_RUN_ID"]}-{os.environ["GITHUB_RUN_ATTEMPT"]}'
assert re.fullmatch(r'[0-9a-f]{40}',source) and re.fullmatch(r'sha256:[0-9a-f]{64}',digest) and tag==expected_tag
assert subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip()==source
q=urllib.parse.urlencode({'scope':f'repository:{REPO}:pull','service':'ghcr.io'})
with urllib.request.urlopen('https://ghcr.io/token?'+q,timeout=20) as response: token=json.load(response)['token']
accept=', '.join(('application/vnd.oci.image.index.v1+json','application/vnd.docker.distribution.manifest.list.v2+json','application/vnd.oci.image.manifest.v1+json','application/vnd.docker.distribution.manifest.v2+json'))
def manifest(ref,expected):
    req=urllib.request.Request(f'https://ghcr.io/v2/{REPO}/manifests/{ref}',headers={'Authorization':'Bearer '+token,'Accept':accept})
    with urllib.request.urlopen(req,timeout=30) as response:
        raw=response.read(2**20)
        assert response.headers['Docker-Content-Digest']==expected
    assert 'sha256:'+hashlib.sha256(raw).hexdigest()==expected
    return json.loads(raw)
index=manifest(tag.split(':',1)[1],digest)
assert manifest(digest,digest)==index
children=index['manifests']
assert sorted((r['platform']['os'],r['platform']['architecture']) for r in children)==[('linux','amd64'),('linux','arm64')]
out={'version':version,'source':source,'tag':tag,'index_digest':digest,'image':registry+'@'+digest,'verification':'actual registry digest, local pull and file byte verification; not stock platform/hardware/market release','architectures':{}}
for arch in ('amd64','arm64'):
    child=next(r['digest'] for r in children if r['platform']['architecture']==arch)
    assert re.fullmatch(r'sha256:[0-9a-f]{64}',child)
    child_manifest=manifest(child,child)
    config=child_manifest['config']['digest']; child_ref=registry+'@'+child
    assert re.fullmatch(r'sha256:[0-9a-f]{64}',config)
    subprocess.run(['docker','pull','--platform','linux/'+arch,child_ref],check=True)
    observed=json.loads(subprocess.check_output(['docker','image','inspect',child_ref]))[0]
    c=observed['Config']
    assert observed['Id']==config and observed['Os']=='linux' and observed['Architecture']==arch
    assert c['User']=='65534:65534' and c['Entrypoint']==['/app'] and not c.get('Labels') and not c.get('Volumes') and not c.get('OnBuild')
    assert c.get('Env')==['PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin']
    cid=subprocess.check_output(['docker','create','--platform','linux/'+arch,child_ref],text=True).strip()
    assert re.fullmatch(r'[0-9a-f]{64}',cid)
    h={}
    try:
        with tempfile.TemporaryDirectory() as dest:
            p=pathlib.Path(dest)
            subprocess.run(['docker','cp',cid+':/licenses',str(p/'licenses')],check=True)
            subprocess.run(['docker','cp',cid+':/app',str(p/'app')],check=True)
            tree=p/'licenses'
            for f in ('LICENSE','LICENSE_SCOPE.md','NOTICE'):
                raw=pathlib.Path(f).read_bytes();assert (tree/'thingspanel-first-party'/f).read_bytes()==raw
                h[f]=hashlib.sha256(raw).hexdigest()
            expected=sorted(f.relative_to('licenses').as_posix() for f in pathlib.Path('licenses').rglob('*') if f.is_file())
            expected_all=set(expected)|{'thingspanel-first-party/'+f for f in ('LICENSE','LICENSE_SCOPE.md','NOTICE')}|{'go-stdlib-LICENSE.txt','go-stdlib-PATENTS.txt'}
            actual={f.relative_to(tree).as_posix() for f in tree.rglob('*') if f.is_file()}
            assert actual==expected_all
            for f in expected:
                assert (tree/f).read_bytes()==(pathlib.Path('licenses')/f).read_bytes()
            go_files={}
            for f in ('go-stdlib-LICENSE.txt','go-stdlib-PATENTS.txt'):
                raw=(tree/f).read_bytes();assert len(raw)>100
                go_files[f]=hashlib.sha256(raw).hexdigest()
            app=(p/'app').read_bytes()
            assert app[:4]==b'\x7fELF' and app[4:6]==bytes([2,1]) and struct.unpack_from('<H',app,18)[0]==({'amd64':62,'arm64':183}[arch])
            app_sha=hashlib.sha256(app).hexdigest()
    finally:subprocess.run(['docker','rm',cid],check=True,stdout=subprocess.DEVNULL)
    out['architectures'][arch]={'child_digest':child,'config_digest':config,'user':c['User'],'entrypoint':c['Entrypoint'],'first_party_sha256':h,'third_party_file_count':len(expected),'go_stdlib_file_sha256':go_files,'app_sha256':app_sha,'pulled_exact':True}
    print('PASS',arch,'registry child/config digest, actual pull, numeric UID/GID, entrypoint, exact first-party and all third-party license files')
pathlib.Path('candidate-evidence.json').write_text(json.dumps(out,indent=2,sort_keys=True)+'\n')
