# -*- coding: utf-8 -*-
"""Write an evidence-linked architecture and benchmark report."""
import json
import pathlib
import sys

out=pathlib.Path(sys.argv[1])
four=json.loads((out/'four-engines.json').read_text())
personal=json.loads((out/'results.json').read_text())
probe=[json.loads(x) for x in (out/'duckdb-native-index.jsonl').read_text().splitlines()]
def val(n,e,key,records=None):
    return next(r['median'] for r in (four['records'] if records is None else records) if r['rows']==n and r['engine']==e and r['metric']==key)
def pr(profile,key):return next(r['median'] for r in probe if r['profile']==profile and r['metric']==key)
def f(x):return f'{x:,.2f}'
engines=['sqlite','duckdb_6','clickhouse_6','postgres']
lines=['# Plost 四库对照与个人版选型', '',
'2026-11-11。全部使用本机新建临时合成事件；没有读取或修改现有实例，没有更换、迁移或部署生产数据库。', '',
'[四库交互图表](index.html) · [个人版详细交互图表](personal.html) · [浅色图](plost-four-light.png) · [深色图](plost-four-dark.png) · [English light](plost-four-light-en.png) · [English dark](plost-four-dark-en.png)', '',
'## 产品怎么选', '',
'商业版继续使用 PostgreSQL + ClickHouse 的分工是合理的，当前 plost.io 源码已经采用这个组合：PostgreSQL 保存账号、团队、站点与权限等业务记录，ClickHouse 保存事件并执行统计。它们承担不同职责，不能仅凭某一条聚合 SQL 的速度决定删掉其中一个。此次只核查源码，没有检查线上配置或改动云版。', '',
'个人版建议继续默认 SQLite。DuckDB 是很有价值的嵌入式统计候选：这组百万明细长范围报告明显更快，Appender 直接批写也很快；当前 Go 版逐事件查找再 INSERT 的路径仍需单独优化和集成验证。下面把原生单列查找索引的补充实验也列出，避免仅用对应 SQLite 字段组合的索引评价 DuckDB。', '',
'| 产品或职责 | 建议 | 当前状态 |', '|---|---|---|',
'| 个人版完整应用 | SQLite 默认；已有 PostgreSQL 可选 | 保持现状 |',
'| 个人版长范围统计候选 | DuckDB，可继续验证原生批量采集路径或独立分析层 | 本轮仅隔离实验 |',
'| 商业版账号、团队、站点和权限 | PostgreSQL | 当前云版源码已有 |',
'| 商业版事件统计 | ClickHouse，与 PostgreSQL 配合 | 当前云版源码已有 |', '',
'## 同一输入，四库精确统计', '',
'每档 10 万/100 万/300 万事件，seed 20261110，每档均覆盖 30 天；27 列输入 SHA-256 在四库间全部一致。五类报告完整结果规范化后也全部一致（浮点保留六位），没有近似去重、每会话取一个访客或预计算汇总。完整汇总包括访客、访问、浏览量、跳出率与访问时长。', '',
'直接执行 SQL，绕过应用结果缓存和分钟预热，不是页面加载时延。单位：毫秒，1 次预热后 5 次计时的中位数。DuckDB/ClickHouse 查询线程上限 6；PostgreSQL 由执行计划自动选择并行，gather 的 worker 上限 6（不等于整个查询硬限制为 6 个 CPU）。', '',
'| 初始事件 | 报告 | SQLite 已优化 | DuckDB | ClickHouse | PostgreSQL |', '|---:|---|---:|---:|---:|---:|']
for n in [100000,1000000,3000000]:
    for key,label in [('summary_1d','24 小时完整汇总'),('summary_30d','30 天完整汇总'),('page_visitors_30d','页面访客榜'),('entry_pages_30d','入口页面'),('trend_30d','30 天趋势')]:
        lines.append(f'| {n:,} | {label} | '+' | '.join(f(val(n,e,key)) for e in engines)+' |')
