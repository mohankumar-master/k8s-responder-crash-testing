import base64, json, os, tempfile, yaml, requests
KC = os.environ.get('KUBECONFIG', os.path.expanduser('~/.kube/config'))
class Api:
    def __init__(s):
        c = yaml.safe_load(open(KC)); d = tempfile.mkdtemp(); s.s = requests.Session(); s.s.trust_env = False
        def w(n, v): p = os.path.join(d, n); open(p, 'wb').write(base64.b64decode(v)); return p
        u = c['users'][0]['user']; cl = c['clusters'][0]['cluster']; s.base = cl['server']
        s.s.cert = (w('c', u['client-certificate-data']), w('k', u['client-key-data'])); s.s.verify = w('ca', cl['certificate-authority-data'])
    def __call__(s, m, p, body=None, ct='application/json', **q): return s.s.request(m, s.base + p, data=json.dumps(body) if body is not None else None, headers={'Content-Type': ct}, params=q, timeout=30)
