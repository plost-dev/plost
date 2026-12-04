# -*- coding: utf-8 -*-
"""Build the personal-edition study with the established offline chart layout."""
import argparse
import hashlib
import json
import pathlib
import re

p = argparse.ArgumentParser()
p.add_argument('--input', required=True)
p.add_argument('--profiles', required=True)
p.add_argument('--out', required=True)
p.add_argument('--chartjs', required=True)
a = p.parse_args()
base = pathlib.Path(__file__).resolve().parent
dest = pathlib.Path(a.out)
raw = [json.loads(s) for s in pathlib.Path(a.input).read_text().splitlines() if s.strip()]
profiles = ['sqlite', 'duckdb_1', 'duckdb_6']
reads = ['summary_1d', 'summary_30d', 'page_visitors_30d', 'entry_pages_30d', 'trend_30d']
writes = [f'bulk_{mode}_{batch}' for mode in ['append', 'shuffled'] for batch in [64, 256, 16384]]
records = []
for n in [100000, 1000000, 3000000]:
    for profile in profiles:
        wanted = reads + (['session_lookup'] if profile != 'duckdb_6' else [])
        if profile != 'duckdb_1':
            wanted += writes + ['app_ingest_64', 'storage_before', 'mixed_summary_30d']
        for key in wanted:
            hits = [r for r in raw if r['initial_rows'] == n and r['profile'] == profile and r['metric'] == key]
            if len(hits) != 1:
                raise ValueError(f'Missing/duplicate {n}/{profile}/{key}')
            records.append(dict(hits[0], engine=profile, rows=n))
    for metric in reads:
        checks = [r['details']['result_sha256'] for r in records if r['rows'] == n and r['metric'] == metric]
        assert len(checks) == 3 and len(set(checks)) == 1
    for profile in profiles[1:]:
        path = pathlib.Path(a.profiles) / f'profile-{n}-{profile}-summary_30d.json'
        diagnostic = json.loads(path.read_text())
        system = diagnostic.get('system', {})
        value = system.get('peak_buffer_memory', diagnostic.get('system_peak_buffer_memory'))
        assert isinstance(value, (float, int)) and value > 0
        records.append({'engine': profile, 'profile': profile, 'rows': n, 'initial_rows': n,
                        'metric': 'summary_buffer_peak', 'unit': 'bytes', 'samples': [value], 'median': value,
                        'details': {'derived_from': 'profiles/' + path.name,
                                    'json_pointer': '/system/peak_buffer_memory',
                                    'note': 'Separate diagnostic execution; engine buffer peak, not process RSS',
                                    'peak_temp_dir_size': system.get('peak_temp_dir_size')}})
versions = next(r['details'] for r in raw if r['metric'] == 'input_sha256')
data = {'date': '2026-11-11', 'records': records, 'failures': [],
        'versions': [{'engine': 'sqlite', 'version': versions['sqlite_version']},
                     {'engine': 'duckdb', 'version': versions['duckdb_version']}],
        'machine': {'cpu': 'Apple M5 Max', 'memory': '64 GiB', 'logical_cpus': 18, 'os': 'macOS 27.3',
                    'description': 'Apple M5 Max · 18 logical CPUs · 64 GiB RAM · macOS 27.3'},
        'method': {'reads': '1 warmup + 5 samples; exact canonical outputs match',
                   'writes': '3 samples; Appender direct bulk versus per-event lookup/prepared INSERT measured separately',
                   'mixed': 'One reader: four summaries overlapping 8192 inserts, one finite experiment',
                   'memory': 'DuckDB engine profiling peak; not process RSS or equal cache budgets',
                   'not_integrated': 'DuckDB is not an application backend; no existing instance data accessed'},
        'source_sha256': hashlib.sha256((base/'duckdb_study.go').read_bytes()).hexdigest()}
