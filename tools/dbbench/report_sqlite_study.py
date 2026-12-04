# -*- coding: utf-8 -*-
import json,pathlib,sys,statistics,math
out=pathlib.Path(sys.argv[1]);data=json.loads((out/'results.json').read_text());r=data['records']
profiles=['baseline','sql_only','sql_narrow','sql_wide'];names=['原始查询','只改查询','查询＋窄索引','查询＋宽索引']
def row(p,m,n=3000000):return next(x for x in r if x['engine']==p and x['rows']==n and x['metric']==m)
def v(p,m,n=3000000):return row(p,m,n)['median']
def num(p,m,n=3000000,scale=1,digits=2):return f'{v(p,m,n)/scale:,.{digits}f}'
def table(items,n=3000000):
 s='| 项目 | '+' | '.join(names)+' |\n|---|---:|---:|---:|---:|\n'
 for label,key,scale,digits in items:s+='| '+label+' | '+' | '.join(num(p,key,n,scale,digits) for p in profiles)+' |\n'
 return s
s='''# SQLite 查询优化与索引代价复测

2026-11-10 · [打开交互对比图](index.html) · [全部结果与执行计划](results.json) · [原始测量](results.jsonl)

## 已采用的方案

**本地个人部署版源码采用“只改查询”，不默认增加索引。现有实例、数据库及历史数据均未读取或修改，没有部署。**

汇总改成先读取一次过滤后的窄明细，再独立计算访客去重、按访问分组和派生指标，避免重复建立访问去重结构。趋势明确复用同一份窄明细，减少重复扫描和日历分桶计算。访客、访问、跳出、时长、筛选、快照与时区口径保持一致；没有把每日去重数相加。

查询构造位于 `internal/reportquery/sqlite.go`，生产查询和本轮基准共用同一构造函数。PostgreSQL 查询路径保持原样。新增索引只存在于临时合成数据库中；候选语句见 [candidate-indexes.sql](candidate-indexes.sql)。

![SQLite 查询优化、追加采集、乱序批量写入与占用对比](plost-sqlite-optimization-light.png)

## 300 万条事件：读取

单位为毫秒，预热一次后计时五次，取中位数。**完整汇总包括访客、访问、浏览量、跳出率、访问时长**：原始路径两条 SQL，优化路径一条 SQL。不能把它与上一轮三字段 overview 的数值直接混比。

'''+table([('完整 24 小时汇总','summary_1d',1,2),('完整 30 天汇总','summary_30d',1,2),('30 天访问趋势','trend_30d',1,2),('30 天页面访客榜','page_visitors_30d',1,2),('30 天入口页面','entry_pages_30d',1,2)])
s+=f'''
只改查询：30 天汇总下降 {(1-v('sql_only','summary_30d')/v('baseline','summary_30d'))*100:.1f}%，趋势下降 {(1-v('sql_only','trend_30d')/v('baseline','trend_30d'))*100:.1f}%。页面访客榜和入口页面 SQL 本次未改，保留它们是为了观察索引是否带来收益，不能把原始与 SQL-only 之间的少量波动归因于查询改写。

## 300 万条事件：写入与持久占用

采集式写入为时间递增的追加事件，每条先查询所属访问再插入，每批最多 64 条；每个方案重复五次。批量写入为乱序历史事件，每批 256 条，重复三次，速率只计 SQL 执行时间。混合读取为六个工作线程各查询五次完整 24 小时汇总，与一次采集写入突发重叠。

'''+table([('追加采集（条/秒）','ingest',1,0),('乱序批量（条/秒）','bulk_ingest',1,0),('混合场景写入（条/秒，单次突发）','mixed_ingest',1,0),('混合读取延迟（ms，30 次样本）','mixed_read',1,2),('相同行数的表及索引（MiB）','storage_before',1048576,2)])
s+='\n新增索引相对 **SQL-only 无新增索引方案** 的代价：\n\n| 候选 | 追加采集变化 | 乱序批量变化 | 增加占用 | 占用增幅 |\n|---|---:|---:|---:|---:|\n'
for p,name in [('sql_narrow','窄索引'),('sql_wide','宽索引')]:
 growth=v(p,'storage_before')-v('sql_only','storage_before')
 s+=f"| {name} | {(v(p,'ingest')/v('sql_only','ingest')-1)*100:+.1f}% | {(v(p,'bulk_ingest')/v('sql_only','bulk_ingest')-1)*100:+.1f}% | {growth/1048576:,.2f} MiB | {growth/v('sql_only','storage_before')*100:+.1f}% |\n"
