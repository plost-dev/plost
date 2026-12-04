# -*- coding: utf-8 -*-
import json,pathlib,sys
out=pathlib.Path(sys.argv[1]);data=json.loads((out/'results.json').read_text());rows=data['records']
engines=['sqlite','postgres','mysql'];names=['SQLite','PostgreSQL','MySQL']
def get(e,n,m):return next(r for r in rows if r['engine']==e and r['rows']==n and r['metric']==m)
def val(e,n,m,div=1):
 d=get(e,n,m)
 return f'**>{d.get("threshold_ms",0):,}（超时）**' if d.get('median') is None else f'{d["median"]/div:,.2f}'
def table(metrics,n=3000000,unit='ms'):
 s='| 测试项目 | SQLite | PostgreSQL | MySQL |\n|---|---:|---:|---:|\n'
 for label,m in metrics:s+='| '+label+' | '+' | '.join(val(e,n,m) for e in engines)+' |\n'
 return s
versions='\n'.join('- '+v['engine']+': '+v['version'] for v in data['versions'])
s='''# Plost 数据库 SQL 初测

日期：2026-11-10。**这是 30 天乱序合成历史数据的本机 SQL 测试，不是生产容量承诺，也不是三个后端均已可用的产品公告。**

[打开交互图](index.html) · [原始结果与执行计划](results.json) · [复现工具及详细方法](../../../tools/dbbench/README.md)

![SQLite、PostgreSQL、MySQL 在 300 万条乱序历史事件上的查询、写入和存储对比](plost-benchmark-light.png)

## 建议

个人部署版继续默认 SQLite；它部署简单，短范围查询和单写入队列的工作方式都适合当前产品。PostgreSQL 保留为可选项，特别是长范围报表、复杂聚合与读并发较多时；本轮多项读取确实更快，不能预设它“查询并不会更好”。MySQL 暂保留为 SQL 评估，不仅凭一组跑分就增加正式存储后端的维护范围。

选型主要看**每次要统计的事件量、去重基数、查询复杂度和并发量**，不能只按数据库总行数划线。当前产品的结果缓存和预热能改善用户感知，但图中的读取绕过了这些缓存，目的是观察数据库计算成本。

## 测试环境

'''+data['machine']['description']+'\n\n'+versions+'''

三种引擎顺序测试，均只使用新建临时数据库。没有读取、迁移或修改现有实例，没有发布、部署或新增 MySQL 产品选项。

基准缓存：SQLite 每连接 4 MiB，WAL/NORMAL；PG shared_buffers 128 MiB、work_mem 4 MiB、同步提交；MySQL InnoDB 128 MiB、同步提交、binlog 关闭。**缓存预算和持久性语义不相等。** SQLite FULL 同步写入另测，不将它与 NORMAL 混为一谈。系统文件缓存未清空，不是冷盘测试。

数据包括多个站点；主站约占 66% 总事件，全部事件的 90% 为 pageview。300 万总事件中，主站 30 天内有 180 万条 pageview。访问含 1、2、3、4 条事件，存在跳出和重复访客。固定种子 20261110；每一档数据均覆盖 30 天。物理写入顺序与时间顺序不同，可能比连续实时采集更容易触发随机回表，必须保留这一限定。

## 读取耗时

单位为毫秒。每项先预热 1 次，再计时 5 次，以下取中位数。最小值、最大值与每个样本可在交互图和原始结果中查看；小差异不作胜负结论。

### 近 24 小时汇总

| 事件总量 | SQLite | PostgreSQL | MySQL |
|---|---:|---:|---:|
'''
for n in [100000,1000000,3000000]:s+='| '+f'{n:,}'+' | '+' | '.join(val(e,n,'overview_24h') for e in engines)+' |\n'
s+='\n### 300 万条时的各项查询\n\n'+table([('24 小时汇总','overview_24h'),('30 天汇总','overview_30d'),('30 天跳出率与访问时长','bounce_duration_30d'),('30 天页面访客榜','pages_rank_30d'),('30 天入口页面','entry_pages_30d'),('30 天访问趋势','trend_30d')])
s+='''
## 写入与混合负载

采集式写入每批最多 64 条、每条先 SELECT 所属访问再 INSERT；每次突发 2,048 条。只测数据库调用，包含客户端生成和提交，不含 HTTP、GeoIP、4ms 收集等待和完整服务队列。**只有一次有限突发采样，不是持续承载上限，也不是高并发 HTTP 请求数。**

单位为条/秒：

'''+table([('采集式写入','ingest_rows_per_sec'),('6 读线程重叠时写入','mixed_write_rows_per_sec'),('每批 256 条灌入','load_rows_per_sec')],unit='rows/s')
s+='''
混合读取是六个线程各执行五次近 24 小时去重查询，与一个写线程重叠。它是短突发，不是持续稳态；原始结果保存每次读取耗时。批量灌入速率只针对本阶段新增行，不代表历史总行数除以全程时间。

## 存储占用

只比较事件表及其索引；单位 MiB。MySQL 来自系统表估计，不是精确文件大小；SQLite 包含写入探针后释放的页。表类型、部分索引实现和 VARCHAR 适配也会影响占用。

| 事件总量 | SQLite | PostgreSQL | MySQL |
|---|---:|---:|---:|
'''
for n in [100000,1000000,3000000]:s+='| '+f'{n:,}'+' | '+' | '.join(val(e,n,'table_and_indexes_bytes',1048576) for e in engines)+' |\n'
s+='''
## 主要瓶颈与优化顺序

1. **历史报表反复读取大范围事件。** SQLite 执行计划显示趋势查询对同一范围存在多个读取分支。当前完整报表同时计算多个分区，会放大读取、CPU 和临时结构的开销。先减少重复扫描、按需加载，再评估长期结果快照。
2. **高基数去重、分组和排序。** 访客和访问是长字符串标识，`COUNT(DISTINCT)`、按访问分组、窗口排序都要建立临时结构。SQLite 显示临时 B 树；PG 计划中出现外部归并排序和临时块读写。不能把每日去重访客直接相加来替代整段准确去重。
3. **时间索引取数需要回到宽事件行。** 乱序历史数据会放大这个成本。覆盖索引探针能验证一部分影响，但索引变大也会增加存储、写入和维护成本，不能仅凭读耗时就加入正式结构。
4. **采集有应用层串行瓶颈。** 当前一个写队列、一个写连接，64 条一批；每条还先查询所属访问。换成服务型数据库也不会自动增加写线程，反而会增加每条查询的网络往返。应先看队列等待、会话查询与提交成本，再决定是否需要调整批量写入或会话定位方式。
5. **资源配置与稳定性同样重要。** PG 的 work_mem、MySQL 的缓冲池、临时表和排序落盘会影响长报表。SQL 优化或缓存调整后的结果应独立标注，不应替换基线成绩。

SQLite 覆盖索引仅加在本轮临时测试库，未改正式项目。完整执行计划与附加实验保存在 raw/ 中。
'''
probe=out/'raw/sqlite-covering.jsonl'
if probe.exists():
 pr=[json.loads(l) for l in probe.read_text().splitlines()]
 def pv(m):return next(r['median'] for r in pr if r['metric']==m)
 if any(r['metric']=='trend_30d' for r in pr):
  old=get('sqlite',3000000,'table_and_indexes_bytes')['median'];new=pv('table_and_indexes_bytes')
  s+=f'\n覆盖索引探针：30 天汇总 {get("sqlite",3000000,"overview_30d")["median"]:,.2f} → {pv("overview_30d"):,.2f} ms；事件表及索引 {old/1048576:,.2f} → {new/1048576:,.2f} MiB，增加 {(new-old)/1048576:,.2f} MiB。该探针未测加索引后的写入代价，不能直接建议采用。\n'
