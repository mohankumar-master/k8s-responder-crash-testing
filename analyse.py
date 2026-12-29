"""Builds results/summary.json from simulator output and live records."""
import json,collections,statistics as st,os,glob
J=lambda f:[json.loads(l) for l in open(f)] if os.path.exists(f) else []
s1,s2=J('results/sim1.jsonl'),J('results/sim2.jsonl'); L=[r for r in J('results/live.jsonl') if 'error' not in r]; E=[r for r in J('results/live.jsonl') if 'error' in r]; TM=[r for r in J('results/timing.jsonl') if 'error' not in r]
ST=('script','rerun','inspect','donelog','intentlog','embedded'); MD=('before','after','lost','reject','stale','stalecrash'); o={'strategies':{}}
sim={(r['strategy'],r['faults'],r['pre']):r['violations'] for r in s1}
for s in ST:
    x=[r for r in s1 if r['strategy']==s and r['faults']]; y=[r for r in s2 if r['strategy']==s and r['faults']]; l=[r for r in L if r['strategy']==s]; b=[r for r in s1 if r['strategy']==s and not r['faults']]
    d={'calls':b[0]['calls'][0],'sim':{},'live':{},'inv':dict(collections.Counter(v for r in x for v in r['violations'])),'n':len(x),'viol':sum(bool(r['violations']) for r in x),'dbl':[sum(bool(r['violations']) for r in y),len(y)]}
    for m in MD: q=[r for r in x if r['faults'].endswith(':'+m)]; d['sim'][m]=[sum(bool(r['violations']) for r in q),len(q)]; q=[r for r in l if r['faults'].endswith(':'+m)]; d['live'][m]=[sum(bool(r['violations']) for r in q),len(q)]
    q=[r for r in l if not r['faults']]; d['live']['none']=[sum(bool(r['violations']) for r in q),len(q)]; o['strategies'][s]=d
    t=[r for r in TM if r['strategy']==s and not r['faults'] and r['resp_s']]; c=[r for r in TM if r['strategy']==s and r['faults'] and r['resp_s']]
    if t: d['time']=dict(n=len(t),med=st.median(r['resp_s'] for r in t),q=[st.quantiles([r['resp_s'] for r in t],n=4)[i] for i in (0,2)],leak=st.median(r['leak_s'] for r in t),cfail=sum(r['client_fail'] for r in t)/sum(r['client_n'] for r in t))
    if c: d['ctime']=dict(n=len(c),med=st.median(r['resp_s'] for r in c),leak=st.median(r['leak_s'] for r in c))
dis=[(r['run'],r['strategy'],r['faults'],r['pre'],r['violations'],sim[(r['strategy'],r['faults'],r['pre'])]) for r in L if r['violations']!=sim[(r['strategy'],r['faults'],r['pre'])]]
o.update(live_runs=len(L),errors=len(E),agree=len(L)-len(dis),disagree=dis,scen=len({(r['strategy'],r['faults'],r['pre']) for r in L}),min_ready=min([r['min_ready'] for r in L],default=None),sim1=len(s1),sim2=len(s2))
json.dump(o,open('results/summary.json','w'),indent=1)
if __name__=='__main__':
    for s,d in o['strategies'].items(): print(s,json.dumps(d))
    print(o['live_runs'],o['errors'],o['agree'],o['min_ready']); [print(x) for x in dis]
