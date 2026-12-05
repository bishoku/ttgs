"""Load the same golden pilot into the optional real Tempo lab at a recent UTC epoch."""
import gzip
import hashlib
import json
import sys
import time
from urllib.request import Request,urlopen
from urllib.error import URLError

def wait(fn,seconds=120):
    until=time.monotonic()+seconds
    while time.monotonic()<until:
        try:
            if fn():return
        except (URLError,TimeoutError):pass
        time.sleep(1)
    raise TimeoutError('Tempo did not become ready or searchable')

def main():
    wait(lambda:urlopen('http://tempo:3200/ready',timeout=3).status==200)
    start=int(time.time())-20
    kinds={'SPAN_KIND_SERVER':2,'SPAN_KIND_CLIENT':3,'SPAN_KIND_INTERNAL':1,'SPAN_KIND_PRODUCER':4,'SPAN_KIND_CONSUMER':5}
    expected=set()
    with gzip.open(sys.argv[1],'rt') as f:
        for line in f:
            trace=json.loads(line)['trace']
            for b in trace['resourceSpans']:
                for scope in b['scopeSpans']:
                    for s in scope['spans']:
                        s['traceId']=hashlib.sha256((str(start)+'-'+s['traceId']).encode()).hexdigest()[:32]
                        expected.add(s['traceId'])
                        s['kind']=kinds[s['kind']]
                        s.pop('status',None)
                        for link in s.get('links',[]):
                            link['traceId']=s['traceId']
                        for key in ('startTimeUnixNano','endTimeUnixNano'):
                            s[key]=str(int(s[key])+(start-1764547200)*10**9)
            req=Request('http://tempo:4318/v1/traces',data=json.dumps(trace).encode(),headers={'Content-Type':'application/json'})
            with urlopen(req,timeout=10) as resp:
                result=json.loads(resp.read() or '{}')
                if int((result.get('partialSuccess') or {}).get('rejectedSpans',0)):raise ValueError('Tempo rejected pilot spans')
    def searchable():
        with urlopen(f'http://tempo:3200/api/search?start={start}&end={start+30}&limit=100',timeout=5) as resp:
            return expected.issubset(t['traceID'].zfill(32) for t in json.load(resp).get('traces',[]))
    wait(searchable)
    print(f'python3 scripts/smoke.py --start {start}')
if __name__=='__main__':main()
