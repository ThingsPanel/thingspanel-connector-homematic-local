#!/usr/bin/env python3
"""Discover exact disposable plugin-side veth and both broker process epochs."""
import ipaddress, json, os, pathlib, re, subprocess
project=os.environ['TP819_PROJECT']
assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',project)
assert os.environ.get('GITHUB_ACTIONS')=='true' and os.environ.get('RUNNER_OS')=='Linux' and os.geteuid()==0
root=pathlib.Path(os.environ['TP819_LAB_DIR']).resolve()
assert root==(pathlib.Path(os.environ['RUNNER_TEMP'])/project/'stack').resolve()
network=project+'_thingspanel_network'
def call(*a):
    return subprocess.check_output(a,cwd=root,text=True,stderr=subprocess.DEVNULL,timeout=20).strip()
def cid(s):
    assert re.fullmatch(r'[0-9a-f]{64}',s);return s
ledger=json.loads(call('docker','exec','tp-agent-'+project,'cat','/run/agent/state/state.json.activation'))
row=ledger['instances']['homematic-local']
assert row['started'] is True and row['revoked'] is False
plugin=cid(row['container_id'])
broker=cid(call('docker','compose','ps','-q','broker-owner'))
mosq=cid(call('docker','compose','ps','-q','mosquitto'))
assert call('docker','inspect','--format','{{.HostConfig.NetworkMode}}',mosq)=='container:'+broker
def running(container):
    assert call('docker','inspect','--format','{{.Id}}',container)==container
    assert call('docker','inspect','--format','{{.State.Running}}',container)=='true'
    started=call('docker','inspect','--format','{{.State.StartedAt}}',container)
    assert re.fullmatch(r'\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z',started)
    return started
def addr(container):
    data=json.loads(call('docker','inspect','--format','{{json .NetworkSettings.Networks}}',container))
    assert set(data)=={network}
    ip=ipaddress.IPv4Address(data[network]['IPAddress'])
    assert ip in ipaddress.IPv4Network('172.31.219.0/24')
    return str(ip)
ps,bs,ms=map(running,(plugin,broker,mosq));p,b=addr(plugin),addr(broker);assert p!=b
# Scope refresh restarts/recreates broker containers; only observe the stable
# exact plugin's host veth. Check its peer index and unique bridge master.
peer=int(call('docker','exec',plugin,'cat','/sys/class/net/eth0/iflink'))
nid=call('docker','network','inspect','--format','{{.Id}}',network)
assert re.fullmatch(r'[0-9a-f]{64}',nid)
assert call('docker','network','inspect','--format','{{.Driver}}',network)=='bridge'
bridge='br-'+nid[:12]
peers=[x for x in pathlib.Path('/sys/class/net').glob('veth*') if (x/'ifindex').read_text().strip()==str(peer)]
assert len(peers)==1 and (peers[0]/'master').resolve().name==bridge
# Only synthetic endpoints/epochs, never credentials.
print(json.dumps({'network':nid,'plugin':{'id':plugin,'ip':p,'started_at':ps,'veth':peers[0].name,'ifindex':peer},'broker_owner':{'id':broker,'ip':b,'started_at':bs},'mosquitto':{'id':mosq,'started_at':ms}},separators=(',',':')))
