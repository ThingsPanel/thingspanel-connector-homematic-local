#!/usr/bin/env python3
from lab_api import *
import hashlib
admin,tenant=init()
installation=next(e['installation'] for e in api('GET','/api/v1/plugin/catalog',admin) if e['id']=='homematic-local')
assert installation['state']=='enabled'
plugin=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'homematic-local'})
pid=plugin['id']
form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':pid})
assert 'meterchannel' in json.dumps(form) and 'statechannel' in json.dumps(form) and 'control_enabled' not in json.dumps(form)
state={}
model=os.environ.get("TP819_P019_MONITOR_MODEL","baseline")
assert model in ("baseline","hm-es-pmsw1-pl")
profiles=[
    ('GRID','grid',2001,1,{'power_w':-125,'energy_kwh':123.5},{'power_w':0,'energy_kwh':124.25}),
    ('PLUG','plug',2010,6,{'power_w':250,'energy_kwh':3.5,'current_a':2.25,'relay_on':True},{'power_w':0,'energy_kwh':3.75,'current_a':0,'relay_on':False}),
    ('CONTROL','plug',42010,6,{'power_w':0,'energy_kwh':3.5,'current_a':0,'relay_on':False},None)]
if model=='hm-es-pmsw1-pl':
    profiles=[('PLUG','plug',2001,2,{'power_w':123.75,'energy_kwh':4.5678,'current_a':0.5379,'voltage_v':230.5,'frequency_hz':49.97,'relay_on':True},{'power_w':0,'energy_kwh':4.5685,'current_a':0,'voltage_v':229.9,'frequency_hz':50.02,'relay_on':False})]
for task,profile,port,meter,expected,recovery in profiles:
    serial='LEQ1234567' if model=='hm-es-pmsw1-pl' else ('00000000000001' if task=='CONTROL' else 'TESTCCU123')
    number='hm-'+hashlib.sha256(('172.31.219.240:'+str(port)+'\x00'+serial+':'+str(meter)).encode()).hexdigest()[:32]
    name='TP819-LAB-P019-'+task
    cfg={'host':'172.31.219.240','port':port,'profile':profile,'device':serial,'meterchannel':meter,'user':'fixture-user','password':'fixture-password','interval_seconds':5,'timeout_seconds':4}
    if profile=='plug': cfg['switchchannel']=1 if model=='hm-es-pmsw1-pl' else 3
    if task=='CONTROL': cfg.update({'scheme':'https','statechannel':2,'timeout_seconds':10})
    voucher=json.dumps(cfg)
    aid=api('POST','/api/v1/service/access',tenant,{'name':name,'service_plugin_id':pid,'voucher':voucher})['id']
    records=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})['list']
    assert len(records)==1
    d=records[0];pc=json.loads(d['protocol_config'])
    assert d['device_number']==number==pc['device_number'] and pc['remote_id']==number and not d.get('is_bind',False)
    template=api('POST','/api/v1/device/template',tenant,{'name':name,'description':'synthetic Homematic monitoring/control fixture' if task=='CONTROL' else 'synthetic read-only Homematic test'})
    if isinstance(template,dict) and template.get('id'):
        tid=template['id']
    else:
        hits=[x for x in api('GET','/api/v1/device/template',tenant,query={'name':name,'page':1,'page_size':10})['list'] if x.get('name')==name]
        assert len(hits)==1
        tid=hits[0]['id']
    fields=[('power_w','W','Number'),('energy_kwh','kWh','Number')]
    if profile=='plug': fields += [('current_a','A','Number'),('relay_on','','Boolean')]
    if model=='hm-es-pmsw1-pl': fields += [('voltage_v','V','Number'),('frequency_hz','Hz','Number')]
    for k,u,typ in fields:
        api('POST','/api/v1/device/model/telemetry',tenant,{'data_identifier':k,'data_name':k,'unit':u,'data_type':typ,'read_write_flag':'R','description':'Synthetic fixture field','device_template_id':tid})
    if task=='CONTROL':
        api('POST','/api/v1/device/model/commands',tenant,{'data_identifier':'set_power','data_name':'Set power','params':json.dumps([{'data_identifier':'value','data_name':'Power','param_type':'Boolean','data_type':'Boolean'}]),'description':'Synthetic binary relay command','device_template_id':tid})
    cid=api('POST','/api/v1/device_config',tenant,{'name':name+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':tid})['id']
    if task=='CONTROL': pc['control_enabled']=True
    result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':aid,'device_list':[{'device_name':name,'device_number':number,'device_config_id':cid,'protocol_config':json.dumps(pc,separators=(',',':'))}]})
    if isinstance(result,list) and len(result)==1:
        bound=result[0]
    else:
        hits=[r for r in api('GET','/api/v1/device/list',tenant,query={'name':name,'page':1,'page_size':10})['list'] if r.get('name')==name]
        assert len(hits)==1
        bound=hits[0]
    detail=api('GET','/api/v1/device/detail/'+bound['id'],tenant)
    assert json.loads(detail['protocol_config'])==pc
    assert 'control_enabled' not in cfg
    state[task]={'device_id':bound['id'],'device_number':number,'voucher':voucher,'expected':expected,'recovery':recovery,'config_id':cid,'access_id':aid,'actual_device_number':detail['device_number'],'tenant_id':detail['tenant_id']}
    save_private('p019-bound-ids.json',state)
assert len({v['device_id'] for v in state.values()})==len(profiles)
print('BIND COMPLETE')