s+='''
本轮追加采集的差异明显小于乱序批量导入。追加写入的时间索引键接近顺序增长，乱序历史写入更容易更新分散的索引页；这一数据形状与观察到的代价差别一致，但本轮未单独采集磁盘写入字节数，不能把所有差异归结为某一个 I/O 计数。

SQL-only 没有改变写入语句或索引。其单独写入速率与基线之间的差异属于本轮观测，不据此宣传写入能力提升。混合负载也是有限突发，不能当成持续最大承载量。

窄索引对汇总和趋势有效，但没有改善本轮入口页；宽索引明显改善页面访客榜，却多占约三成空间。先采用没有持久占用增长的查询改写更稳妥；索引留作有明确报表需求时的后续选择，不对现有实例自动创建。

## 不同数据量

### 完整 30 天汇总（ms）

| 初始事件数 | 原始查询 | 只改查询 | 查询＋窄索引 | 查询＋宽索引 |
|---|---:|---:|---:|---:|
'''
for n in [100000,1000000,3000000]:s+='| '+f'{n:,}'+' | '+' | '.join(num(p,'summary_30d',n) for p in profiles)+' |\n'
s+='\n### 写入前、相同行数的表和索引占用（MiB）\n\n| 初始事件数 | 原始查询 | 只改查询 | 查询＋窄索引 | 查询＋宽索引 |\n|---|---:|---:|---:|---:|\n'
for n in [100000,1000000,3000000]:
 assert v('baseline','storage_before',n)==v('sql_only','storage_before',n)
 s+='| '+f'{n:,}'+' | '+' | '.join(num(p,'storage_before',n,1048576) for p in profiles)+' |\n'
s+='''
写入探针会增加事件数；每档、每方案增加相同数量，没有通过删除数据或 VACUUM 制造空间收益。结束占用另存于原始结果 `storage_after` 中：

| 初始事件数 | 写入后事件数（各方案相同） | 原始占用 MiB | SQL-only 占用 MiB | 窄索引占用 MiB | 宽索引占用 MiB |
|---|---:|---:|---:|---:|---:|
'''
for n in [100000,1000000,3000000]:
 counts=[row(p,'storage_after',n)['details']['rows_after_probes'] for p in profiles];assert len(set(counts))==1
 s+='| '+f'{n:,}'+' | '+f'{counts[0]:,}'+' | '+' | '.join(num(p,'storage_after',n,1048576) for p in profiles)+' |\n'
s+='''
## 方法、正确性和边界

- 硬件：Apple M5 Max，18 逻辑核，64 GiB RAM，macOS 27.3；SQLite 版本见图和 results.json。
- 每档全新生成基础库，再复制为四种独立副本；基础数据内容、行顺序和标识一致。固定种子 20261110，所有档位覆盖 30 天，多站点、重复访客和不同长度访问；主站占总事件约 66%，总事件中 90% 为 pageview。
- 所有方案配置相同：WAL、synchronous=NORMAL、cache_size=-4096 每连接、temp_store=FILE；一个写连接，最多六个读连接。读取绕过产品缓存，操作系统缓存预热，不是冷盘测试。
- 五类受测报表在四种方案、三个规模下核对结果校验值，全部一致；校验规范将数值格式化到小数点后六位并排序。应用代码回归测试另外覆盖空范围、浏览器标识回退、同一次访问中多个访客标识、过滤、快照水位、跨日、DST、UTC 和 45 分钟偏移时区，以及分钟至月分桶。
- 访客仍独立去重，不能用每访问选一个访客或把每日访客相加代替。没有改写统计指标定义。
- 中位数采用通常定义：偶数个样本取中间两项平均值。混合读取的 30 个原始样本完整保留，原始上中位汇总另存于 results-upper-median-original.jsonl，未重新采样或改写计时值。
- 每次采集突发的事件数、64 行事务批次耗时、所有样本和最后行数均在结果中；追加采集包含客户端合成事件生成、所属访问查询、插入及提交，排除 HTTP、GeoIP 与 4ms 收集等待。批量速率只计 SQL 执行。
- 空间比较在相同初始行数和 WAL 回写后进行，包含统计信息页；没有测查询期间临时工作文件峰值，也没有做断电、低内存 VPS、远程数据库或长时间饱和测试。不要据此承诺生产容量。
- 全程只使用本轮新建的临时库，没有读取或操作现有实例。测试结束后清理临时数据，保留数值结果和复现工具。

## 你提到的另一个统计数据库

旧版源码使用 **PostgreSQL + ClickHouse**。前者维护账号、站点等业务信息，ClickHouse 的 `events_v2` / MergeTree 负责访问事件及统计分析。当前 Go 个人版已经改成 SQLite 或 PostgreSQL 二选一，没有同时运行 ClickHouse；现有资料中没有发现 InfluxDB 接入记录。本次没有改动、启动或迁移旧版数据库。

## 文件与复现

[查询源码差异](query-changes.patch) · [候选索引](candidate-indexes.sql) · [复现工具说明](../../../../tools/dbbench/README.md)

交互图支持中英文、浅深色、数据量和场景切换，可导出当前场景 PNG。PNG 适用于 GitHub README；交互 HTML 可自行托管到官网，本次未发布。浅色/深色中文总览和英文总览均在本目录。

参考：[SQLite 物化提示](https://www.sqlite.org/lang_with.html)、[表达式索引](https://www.sqlite.org/expridx.html)、[覆盖索引和查询计划](https://www.sqlite.org/queryplanner.html)。
'''
(out/'README.md').write_text(s)
print(out/'README.md')
