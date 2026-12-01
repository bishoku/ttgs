"""Publish immutable Parquet tables and register each finished job in PostgreSQL."""
import gzip
import hashlib
import json
import os
from pathlib import Path
import sys
import tempfile
import uuid

SCHEMAS = {
    'traces': {'trace':'VARCHAR','endpoint':'VARCHAR','root':'VARCHAR','reason':'VARCHAR','observed_ns':'BIGINT','baseline_ns':'BIGINT','quality':'JSON'},
    'spans': {'trace':'VARCHAR','span':'VARCHAR','parent':'VARCHAR','service':'VARCHAR','operation':'VARCHAR','start_ns':'BIGINT','end_ns':'BIGINT','kind':'VARCHAR','links':'JSON','dc':'VARCHAR'},
    'calls': {'trace':'VARCHAR','invocation':'VARCHAR','source':'VARCHAR','target':'VARCHAR','kind':'VARCHAR','duration_ns':'BIGINT','paired':'BOOLEAN','failed':'BOOLEAN'},
    'execution_nodes': {'trace':'VARCHAR','node':'BIGINT','span':'VARCHAR','role':'VARCHAR','duration_ns':'BIGINT','charge':'VARCHAR'},
    'execution_edges': {'trace':'VARCHAR','predecessor':'BIGINT','successor':'BIGINT'},
    'critical_paths': {'trace':'VARCHAR','ordinal':'BIGINT','node':'BIGINT','service':'VARCHAR','operation':'VARCHAR'},
    'dependencies': {'source':'VARCHAR','target':'VARCHAR','kind':'VARCHAR','calls':'BIGINT','traces':'BIGINT','errors':'BIGINT','duration_ns':'BIGINT'},
    'trace_results': {'trace':'VARCHAR','endpoint':'VARCHAR','reason':'VARCHAR','baseline_ms':'DOUBLE','simulated_ms':'DOUBLE','weight':'DOUBLE','block':'BIGINT','hits':'JSON'},
    'service_results': {'name':'VARCHAR','stats':'JSON'},
    'endpoint_results': {'name':'VARCHAR','stats':'JSON'},
    'summary': {'dataset':'VARCHAR','engine':'VARCHAR','scenario_hash':'VARCHAR','stats':'JSON','excluded':'JSON'}
}

def load(path):
    if path.suffix == '.gz':
        with gzip.open(path, 'rt') as f:
            return json.load(f)
    return json.loads(path.read_text())

def checksum(path):
    with path.open('rb') as file:
        return hashlib.file_digest(file, 'sha256').hexdigest()

def baseline(dag):
    if dag['Reason']:
        return None, []
    nodes = dag['Nodes']
    finish, parents = [], []
    for node in nodes:
        prev = max(node['Pred'] or [], key=finish.__getitem__, default=None)
        parents.append(prev)
        finish.append((finish[prev] if prev is not None else 0) + node['NS'])
    end = dag['Response']
    path = []
    while end is not None:
        path.append(end)
        end = parents[end]
    return finish[dag['Response']], list(reversed(path))

def dataset_rows(folder):
    for path in sorted((folder/'compiled').glob('*.json.gz')):
        artifact = load(path)
        r, d = artifact['Record'], artifact['DAG']
        tid = r['Trace']
        ns, critical = baseline(d)
        yield 'traces', [tid,r['Endpoint'],r['Root'],d['Reason'],d['Observed'],ns,r['Quality']]
        for s in r['Spans'].values():
            yield 'spans',[tid,s['ID'],s['Parent'],s['Service'],s['Op'],s['Start'],s['End'],s['Kind'],s['Links'],s['DC']]
        for c in r['Calls'] or []:
            yield 'calls',[tid,c['ID'],c['Source'],c['Target'],c['Type'],c['Duration'],c['Paired'],c['Failed']]
        for i,n in enumerate(d['Nodes'] or []):
            yield 'execution_nodes',[tid,i,n['Span'],n['Role'],n['NS'],n['Charge']]
            for prev in n['Pred'] or []:
                yield 'execution_edges',[tid,prev,i]
        for i,k in enumerate(critical):
            n=d['Nodes'][k]
            yield 'critical_paths',[tid,i,k,n['Service'],n['Op']]
    for e in load(folder/'index.json')['Edges']:
        yield 'dependencies',[e['Source'],e['Target'],e['Type'],e['Count'],e['Traces'],e['Errors'],e['DurationNS']]

