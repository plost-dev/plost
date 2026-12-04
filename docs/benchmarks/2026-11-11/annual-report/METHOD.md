# 12 个月报表实验方法

本轮只修改隔离基准工具与 opt-in 测试，不改变个人版服务查询、不部署、不读取 Umami 或 CleanIP 现有数据。TinyTraffic 作为架构参考：列式追加分析、按引擎重写聚合、减少重复扫描。实验自行实现，没有复制其源码；不是 TinyTraffic 完整应用与 Plost 的产品跑分。

## 固定标本

- 2,200,000 条 pageview、1,200,000 个访问标识、808,000 个访客标识、200 个真实 ISO 国家代码。
- 查询区间：2025-11-01 00:00:00 至 2026-11-01 00:00:00 UTC，左闭右开；有数据的月份为 2026 年 5–10 月。
- 每 6 个访问的浏览量为 3、2、2、2、1、1，共 11 条；重复访问保留同一访客标识，标识限定在同一个 UTC 月内。
- 3,000 个页面、1,000 个省份标签、10,000 个城市标签，6 类来源；地理和来源分布为合成压力输入，不代表 CleanIP 真实分布。
- 字段采用当前个人版事件表结构与长哈希标识；SQLite 沿用当前应用索引与 6 个读连接、每连接 4 MiB 缓存、temp_store=FILE、WAL/NORMAL。
- 同一个确定性生成器为两个数据库生成完全相同的有序输入；分别计算完整逐行 JSON 输入 SHA-256，只有一致才开始比较。SQLite 和 DuckDB 再独立核对四个基数。
- 合成数据库在任务独立临时目录保留；不提交数据库。生成器、固定日期、输入摘要和原始测量可以复现标本。

## 三个 SQL 方案

1. 当前 SQLite：使用当前 SQLiteOverview 构造器、当前月/日边界 CASE 和分类 SQL，已包含现有的 CTE materialization 优化，不拿旧未优化版本作基线。
2. DuckDB 相同 SQL：对同一输入运行相同查询，隔离数据库引擎与存储方式的影响。追加式分析副本不设置事务业务的点查索引。
3. DuckDB 重写：汇总用 GROUPING SETS 分别对访客与访问精确分组；入口/出口用带 timestamp/id 联合排序键的 arg_min/arg_max，替代每条明细的 row_number 排序。其余查询与第二个方案相同。

每个方案包含 15 个查询族：完整五项汇总、趋势、国家、页面浏览量、来源、浏览器、OS、设备、语言、屏幕、页面访客、省份、城市、入口、出口。不是完整 UI 的全部隐藏页签，也不含实时地图、健康检查、网络和浏览器渲染。

同时最多 6 个查询。DuckDB 每个查询最多 6 线程，实例内存上限 1 GiB；SQLite 没有相同的整体内存硬限制，这不是内存或 CPU 严格等额的数据库排名。未测进程峰值 RSS，也不把数据库缓冲上限当成 RSS。机器为本机 macOS arm64，Go/数据库版本与 CPU 数见 fixture.json，不能外推到小 VPS。

先记录一次 SQLite 首次计算，再测 3 轮，每轮旋转方案执行顺序；逐项保存耗时与规范化完整结果摘要。浮点数统一到小数点后 6 位，分类结果排序后比较所有返回行，不只比较行数或总和。结果不一致立即中止。第一遍并不等于真正磁盘冷读：没有清空操作系统文件缓存。

## 精确快照与现有应用缓存

另测 SQLite 保存这 15 个查询的完整返回结果：构建包含原始查询、结果序列化与写盘；关闭并重开快照库后，测 12 个月→30 天→12 个月的真实读取与反序列化。逐项校验读取结果与基线一致，并验证数据修订号改变后缓存必须未命中。缓存命中耗时不作为原始 SQL 性能。

快照实验仅针对不可变的合成输入。生产化仍需站点/时区/筛选/范围/口径版本键、稳定截止时间，以及导入、删除、恢复和迟到事件的修订失效；维护修订号，不能每次请求重新计算全库 SHA-256。也未证明任意新筛选或首次打开都能毫秒返回。不直接相加每日访客、不平均每日跳出率或时长，不丢弃明细。

实际应用测试调用当前 App.cachedReport / computeReport，使用同一合成 SQLite 标本，执行 12mo→30d→12mo→30d→12mo。包括基础 Report 的汇总、对比期、趋势与分类，不包含 ui=1 扩展页签，也不包含 HTTP、鉴权、网络、浏览器或 Umami。此测试的数值与 SQL 15 族总耗时不能混为同一指标。

## 正确性与复现

小规模测试另外覆盖一个访问中有多个访客、回退浏览器标识、相同时间戳的 id 次序、非 pageview 事件和空结果。

```sh
cd self-hosted-go/tools/dbbench
GOCACHE=/tmp/plost-annual-go-cache go test -tags duckdb_bench ./...
GOCACHE=/tmp/plost-annual-go-cache go build -tags duckdb_bench -o /tmp/plost-annual-bench .
/tmp/plost-annual-bench -annual-study-dir /tmp/plost-annual-NEW -annual-rows 2200000
cd ../..
PLOST_ANNUAL_SYNTHETIC_DIR=/tmp/plost-annual-NEW GOCACHE=/tmp/plost-annual-go-cache go test -tags annual_bench -run TestAnnualSyntheticApplicationReport -v ./internal/plost
```

目录必须新建，工具拒绝用户 DSN。实际应用测试还要求 /tmp/plost-annual- 前缀、经过验证的专用标本清单和 SQLite application_id 标记。

补充扫描与单线程实验在主实验退出、所有连接关闭后顺序执行：

```sh
/tmp/plost-annual-bench -annual-read-probe-dir /tmp/plost-annual-NEW
cd tools/dbbench
python3 report_annual.py /tmp/plost-annual-NEW
```

补充实验的 SQLite 基线重新测量为年度 24.156 秒、30 天 6.879 秒；强制顺序扫描分别为 21.244 秒、3.361 秒。主表保留主实验的 SQLite 基线，不用补测替换或挑选成绩。年度 EXPLAIN 已显示 SCAN events_v2，因此强制顺序扫描没有数量级收益；30 天访问路径的改善仍需要在其他选择率、筛选和读写混合场景验证后才能考虑生产采用。单线程 DuckDB 为每查询 1 线程、最多 6 个查询并发；不是严格等额内存或 CPU 的承诺。

应用函数序列是一次完整切换过程，不是三轮中位数。再次切回的计时精度为微秒，显示 `<0.001 毫秒` 表示低于该精度，不表示真正零耗时。
