#!/usr/bin/env python3
"""Emit only fixed control milestones and numeric synthetic counters, never logs."""
import json, os, pathlib, re, subprocess
root=pathlib.Path(os.environ['TP819_LAB_DIR']).resolve()
agent='tp-agent-'+os.environ['TP819_PROJECT']
allowed={
 'entitlement ready':'entitlement_ready',
 'entitlement rejected opt_in':'entitlement_opt_in',
 'entitlement rejected disabled':'entitlement_disabled',
 'entitlement rejected inactive':'entitlement_inactive',
 'entitlement rejected number':'entitlement_number',
 'entitlement rejected managed_identity':'entitlement_identity',
 'entitlement rejected voucher':'entitlement_voucher',
 'entitlement rejected upstream':'entitlement_upstream',
 'scoped subscription unavailable':'sub_unavailable',
 'scoped subscription denied':'sub_denied',
 'scoped subscription granted':'sub_granted',
 'scoped message received':'message_received',
 'managed authorization rejected':'auth_rejected',
 'vendor operation unconfirmed':'vendor_unconfirmed',
 'vendor output independently confirmed':'output_confirmed',
 'command invalid':'command_invalid',
 'receipt success published':'receipt_success',
 'receipt failure published':'receipt_failure',
 'receipt publish unavailable':'receipt_unavailable',
}
def milestones():
    raw=subprocess.check_output(['docker','exec',agent,'cat','/run/agent/state/state.json.activation'],stderr=subprocess.DEVNULL,text=True,timeout=20)
    row=json.loads(raw).get('instances',{}).get('homematic-local',{})
    cid=row.get('container_id','')
    if not re.fullmatch(r'[0-9a-f]{64}',cid):raise RuntimeError('unverified lab container')
    observed=subprocess.check_output(['docker','inspect','--format','{{.Id}}',cid],stderr=subprocess.DEVNULL,text=True,timeout=15).strip()
    if observed!=cid:raise RuntimeError('lab container mismatch')
    p=subprocess.run(['docker','logs',cid],stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=20)
    if p.returncode!=0:raise RuntimeError('lab container logs unavailable')
    return {item:sum(('P019 control '+phrase) in line for line in p.stdout.splitlines()) for phrase,item in allowed.items()}

def safe_report():
    try:
        f=json.loads((root.parent/'private'/'control-state'/'result.json').read_text())
        if type(f.get('state')) is bool and type(f.get('writes')) is int and type(f.get('readbacks')) is int:
            print('DIAG CONTROL synthetic output', f['state'], 'writes', f['writes'], 'independent_readbacks',f['readbacks'])
    except (OSError,ValueError,KeyError,TypeError):
        print('DIAG CONTROL synthetic counters unavailable')
    try:
        print('DIAG CONTROL fixed counters',json.dumps(milestones(),sort_keys=True,separators=(',',':')))
    except (subprocess.SubprocessError,ValueError,OSError,TypeError,RuntimeError):
        print('DIAG CONTROL connector milestones unavailable')
if __name__=='__main__':safe_report()
