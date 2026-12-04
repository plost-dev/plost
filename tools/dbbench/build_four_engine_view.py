# -*- coding: utf-8 -*-
"""Combine same-input, exact-report studies with explicit run provenance."""
import argparse
import copy
import json
import pathlib
import re

p = argparse.ArgumentParser()
p.add_argument('--dir',required=True)
p.add_argument('--clickhouse-raw',required=True)
a=p.parse_args()
out=pathlib.Path(a.dir)
personal=json.loads((out/'results.json').read_text())
pg=[json.loads(x) for x in (out/'postgres-results.jsonl').read_text().splitlines()]
ch=[json.loads(x) for x in pathlib.Path(a.clickhouse_raw).read_text().splitlines()]
raw=[json.loads(x) for x in (out/'results.jsonl').read_text().splitlines()]
engines=['sqlite','duckdb_6','clickhouse_6','postgres']
reads=['summary_1d','summary_30d','page_visitors_30d','entry_pages_30d','trend_30d']
writes=[f'bulk_{mode}_{batch}' for mode in ['append','shuffled'] for batch in [64,256,16384]]
records=[]
for n in [100000,1000000,3000000]:
    fixture=next(r['details']['json_compact_each_row_sha256'] for r in raw if r['initial_rows']==n and r['metric']=='input_sha256')
    for other in [pg,ch]:
        assert next(r['details']['json_compact_each_row_sha256'] for r in other if r['initial_rows']==n and r['metric']=='input_sha256')==fixture
    for engine in engines:
        source=personal['records'] if engine in engines[:2] else ch if engine=='clickhouse_6' else pg
        for key in reads+writes+['storage_before']:
            hits=[r for r in source if r['initial_rows']==n and r['profile']==engine and r['metric']==key]
            assert len(hits)==1,(n,engine,key)
            r=dict(hits[0],engine=engine,rows=n)
            r['provenance']='Reused verified ClickHouse run completed 2026-11-11' if engine=='clickhouse_6' else 'SQLite/DuckDB/PostgreSQL study 2026-11-11'
            records.append(r)
            if key=='storage_before':
                v=r['median'] if engine!='clickhouse_6' else float(r['details']['parts']['all_parts_bytes'])
                records.append(dict(r,metric='storage_all_parts',samples=[v],median=v,details={'derived_from':'same storage observation; CH all parts including inactive; others unchanged database/relation bytes'}))
    for key in reads:
        checks=[r['details']['result_sha256'] for r in records if r['rows']==n and r['metric']==key]
        assert len(checks)==4 and len(set(checks))==1,(n,key)
data=copy.deepcopy(personal)
data['records']=records
data['versions'] += [{'engine':'clickhouse','version':next(r['details'] for r in ch if r['metric']=='version')},
                    {'engine':'postgres','version':next(r['details']['version'] for r in pg if r['metric']=='version')}]
