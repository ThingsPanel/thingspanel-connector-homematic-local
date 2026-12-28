#!/usr/bin/env python3
"""Actual stock ThingsPanel command route to a synthetic TLS HmIP-PSM only."""
from lab_api import *
from control_sdk_readiness import sdk_flags
from datetime import datetime
import re
import subprocess
from math import isclose

admin,tenant=init()
info=read_private('p019-bound-ids.json')['CONTROL']
device=info['device_id']
fixture=ROOT.parent/'private'/'control-state'/'result.json'

def wait(label, check, seconds=180):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            if result := check():
                print('PASS CONTROL '+label,flush=True)
                return result
        except (RuntimeError, TimeoutError, urllib.error.URLError, FileNotFoundError):
            pass
        time.sleep(2)
    print('FAIL_GATE CONTROL '+label,flush=True)
    raise RuntimeError('Timed out CONTROL '+label)

def observed():
    x=json.loads(fixture.read_text())
    assert isinstance(x['state'],bool) and type(x['writes']) is int and type(x['readbacks']) is int
    return x

def discovered(bound):
    result=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':info['voucher'],'page':1,'page_size':10})
    return any(r.get('device_number')==info['device_number'] and r.get('is_bind',False)==bound for r in result.get('list',[]))

def current(want):
    rows=api('GET','/api/v1/telemetry/datas/current/'+device,tenant)
    if not isinstance(rows,list):return False
    f={r.get('key'):r.get('value') for r in rows if r.get('device_id')==device and r.get('ts') is not None}
    return f.get('relay_on') is want and f.get('power_w')==(250 if want else 0) and f.get('energy_kwh')==3.5 and f.get('current_a')==(2.25 if want else 0)

def history(want,since=None):
    now=int(time.time())
    for key,value in [('relay_on',want),('power_w',250 if want else 0)]:
        rows=api('GET','/api/v1/telemetry/datas/history',tenant,query={'device_id':device,'key':key,'start_time':now-600 if since is None else since,'end_time':now+1})
        def match(r):
            got=r.get('value')
            eq=(got is value) if isinstance(value,bool) else not isinstance(got,bool) and isinstance(got,(int,float)) and isclose(got,value,rel_tol=0,abs_tol=1e-8)
            return r.get('device_id')==device and r.get('key')==key and r.get('ts') is not None and eq
        if not isinstance(rows,list) or not any(match(r) for r in rows):return False
    return True

def online():
    status=api('GET','/api/v1/device/online/status/'+device,tenant)
    return status.get('is_online')==1 and status.get('device_status')==1

def command(token,value):
    return api('POST','/api/v1/command/datas/pub',token,{'device_id':device,'identify':'set_power','value':json.dumps(value),'ack_timeout_seconds':60},timeout=25)

def receipt(token,mid):
    return api('GET','/api/v1/command/datas/status/'+mid,token)

def accepted(res):
    assert isinstance(res,dict) and res.get('status')=='accepted' and isinstance(res.get('message_id'),str) and len(res['message_id'])==36
    return res['message_id']

def denial(token):
    try:
        res=command(token,{'value':True})
    except RuntimeError:
        # Source CE routes reject non-owned/nonexistent devices before dispatch;
        # verify API health and independent fixture write count outside this helper.
        return
    raise AssertionError('unauthorized or deleted device command unexpectedly accepted')

wait('bound device discovery',lambda:discovered(True))
wait('initial physical monitor current and online',lambda:current(False) and online() and history(False))
# Actual authenticated managed binding and two new monitor samples after the
# official scope restart; these prove authorized synthetic target and live
# telemetry, not MQTT SUBACK. Native durable receipt+fixture write/readback
# decides the one authorized test command. No command retry or real device.
detail=api('GET','/api/v1/device/detail/'+device,tenant)
assert detail.get('is_enabled')=='enabled' and detail.get('activate_flag')=='active'
assert re.fullmatch(r'svc-[0-9a-f]{32}',detail.get('device_number',''))
assert detail.get('device_number')==info['actual_device_number'] and detail.get('tenant_id')==info['tenant_id']
assert detail.get('device_config_id')==info['config_id'] and detail.get('service_access_id')==info['access_id']
assert json.loads(detail['protocol_config'])['remote_id']==info['device_number']
assert json.loads(detail['protocol_config']).get('control_enabled') is True
assert 'control_enabled' not in json.loads(info['voucher'])
def managed():return sdk_flags(info)
def stamp(v):
    if isinstance(v,(int,float)) and not isinstance(v,bool):return v/1000 if v>1e12 else v
    if isinstance(v,str):return datetime.fromisoformat(v.replace('Z','+00:00')).timestamp()
    raise AssertionError('invalid stock telemetry time')
def fresh_initial(since):
    if not current(False) or not online():return False
    rows=api('GET','/api/v1/telemetry/datas/current/'+device,tenant)
    f={r.get('key'):r for r in rows if r.get('device_id')==device and r.get('ts') is not None}
    expected={'relay_on':False,'power_w':0,'energy_kwh':3.5,'current_a':0}
    if any(k not in f or f[k].get('value')!=v for k,v in expected.items()) or f['relay_on'].get('value') is not False:return False
    ts=min(stamp(f[k]['ts']) for k in expected)
    return ts if ts>since else False
