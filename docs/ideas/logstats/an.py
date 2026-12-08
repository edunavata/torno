exec(open('load.py').read())
import re,statistics as st
CUT='2026-12-07T01:00:00'
def grp(t): return 'AFTER' if t>=CUT else 'BEFORE'
def norm(s):
    s=re.sub(r'/home/[^/\s]+/\S+','<path>',s); s=re.sub(r'\d+','N',s); return s[:110]
S={'BEFORE':[], 'AFTER':[]}
for f,L in rows:
    g=grp(L[0]['time']); d=dict(f=f,id=os.path.basename(f)[:8],cwd=L[0]['data'].get('cwd'),model=L[0]['data'].get('model'),
      turns=0,tools=collections.Counter(),errs=collections.Counter(),errmsg=collections.Counter(),den=collections.Counter(),denfam=collections.Counter(),
      inp=0,out=0,cached=0,cost=0.0,hasusage=False,end=None,sym=0,outline=0,usageturns=0,nden=0,nerr=0,reads=collections.Counter(),rep=0,bashnames=collections.Counter())
    names={}; inputs={}
    for l in L:
        t=l['type']; x=l.get('data') or {}
        if t=='message':
            if x['role']=='assistant':
                d['turns']+=1
                for c in x.get('tool_calls') or []:
                    names[c['id']]=c['name']; inputs[c['id']]=c['input']; d['tools'][c['name']]+=1
                    if c['name']=='read':
                        if c['input'].get('symbol'): d['sym']+=1
                        k=(c['input'].get('path'),c['input'].get('offset'),c['input'].get('limit'),c['input'].get('symbol'))
                        if d['reads'][k]: d['rep']+=1
                        d['reads'][k]+=1
            elif x['role']=='tool' and x.get('is_error'):
                n=names.get(x.get('tool_call_id'),'?'); c=x['content']
                if 'denied:' in c[:60]:
                    d['nden']+=1
                    cls='approval' if 'requires approval' in c else 'norule' if 'no rule allows' in c else 'outside' if 'outside the working' in c else 'protected' if 'protected' in c else 'planmode' if 'plan mode' in c else 'other'
                    d['den'][(n,cls)]+=1
                    if n=='bash':
                        cmd=inputs[x['tool_call_id']].get('command','').strip(); cmd=re.sub(r'^(cd \S+\s*(&&|;)\s*)+','',cmd)
                        w=cmd.split()[:1]; d['denfam'][w[0] if w else '']+=1
                else:
                    d['nerr']+=1; d['errs'][n]+=1; d['errmsg'][(n,norm(c.strip().split('\n')[0] if c.strip() else c))]+=1
        elif t=='usage':
            d['hasusage']=True; d['usageturns']+=1; d['inp']+=x['input_tokens']; d['out']+=x['output_tokens']; d['cached']+=x['cached_tokens']; d['cost']+=x['cost_usd']
        elif t=='end': d['end']=x['reason']
    d['outline']=d['tools']['outline']
    S[g].append(d)