data['method']['run_provenance']='CH reuses earlier run completed today; every input SHA256 and full report hash matches; PG remeasured five-field reports. Engine resources/durability/client preparation differ.'
data['method']['commercial']='Current cloud source uses PostgreSQL for operational records and ClickHouse for events; no application integration changes in this study.'
(out/'four-engines.json').write_text(json.dumps(data,ensure_ascii=False,indent=2))
s=(out/'index.html').read_text()
(out/'personal.html').write_text(s)
s=s.replace(json.dumps(personal,ensure_ascii=False).replace('<','\\u003c'),json.dumps(data,ensure_ascii=False).replace('<','\\u003c'))
s=s.replace("engines=['sqlite','duckdb_1','duckdb_6']","engines=['sqlite','duckdb_6','clickhouse_6','postgres']")
s=s.replace("names=lang==='zh'?['SQLite（已优化）','DuckDB · 1线程','DuckDB · 6线程']:['SQLite optimized','DuckDB · 1 thread','DuckDB · 6 threads']","names=lang==='zh'?['SQLite（已优化）','DuckDB · 6线程','ClickHouse · 6线程','PostgreSQL']:['SQLite optimized','DuckDB · 6 threads','ClickHouse · 6 threads','PostgreSQL']")
s=s.replace("const axisNames=['SQLite','Duck 1T','Duck 6T']","const axisNames=['SQLite','DuckDB','ClickHouse','PostgreSQL']")
s=s.replace("['--a','--b','--c'].map(css)","['--a','--b','--c','--d'].map(css)")
s=s.replace("v.engine==='postgres'?'PostgreSQL':v.engine==='sqlite'?'SQLite':'DuckDB'","v.engine==='postgres'?'PostgreSQL':v.engine==='sqlite'?'SQLite':v.engine==='clickhouse'?'ClickHouse':'DuckDB'")
s=s.replace("[t('sqliteConfig'),t('singleConfig'),t('parallelConfig')][i]","[t('sqliteConfig'),t('parallelConfig'),t('parallelConfig'),(lang==='zh'?'自动并行':'Automatic parallelism')][i]")
s=s.replace('<span id="legend-2"></span></span></div>','<span id="legend-2"></span></span><span><i class="dot" style="background:var(--d)"></i><span id="legend-3"></span></span></div>')
start=s.index('const copy=');end=s.index(';\nconst metrics=',start)
c=json.loads(s[start+11:end])
c['zh'].update({'crumb':'四库实测 / 2026.11.11','title':'同一批事件，四种数据库。','intro':'SQLite、DuckDB、ClickHouse、PostgreSQL 的精确统计、直接批写与空间占用。个人版的逐事件采集实验另附。','recovery':'ClickHouse 沿用今天已完成的测试；各规模输入 SHA-256 和五类报告结果均与本轮一致。DuckDB/ClickHouse 查询上限 6 线程，PostgreSQL 自动并行，资源预算与持久性不同。','samples':'读取：预热 1 次后计时 5 次；直接批写：3 次。ClickHouse 标明为沿用的实测批次。','method1':'四种引擎处理相同 27 列事件，seed 20261110，10 万/100 万/300 万各覆盖 30 天。输入 SHA-256 全部一致，五类报告完整结果校验值也全部一致。','method2':'完整汇总包含访客、访问、浏览量、跳出率、时长，所有去重均精确，没有预计算。ClickHouse 是今天较早完成的独立轮次；PostgreSQL 本轮重测完整五项，未混用旧版三项 overview。','method3':'SQLite 缓存 4 MiB/连接；DuckDB 上限 4 GiB；ClickHouse 查询上限 4 GiB、mark cache 128 MiB、服务器上限 8 GiB；PostgreSQL shared_buffers 128 MiB、work_mem 4 MiB、每次 gather 最多 6 个并行 worker。不是等内存、等 CPU 或同持久性实验。','method4':'预分配编号的直接批写，每批 64/256/16384 条，追加与乱序各测 3 次。DuckDB Appender 转换、ClickHouse JSON 编码在计时外；SQLite/PostgreSQL SQL 拼装仍计时。SQLite/PG 单 SQL 最多 512 行，同一逻辑批次一个事务。不是完整应用采集吞吐。','method5':'空间为事件数据与索引；SQLite/DuckDB 数据库文件、PG relation 总字节、CH 压缩 parts。CH 另列包含待清理旧块的全部 parts；其余引擎在第二项沿用同次基准大小。排除固定服务、二进制、WAL 和峰值临时空间。操作系统暖缓存、64 GiB 桌面，不是小型 VPS 容量测试。'})
c['en'].update({'crumb':'Four-database measurements / 2026.11.11','title':'Identical events. Four databases.','intro':'Exact reports, direct batch writes and storage across SQLite, DuckDB, ClickHouse and PostgreSQL. Per-event ingestion for the personal edition is a separate view.','recovery':'ClickHouse reuses the completed run from earlier today. Input SHA-256 and all five report hashes match at every scale. DuckDB/CH cap queries at 6 threads; PG uses automatic parallelism. Budgets and durability differ.','samples':'Reads: 1 warmup + 5 timed samples. Direct writes: 3 samples. ClickHouse comes from the explicitly reused run.','method1':'The same 27-column events, seed 20261110, with 100k/1m/3m fixtures each covering 30 days. Every engine input SHA-256 matches, as do all five full canonical report outputs.','method2':'Complete summaries include visitors, visits, pageviews, bounce rate and duration. Exact distinct counts, no precomputation. CH is a separate completed run from earlier today. PG remeasures all five fields; old three-field overview scores are not reused.','method3':'SQLite cache: 4 MiB/conn. DuckDB cap: 4 GiB. CH: query cap 4 GiB, mark cache 128 MiB, server cap 8 GiB. PG: shared_buffers 128 MiB, work_mem 4 MiB, up to 6 parallel workers per gather. This is not equal RAM, CPU or durability.','method4':'Preassigned-ID direct writes in batches 64/256/16384, three append/shuffled samples. DuckDB Appender conversion and CH JSON encoding are outside timing; SQLite/PG SQL packing remains timed. SQLite/PG statements cap at 512 rows in one logical batch transaction. Not application ingestion throughput.','method5':'Event data and indexes: SQLite/DuckDB files, PG total relation bytes, CH compressed parts. CH also reports all parts including inactive data awaiting cleanup; others repeat the same baseline bytes for that view. Fixed service overhead, binaries, WAL and peak temporary space excluded. Warm 64-GiB desktop, not VPS capacity.'})
c['zh']['personalView']='个人版 SQLite / DuckDB：逐事件采集与边写边查'
c['en']['personalView']='Personal edition: per-event ingestion and overlapping reads/writes'
s=s[:start]+'const copy='+json.dumps(c,ensure_ascii=False)+s[end:]
for key in ['title','intro','crumb']+[f'method{i}' for i in range(1,6)]:
    s=re.sub(r'(data-t="'+key+r'">)[^<]*(</[^>]+>)',lambda m:m[1]+c['zh'][key]+m[2],s)
