"""Start PostgreSQL only inside a newly generated Plost benchmark root."""
import argparse
import os
import pathlib
import subprocess

p=argparse.ArgumentParser()
p.add_argument('--bin',required=True,help='PostgreSQL bin directory containing initdb and pg_ctl')
p.add_argument('--root',required=True,help='Existing private generated study root, with retained input')
a=p.parse_args()
root=pathlib.Path(os.path.abspath(a.root))
if not root.name.startswith('plost-duckdb-study.') or not (root/'shared-events-3000000.jsonl').is_file():
    raise SystemExit('Use only a private generated study root with the retained synthetic input')
if (root/'pgdata').exists():
    raise SystemExit('Refusing existing PostgreSQL data directory')
bin=pathlib.Path(a.bin).resolve(strict=True)
r=subprocess.run([str(bin/'initdb'),'-D',str(root/'pgdata'),'-A','trust','-U','postgres','-E','UTF8','--locale=C'],capture_output=True,text=True)
if r.returncode:
    raise SystemExit('Private study PostgreSQL initialization failed')
options=f'-h 127.0.0.1 -p 55467 -k {root} -c shared_buffers=128MB -c work_mem=4MB -c max_parallel_workers_per_gather=6 -c max_parallel_workers=8 -c max_connections=16 -c log_statement=none'
r=subprocess.run([str(bin/'pg_ctl'),'-D',str(root/'pgdata'),'-l',str(root/'pg-server.log'),'-o',options,'-w','start'],capture_output=True,text=True)
if r.returncode:
    raise SystemExit('Private study PostgreSQL start failed')
print('Private loopback-only PostgreSQL ready on port 55467; stop only this pgdata using pg_ctl when finished.')
