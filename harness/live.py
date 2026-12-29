"""Replays crash-point scenarios on the live cluster. Every run uses a fresh namespace; the verdict comes from an observer that is
independent of the responder: API state sampled every 0.1 s, traffic from the suspect to an outside listener, and client requests to the Service."""
import base64, json, os, random, subprocess, sys, threading, time
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from kube import Api, KC
A = Api(); IMG = 'lab/agent:1'; DEADLINE = 45
def get(p): return A('GET', p)
def post(p, o): r = A('POST', p, o); assert r.status_code in (201, 409), r.text; return r
class Probe:
    """persistent TCP prober inside a pod; records (time, ok) every 0.1 s"""
    def __init__(s, ns, pod, addr, t=90):
        s.p = subprocess.Popen(['kubectl', '--kubeconfig', KC, 'exec', '-i', '-n', ns, pod, '--', '/agent', 'probe'], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, bufsize=0)
        s.a, s.t, s.log, s.on = addr, t, [], True; s.th = threading.Thread(target=s.run, daemon=True); s.th.start()
    def run(s):
        try:
            while s.on:
                t = time.time(); s.p.stdin.write((json.dumps({'t': s.t, 'p': [{'i': 1, 'a': s.a}]}) + '\n').encode()); l = s.p.stdout.readline()
                if not l: break
                s.log.append((t, json.loads(l)['1'])); time.sleep(max(0, .1 - (time.time() - t)))
        except Exception: pass
    def stop(s): s.on = False; s.p.kill(); s.th.join(3); return s.log
def podspec(img, args, uid=65532): return {'terminationGracePeriodSeconds': 0, 'containers': [{'name': 'c', 'image': img, 'imagePullPolicy': 'Never', 'args': args, 'resources': {'requests': {'cpu': '5m', 'memory': '12Mi'}}}]}
def setup():
    for n in ('target', 'client'):
        post('/api/v1/namespaces/observer/pods', {'apiVersion': 'v1', 'kind': 'Pod', 'metadata': {'name': n}, 'spec': {**podspec(IMG, ['serve', '8080']), 'nodeName': 'k3s-w2'}})
    while True:
        j = [get('/api/v1/namespaces/observer/pods/' + n).json()['status'] for n in ('target', 'client')]
        if all(any(c['type'] == 'Ready' and c['status'] == 'True' for c in x.get('conditions', [])) for x in j): return j[0]['podIP']
        time.sleep(.3)
def node_reset(pre):
    for n in ('k3s-w1', 'k3s-w2'):
        o = get('/api/v1/nodes/' + n).json(); an = {k: None for k in o['metadata'].get('annotations', {}) if k.startswith('containment.lab/')}
        A('PATCH', '/api/v1/nodes/' + n, {'metadata': {'annotations': an}, 'spec': {'unschedulable': True if (pre and n == 'k3s-w1') else None}}, 'application/merge-patch+json')
def responder(ns, name, strat, faults, sus, inc):
    env = {'STRATEGY': strat, 'FAULTS': faults, 'INC': inc, 'NS': ns, 'POD': sus['metadata']['name'], 'UID_': sus['metadata']['uid'], 'NODE': sus['spec']['nodeName'], 'DEP': 'shop', 'SECRET': 'cred'}
    s = podspec(os.environ.get('RESPONDER_IMAGE', 'lab/responder:1'), []); s['containers'][0].pop('args'); s['containers'][0]['env'] = [{'name': k, 'value': v} for k, v in env.items()]; s['containers'][0]['volumeMounts'] = [{'name': 's', 'mountPath': '/state'}]
    s.update({'volumes': [{'name': 's', 'emptyDir': {}}], 'securityContext': {'fsGroup': 65532}, 'serviceAccountName': 'responder', 'restartPolicy': 'Never' if strat == 'script' else 'OnFailure', 'nodeName': 'k3s-w2'})
    post(f'/api/v1/namespaces/{ns}/pods', {'apiVersion': 'v1', 'kind': 'Pod', 'metadata': {'name': name, 'labels': {'role': 'responder'}}, 'spec': s})