lines += ['', '10 万条个人版在发现初始检查与第一轮开头重叠后完整重复了一次，选用后测值；原始两轮与选择原因全部保留，非按成绩择优。100 万/300 万沿用首个完整轮次。', '',
'ClickHouse 沿用本次对话中今天较早完成的已验证测量，原始文件单独保留为 clickhouse-reused-results.jsonl；输入与五类完整结果均再次校验一致。SQLite/DuckDB 是本轮新测，PostgreSQL 也已按五项完整汇总重测。没有使用上一轮旧的三字段 overview 填入本表。四库不是同时测量，资源和内存预算也不同；这不是通用性能排名。', '',
'## 个人版：采集路径与批写要分开看', '',
'下表“采集式”每条事件都执行一次当前应用使用的访问查找，以及一条准备好的 INSERT，每批 64 条提交；每个样本 512 条、共 3 次。事件内容在计时前生成，编号预分配，不含 HTTP、GeoIP 或完整采集队列。它接近当前 SQL 操作结构，仍然只是有限突发，不能当作生产最大容量。', '',
'“直接批写”不做逐事件访问查找，DuckDB 使用 Appender，SQLite 使用多行 SQL。两条路径不是同一个测试。', '',
'| 初始事件 | SQLite 采集式 条/秒 | DuckDB 采集式 条/秒 | SQLite 直接追加批量 256 条/秒 | DuckDB 直接追加批量 256 条/秒 |', '|---:|---:|---:|---:|---:|']
for n in [100000,1000000,3000000]:
    lines.append(f'| {n:,} | '+ ' | '.join(f(val(n,e,k,personal['records'])) for e,k in [('sqlite','app_ingest_64'),('duckdb_6','app_ingest_64'),('sqlite','bulk_append_256'),('duckdb_6','bulk_append_256')])+' |')
lines += ['', '访问查找另用 32 个已存在访客/时间条件，重复 5 组；每组先计算每次查找的平均耗时，再取组中位数。这不是 160 条独立请求的 p50/p95。单线程查询耗时和全应用采集吞吐不能互相倒推。', '',
'| 初始事件 | SQLite 查找 毫秒/次 | DuckDB 单线程查找 毫秒/次 |', '|---:|---:|---:|']
for n in [100000,1000000,3000000]:
    lines.append(f'| {n:,} | {f(val(n,"sqlite","session_lookup",personal["records"]))} | {f(val(n,"duckdb_1","session_lookup",personal["records"]))} |')
lines += ['', '### DuckDB 原生单列查找索引补充实验', '',
'仅针对同样的 300 万行新建合成 DuckDB，比较已有对应字段组合索引，与再增加 session_visitor_id 单列索引。两个方案都重新打开/检查点；采集式写入在独立副本进行，初始数据不变。此探针为独立重复，不替换主表基准，也没有把新增索引的速度套到其他规模。', '',
'| 300 万行方案 | 查找 毫秒/次（1 线程） | 采集式 条/秒（最多 6 线程） | 文件 MiB |', '|---|---:|---:|---:|']
for profile,label in [('duckdb_existing_column_sets','对应字段组合索引'),('duckdb_native_lookup_index','再加原生单列查找索引')]:
    lines.append(f'| {label} | {f(pr(profile,"session_lookup"))} | {f(pr(profile,"app_ingest_64"))} | {f(pr(profile,"storage_before")/2**20)} |')
extra=(pr('duckdb_native_lookup_index','storage_before')-pr('duckdb_existing_column_sets','storage_before'))/2**20
lines += ['', f'新增索引构建耗时 {f(pr("duckdb_native_lookup_index","index_build_ms"))} 毫秒，已分配文件大小变化 {f(extra)} MiB。文件未增长不代表索引无空间成本，可能复用文件内部空间；未单独统计索引块字节。这个探针的 EXPLAIN 仍显示顺序扫描，添加索引没有改善当前查找与采集路径；执行计划保留于 duckdb-native-index.jsonl。这不排除改写查询或采用专用会话表后改善，也没有验证后台账号表、迁移、备份恢复、冲突重试或整套应用兼容。', '',
'### 边写边查', '',
'一次有限实验：一个读工作线程连续发起 4 次完整 30 天汇总，与一次 8,192 条、每批 256 条的写入重叠。下面是四次读耗时的中位数；原始四个值与重叠写速率都保留在 details。不是持续并发或饱和测试。', '',
'| 初始事件 | SQLite 汇总毫秒 | DuckDB 汇总毫秒 |', '|---:|---:|---:|']
for n in [100000,1000000,3000000]:
    lines.append(f'| {n:,} | {f(val(n,"sqlite","mixed_summary_30d",personal["records"]))} | {f(val(n,"duckdb_6","mixed_summary_30d",personal["records"]))} |')