failure=out/'raw/mysql-failure.json'
if failure.exists():s+='''
## MySQL 失败记录

MySQL 8.4.7 的 300 万条入口页面查询在首次和同配置重启后均触发 180 秒客户端超时，同时管理连接也卡住。线程采样看到 `buf_LRU_get_free_block` 等待；根因尚未确定，不能据此宣称 MySQL 普遍不适合本项目。失败元数据保留在 [mysql-failure.json](raw/mysql-failure.json)，实际展示成绩的重试条件与结果以该记录和恢复记录为准。不得将超时填成零毫秒，或隐去失败后宣称测试全程稳定。
'''
s+='''
## 分享和复现

- GitHub README 不能执行 Chart.js。使用 PNG 图片，链接到自行托管的 `index.html`。
- 官网可嵌入交互图，或直接托管本文件夹；本次没有自动改动或部署官网。
- `index.html` 内嵌 Chart.js 4.5.1 和测量数据，可离线打开。保留同目录的 results.json、README.md 与 raw/ 可继续检查来源。
- `plost-benchmark-light.png` / `plost-benchmark-dark.png` 是中文总览；带 `-en` 的为英文版。交互图里的“导出 PNG”可导出当前选中的单项对比。
- 深色总览：![深色数据库对比](plost-benchmark-dark.png)
- 英文总览：![Database benchmark, English](plost-benchmark-light-en.png)

详细运行方式、数据生成规则、MySQL 适配和边界见 [工具说明](../../../tools/dbbench/README.md)。根目录应用依赖不因测试增加 MySQL 驱动。

参考：[SQLite WAL](https://www.sqlite.org/wal.html)、[PostgreSQL EXPLAIN](https://www.postgresql.org/docs/current/sql-explain.html)、[MySQL InnoDB buffer pool](https://dev.mysql.com/doc/refman/8.4/en/innodb-buffer-pool.html)、[Chart.js API](https://www.chartjs.org/docs/latest/developers/api.html)。
'''
s+='\n## 验证记录\n\nGoogle Chrome 检查了 144 种图表状态、中英文、深浅色、360/1200px、实际控件、PNG 下载及减少动态效果。主项目通过 go test ./...、go test -race ./...、go vet ./... 和 CGO_ENABLED=0 Linux amd64 构建；独立测试工具通过竞态测试与 vet。所有数据库集成测试仅使用本轮新建临时实例。界面检查记录见 checks/verification.json。\n'
(out/'README.md').write_text(s)
print(out/'README.md')