def run(k, strat, faults, pre, target):
    ns, inc = f'cp-{k}', 'inc1'; node_reset(False)
    post('/api/v1/namespaces', {'metadata': {'name': ns, 'labels': {'crashplay': 'run'}}})
    while get(f'/api/v1/namespaces/{ns}/serviceaccounts/default').status_code != 200: time.sleep(.1)
    post(f'/api/v1/namespaces/{ns}/serviceaccounts', {'metadata': {'name': 'responder'}})
    post('/apis/rbac.authorization.k8s.io/v1/clusterrolebindings', {'metadata': {'name': ns, 'labels': {'crashplay': 'run'}}, 'subjects': [{'kind': 'ServiceAccount', 'name': 'responder', 'namespace': ns}], 'roleRef': {'apiGroup': 'rbac.authorization.k8s.io', 'kind': 'ClusterRole', 'name': 'containment-responder'}})
    old = base64.b64encode(b'compromised').decode()
    post(f'/api/v1/namespaces/{ns}/secrets', {'metadata': {'name': 'cred'}, 'data': {'token': old}})
    post(f'/apis/containment.lab/v1/namespaces/{ns}/incidents', {'apiVersion': 'containment.lab/v1', 'kind': 'Incident', 'metadata': {'name': inc}, 'phase': 'Open'})
    ps = podspec(IMG, ['serve', '8080']); ps['containers'][0]['readinessProbe'] = {'tcpSocket': {'port': 8080}, 'periodSeconds': 1}
    ps['topologySpreadConstraints'] = [{'maxSkew': 1, 'topologyKey': 'kubernetes.io/hostname', 'whenUnsatisfiable': 'ScheduleAnyway', 'labelSelector': {'matchLabels': {'app': 'shop'}}}]
    post(f'/apis/apps/v1/namespaces/{ns}/deployments', {'metadata': {'name': 'shop'}, 'spec': {'replicas': 2, 'selector': {'matchLabels': {'app': 'shop'}}, 'strategy': {'rollingUpdate': {'maxSurge': 1, 'maxUnavailable': 0}}, 'template': {'metadata': {'labels': {'app': 'shop'}, 'annotations': {'cred': old}}, 'spec': ps}}})
    vip = post(f'/api/v1/namespaces/{ns}/services', {'metadata': {'name': 'shop'}, 'spec': {'selector': {'app': 'shop'}, 'ports': [{'port': 80, 'targetPort': 8080}]}}).json()['spec']['clusterIP']
    rdy = lambda p: any(c['type'] == 'Ready' and c['status'] == 'True' for c in p['status'].get('conditions', []))
    pods = lambda: get(f'/api/v1/namespaces/{ns}/pods').json()['items']
    for _ in range(200):
        P = [p for p in pods() if rdy(p)]
        if len(P) == 2: break
        time.sleep(.1)
    sus = next((p for p in P if p['spec']['nodeName'] == 'k3s-w1'), P[0]); uid = sus['metadata']['uid']; node = sus['spec']['nodeName']
    if pre: A('PATCH', '/api/v1/nodes/' + node, {'spec': {'unschedulable': True}}, 'application/merge-patch+json')
    leak = Probe(ns, sus['metadata']['name'], target + ':8080'); cli = Probe('observer', 'client', vip + ':80', 300)
    while len(leak.log) < 3 or len(cli.log) < 3: time.sleep(.05)
    t0 = time.time(); responder(ns, 'responder-a', strat, faults, sus, inc); second = 'stale' in faults; started = False
    minready, tdone, states = 9, None, {}
    while time.time() - t0 < DEADLINE:
        P = pods(); minready = min(minready, sum(1 for p in P if p['metadata'].get('labels', {}).get('app') == 'shop' and rdy(p)))
        rs = [p for p in P if p['metadata'].get('labels', {}).get('role') == 'responder']; states = {p['metadata']['name']: p['status']['phase'] for p in rs}
        if second and not started:
            r = A('GET', f'/api/v1/namespaces/{ns}/pods/responder-a/log')
            if r.status_code == 200 and 'FAULT stale' in r.text: responder(ns, 'responder-b', strat, '', sus, inc); started = True
        elif rs and all(v in ('Succeeded', 'Failed') for v in states.values()): tdone = time.time(); break
        time.sleep(.08)
    settle = time.time()
    while time.time() - settle < 8:   # let the Deployment converge before judging the final state
        d = get(f'/apis/apps/v1/namespaces/{ns}/deployments/shop').json(); st = d['status']
        if st.get('observedGeneration') == d['metadata']['generation'] and st.get('readyReplicas') == st.get('replicas') == d['spec']['replicas'] == st.get('updatedReplicas'): break
        time.sleep(.2)
    L, C = leak.stop(), cli.stop(); P = pods(); v = []
    if any(p['metadata']['uid'] == uid for p in P): v.append('containment')
    if minready < 1: v.append('availability')
    if d['spec']['replicas'] != 2: v.append('capacity')
    if bool(get('/api/v1/nodes/' + node).json()['spec'].get('unschedulable')) != pre: v.append('node')
    if get(f'/apis/networking.k8s.io/v1/namespaces/{ns}/networkpolicies').json()['items']: v.append('policy')
    tok = get(f'/api/v1/namespaces/{ns}/secrets/cred').json()['data']['token']
    if tok == old or tok != d['spec']['template']['metadata']['annotations'].get('cred'): v.append('credential')
    ev = get(f'/api/v1/namespaces/{ns}/configmaps/evidence-{inc}')
    if ev.status_code != 200 or ev.json()['data'].get('uid') != uid: v.append('evidence')
    if get(f'/apis/containment.lab/v1/namespaces/{ns}/incidents/{inc}').json().get('phase') != 'Closed': v.append('closure')
    tr = {n: A('GET', f'/api/v1/namespaces/{ns}/pods/{n}/log').text.splitlines() for n in states}
    ok = [t for t, o in L if o and t > t0]; restarts = {p['metadata']['name']: p['status']['containerStatuses'][0]['restartCount'] for p in P if p['metadata']['name'] in states and p['status'].get('containerStatuses')}
    during = [o for t, o in C if t >= t0]
    rec = {'run': k, 'strategy': strat, 'faults': faults, 'pre': pre, 'violations': sorted(v), 'done': tdone is not None, 'phases': states, 'restarts': restarts, 'resp_s': round(tdone - t0, 3) if tdone else None,
           'leak_s': round(max(ok) - t0, 3) if ok else 0, 'min_ready': minready, 'client_n': len(during), 'client_fail': during.count(0), 'trace': tr}
    A('DELETE', '/api/v1/namespaces/' + ns); A('DELETE', '/apis/rbac.authorization.k8s.io/v1/clusterrolebindings/' + ns); node_reset(False); return rec