lines += ['', '## 四库直接批写', '',
'条/秒，中位数，3 个有限样本。64/256 条模式每个样本 8,192 条；16,384 条模式每个样本 32,768 条。各用例均从相同初始行数的新副本/新表开始。SQLite/PG 一个逻辑批次一个事务，单条 SQL 最多 512 行；DuckDB 使用 Appender，CH 同步 HTTP JSON，async_insert 关闭。', '',
'生成事件全部在计时外；DuckDB 值转换与 CH JSON 编码在计时外，SQLite/PG 参数及 SQL 拼装仍在计时内。这些客户端路径不同，不能称为纯引擎性能。各引擎持久性配置也不同。', '',
'| 初始事件 | 顺序 / 每批条数 | SQLite | DuckDB | ClickHouse | PostgreSQL |', '|---:|---|---:|---:|---:|---:|']
for n in [100000,1000000,3000000]:
    for batch in [64,256,16384]:
        for mode,label in [('append','追加'),('shuffled','乱序')]:
            key=f'bulk_{mode}_{batch}'
            lines.append(f'| {n:,} | {label} / {batch:,} | '+' | '.join(f(val(n,e,key)) for e in engines)+' |')
lines += ['', '## 空间、内存与构建', '',
'空间按相同初始行数、写入探针前采样。SQLite/DuckDB 为检查点后数据库文件；PG 为 pg_total_relation_size（事件表与索引等）；CH 为 system.parts.bytes_on_disk。它们不是完整服务器占用，排除服务固定开销、二进制、WAL 和峰值临时空间。', '',
'| 初始事件 | SQLite MiB | DuckDB MiB | CH 有效 MiB | CH 含待清理旧块 MiB | PG MiB |', '|---:|---:|---:|---:|---:|---:|']
for n in [100000,1000000,3000000]:
    values=[val(n,'sqlite','storage_before'),val(n,'duckdb_6','storage_before'),val(n,'clickhouse_6','storage_before'),val(n,'clickhouse_6','storage_all_parts'),val(n,'postgres','storage_before')]
    lines.append(f'| {n:,} | '+' | '.join(f(v/2**20) for v in values)+' |')
lines += ['', 'CH 的有效压缩 parts 与含 inactive parts 的总数据块同时列出；后台合并静默不代表旧块已清理。未执行 OPTIMIZE FINAL。SQLite/DuckDB/PG 在“含 CH 旧块”视图中重复同次基准大小，不是它们也产生了 CH parts。', '',
'内存是另一次未计时 DuckDB JSON 诊断执行中的 /system/peak_buffer_memory，反映引擎缓冲区峰值，不等于进程 RSS、整机内存或纯单算子工作内存。SQLite 没有可对应的同类数值，不补零。DuckDB 2.0 的原始 profile 使用嵌套 system 字段；图表构建器从保留的完整 profile 解析，原始 Go 记录旧式平坦字段为 null，不据此推断零内存。', '',
'| 初始事件 | DuckDB 单线程缓冲峰值 MiB | DuckDB 最多 6 线程缓冲峰值 MiB |', '|---:|---:|---:|']
for n in [100000,1000000,3000000]:
    lines.append(f'| {n:,} | {f(val(n,"duckdb_1","summary_buffer_peak",personal["records"])/2**20)} | {f(val(n,"duckdb_6","summary_buffer_peak",personal["records"])/2**20)} |')
