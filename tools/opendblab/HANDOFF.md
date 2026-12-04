# OpenDB 会话交接

日期：2026-11-11。用户已明确授权把当前会话的开发成果交给另一 OpenDB 会话继续开发。本文件是交接入口；未能通过会话接口自动投递时，可让目标会话直接读取此绝对路径：

`tools/opendblab/HANDOFF.md`

## 用户目标与当前边界

用户考虑用 Go 或 Rust 开发真正独立的网站统计数据库，包含存储与查询，而不只是包装 DuckDB；希望先做简单原型，用同一份数据比较 SQLite/DuckDB/自研引擎。用户最新指示：另一个 OpenDB 会话负责后续开发，本会话把成果交接过去。不要在两个会话并行实现同一引擎。

本轮所有代码和测试都属于 Plost 个人版内的隔离实验；没有接入 Plost 服务器、迁移生产数据、提交、推送 Git 或部署。不要据此修改其他产品或读取 CleanIP/Umami 现有数据。遵守接收会话自身工作区 AGENTS.md；参考文件只按需要复制，不把 Plost 的业务代码或私有数据打包公开。

## 1. 已实现的纯 Go 原型

源码目录：`tools/opendblab/`

- `store.go`：标准库实现的追加式列存块文件，文件头 OPENDB01；每块最多 65,536 行，每行 42 字节逻辑输入；列式编码、CRC32C 校验；Append 追加后调用 File.Sync 才返回成功；关闭后可重新打开校验并查询。
- `query.go`：按站点、左闭右开时间范围及可选国家过滤，一次扫描完成精确汇总、国家访客与 UTC 月趋势；没有近似去重，不把每日 UV 相加。
- `fixture.go`：确定性合成生成器，220 万行对应 120 万次访问、80.8 万访客、200 个国家编号，12 个月窗口中 6 个月有数据。所有引擎应共享这一精简数字字段输入。Opaque numeric visitor/session IDs 为一一映射身份值，不允许用已知最大编号的稠密位图特判标本。
- `store_test.go`：正常追加/重开、输入摘要往返、跨月会话、同一会话多访客、同一访客多国家、跨站点 session 冲突、重复事件 ID 拒绝、截断尾部检测/显式修复、完整帧损坏拒绝、空筛选、取消请求和读写并发。
- `cmd/opendb/main.go`：检查现有原型文件并输出统计的 CLI。不是运行 Plost 的入口。

### 文件协议

8 字节 magic `OPENDB01`。后续每个块：16 字节 little-endian 头（行数 uint32、payload 字节数 uint32、payload 的 CRC32C uint32、保留 uint32=0），紧接列式 payload。各列依次为：

| 列 | 类型 | 每行字节 |
|---|---|---:|
| ID | uint64 | 8 |
| Site | uint32 | 4 |
| At | int64 Unix 秒 | 8 |
| Visitor | uint64 | 8 |
| Session | uint64 | 8 |
| Country | uint16 字典编号 | 2 |
| Page | uint32 字典编号 | 4 |

Append 要求 ID 全局严格递增。文件块本身兼作追加日志与存储，不是已实现了完整 WAL+checkpoint。CRC 只用于损坏检测，不是认证加密。Open 将全部块读入内存并验证，块时间 min/max 是打开时重建的内存信息。Create 创建写句柄；Open/Recover 返回只读句柄，尚不支持重开后继续追加。

### 重要未完成项

- **没有 Rust 实现或 Rust 测试**：本会话环境没有找到 rustc/cargo；不要声称 Rust 已完成或已比 Go 快。
- **没有完成这个 Go 原型与 SQLite/DuckDB 的大规模性能对比**：在开始制作三方基准前用户改为交接，本会话停止该方向的继续实现。现有 24 秒/0.54 秒是另一个 SQL 实验，不能当作 Go 原型成绩。
- 仅有 pageview 专用数字字段和固定统计 API，没有 SQL parser/优化器、名称字段、事件属性、账号表、更新/删除、索引、压缩、字典维护、流式查询或大于内存数据处理。
- 无跨进程锁；要求调用者保证单进程拥有文件。查询持有读锁，追加和 fsync 持有写锁，重查询会阻塞追加。无事务隔离、多表原子性或并发读写性能承诺。
- 部分最后帧只能显式 Recover 后截断；完整帧 CRC 错误始终失败。**没有真实断电、进程 kill、文件系统故障注入验证**，不能称为生产级崩溃恢复。File.Sync 不等于已经证明掉电不丢数据。
- 读入全文件与去重 map 的内存占用尚未测量，不适合直接承诺小 VPS 可用。

### 已实际执行的检查

在仓库根目录：

```sh
GOCACHE=/tmp/plost-annual-go-cache go test -race ./tools/opendblab/...
GOCACHE=/tmp/plost-annual-go-cache go vet ./tools/opendblab/...
CGO_ENABLED=0 GOCACHE=/tmp/plost-annual-go-cache go build -o /tmp/plost-opendb-probe ./tools/opendblab/cmd/opendb
```

以上通过；race 测试使用临时 2,200 条标本和边界用例。Go 模块 stat cache 曾有一条只读权限告警，但构建退出 0。主包导入路径为 `github.com/plost-dev/plost/tools/opendblab`，目前使用父级 Plost go.mod；接收项目应独立建立自己的模块并调整导入。

## 2. 已完成的 SQLite/DuckDB 年度 SQL 基准

完整报告：`docs/benchmarks/2026-11-11/annual-report/README.md`

同目录 METHOD.md、VERIFICATION.md、fixture.json、results.jsonl、read-probe.jsonl、application-results.json、application-plans.json、queries-*.json 与 source-sha256.json 包含方法、原始结果、输入摘要和边界。

