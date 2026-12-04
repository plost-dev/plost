"""Generate the recorded ClickHouse study report from validated measurements."""
import json
import pathlib
import sys

out = pathlib.Path(sys.argv[1])
data = json.loads((out/'results.json').read_text())
records = data['records']
def row(n, engine, metric):
    return next(r for r in records if r['rows']==n and r['engine']==engine and r['metric']==metric)
def val(n, engine, metric):
    return row(n,engine,metric)['median']
def f(x): return f'{x:,.2f}'
lines = ['# Plost：ClickHouse 统计查询、写入和空间实测', '',
'日期：2026-11-11（目录按本组测试开始日 2026-11-10 归档）。所有测试使用新建临时合成数据；没有打开、读取或修改现有实例。没有迁移、部署或接入 ClickHouse 到当前 Go 后端。', '',
'[打开离线交互图表](index.html) · [浅色图](plost-clickhouse-light.png) · [深色图](plost-clickhouse-dark.png) · [English light](plost-clickhouse-light-en.png) · [English dark](plost-clickhouse-dark-en.png)', '',
'## 结论', '',
'在这台机器、这套精确统计和配置下，300 万条事件的完整 30 天汇总，优化后的 SQLite 为 6.85 秒，ClickHouse 单查询线程为 243 毫秒、最多 6 线程为 62 毫秒，分别约快 28 倍、110 倍。访问趋势为 7.11 秒、287 毫秒、77 毫秒。所有规模的五类报告结果规范化校验均一致，没有用近似去重换速度。', '',
'小数据短窗口并非必然受益：10 万条事件的 24 小时完整汇总，SQLite 约 4.12 毫秒，ClickHouse 单线程 7.02 毫秒、最多 6 线程 4.41 毫秒。', '',
'写入的决定因素是批量大小。300 万初始事件、追加批量 64 条时，SQLite 约 16,817 条/秒，ClickHouse 约 1,052；乱序批量 16,384 条时分别为 14,865、167,405 条/秒。这里是预分配访客/访问编号后的直接批写，不是 Plost 接口或完整事件处理吞吐。', '',
'建议个人部署继续以 SQLite 为默认选项。经常跨百万明细做长时间范围统计、并且能聚合写入的场景，可以考虑另设 ClickHouse 统计库；它需要额外服务、批量队列、失败重试和运维投入。此建议是本次结果与运行方式的推断，尚未完成应用集成或生产负载验证。', '',
'## 统计查询', '',
'单位：毫秒，越低越好。每项 1 次预热后 5 次计时，取中位数。完整汇总包含访客、访问、浏览量、跳出率、访问时长五项。CH1/CH6 表示查询线程上限 1/6。', '',
'| 初始事件 | 查询 | SQLite（已优化） | CH1 | CH6 | SQLite/CH6 |',
'|---:|---|---:|---:|---:|---:|']
metrics = [('summary_1d','完整 24 小时汇总'),('summary_30d','完整 30 天汇总'),('page_visitors_30d','页面访客榜'),('entry_pages_30d','入口页面'),('trend_30d','30 天访问趋势')]
for n in [100000,1000000,3000000]:
    for key,label in metrics:
        a,b,c = [val(n,e,key) for e in ['sqlite','clickhouse_1','clickhouse_6']]
        lines.append(f'| {n:,} | {label} | {f(a)} | {f(b)} | {f(c)} | {a/c:.1f}× |')
lines += ['', '## 写入', '',
'单位：条/秒，越高越好；每项 3 次有限批次的中位数。两边每个写入用例都从独立、相同初始行数的副本开始；已有的五个 SQLite 索引保持启用。ClickHouse 写入只测一组，图中 CH1 显示未单独测量，不能把线程组当作两次写入观测。', '',
'| 初始事件 | 时间顺序 | 每次提交条数 | SQLite | ClickHouse |', '|---:|---|---:|---:|---:|']
for n in [100000,1000000,3000000]:
    for batch in [64,256,16384]:
        for mode,label in [('append','追加'),('shuffled','乱序历史')]:
            key=f'bulk_{mode}_{batch}'
            lines.append(f'| {n:,} | {label} | {batch:,} | {f(val(n,"sqlite",key))} | {f(val(n,"clickhouse_6",key))} |')
