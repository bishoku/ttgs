"""Check the bundled pilot through a running TTGS deployment and its Tempo source."""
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
    eligible = rep['Overall']['N']
    excluded = rep['Excluded']
    # Tempo search can include boundary candidates outside the half-open cohort.
    in_window_exclusions = {k: v for k, v in excluded.items() if k != 'out-of-range'}
    if eligible != 11 or in_window_exclusions != {'orphan': 1} or any(results.get(k) != v for k, v in expected.items()):
        raise RuntimeError(f'unexpected pilot results: eligible={eligible}, excluded={excluded}, endpoints={results}')
    example = rep['Overall']['Example']
    detail = api('jobs/'+run+'/trace/'+example)
    if detail['trace']['Record']['Trace'] != example:
        raise RuntimeError('trace detail does not match the report example')
    print(json.dumps({'dataset': ds, 'run': run, 'eligible': eligible, 'excluded': excluded,
                      'endpoint_p95_change_ms': {k: results[k] for k in expected}, 'example': example}))
if __name__=='__main__':main()
