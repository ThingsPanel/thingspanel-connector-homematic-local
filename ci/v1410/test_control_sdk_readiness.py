"""Pure diagnostics only. No Docker/network/credential acquisition in tests."""
import json,pathlib,subprocess,unittest
from control_sdk_readiness import FIELDS,classify_result
SCRIPT=pathlib.Path(__file__).with_name('control_sdk_filter.awk')
ID='aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa'; TENANT='abcdef12'; REMOTE='hm-'+'a'*32; NUMBER='svc-'+'b'*32
CFG='bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb'; ACCESS='cccccccc-cccc-cccc-cccc-cccccccccccc'
def row(flag=True):
    return {'id':ID,'device_number':NUMBER,'tenant_id':TENANT,'device_config_id':CFG,'service_access_id':ACCESS,'is_enabled':'enabled','activate_flag':'active','voucher':json.dumps({'username':'secret-synthetic-voucher'}),'protocol_config':json.dumps({'remote_id':REMOTE,'device_number':REMOTE,'control_enabled':flag})}
def voucher():
    return {'host':'172.31.219.240','port':42010,'scheme':'https','profile':'plug','device':'00000000000001','meterchannel':6,'switchchannel':3,'statechannel':2,'user':'fixture-user','password':'secret-fixture-password'}
def access(devs,v=None):
    return {'voucher':json.dumps(v if v is not None else voucher()),'devices':devs}
def inspect(devs,v=None):
    obj={'code':200,'data':[access([{'id':'other-device'}]),access(devs,v),access([{'id':'another-device'}])]}
    values={'label':'CONTROL','did':ID,'number':NUMBER,'tenant':TENANT,'cfg':CFG,'access':ACCESS,'remote':REMOTE,'discovery':REMOTE,'expect':'true'}
    args=['awk']
    for k,val in values.items():args.extend(['-v',k+'='+val])
    args.extend(['-f',str(SCRIPT)])
    p=subprocess.run(args,input=json.dumps(obj).encode(),stdout=subprocess.PIPE,stderr=subprocess.PIPE)
    status,line=classify_result(p.returncode,p.stdout)
    assert status=='parsed' and line is not None and not p.stderr
    assert all(x not in line for x in ('secret-',ID,TENANT,REMOTE,NUMBER,CFG,ACCESS,'172.31.219.240'))
    return dict(x.split('=') for x in line.split()[4:])
class TestReadiness(unittest.TestCase):
    def test_exact_managed_binding(self):
        self.assertEqual(inspect([row()]),dict.fromkeys(FIELDS,'true'))
    def test_binding_wrong_false_nonboolean_duplicate(self):
        self.assertEqual(inspect([row(),row()])['one_binding'],'false')
        for flag in (False,'true',1,None):
            self.assertEqual(inspect([row(flag)])['optin_expected'],'false')
        d=row(); d['protocol_config']=json.dumps({'remote_id':REMOTE,'device_number':REMOTE})
        self.assertEqual(inspect([d])['optin_expected'],'false')
        for k,val,w in [('tenant_id','other','device_identity'),('device_config_id','other','device_identity'),('service_access_id','other','device_identity'),('device_number','other','device_identity'),('activate_flag','inactive','active'),('is_enabled','disabled','active')]:
            d=row();d[k]=val;self.assertEqual(inspect([d])[w],'false')
    def test_wrong_credential_origin_and_global_optin(self):
        d=row();d['voucher']=json.dumps({'username':'','password':'x'});self.assertEqual(inspect([d])['credential_present'],'false')
        d=row();d['voucher']=json.dumps({'username':'token','password':'x'});self.assertEqual(inspect([d])['credential_present'],'false')
        for k,val in [('host','other'),('port',8443),('scheme','http'),('device','other'),('meterchannel',5),('switchchannel',4),('statechannel',3),('password',''),('control_enabled',True)]:
            v=voucher();v[k]=val;self.assertEqual(inspect([row()],v)['origin_match'],'false')
    def test_unavailable_not_entitlement(self):
        status,line=classify_result(12,b'secret synthetic data');self.assertEqual(status,'http-read-unavailable');self.assertIsNone(line)
        self.assertEqual(classify_result(0,b'secret raw')[0],'malformed-filter-output')
        self.assertEqual(classify_result(0,b'')[0],'malformed-filter-output')
if __name__=='__main__':unittest.main()