(dest/'results.json').write_text(json.dumps(data, ensure_ascii=False, indent=2))
s = (base/'clickhouse_viewer.html').read_text().replace('ClickHouse', 'DuckDB').replace('clickhouse', 'duckdb')
start = s.index('const copy=')
end = s.index(';\nconst metrics=', start)
copy = json.loads(s[start+11:end])
zh = {
    'crumb': '个人版 SQLite / DuckDB · 2026.11.11',
    'title': '个人部署，SQLite 还是 DuckDB。',
    'intro': '相同合成事件，核对精确统计、逐事件采集、批量写入和边写边查。比较嵌入式数据库的实际工作负载。',
    'recovery': 'DuckDB 为独立实验，未接入当前 Go 版。1T / 6T 是查询线程上限；批量写入和空间只测一组，访问查找仅测单线程。',
    'samples': '读取预热 1 次后计时 5 次；写入测 3 次。混合负载为一次有限实验；内存为单独诊断执行的引擎峰值。',
    'smaller': '占用越小越好',
    'singleConfig': '查询最多 1 线程',
    'parallelConfig': '查询最多 6 线程',
    'method1': '各档新建 10 万、100 万、300 万条事件。同一生成器和 seed 20261110，相同 27 列行写入 SQLite 与 JSON 输入，再通过 DuckDB Appender 加载。30 天乱序历史、多站点、重复访客和不同访问长度；输入 SHA-256 保留。',
    'method2': '五类报告全结果规范化校验一致，浮点保留六位。完整汇总包括访客、访问、浏览量、跳出率和时长；没有近似去重或预计算。读取先预热一次，再计时五次。',
    'method3': 'SQLite 为优化后的现有 SQL，WAL/NORMAL、缓存 4 MiB/连接、原有五个索引。DuckDB 2.0.0 为本地嵌入模式，查询线程 1/6、内存上限 4 GiB；保留相同字段组合的四个索引及 source 唯一表达式索引，但使用全索引而非部分索引，另有 id 主键。缓存预算、原生物理结构和持久性保证不同。',
    'method4': '直接写入以 64/256/16384 条为批次，追加与乱序各三次，编号预先分配；DuckDB 使用 Appender，值转换在计时外，SQLite SQL 拼装在计时内。采集式写入两边均为每条做访问查找与一条准备好的 INSERT，每批 64 条提交，样本各 512 条、三次；事件生成不计时，不含 HTTP/GeoIP。',
    'method5': '空间为相同行数、写入探针前的检查点后数据库文件（数据和索引），不含二进制和临时文件峰值。内存项来自单独 DuckDB JSON 诊断执行，不等于进程 RSS；SQLite 没有对应的引擎峰值数据，不补零。混合负载只有一个读工作线程连续四次完整 30 天查询，重叠一次 8192 条写入；不代表持续容量。64 GiB 桌面暖缓存，不是小型 VPS 实测。'
}
en = {
    'crumb': 'Personal edition: SQLite / DuckDB · 2026.11.11',
    'title': 'SQLite or DuckDB for personal hosting?',
    'intro': 'Identical generated events, exact reports, per-event ingestion, bulk writes and overlapping reads/writes. Compare real embedded-database workloads.',
    'recovery': 'DuckDB is an experiment, not an integrated Go backend. 1T / 6T cap query threads; writes and storage are measured once. Session lookups use one thread.',
    'samples': 'Reads: 1 warmup + 5 samples. Writes: 3 samples. Mixed load is one finite experiment; memory is a separate engine diagnostic.',
    'smaller': 'Less storage or buffer memory is better',
    'singleConfig': 'Up to 1 query thread',
    'parallelConfig': 'Up to 6 query threads',
    'method1': 'Fresh 100k, 1m and 3m fixtures, seed 20261110. Identical 27-column rows go to SQLite and JSON loaded through the DuckDB Appender. Shuffled 30-day history, multiple sites, repeat visitors and variable visit lengths. Input SHA-256 is retained.',
    'method2': 'All five canonical report outputs match, floating point rounded to six decimals. Complete summaries include visitors, visits, pageviews, bounce rate and duration. No approximate counts or precomputed summaries. One warmup, five timed samples.',
    'method3': 'SQLite: optimized current SQL, WAL/NORMAL, 4 MiB cache/connection and five existing indexes. DuckDB 2.0.0: in-process, query caps 1/6 threads, memory limit 4 GiB. Four indexes use the same column sets, plus source uniqueness and id PK; full indexes replace partial indexes. Cache budgets, physical structures and durability guarantees differ.',
    'method4': 'Direct writes use batches 64/256/16384 with preassigned IDs, three append/shuffled samples. DuckDB Appender values are converted before timing; SQLite packing is timed. Ingestion performs a session lookup and one prepared INSERT per event in both engines, committing every 64 events: three 512-event samples. Generation is outside timing; HTTP/GeoIP excluded.',
    'method5': 'Storage is the checkpointed database file with indexes at equal initial rows, before probes. Binaries and peak temporary files are excluded. Memory is a separate DuckDB JSON diagnostic, not process RSS; SQLite has no equivalent metric, so it stays missing. Mixed load is one reader issuing four complete 30-day queries overlapping 8192 inserts. A warm 64-GiB desktop test cannot establish VPS capacity.'
}
copy['zh'].update(zh)
copy['en'].update(en)
s = s[:start] + 'const copy=' + json.dumps(copy, ensure_ascii=False) + s[end:]
for key in ['title','intro','crumb'] + [f'method{i}' for i in range(1,6)]:
    s = re.sub(r'(data-t="'+key+r'">)[^<]*(</[^>]+>)', lambda m: m[1]+zh[key]+m[2], s)