start=s.index('const metrics=');end=s.index(';\nconst ok=',start)
metrics=json.loads(s[start+14:end])
metrics=[m for m in metrics if m[0] in reads+writes+['storage_before']]
metrics.append(['storage_all_parts','含 CH 待清理旧块的占用','Storage including CH inactive parts','bytes'])
s=s[:start]+'const metrics='+json.dumps(metrics,ensure_ascii=False)+s[end:]
start=s.index("$('status').textContent=lang==='zh'?");end=s.index(';\n',start)
s=s[:start]+"$('status').textContent=lang==='zh'?"+json.dumps('同一输入、精确报告一致。DuckDB/CH 查询最多 6 线程，PG 自动并行。资源、客户端路径和持久性不同；写入为预分配编号直接批写。',ensure_ascii=False)+':'+json.dumps('Identical input and exact outputs. DuckDB/CH: up to 6 query threads; PG: automatic parallelism. Resources, client paths and durability differ; writes use preassigned IDs.')+s[end:]
s=s.replace('<a href="results.json" download','<a href="four-engines.json" download')
s=s.replace('<details class="details">','<p style="margin-top:24px"><a href="personal.html" data-t="personalView">个人版 SQLite / DuckDB：逐事件采集与边写边查</a></p><details class="details">')
s=s.replace('Plost · DuckDB comparison','Plost · Four database comparison')
s=s.replace('Exact DuckDB analytics compared with optimized SQLite on identical generated events.','Exact statistics, batch writes and storage across SQLite, DuckDB, ClickHouse and PostgreSQL.')
(out/'index.html').write_text(s)
print({'four_engine_records':len(records),'exact_report_hash_groups':15,'input_sha256_groups':3})
