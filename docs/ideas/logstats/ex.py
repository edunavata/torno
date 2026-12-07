import json,sys
f=sys.argv[1]; names={}
for l in open(f):
    d=json.loads(l); x=d.get('data') or {}
    if d['type']=='meta': print('META',d['time'],x)
    if d['type']!='message': continue
    if x['role']=='user': print('USER:',x['content'][:500].replace('\n',' '))
    elif x['role']=='assistant':
        for c in x.get('tool_calls') or []:
            names[c['id']]=c['name']; print('  CALL',c['name'],json.dumps(c['input'])[:160])
        if x.get('content'): print('  SAY',x['content'][:200].replace('\n',' '))
    else: print('    RES','ERR' if x.get('is_error') else 'ok',x['content'][:200].replace('\n','\\n'))
