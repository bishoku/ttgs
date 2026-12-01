"""Controlled echo-link experiment. Delay exists only in the forwarding relay."""
import argparse
import concurrent.futures
import json
import math
import random
import socket
import statistics
import subprocess
import threading
import time

def pair(transport):
    if transport=='unix':
        return socket.socketpair()
    with socket.socket() as listener:
        listener.bind(('127.0.0.1',0))
        listener.listen()
        client=socket.create_connection(listener.getsockname())
        peer,_=listener.accept()
        for s in (client,peer):
            s.setsockopt(socket.IPPROTO_TCP,socket.TCP_NODELAY,1)
        return client,peer

class Link:
    def __init__(self, transport):
        self.client,proxy=pair(transport)
        upstream,server=pair(transport)
        self.sockets=[self.client,proxy,upstream,server]
        self.delay=0
        def echo():
            while server.recv(1):
                server.sendall(b'x')
        def relay():
            while proxy.recv(1):
                if self.delay: time.sleep(self.delay/2000)
                upstream.sendall(b'x')
                if not upstream.recv(1): break
                if self.delay: time.sleep(self.delay/2000)
                proxy.sendall(b'x')
        self.threads=[]
        for fn in (echo,relay):
            thread=threading.Thread(target=fn,daemon=True)
            thread.start()
            self.threads.append(thread)
    def call(self):
        self.client.sendall(b'x')
        if not self.client.recv(1): raise RuntimeError("link closed")
    def close(self):
        self.client.shutdown(socket.SHUT_WR)
        self.threads[1].join()
        self.sockets[2].shutdown(socket.SHUT_WR)
        self.threads[0].join()
        for s in self.sockets: s.close()

def elapsed(fn):
    start=time.perf_counter_ns()
    fn()
    return (time.perf_counter_ns()-start)/1e6

def q(samples,p):
    return sorted(samples)[max(0,math.ceil(p*len(samples))-1)]

def main():
    p=argparse.ArgumentParser()
    p.add_argument('--predictor',required=True)
    p.add_argument('--transport',choices=['tcp','unix'],default='tcp')
    p.add_argument('--blocks',type=int,default=5)
    p.add_argument('--samples',type=int,default=6)
    args=p.parse_args()
    if args.blocks<5 or args.samples<1: p.error('at least five blocks and one sample required')
    links=[Link(args.transport) for _ in range(11)]
    rows=[]
    with concurrent.futures.ThreadPoolExecutor(max_workers=10) as pool:
        try:
            for block in range(args.blocks):
                for delay in [0,2,5,10]:
                    phases={}
                    for d,tag in ([(0,'base'),(delay,'changed')] if block%2==0 else [(delay,'changed'),(0,'base')]):
                        for link in links[:10]: link.delay=d
                        # Calibration observations are excluded from endpoint measurements.
                        calibration=[elapsed(links[0].call) for _ in range(12)]
                        samples={'serial-db':[],'parallel-db':[],'control':[]}
                        for _ in range(args.samples):
                            samples['serial-db'].append(elapsed(lambda:[links[0].call() for _ in range(40)]))
                            samples['parallel-db'].append(elapsed(lambda:list(pool.map(lambda link:link.call(),links[:10]))))
                            samples['control'].append(elapsed(links[10].call))
                        phases[tag]={'link_ms':statistics.median(calibration),'samples':samples}
                    measured=phases['changed']['link_ms']-phases['base']['link_ms']
                    predicted=json.loads(subprocess.check_output([args.predictor,str(max(0,measured))]))
                    rows.append(dict(block=block,configured_ms=delay,measured_ms=measured,predicted=predicted,phases=phases))
        finally:
            for link in links: link.close()
    rng=random.Random(42)
    summary=[]
    for d in (0,2,5,10):
        blocks=[r for r in rows if r['configured_ms']==d]
        for name in ('serial-db','parallel-db','control'):
            for percentile in (.5,.95):
                def change(selected):
                    return q([x for b in selected for x in b['phases']['changed']['samples'][name]],percentile)-q([x for b in selected for x in b['phases']['base']['samples'][name]],percentile)
                observed=change(blocks)
                prediction=statistics.mean(b['predicted'][name] for b in blocks)
                interval=[change(rng.choices(blocks,k=len(blocks))) for _ in range(200)]
                summary.append(dict(target_ms=d,endpoint=name,q=percentile,observed_ms=observed,predicted_ms=prediction,
                    absolute_error_ms=abs(observed-prediction),ci95_ms=[q(interval,.025),q(interval,.975)],within_error_gate=abs(observed-prediction)<=max(2,abs(observed)*.2)))
    print(json.dumps(dict(transport=args.transport,blocks=args.blocks,samples_per_block=args.samples,summary=summary,raw=rows),indent=2))
if __name__=='__main__': main()
