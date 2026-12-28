#!/usr/bin/env python3
"""Fixed passive grant/fixture counters only; no container logs or raw packets."""
import json, os, pathlib, subprocess
from ready_gate import scope_restart_valid,state_valid
root=pathlib.Path(os.environ['TP819_LAB_DIR']).resolve()
private=root.parent/'private'
here=pathlib.Path(__file__).resolve().parent

def grant_status():
    try:
        pid=int((private/'passive-capture.pid').read_text())
        if pid<=1:return None
        os.kill(pid,0)
        before=json.loads((private/'passive-route-before.json').read_text())
        after=json.loads((private/'passive-route-after.json').read_text())
        if not scope_restart_valid(before,after):return None
        # Exact helper, exact approved plugin veth/index/IP and original broker
        # IP (required unchanged), tied to our private output and live PID.
        argv=pathlib.Path(f'/proc/{pid}/cmdline').read_bytes().split(b'\0')
        expected=[str(here/'mqtt_suback_observer.py'),before['plugin']['veth'],str(before['plugin']['ifindex']),before['plugin']['ip'],before['broker_owner']['ip'],str(private/'mqtt-grants.json')]
        if len(argv)!=8 or [os.fsdecode(x) for x in argv[1:7]]!=expected:return None
        current=json.loads(subprocess.check_output(['python3',str(here/'resolve_capture_route.py')],stderr=subprocess.DEVNULL,text=True,timeout=30))
        if current!=after:return None
        data=json.loads((private/'mqtt-grants.json').read_text())
        if not state_valid(data):return None
        return data,after
    except (OSError,ValueError,TypeError,KeyError,subprocess.SubprocessError):
        return None

def safe_report():
    try:
        f=json.loads((private/'control-state'/'result.json').read_text())
        if type(f.get('state')) is bool and type(f.get('writes')) is int and type(f.get('readbacks')) is int:
            print('DIAG CONTROL synthetic output', f['state'], 'writes', f['writes'], 'independent_readbacks',f['readbacks'])
    except (OSError,ValueError,KeyError,TypeError):
        print('DIAG CONTROL synthetic counters unavailable')
    grants=grant_status()
    if grants is None:
        print('DIAG CONTROL passive observer or route/epoch unavailable')
    else:
        data,_=grants
        print('DIAG CONTROL passive observer active grants',len(data['grant_sha256']),'counts',json.dumps(data['stats'],sort_keys=True,separators=(',',':')))

if __name__=='__main__':safe_report()