post_scope=json.loads((ROOT.parent/'private'/'post-scope-time.json').read_text())['time']
assert isinstance(post_scope,(int,float)) and 0<time.time()-post_scope<180
wait('exact authenticated managed SDK binding',managed,60)
# Existing P019 isolated run uses 10s reconciliation and 5s device poll; wait
# at least two intervals, then two observed newer current snapshots.
time.sleep(25)
fresh_wall=max(post_scope,time.time())
first=wait('fresh post-scope monitor sample',lambda:fresh_initial(fresh_wall),30)
wait('two fresh post-scope monitor samples',lambda:fresh_initial(first),30)
wait('exact authenticated managed SDK binding',managed,30)
print('DIAG CONTROL broker grant unobserved; authorized synthetic native receipt is decisive',flush=True)
assert observed()['writes']==0 and observed()['readbacks']==0
cmds=api('GET','/api/v1/command/datas/'+device,tenant)
matches=[c for c in cmds if c.get('data_identifier')=='set_power']
assert len(matches)==1 and json.loads(matches[0]['params'])[0]['data_identifier']=='value'
# A second synthetic tenant admin created in this disposable platform only,
# not a second user in the first tenant and no real account.
outside={'email':'tp819-lab-other-tenant@example.invalid','password':'Aa9!'+secrets.token_hex(9)}
api('POST','/api/v1/user',admin,{**outside,'name':'TP819 Other Isolated Tenant','phone_number':'2025550101','remark':'isolated synthetic negative tenant'})
other=login(outside)
denial(other)
assert current(False) and observed()['writes']==0
time.sleep(3)
assert observed()['writes']==0
print('PASS CONTROL cross-tenant submission denied',flush=True)
ids=[]
for count,want in enumerate((True,False),start=1):
    prior=observed()['readbacks']
    sent_at=int(time.time())
    if not managed():
        print('FAIL_GATE CONTROL managed binding unavailable before command',flush=True)
        raise RuntimeError('authenticated binding lost; command not sent')
    assert observed()['writes']==count-1 and observed()['state'] is (not want) and current(not want) and online()
    mid=accepted(command(tenant,{'value':want}))
    assert mid not in ids;ids.append(mid)
    def complete():
        r=receipt(tenant,mid)
        if r.get('status') in ('device_reported_failure','device_failed','expired','failed','fenced','publish_failed'):
            reasons={
                'device acknowledgement timed out':'device_ack_timeout',
                'caller or command configuration no longer authorized':'dispatch_auth_rejected',
                'expired before dispatch':'expired_before_dispatch',
                'route changed before dispatch':'route_changed',
                'command configuration changed before dispatch':'config_changed',
                'device ancestry changed before dispatch':'ancestry_changed',
                'broker publication outcome unknown':'broker_publication_unknown',
                'command configuration changed after acceptance':'config_changed',
            }
            print('DIAG CONTROL receipt '+r['status']+' reason='+reasons.get(r.get('error_message',''),'other'),flush=True)
            raise AssertionError('positive command failed durable receipt')
        x=observed()
        return (r.get('status')=='device_reported_success' and r.get('message_id')==mid and r.get('device_id')==device and x['writes']==count and x['state'] is want and x['readbacks']>prior and x['last_method']=='setValue' and x['last_address']=='00000000000001:3' and x['last_parameter']=='STATE' and current(want) and history(want,sent_at) and online())
    wait('set_power '+('on' if want else 'off')+' durable receipt and output readback',complete)
    assert observed()['writes']==count
assert receipt(other,ids[0]).get('status')=='not_found'
print('PASS CONTROL cross-tenant receipt hidden',flush=True)
# A malformed put explicitly targets the existing synthetic fixture. The broker
# might accept for dispatch; the candidate must reject before mutation.
try:
    res=command(tenant,{'value':'true','channel':3})
except RuntimeError:
    res=None
if res is not None:
    mid=accepted(res)
    def failed():
        r=receipt(tenant,mid)
        if r.get('status')=='device_reported_success':raise AssertionError('invalid command reported success')
        # Device refusal only; do not call an infrastructure timeout a pass.
        return r.get('status')=='device_reported_failure'
    wait('unknown field or non-boolean command denied',failed,70)
else:
    print('PASS CONTROL unknown field or non-boolean command denied',flush=True)
assert observed()['writes']==2 and observed()['state'] is False and current(False)
# Delete only this created synthetic device. Reconcile the official broker scope
# with the fresh lab stack; a stale command using old ID must fail.
api('DELETE','/api/v1/device/'+device,tenant)
wait('unbound device discovery',lambda:discovered(False),90)
subprocess.run(['python3',str(ROOT/'tools/scope_sync.py'),'once','--stack-dir',str(ROOT)],check=True,timeout=120)
denial(tenant)
# Verify platform is live and no synthetic write slipped through.
assert isinstance(api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'homematic-local'}),dict)
time.sleep(7)
assert observed()['writes']==2 and observed()['state'] is False
print('PASS CONTROL revoked device command denied',flush=True)
