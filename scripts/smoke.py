"""Check a running TTGS deployment using the bundled mock Tempo pilot."""
import argparse
import json
import time
from urllib.request import Request,urlopen

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--url',default='http://127.0.0.1:8080')
    parser.add_argument('--start',type=int,default=1764547200)
    args=parser.parse_args()
    def api(path,body=None):
        req=Request(args.url.rstrip('/')+'/api/'+path,data=None if body is None else json.dumps(body).encode(),headers={'Content-Type':'application/json'})
        with urlopen(req,timeout=30) as response: return json.load(response)
    def wait(job):
        deadline=time.monotonic()+240
        while time.monotonic()<deadline:
            status=api('jobs/'+job)
            if status['State']=='complete':return
            if status['State'] not in ('running','queued'):raise RuntimeError(status['Error'] or status['State'])
            time.sleep(.5)
        raise TimeoutError(job)
    if not api('connection')['connected']:raise RuntimeError('Tempo connection failed')
    ds=api('datasets',{'Start':args.start,'End':args.start+12,'Query':'{}','Limit':3})['id']
    wait(ds)
    idx=api('jobs/'+ds+'/index')
    db=next(e['Target'] for e in idx['Edges'] if e['Type']=='db')
    run=api('runs',{'Dataset':ds,'Scenario':{'Name':'Smoke +3 ms','Rules':[{'Target':db,'AdditionalRTTMS':3}]}})['id']
    wait(run)
    rep=api('jobs/'+run+'/report')
    results={e['Name'].removeprefix('test/shop/gateway · '):e['Stats']['P95Change'] for e in rep['Endpoints']}
    expected={'/serial-db':120,'/barriers':24,'/parallel-db':3,'/control':0}
    if rep['Overall']['N']!=11 or any(results.get(k)!=v for k,v in expected.items()):
        raise RuntimeError(f'unexpected mock cohort or replay: {results}')
    t=api('jobs/'+run+'/trace/'+rep['Overall']['Example'])
    print(json.dumps({'dataset':ds,'run':run,'eligible':rep['Overall']['N'],'endpoint_p95_change_ms':expected,'example':t['trace']['Record']['Trace']}))
if __name__=='__main__':main()