def result_rows(folder):
    for path in sorted((folder/'results').glob('*.json.gz')):
        row=load(path)
        s=row['Sample']
        yield 'trace_results',[path.name.split('.')[0],s['Endpoint'],row['Reason'],s['B'],s['S'],s['W'],s['Block'],row['Hits']]
    report=load(folder/'summary.json')
    for key,table in [('Services','service_results'),('Endpoints','endpoint_results')]:
        for s in report[key]:
            yield table,[s['Name'],s['Stats']]
    yield 'summary',[report['Dataset'],report['Engine'],report['ScenarioHash'],report['Overall'],report['Excluded']]

def parquet(folder,job):
    import duckdb
    from contextlib import ExitStack
    dataset=job['Kind']=='dataset'
    tables=list(SCHEMAS)[:7] if dataset else list(SCHEMAS)[7:]
    target=folder/'analytics'
    target.mkdir(exist_ok=True)
    manifest_path=target/'manifest.json'
    if manifest_path.exists():
        manifest=load(manifest_path)
        if all(checksum(target/p['file']) == p['sha256'] for p in manifest['parts']):
            return manifest
    with tempfile.TemporaryDirectory(dir=target) as scratch:
        work=Path(scratch)
        with ExitStack() as stack:
            files={k:stack.enter_context((work/(k+'.ndjson')).open('w')) for k in tables}
            for k,values in (dataset_rows(folder) if dataset else result_rows(folder)):
                files[k].write(json.dumps(dict(zip(SCHEMAS[k], values, strict=True)))+'\n')
        parts=[]
        with duckdb.connect() as db:
            db.execute("SET memory_limit='512MB'")
            for name in tables:
                schema=SCHEMAS[name]
                path=work/(name+'.ndjson')
                if path.stat().st_size:
                    source=db.read_json(str(path),columns=schema,format='newline_delimited')
                else:
                    source=db.sql('select '+','.join('NULL::'+t+' as "'+k+'"' for k,t in schema.items())+' where false')
                part=work/(name+'.parquet')
                source.write_parquet(str(part),compression='zstd')
                parts.append({'file':part.name,'sha256':checksum(part),'rows':db.read_parquet(str(part)).count('*').fetchone()[0]})
            if dataset:
                calls=db.read_parquet(str(work/'calls.parquet')).count('*').fetchone()[0]
                edges=db.sql("select coalesce(sum(calls),0) from read_parquet(?)",params=[str(work/'dependencies.parquet')]).fetchone()[0]
                if calls!=edges:
                    raise ValueError('dependency and invocation counts differ')
        generation=uuid.uuid4().hex
        (target/generation).mkdir()
        for p in parts:
            name=p['file']
            (work/name).replace(target/generation/name)
            p['file']=generation+'/'+name
        manifest={'version':1,'tenant':job['Tenant'],'job':job['ID'],'engine':job['Engine'],'parts':parts}
        pending=work/'manifest.json'
        pending.write_text(json.dumps(manifest,sort_keys=True))
        pending.replace(manifest_path)
        return manifest

def register(folder,job):
    import psycopg
    from admin import verified_manifest, verify_registration
    from psycopg.types.json import Jsonb
    payload=load(folder/('summary.json' if job['Kind']=='run' else 'index.json'))
    manifest=verified_manifest(folder/'analytics', job['Tenant'], job['ID'])
    with psycopg.connect(os.environ['DATABASE_URL'],connect_timeout=10) as conn:
        # Serialize first-time schema creation across the two job workers.
        conn.execute("select pg_advisory_xact_lock(84712251)")
        conn.execute("""create table if not exists ttgs_publications(
            tenant text not null, job_id text not null, dataset_id text not null, kind text not null,
            engine text not null, created_at timestamptz not null, spec jsonb not null,
            manifest jsonb not null, report jsonb not null, primary key(tenant,job_id))""")
        conn.execute("""insert into ttgs_publications values(%s,%s,%s,%s,%s,%s,%s,%s,%s)
            on conflict(tenant,job_id) do update set manifest=excluded.manifest,report=excluded.report""",
            (job['Tenant'],job['ID'],job['Dataset'] or job['ID'],job['Kind'],job['Engine'],job['Started'],
             Jsonb(job['Spec'] if job['Kind']=='dataset' else job['Scenario']),Jsonb(manifest),Jsonb(payload)))
        verify_registration(conn, manifest)

if __name__=='__main__':
    folder=Path(sys.argv[1]).resolve()
    job=load(folder/'job.json')
    parquet(folder,job)
    register(folder,job)
