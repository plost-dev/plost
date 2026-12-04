# -*- coding: utf-8 -*-
import argparse,json,pathlib,hashlib
p=argparse.ArgumentParser();p.add_argument('--input',required=True);p.add_argument('--out',required=True);p.add_argument('--chartjs',required=True);a=p.parse_args()
base=pathlib.Path(__file__).resolve().parent;dest=pathlib.Path(a.out);dest.mkdir(parents=True,exist_ok=True)
raw=[json.loads(l) for l in pathlib.Path(a.input).read_text().splitlines() if l.strip()]
profiles=['baseline','sql_only','sql_narrow','sql_wide']
metrics=['storage_before','summary_1d','summary_30d','page_visitors_30d','entry_pages_30d','trend_30d','ingest','mixed_read','mixed_ingest','bulk_ingest','storage_after']
records=[]
for n in [100000,1000000,3000000]:
 for profile in profiles:
  for metric in metrics:
   hits=[r for r in raw if r['initial_rows']==n and r['profile']==profile and r['metric']==metric]
   if len(hits)!=1:raise SystemExit(f'Missing or duplicate {n}/{profile}/{metric}')
   r=hits[0];records.append(dict(r,engine=profile,rows=n))
 for metric in ['summary_1d','summary_30d','page_visitors_30d','entry_pages_30d','trend_30d']:
  values=[r['details']['result_sha256'] for r in records if r['rows']==n and r['metric']==metric]
  assert len(values)==4 and len(set(values))==1,(n,metric)
 for metric in ['ingest']:
  assert all(len(r['samples'])==5 for r in records if r['rows']==n and r['metric']==metric)
version=next(r['details'] for r in raw if r['metric']=='sqlite_version')
helper=base.parent.parent/'internal/reportquery/sqlite.go'
data={'date':'2026-11-10','records':records,'versions':[{'engine':'sqlite','version':version}],'failures':[],
 'machine':{'cpu':'Apple M5 Max','memory':'64 GiB','logical_cpus':18,'os':'macOS 27.3','description':'Apple M5 Max · 18 logical CPUs · 64 GiB RAM · macOS 27.3'},
 'method':{'median':'conventional median; even sample counts average the two central values. Original timing samples are preserved; pre-normalization aggregates retained in results-upper-median-original.jsonl','initial_rows':[100000,1000000,3000000],'fixture_seed':20261110,'profiles':profiles,'reads':'1 warmup + 5 timed samples; report caches bypassed; warm OS cache','summary_fields':['visitors','visits','pageviews','bounce_rate','duration'],'summary_note':'baseline executes two SQL statements; optimized variants one; not comparable to previous three-field engine overview figures','correctness':'all 5 report families checked across all 4 profiles at each size; canonical numeric values rounded to 6 decimals for checksum','writes':'5 finite bursts with per-event session SELECT+INSERT and batches<=64; client generation included','bulk':'3 finite bursts, batches<=256; SQL execution only','mixed':'6 readers x 5 complete 24h summaries overlapping a single write burst; not steady-state saturation','configuration':'all identical: WAL/NORMAL, cache_size=-4096 per connection, temp_store=FILE, 1 writer / 6 readers','storage':'same-count persistent table/index before probes; after probes measured after WAL checkpoint; query temp-file peak not measured','production':'no existing data or instances read or modified; additional indexes are experimental only; query changes are local source edits'},
 'source_sha256':{'benchmark':hashlib.sha256((base/'sqlite_study.go').read_bytes()).hexdigest(),'query_helper':hashlib.sha256(helper.read_bytes()).hexdigest()}}
(dest/'results.json').write_text(json.dumps(data,ensure_ascii=False,indent=2))
chart=pathlib.Path(a.chartjs);license=(chart.parent.parent/'LICENSE.md').read_text()
s=(base/'sqlite_study_viewer.html').read_text().replace('__CHARTJS__',chart.read_text()).replace('__CHART_LICENSE__',license.replace('*/','* /')).replace('__DATA__',json.dumps(data,ensure_ascii=False).replace('<','\\u003c'))
(dest/'index.html').write_text(s)
print(json.dumps({'output':str(dest/'index.html'),'records':len(records),'bytes':len(s.encode()),'cross_variant_report_parity':'passed'}))