基准实现：

- `tools/dbbench/annual_study.go`
- `tools/dbbench/annual_study_test.go`
- `tools/dbbench/report_annual.py`
- `internal/plost/annual_fixture_bench_test.go`
- `tools/dbbench/main.go` 新增 `-annual-study-dir`、`-annual-rows` 和 `-annual-read-probe-dir` 路由，runner 仅在 duckdb_bench 构建标签可用。这些文件与其他用户未提交修改混合，勿把整目录/整工作区直接提交。

数据：2,200,000 pageview、1,200,000 session、808,000 visitor、200 个 ISO 国家代码，查询 [2025-11-01,2026-11-01) UTC，仅 2026 年 5–10 月有数据；27 列完整应用风格输入。两引擎有序输入 SHA-256 一致：`eadc1dc6e689c050635bad8fc5e7e2bd6a2e5dac35ebe0f7d1878ea5d0ba7a03`。这不是新原型的 7 列数字输入！

本机 macOS arm64、18 逻辑 CPU、Go 1.27.3、SQLite 3.54.1、DuckDB 2.0.0。15 查询族、最多 6 个查询并发、三轮中位数：

| 方案 | 年度秒 | 30 天秒 |
|---|---:|---:|
| 当前 SQLite SQL | 24.143 | 7.235 |
| SQLite 强制顺序扫描补测 | 21.244 | 3.361 |
| DuckDB 相同 SQL，每查询 1 线程 | 0.875 | 0.245 |
| DuckDB 相同 SQL，每查询最多 6 线程 | 0.540 | 0.158 |
| DuckDB 聚合重写 | 0.638 | 0.181 |

重写 GROUPING SETS/arg_min 没赢，不应把它宣传为胜出优化。SQLite 有当前索引、WAL/NORMAL、6 连接每连接 4 MiB cache/temp FILE；DuckDB 列式分析副本无事务点查索引、1 GiB 引擎 memory_limit。**不是等额内存实验，也没有测峰值 RSS**。不是 C/C++ 与 Go 的同算法语言跑分，更不是完整 TinyTraffic/Umami 与 Plost 跑分。

实际 App.cachedReport 基础报告首次年度 18.998 秒、30 天 7.071 秒；再次切换现有内存缓存几乎立即命中，不含序列化/网络/浏览器。完整精确报表快照构建年度 24.383 秒，重开快照库读取解码年度中位数 0.473 毫秒，30 天 0.429 毫秒。快照只验证不可变标本和修订键未命中，尚无生产增量更新/失效机制。

临时合成数据库（若仍存在）位于 `/tmp/plost-annual-20261111-2200k/`，包括 specimen.sqlite、analysis.duckdb、exact-report-snapshots.sqlite。可以按方法重建；不要打开正常实例，也不要打包生产数据。

工具普通测试、race、vet 通过；主模块 vet 和 CGO=0 Linux build 通过；全量主模块 HTTP 回归因本机 bind 权限失败而未完成（不是断言失败），不能声称全量测试通过。

## 3. 其他已有基准

`docs/benchmarks/2026-11-11/duckdb/README.md`：10万/100万/300万规模四库实验与写入路径区分。沿用当前逐事件会话查找+INSERT 时 DuckDB 更差，Appender 直接批写则更快。包括有限读写重叠，不是持续饱和并发或故障验证。

相应实现为 tools/dbbench/duckdb_study.go、sqlite_study.go、clickhouse_study.go、postgres_study.go 等。只根据具体需要复用，勿复制整套 Plost 私有源码。

## 4. 推荐的接手顺序

1. 先读本文件和两个基准报告，明确原型缺失能力；由接收会话按其项目架构选择 Go/Rust，不必沿用本原型格式。
2. 第一组对比使用统一字段、统一身份编码、同一数据生成器、同一输入摘要。SQLite/DuckDB 都重跑这一新 schema，不能拿 7 列自研成绩对比旧 27 列成绩。
3. 对齐筛选、精确去重、会话跨桶、跳出与时长语义，先做边界与随机数据结果一致性；计时区分生成、持久化、打开加载、热查询、重新打开后查询、缓存命中。
4. 记录线程、内存、GC、文件大小与实际持久性配置。Go 查询融合一次扫描、SQL 拆多查询时应明示工作差异。无 SQL/事务/权限的原型即便快，也不等于胜过成熟数据库。
5. Rust 环境准备好后读取相同文件或共享输入，与 Go 做可复现的等价查询；不能从某次成绩推导 Go 或 Rust 天然更强。
6. 需要进生产前，再补文件锁、写入可恢复性、错误路径、内存上限、事务一致性、迁移/备份/恢复和持续读写测试。

## 5. 已查资料（仅提供背景）

- https://go.dev/doc/gc-guide ：分配率、GC、CPU/内存取舍。
- https://benchmarksgame-team.pages.debian.net/benchmarksgame/fastest/gpp-go.html ：公开算法小程序对比，强调实现差异，版本较旧，不是数据库/服务器结论。
- https://github.com/dgraph-io/badger 和 https://github.com/cockroachdb/pebble ：Go 存储引擎实例；KV benchmark 不能直接外推网站分析性能。
- https://duckdb.org/docs/2.0/clients/go/overview ：官方 Go 客户端使用 cgo，预构建原生库可静态链接。
- https://duckdb.org/docs/2.0/connect/concurrency ：嵌入读写进程边界。

这里没有新增许可声明或独立产品名权利调查；OpenDB 名称可作为工作名，尚未验证商标/域名。
