"""Pure exact route/restart and kernel-observed fresh subscription predicates."""
import calendar,datetime,hashlib,re
def epoch_ns(rfc3339):
    m=re.fullmatch(r'(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z',rfc3339)
    if m is None:raise ValueError('invalid epoch')
    wall=datetime.datetime.strptime(m.group(1),'%Y-%m-%dT%H:%M:%S')
    return calendar.timegm(wall.timetuple())*10**9+int((m.group(2) or '').ljust(9,'0'))
def scope_restart_valid(before,after):
    try:
        return (
            before['network']==after['network'] and before['plugin']==after['plugin']
            and before['broker_owner']['id']==after['broker_owner']['id']
            and before['broker_owner']['ip']==after['broker_owner']['ip']
            and before['mosquitto']['id']!=after['mosquitto']['id']
            and epoch_ns(after['broker_owner']['started_at'])>epoch_ns(before['broker_owner']['started_at'])
            and epoch_ns(after['mosquitto']['started_at'])>epoch_ns(before['mosquitto']['started_at'])
            and epoch_ns(after['mosquitto']['started_at'])>=epoch_ns(after['broker_owner']['started_at'])
        )
    except (KeyError,TypeError,ValueError,OverflowError):return False
def expected_digest(number):
    if not isinstance(number,str) or not re.fullmatch(r'svc-[0-9a-f]{32}',number):return None
    return hashlib.sha256(('plugin/homematic-local/devices/command/'+number+'/+').encode('ascii')).hexdigest()
def state_valid(data):
    if not isinstance(data,dict) or set(data)!={'ready','grant_sha256','grant_epoch_ns','stats'} or data['ready'] is not True:return False
    hashes,epochs=data['grant_sha256'],data['grant_epoch_ns']
    stats=data['stats']
    if not isinstance(stats,dict) or set(stats)!={'syn','subscribe','suback_granted','suback_denied','invalid_flow','timestamp_invalid'} or not all(type(x) is int and 0<=x<=10**9 for x in stats.values()):return False
    if not isinstance(hashes,list) or len(hashes)>128 or not isinstance(epochs,dict):return False
    if not all(isinstance(x,str) and re.fullmatch(r'[0-9a-f]{64}',x) for x in hashes):return False
    if len(hashes)!=len(set(hashes)) or set(hashes)!=set(epochs):return False
    for value in epochs.values():
        if not isinstance(value,dict) or set(value)!={'syn','grant'}:return False
        syn,grant=value['syn'],value['grant']
        if type(syn) is not int or type(grant) is not int or syn<=0 or grant<syn:return False
    return True
def ready(data,number,after):
    digest=expected_digest(number)
    if digest is None or not state_valid(data) or digest not in data['grant_epoch_ns']:return False
    try:
        threshold=max(epoch_ns(after['broker_owner']['started_at']),epoch_ns(after['mosquitto']['started_at']))
        pair=data['grant_epoch_ns'][digest]
        return pair['syn']>=threshold and pair['grant']>=pair['syn']
    except (TypeError,ValueError,KeyError,OverflowError):return False
