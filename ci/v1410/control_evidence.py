#!/usr/bin/env python3
"""Fixed synthetic fixture counters only; passive observation is not a readiness gate."""
import json,os,pathlib
private=pathlib.Path(os.environ['TP819_LAB_DIR']).resolve().parent/'private'
try:
    f=json.loads((private/'control-state'/'result.json').read_text())
    if type(f.get('state')) is bool and type(f.get('writes')) is int and type(f.get('readbacks')) is int:
        print('DIAG CONTROL synthetic output',f['state'],'writes',f['writes'],'independent_readbacks',f['readbacks'])
except (OSError,ValueError,KeyError,TypeError):
    print('DIAG CONTROL synthetic counters unavailable')
