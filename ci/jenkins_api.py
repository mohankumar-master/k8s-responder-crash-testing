"""Small client for the Jenkins REST interface (core freestyle jobs only, no plug-ins)."""
import json,os,time,requests
from xml.sax.saxutils import escape
J='http://127.0.0.1:8081'; H=requests.Session(); H.trust_env=False
def crumb():
    r=H.get(J+'/crumbIssuer/api/json'); 
    if r.ok: H.headers[r.json()['crumbRequestField']]=r.json()['crumb']
def job(name,params,shells,artifacts):
    p=''.join(f'<hudson.model.StringParameterDefinition><name>{n}</name><defaultValue>{d}</defaultValue></hudson.model.StringParameterDefinition>' for n,d in params)
    x=f"<?xml version='1.1' encoding='UTF-8'?><project><properties><hudson.model.ParametersDefinitionProperty><parameterDefinitions>{p}</parameterDefinitions></hudson.model.ParametersDefinitionProperty></properties><canRoam>true</canRoam><builders>"+''.join(f'<hudson.tasks.Shell><command>{escape(s)}</command></hudson.tasks.Shell>' for s in shells)+f"</builders><publishers><hudson.tasks.ArtifactArchiver><artifacts>{artifacts}</artifacts><allowEmptyArchive>true</allowEmptyArchive></hudson.tasks.ArtifactArchiver></publishers></project>"
    H.post(f'{J}/job/{name}/doDelete'); r=H.post(f'{J}/createItem?name={name}',data=x.encode(),headers={'Content-Type':'application/xml'}); assert r.ok,(r.status_code,r.text[:300])
def build(name,**p):
    r=H.post(f'{J}/job/{name}/buildWithParameters',data=p); assert r.status_code==201,r.text[:300]; q=r.headers['Location']
    while True:
        j=H.get(q.replace('http://localhost:8081',J)+'api/json').json()
        if j.get('executable'): n=j['executable']['number']; break
        time.sleep(.1)
    while True:
        b=H.get(f'{J}/job/{name}/{n}/api/json').json()
        if not b.get('inProgress',b.get('building')) and b['result']: break
        time.sleep(.15)
    return {'number':n,'result':b['result'],'duration_s':b['duration']/1000}, H.get(f'{J}/job/{name}/{n}/consoleText').text, n
