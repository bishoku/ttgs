"""Offline retention and publication verification for the configured tenant/source."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import psycopg

def verified_manifest(directory, tenant, job_id):
    manifest = json.loads((directory/'manifest.json').read_text())
    if manifest['job'] != job_id or manifest['tenant'] != tenant or not manifest['parts']:
        raise ValueError('metadata mismatch')
    for part in manifest['parts']:
        with (directory/part['file']).open('rb') as f:
            if hashlib.file_digest(f, 'sha256').hexdigest() != part['sha256']:
                raise ValueError(part['file'])
    return manifest

def verify_registration(conn, manifest):
    row = conn.execute('select manifest from ttgs_publications where tenant=%s and job_id=%s',
                       (manifest['tenant'], manifest['job'])).fetchone()
    if not row or row[0] != manifest:
        raise ValueError('metadata mismatch')

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('action',choices=['verify','purge'])
    parser.add_argument('id')
    parser.add_argument('--apply',action='store_true')
    args=parser.parse_args()
    if not re.fullmatch('[0-9a-f]{32}',args.id):parser.error('invalid job ID')
    tenant=os.environ.get('TEMPO_TENANT','')
    source=os.environ.get('TEMPO_URL','http://mocktempo:3200')
    root=Path(os.environ.get('DATA_DIR','/data'))/hashlib.sha256((tenant+'\0'+source).encode()).hexdigest()
    with psycopg.connect(os.environ['DATABASE_URL']) as conn:
        if args.action=='verify':
            manifest = verified_manifest(root/args.id/'analytics', tenant, args.id)
            verify_registration(conn, manifest)
            print('verified', args.id, len(manifest['parts']), 'parts')
            return
        job=root/args.id/'job.json'
        if not job.is_file() or json.loads(job.read_text())['Kind']!='dataset':raise ValueError('dataset required')
        selected=[args.id]
        for path in root.glob('*/job.json'):
            item=json.loads(path.read_text())
            if item['Dataset']==args.id:selected.append(item['ID'])
        print('dataset and dependent runs:',*selected)
        if not args.apply:return
        conn.execute('delete from ttgs_publications where tenant=%s and dataset_id=%s',(tenant,args.id))
        conn.commit()
        # Remove the dataset last, so an interrupted cleanup can be resumed.
        for job_id in reversed(selected):shutil.rmtree(root/job_id)
if __name__=='__main__':main()