metrics = [
    ('summary_1d', '完整 24 小时汇总', 'Complete 24h summary', 'ms'),
    ('summary_30d', '完整 30 天汇总', 'Complete 30d summary', 'ms'),
    ('page_visitors_30d', '30 天页面访客榜', '30d page visitors', 'ms'),
    ('entry_pages_30d', '30 天入口页面', '30d entry pages', 'ms'),
    ('trend_30d', '30 天访问趋势', '30d trend', 'ms'),
    ('session_lookup', '采集前访问查找（单条）', 'Session lookup per query', 'ms/query'),
    ('app_ingest_64', '逐事件查找再写入：每批 64', 'Lookup + INSERT: batch 64', 'rows/s')]
for mode, z, e in [('append', '追加', 'Append'), ('shuffled', '乱序', 'Shuffled')]:
    for batch in [64, 256, 16384]:
        metrics.append((f'bulk_{mode}_{batch}', f'{z}直接批写：每批 {batch}', f'{e} direct writes: batch {batch}', 'rows/s'))
metrics += [
    ('storage_before', '数据与索引文件占用', 'Checkpointed data and index file', 'bytes'),
    ('mixed_summary_30d', '边写边查：完整 30 天汇总', 'Complete 30d summary during writes', 'ms'),
    ('summary_buffer_peak', '汇总诊断：引擎缓冲区峰值', 'Summary diagnostic: peak engine buffer', 'bytes')]
start = s.index('const metrics=')
end = s.index(';\nconst ok=', start)
s = s[:start] + 'const metrics=' + json.dumps(metrics, ensure_ascii=False) + s[end:]
s = s.replace("const axisNames=['SQLite','CH · 1T','CH · 6T']", "const axisNames=['SQLite','Duck 1T','Duck 6T']")
start = s.index("$('status').textContent=lang==='zh'?")
end = s.index(';\n', start)
s = s[:start] + "$('status').textContent=lang==='zh'?" + json.dumps('SQLite 缓存 4 MiB/连接；DuckDB 内存上限 4 GiB，预算不同。采集式写入含逐事件查找；直接批写不含。内存诊断不是进程 RSS。', ensure_ascii=False) + ':' + json.dumps('SQLite cache 4 MiB/conn; DuckDB memory limit 4 GiB; budgets differ. Ingestion includes per-event lookup; direct bulk writes exclude it. Buffer peak is not process RSS.') + s[end:]
s = s.replace('CH 查询最多 6 线程', 'DuckDB 查询最多 6 线程').replace('CH up to 6 query threads', 'DuckDB up to 6 query threads')
start = s.index("$('download').onclick=")
end = s.index(';\ntry{render(false)',start)
s = s[:start] + (base/'export_benchmark_png.js').read_text() + s[end+2:]
chart = pathlib.Path(a.chartjs)
license_text = (chart.parent.parent/'LICENSE.md').read_text()
s = s.replace('__CHARTJS__', chart.read_text()).replace('__CHART_LICENSE__', license_text.replace('*/', '* /')).replace('__DATA__', json.dumps(data, ensure_ascii=False).replace('<', '\\u003c'))
(dest/'index.html').write_text(s)
print({'records': len(records), 'report_groups_matched': 15})
