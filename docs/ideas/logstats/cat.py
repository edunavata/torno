exec(open('an.py').read())
CATS=[('bash read-via sed/cat/head/tail/awk/ls/find/grep/wc',r'^(sed|cat|head|tail|awk|ls|find|grep|rg|wc|xargs)\b'),
('gofmt',r'^gofmt\b'),('go build/test/vet/run',r'^go (build|test|vet|run|clean)\b'),('make',r'^make\b'),
('write via cat>/printf/echo/python/sed -i/tee',r'^(cat\s*>|printf|echo|python3|sed -i|tee)'),('rm/mv/cp/mkdir/unlink scratch',r'^(rm|mv|cp|mkdir|unlink|rmdir|chmod)\b'),('git',r'^git\b'),('bash ask.sh',r'^bash\b')]
def cat(cmd):
    for n,p in CATS:
        if re.search(p,cmd): return n
    return 'other'
def stats(D):
    out=collections.Counter(); turns=sum(d['turns'] for d in D)
    for d in D:
        for f in [d['f']]:
            pass
    return turns
res={}
for f,L in rows:
    g=grp(L[0]['time']); kd='eval' if '/tmp/torno-eval' in (L[0]['data'].get('cwd') or '') else 'other'
    r=res.setdefault((g,kd),collections.Counter())
    inputs={}; names={}
    for l in L:
        x=l.get('data') or {}
        if l['type']!='message': continue
        if x['role']=='assistant':
            r['turns']+=1
            for c in x.get('tool_calls') or []: inputs[c['id']]=c; 
        elif x['role']=='tool' and x.get('is_error') and 'denied:' in x['content'][:60]:
            c=inputs.get(x['tool_call_id']); 
            if not c: continue
            r['den']+=1
            if c['name']=='bash':
                cmd=re.sub(r'^(cd \S+\s*(&&|;)\s*)+','',c['input'].get('command','').strip()); r['bash:'+cat(cmd)]+=1
            else: r[c['name']+' denied']+=1
        elif x['role']=='tool' and x.get('is_error'):
            c=inputs.get(x['tool_call_id'])
            if c and 'has not been read' in x['content']: r['edit/write before read']+=1
            elif c and 'old_string not found' in x['content']: r['old_string not found']+=1
for k,r in sorted(res.items()):
    t=r['turns']; print(k,'turns',t,'sessions?')
    for n,v in sorted(r.items(),key=lambda z:-z[1]):
        if n!='turns': print('   %-55s %4d  %.1f/100t'%(n,v,100*v/t))