lines += ['', '输入事件在计时前生成；ClickHouse 的 JSON 请求体也在计时前编码，SQLite 参数/SQL 拼装仍在计时内。因此这组数字包含不同客户端路径的开销，不能视为纯服务端性能。没有逐条查找会话、HTTP 接收、GeoIP 或完整采集管道。64/256 条模式每样本写 8,192 条，16,384 条模式每样本写 32,768 条。SQLite 一个逻辑批次一个事务，单条 SQL 最多 512 行；ClickHouse 一个批次一个同步 HTTP 插入，async_insert 关闭，max_insert_threads=1。没有长期饱和压测。', '',
'## 空间：有效数据和实际旧块都列出', '',
'单位：MiB（1,048,576 字节），同样初始事件数、写入探针前。SQLite 为事件表和索引所在数据库页；ClickHouse 为 system.parts.bytes_on_disk，分别列有效 parts 和包含 inactive parts 的全部数据块。全部数据块是该时刻的采样，并非最终稳定占用或峰值。服务程序、日志、固定服务开销、查询临时空间不包含在内。', '',
'| 初始事件 | SQLite 数据与索引 | CH 有效 parts | CH 含待清理旧块的全部 parts | CH 有效/全部块数 |', '|---:|---:|---:|---:|---:|']
for n in [100000,1000000,3000000]:
    r=row(n,'clickhouse_6','storage_before');p=r['details']['parts']
    lines.append(f'| {n:,} | {f(val(n,"sqlite","storage_before")/2**20)} | {f(r["median"]/2**20)} | {f(float(p["all_parts_bytes"])/2**20)} | {int(float(p["active_parts"]))}/{int(float(p["all_parts"]))} |')