lines += ['', '未做 1/2 GiB VPS、进程 RSS 峰值、冷缓存、长期并发或掉电恢复测试。DuckDB 内存上限设为 4 GiB，SQLite 缓存 4 MiB/连接；这个预算差异必须与查询加速一起看。', '',
'同一个基准工具本机未压缩构建约为：不链接 DuckDB 21.6 MiB，链接官方 DuckDB Go 驱动约 90.0 MiB。它只是本基准二进制，不能当作最终 Plost 安装包大小。官方驱动通过 cgo 静态链接预编译 C++ 库，构建时需要 C 编译器；不代表运行时一定需要单独安装 DuckDB 服务。当前应用的 CGO_ENABLED=0 构建不能原样加入该驱动，需要新的跨平台发布验证。[官方 Go 驱动](https://duckdb.org/docs/2.0/clients/go/overview)', '',
'## 瓶颈与适用边界', '',
'结合本次计划和测量，SQLite 长范围精确去重、分组、排序的明细读取与临时 B-tree 是主要报表成本；DuckDB 列式扫描和聚合显著降低这组报告耗时。DuckDB 对应 SQLite 多字段组合的索引并未带来相同的访问查找表现，因此补测原生单列索引。逐事件 SQL 往返、访问查找、每行 INSERT 和索引维护，会影响应用采集路径；Appender 的吞吐需要应用真正采用批量写入才能兑现。以上是执行计划与样本支持的推断，没有做 CPU 火焰图或逐项因果分解。', '',
'- 硬件：Apple M5 Max，18 logical CPUs，64 GiB RAM，macOS 27.3；引擎依次计时，无独占机器或硬 CPU 隔离。桌面其他活动可能影响短查询，不提供 p95/p99 容量保证。',
'- SQLite：modernc 驱动，SQLite 3.54.1，WAL/NORMAL，4 MiB/连接，最多 6 读连接和 1 写连接。原五个索引与上一轮优化后的查询保持；没有修改默认生产索引。',
'- DuckDB：官方 Go v2.20000.0，对应引擎 2.0.0，内存上限 4 GiB，查询上限 1/6 线程。主测试为 id PK + 四个同字段组合全索引 + NULLIF(source_id,\'\') 唯一表达式索引；没有伪造 SQLite 部分索引支持。原生单列查找索引仅属于补充探针。持久文件事务使用默认设置，未关闭 fsync 或测试崩溃。',
'- ClickHouse：26.10.2.103 原生 ARM；MergeTree，月分区，site/time/id 排序，LowCardinality 低基数字段。查询上限 1/6（四库图用 6），内存上限 4 GiB，服务上限 8 GiB，mark cache 128 MiB；fsync_after_insert=0、fsync_part_directory=0。',
'- PostgreSQL：18.6；shared_buffers 128 MiB，work_mem 4 MiB，max_parallel_workers_per_gather=6，max_parallel_workers=8，fsync=on，synchronous_commit=on。初始加载用 COPY，计时写入用多行 INSERT；不把 COPY 初始加载当作计时吞吐。',
'- 原生约束不同：CH MergeTree 排序键不强制唯一，不能把相同生成内容等同于完整事务/去重语义兼容；本次生成的编号唯一，未做并发重复写入故障测试。[MergeTree 说明](https://clickhouse.com/docs/reference/engines/table-engines/mergetree-family/mergetree)',
'- SQLite NORMAL、DuckDB 默认持久事务、PG 同步提交与 CH 默认 part 写入的失败保证不同；没有按同一掉电保证校准。DuckDB/SQLite 为进程内，PG/CH 含本机往返。',
'- DuckDB 2.0 的本地嵌入读写模式由一个进程持有数据库，可在该进程内并发多线程；更新同一行可能发生冲突。2.0 另有 Quack 服务模式等方案，这不等于本次嵌入测试已验证多进程服务或商业租户负载。[官方并发说明](https://duckdb.org/docs/2.0/connect/concurrency)', '',
'## 证据与复现', '',
'index.html 是四库 Chart.js 离线交互图；personal.html 保留个人版单/多线程、访问查找、采集式写入、直接批写、边写边查、缓冲区峰值。GitHub README 用 PNG，网站可托管 HTML。本次未提交、推送或部署。', '',
'- results.jsonl / results.json：SQLite/DuckDB 原始测量与展示值。',
'- postgres-results.jsonl：按完整五项统计新跑的 PG 测量。',
'- clickhouse-reused-results.jsonl：沿用且再次验证输入/报告的 CH 原始测量。',
'- four-engines.json：四库展示值与每条来源。',
'- duckdb-native-index.jsonl：原生查找索引补充探针，包含执行计划。',
'- profiles/：独立的未计时 DuckDB JSON 诊断。',
'- checks/：Chrome 交互、数据核验、源码检查及独立复核。', '',
'完整复现方法见 [基准工具说明](../../../../tools/dbbench/README.md)。桌面包另含所需最小源码。所有数据库、服务目录和事件输入均为本次临时生成；复现时必须新建独立目录，禁止连接现有实例。', '',
'## English guide', '',
'The current cloud source already pairs PostgreSQL for operational records with ClickHouse for event analytics. Keep SQLite as the personal-edition default while evaluating DuckDB as an analytics candidate. Four engines share identical 27-column synthetic inputs and matching complete report hashes; CH reuses the explicitly identified earlier run today and PG remeasures all five summary fields. Direct Appender/bulk writes and per-event lookup plus INSERT are different workloads. The native single-column DuckDB lookup-index probe is separate from the baseline. Resources, cache budgets, client preparation and durability differ; no production instance was accessed or changed. Use the language button for English charts and the English PNGs for sharing. No deployment or data migration was performed.', '']
(out/'README.md').write_text('\n'.join(lines))
print('Four-database report written from observed measurements')