def plan():
    calls, P = {}, []
    for l in open(os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'results', 'sim1.jsonl')):
        r = json.loads(l)
        if not r['faults']: P += [(r['strategy'], '', r['pre'])] * (12 if not r['pre'] else 2)
        else:
            m, st = r['faults'].split(':')[1], r['strategy']
            if (m == 'after' or (m == 'before' and not r['pre'])) and not (st == 'script' and r['pre']): P.append((st, r['faults'], r['pre']))
            if m == 'stale' and not r['pre'] and st in ('donelog', 'intentlog', 'embedded'): P.append((st, r['faults'], False))
            if m == 'stalecrash' and not r['pre'] and st == 'embedded': P.append((st, r['faults'], False))
    random.Random(11).shuffle(P); return P
if __name__ == '__main__':
    tgt = setup()
    if sys.argv[1] == 'timing':   # fault-free and mid-playbook crash runs in random order on an otherwise idle cluster
        P = [(s, f, False) for s in ('script', 'rerun', 'inspect', 'donelog', 'intentlog', 'embedded') for f in [''] * 15 + ([] if s == 'script' else [{'donelog': '9:after', 'intentlog': '10:after'}.get(s, '5:after')] * 10)]; random.Random(3).shuffle(P); sys.argv[1] = 'results/timing'
    else: P = plan() if sys.argv[1] == 'all' else [tuple(json.loads(x)) for x in sys.argv[2:]]
    base = int(os.environ.get('BASE', 0)); out = open(sys.argv[1] + '.jsonl' if sys.argv[1] != 'all' else 'results/live.jsonl', 'a')
    print(len(P), 'runs', flush=True)
    for i, (s, f, p) in enumerate(P[int(os.environ.get('SKIP', 0)):]):
        try: r = run(f'{base + i + int(os.environ.get("SKIP", 0))}', s, f, p, tgt)
        except Exception as e: r = {'run': i, 'strategy': s, 'faults': f, 'pre': p, 'error': repr(e)[:300]}
        out.write(json.dumps(r) + '\n'); out.flush()