lines += ['', '300 万行的 ClickHouse 有效数据约 245 MiB，比 SQLite 1,663 MiB 小约 85%；但采样时包含待清理旧块约 846 MiB，不能宣传整个服务只占 245 MiB。后台合并停止不等于旧块已经被清理。测试等待合并静默（最多 90 秒、连续 3 次检查无活跃合并），没有执行 OPTIMIZE FINAL；原始结果保留静默等待和 parts 信息。', '',
'## 瓶颈与配置边界', '',
'SQLite 的执行计划显示长范围读取需要通过站点/时间索引访问明细，并为精确去重、分组、排序建立临时 B-tree。此次使用上一轮优化后的窄字段物化 SQL，无新增覆盖索引；不能把差异全部归因于单一索引。ClickHouse 的按列扫描、排序存储、精确聚合以及线程并行适合这组长范围报表；单线程结果也保留，避免把多核收益全部算作存储引擎收益。该归因结合执行计划和文档推断，未做 CPU/磁盘火焰图分解。', '',
'ClickHouse 小批同步插入的固定处理、排序/压缩、创建数据块与 HTTP 往返开销难以摊薄；大批次后吞吐显著改善。频繁的小批写入还会积累 parts 和后台合并工作。这与官方的[批量写入说明](https://clickhouse.com/docs/concepts/best-practices/selecting-an-insert-strategy)、[数据块结构](https://clickhouse.com/docs/concepts/core-concepts/parts)一致。精确去重使用 [uniqExact](https://clickhouse.com/docs/reference/functions/aggregate-functions/uniqExact)，其内存会随去重基数增长。', '',
'- 测试机：Apple M5 Max、18 个逻辑 CPU、64 GiB RAM、macOS 27.3。SQLite 3.54.1；ClickHouse 26.10.2.103 official，原生 macOS ARM。结果是本机暖缓存测试，不是小型 VPS 容量承诺。',
'- 相同生成器、seed 20261110；10 万/100 万/300 万，每个规模均覆盖 30 天，多站点，目标站点约 66%，pageview 约 90%；27 列完全相同输入，JSON 输入 SHA-256 保留于 results.jsonl。历史时间戳乱序，不能代表所有追加布局。',
'- SQLite：WAL/NORMAL、4 MiB 缓存/连接，最多 6 读连接、1 写连接；报表单条 SQL 的执行不等于 6 个查询线程。',
'- ClickHouse：MergeTree，按月分区，ORDER BY(site_id,timestamp,id)，低基数字段 LowCardinality(String)，访客/访问标识保持 String，未预计算汇总、未用物化聚合表；每个查询 1/6 线程上限，查询内存上限 4 GiB、服务器上限 8 GiB、mark cache 128 MiB、uncompressed cache=0、结果缓存关闭。内存上限不是实际内存使用量；没有 RSS/峰值内存或每核等资源容量测量。两边缓存预算不同。',
'- SQLite NORMAL 与 ClickHouse fsync_after_insert=0、fsync_part_directory=0 的掉电保证不同；未做断电/崩溃测试。同步返回不意味着相同的持久性承诺。',
'- 引擎依次计时，无独占机器、无操作系统冷缓存清理或硬性 CPU 隔离。ClickHouse HTTP 往返包含在读计时，SQLite 使用进程内驱动。',
'- 五类报告全结果规范化后 SHA-256 一致（浮点保留六位），36 个写入用例最终行数全部通过；这不是任意数据分布、空窗口、Unicode、时区等所有语义的全后端兼容认证。',
'- PostgreSQL/MySQL 未在本轮重跑。原三库测试保留在上一轮交付中；旧版三字段 overview 与本轮五字段完整汇总不能直接比。写入路径也不同，不把旧写入分数与本轮混成四库排名。', '',
'## 交付与复现', '',
'index.html 内嵌 Chart.js 4.5.1（MIT）及原始实测值，可离线打开、切换中英文/浅深色/数据量/查询/批量写入/两种空间口径，并导出当前 PNG。GitHub README 使用 PNG；交互 HTML 可另托管。此次未发布官网或 GitHub。', '',
'results.jsonl 为原始观测，results.json 为图表数据（包含同次空间观测派生的 all-parts 指标），write-validation.json 为写入核验，checks/verification.json 为 Google Chrome 156 个图表状态与实际交互检查。浅深色中英文图、详情图均已导出；360/1200 宽布局已查看。', '',
'源码和复现方法见 [基准工具](../../../../tools/dbbench/README.md#clickhouse-statistics-study)。桌面交付另含仅本工具所需的最小源码目录。所有测试实例和合成数据库使用隔离临时目录，测完停止并清理；未触碰现有实例。', '',
'## English reading guide', '',
'This study compares freshly generated, identical 100k/1m/3m event fixtures with optimized SQLite and ClickHouse query thread caps of 1 and 6. Five exact report outputs match at every scale; no approximate distinct counts or precomputed summaries are used. At 3m rows, the complete 30-day summary is 6,845 ms / 243 ms / 62 ms. Writes and storage are measured once for ClickHouse, not separately per read-thread profile. Small synchronous batches are slower; large batches amortize part creation. The 245 MiB active-part footprint excludes inactive parts (846 MiB including inactive at sampling) and all fixed service overhead. Cache budgets, client preparation and crash guarantees differ. This warm 64-GiB desktop test is neither an application-ingestion capacity claim nor a production backend integration. PostgreSQL/MySQL belong to the earlier separate round. Open index.html and choose English for the interactive chart, or use the English PNGs. No existing instance data was accessed or changed.', '']
(out/'README.md').write_text('\n'.join(lines))
print('Report written from measured records')
