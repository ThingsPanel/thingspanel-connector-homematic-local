#!/usr/bin/env python3
"""Emit only fixed control milestones and numeric synthetic counters, never logs."""
import json, os, pathlib, re, subprocess
root=pathlib.Path(os.environ['TP819_LAB_DIR']).resolve()
agent='tp-agent-'+os.environ['TP819_PROJECT']
try:
    f=json.loads((root.parent/'private'/'control-state'/'result.json').read_text())
    if type(f.get('state')) is bool and type(f.get('writes')) is int and type(f.get('readbacks')) is int:
        print('DIAG CONTROL synthetic output', f['state'], 'writes', f['writes'], 'independent_readbacks',f['readbacks'])
except (OSError,ValueError,KeyError,TypeError):
    print('DIAG CONTROL synthetic counters unavailable')
allowed={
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
try:
    raw=subprocess.check_output(['docker','exec',agent,'cat','/run/agent/state/state.json.activation'],stderr=subprocess.DEVNULL,text=True,timeout=20)
    row=json.loads(raw).get('instances',{}).get('homematic-local',{})
    cid=row.get('container_id','')
    if not re.fullmatch('[0-9a-f]{64}',cid):
        raise ValueError('unverified container identity')
    observed=subprocess.check_output(['docker','inspect','--format','{{.Id}}',cid],stderr=subprocess.DEVNULL,text=True,timeout=15).strip()
    if observed!=cid:raise ValueError('container mismatch')
    p=subprocess.run(['docker','logs','--tail','500',cid],stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=20)
    counts={item:sum(('P019 control '+phrase) in line for line in p.stdout.splitlines()) for phrase,item in allowed.items()}
    print('DIAG CONTROL fixed counters',json.dumps(counts,sort_keys=True,separators=(',',':')))
except (subprocess.SubprocessError,ValueError,OSError,TypeError):
    print('DIAG CONTROL connector milestones unavailable')
