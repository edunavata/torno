import json,glob,os,collections,datetime
rows=[]
for f in glob.glob(os.path.expanduser('~/.local/state/torno/sessions/*/*.jsonl')):
    L=[]
    for l in open(f):
        try:L.append(json.loads(l))
        except: pass
    if not L or L[0]['type']!='meta': continue
    rows.append((f,L))
