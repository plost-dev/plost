# OpenDB lab

纯 Go、零第三方依赖的统计存储/查询原型，未接入 Plost 服务。接收开发会话请先阅读 [HANDOFF.md](HANDOFF.md)，其中包含全部代码与已有基准的绝对路径、实际通过的检查和未完成项。

当前包含追加式列块文件、CRC32C、Sync 后确认、重开验证/查询、显式不完整尾部修复，以及站点/时间/国家筛选、精确汇总、国家访客和 UTC 月趋势。只支持 pageview 数字字段；没有通用 SQL、多进程锁、重开追加、完整事务或生产级崩溃恢复。尚未完成本原型与 SQLite/DuckDB 的大规模同输入对比；无 Rust 实现。

从个人版模块根目录执行：

```sh
GOCACHE=/tmp/plost-annual-go-cache go test -race ./tools/opendblab/...
GOCACHE=/tmp/plost-annual-go-cache go vet ./tools/opendblab/...
CGO_ENABLED=0 GOCACHE=/tmp/plost-annual-go-cache go build -o /tmp/opendb-probe ./tools/opendblab/cmd/opendb
```

只使用新建临时合成数据。禁止据本原型的边界用例成绩，声称其完整性能超过成熟数据库。
