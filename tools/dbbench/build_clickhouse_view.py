# -*- coding: utf-8 -*-
import argparse,json,pathlib,hashlib
p=argparse.ArgumentParser();p.add_argument('--input',required=True);p.add_argument('--out',required=True);p.add_argument('--chartjs',required=True);a=p.parse_args();base=pathlib.Path(__file__).resolve().parent;dest=pathlib.Path(a.out)
raw=[json.loads(l) for l in pathlib.Path(a.input).read_text().splitlines() if l.strip()];profiles=['sqlite','clickhouse_1','clickhouse_6'];records=[]
reads=['summary_1d','summary_30d','page_visitors_30d','entry_pages_30d','trend_30d'];writes=[f'bulk_{m}_{b}' for m in ['append','shuffled'] for b in [64,256,16384]]
for n in [100000,1000000,3000000]:
 for profile in profiles:
  metrics=reads+(writes+['storage_before'] if profile!='clickhouse_1' else [])
  for metric in metrics:
   hits=[r for r in raw if r['initial_rows']==n and r['profile']==profile and r['metric']==metric]
   if len(hits)!=1:raise SystemExit(f'Missing/duplicate {n}/{profile}/{metric}')
   r=hits[0];records.append(dict(r,engine=profile,rows=n))
 for metric in reads:
  checks=[r['details']['result_sha256'] for r in records if r['rows']==n and r['metric']==metric];assert len(checks)==3 and len(set(checks))==1
for record in list(records):
 if record['metric']=='storage_before':
  value=record['median'] if record['engine']=='sqlite' else float(record['details']['parts']['all_parts_bytes'])
  records.append(dict(record,metric='storage_all_parts',samples=[value],median=value,details={'derived_from':'storage_before; same sample, all parts including inactive for ClickHouse; SQLite unchanged file pages'}))
version=next(r['details'] for r in raw if r['metric']=='version');sv=next(r['details']['sqlite_version'] for r in raw if r['metric']=='input_sha256')
data={'date':'2026-11-11','records':records,'versions':[{'engine':'sqlite','version':sv},{'engine':'clickhouse','version':version}],'failures':[],
 'machine':{'cpu':'Apple M5 Max','logical_cpus':18,'memory':'64 GiB','os':'macOS 27.3','description':'Apple M5 Max · 18 logical CPUs · 64 GiB RAM · macOS 27.3'},
 'method':{'reads':'1 warmup + 5 timed samples; exact distinct counts; same input and matching five-report checksums; no result cache','writes':'3 timed samples per 64/256/16384 logical rows per synchronous commit; preassigned IDs; not per-event app/session lookup throughput','storage':'SQLite pages + indexes; ClickHouse active compressed parts + indexes, inactive/all-part bytes retained separately','resource_limits':'SQLite 4 MiB/conn; ClickHouse mark cache 128 MiB, query cap 4 GiB, server cap 8 GiB; query threads 1/6; budgets differ','durability':'SQLite WAL/NORMAL; CH fsync_after_insert=0 fsync_part_directory=0; not identical crash guarantees; no power-loss test','input':'same generated 27-column rows; seed 20261110; each scale covers 30 days; shared JSON input SHA-256 recorded','not_supported_backend':'ClickHouse is a separate statistics-table experiment; no current Go backend integration','previous_engine_round':'PostgreSQL and MySQL were not rerun in this round; their archived results remain a separate comparison'},
 'source_sha256':hashlib.sha256((base/'clickhouse_study.go').read_bytes()).hexdigest()}
(dest/'results.json').write_text(json.dumps(data,ensure_ascii=False,indent=2))
chart=pathlib.Path(a.chartjs);license=(chart.parent.parent/'LICENSE.md').read_text();s=(base/'clickhouse_viewer.html').read_text().replace('__CHARTJS__',chart.read_text()).replace('__CHART_LICENSE__',license.replace('*/','* /')).replace('__DATA__',json.dumps(data,ensure_ascii=False).replace('<','\\u003c'))
(dest/'index.html').write_text(s);print({'records':len(records),'bytes':len(s.encode()),'cross_engine_checksums':'passed'})
