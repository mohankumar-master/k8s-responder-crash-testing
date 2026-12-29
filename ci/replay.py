"""Creates the Jenkins job 'playbook-gate' and replays ten seeded regressions and five harmless commits (three builds each)."""
import sys,os,json,random,subprocess
sys.path.insert(0,os.path.dirname(os.path.abspath(__file__))); from regressions import R,apply; from jenkins_api import *
HERE=os.path.dirname(os.path.dirname(os.path.abspath(__file__))); G='/home/claude/work/responder-commits'
OK=[('C1','longer pause between retries',"200 * time.Millisecond)\n	}\n	return e","250 * time.Millisecond)\n	}\n	return e"),('C2','comment reworded','// 8 delete the suspect','// 8 remove the suspect pod'),('C3','additional evidence field','"started": str(p, "status", "startTime")','"started": str(p, "status", "startTime"), "podIP": str(p, "status", "podIP")'),
    ('C4','policy carries a label for auditing','M{"name": "quarantine-" + r.i.ID}, "spec"','M{"name": "quarantine-" + r.i.ID, "labels": M{"incident": r.i.ID}}, "spec"'),('C5','longer credential','b := make([]byte, 8)','b := make([]byte, 16)')]
def git(*a): return subprocess.run(['git','-C',G,*a],check=True,capture_output=True,text=True).stdout.strip()
if __name__=='__main__':
    crumb(); os.makedirs(G,exist_ok=True); subprocess.run(['git','init','-q','-b','main',G],check=True); git('config','user.email','lab@example.org'); git('config','user.name','lab')
    for f in ('client.go','main.go','playbook.go','sim.go','go.mod'): open(f'{G}/{f}','w').write(open(f'{HERE}/responder/{f}').read())
    git('add','-A'); git('commit','-qm','responder'); src=open(f'{G}/playbook.go').read(); C=[]
    for i,d,a,b in OK: assert src.count(a)==1,(i,src.count(a))
    for i,d,new in [(i,d,apply(src,i)) for i,d,_,_ in R]+[(i,d,src.replace(a,b)) for i,d,a,b in OK]:
        git('checkout','-q','-B',i,'main'); open(f'{G}/playbook.go','w').write(new); git('commit','-qam',f'{i}: {d}'); C.append((i,d,git('rev-parse','HEAD')))
    git('checkout','-q','main'); s=[f'export PATH=/usr/local/go/bin:$PATH GOCACHE=/tmp/gocache GOFLAGS=-mod=mod KUBECONFIG=/root/.kube/config; {HERE}/ci/gate.sh {st} $WORKSPACE/src' for st in ('build','faultfree','explore','image','smoke')]
    job('playbook-gate',[('COMMIT','')],[f'rm -rf src *.txt *.jsonl; mkdir src; git -C {G} archive $COMMIT | tar x -C src']+s,'stages.txt,smoke.jsonl')
    P=[(c,k) for c in C for k in range(3)]; random.Random(8).shuffle(P); out=open(f'{HERE}/results/ci.jsonl','w')
    for (i,d,sha),k in P:
        r,log,n=build('playbook-gate',COMMIT=sha); st=[l.split() for l in H.get(f'{J}/job/playbook-gate/{n}/artifact/stages.txt').text.splitlines()]
        out.write(json.dumps({'id':i,'desc':d,'sha':sha,'rep':k,**r,'stages':[[a,float(b),int(c)] for a,b,c in st],'log':[l for l in log.splitlines() if 'violat' in l]})+'\n'); out.flush()
