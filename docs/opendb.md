# OpenDB 本地部署与迁移

个人 Go 版的新安装默认使用 OpenDB 存储（2026-12-07 起）：没有指定引擎时，空数据目录建成 OpenDB 安装，已有 SQLite 或 PostgreSQL 安装沿用原引擎，不会自动切换。OpenDB 需要与当前源码匹配的原生动态库，源码在 <https://github.com/gentpan/OpenDB>；没有把查询转给 SQLite 或 DuckDB。验收分别记录 macOS arm64 与 Linux amd64 的真实动态库运行；Linux 可执行文件的交叉构建本身不构成运行验收。

## 新安装

先在 OpenDB 源码目录（<https://github.com/gentpan/OpenDB> 的 `main` 分支）构建：

```sh
cargo build --release -p opendb-ffi
```

把生成的库放在 `plost` 程序旁边，用一个新目录启动即可；库在别处时显式指定：

```sh
plost -data /absolute/path/new-data
plost -database opendb -opendb-library /absolute/path/libopendb_ffi.so -data /absolute/path/new-data
```

找不到库时程序停止并说明原因，不会改用其他引擎；不使用 OpenDB 的新安装加 `-database sqlite`。

macOS 的库名为 `libopendb_ffi.dylib`。也可以使用 env 文件中的 `PLOST_DATABASE_DRIVER=opendb` 与 `PLOST_OPENDB_LIBRARY=/absolute/path/library`；不设置 PostgreSQL URL。数据库为 `plost.odb`，目录标记为 `.plost-opendb`。标记存在但文件缺失时拒绝创建空替代库。

OpenDB 由一个写入句柄独占；报表使用最多四个并行的已提交只读视图。捕获视图时短暂占用写连接，查询期间不占用它。视图通过页级旧版本保持一致，每个视图最多保留 256 MiB；超出预算会中止该读取，写入继续提交。不要增加连接池上限，不能同时用外部程序打开同一个库。安装向导对多数安装推荐 OpenDB，预计每年约 50 GB 以上或并发很高时推荐 PostgreSQL，并可保存原生库路径。

## SQLite 转 OpenDB

先停止源 Plost，再构建并运行独立迁移工具：

```sh
go build -o plost-migrate-opendb ./cmd/plost-migrate-opendb
./plost-migrate-opendb -source /absolute/path/old-data/plost.db -data /absolute/path/empty-new-data -opendb-library /absolute/path/library
```

工具锁定源安装、只读源数据库并读取已提交 WAL；结构升级仅作用于临时副本。目标必须为空，不覆盖现有文件。它逐表导入、逐行逐列核对、保留 AUTOINCREMENT 水位、执行原生完整性检查，最后发布目标文件。会话和待确认两步验证失效；登录使用原账户。密钥 env 文件仍由安装单独配置，工具不复制或打印密钥。

原 SQLite 文件保留。请使用目标目录启动并验收后，再自行安排源数据留存。工具不自动部署、删源或修改任何服务器实例。

## 备份、恢复与 Umami

加密 `.plostbk` 格式与现有 Go 版兼容，继续分块流式加密、传输和解密，不设置整库 1 GiB 上限。SQLite 是便携载荷格式，运行时查询依然由 OpenDB 执行。备份先创建一致性原生克隆再导出；恢复在未发布的原生文件中分批导入并逐列核对，校验成功后原子切换，失败保留原库。密码、RESTORE 确认、恢复前快照、会话失效及 env 密钥保护沿用既有规则。

`plost-import-umami` 使用同一 env 文件选择原生目标。目标实例必须停止，预览也需要独占目录。写入先在原生克隆中逐条提交并逐日对账，全部通过后发布；失败不修改原库。重复导入不增加事件，导入回滚保留其他站点和实时事件。

## 当前边界与验证

单逻辑记录最多 8 MiB，单事务最多 4096 个暂存页（约 16 MiB）。恢复与离线导入通过暂存文件分批完成，不把整库放进一个事务。高级关系查询仍有估算内存/工作量预算；Go 读取默认估算预算 1 GiB、八百万保留行，并非整个进程的内存上限。可流式执行的查询在首次输出前遇到内存预算限制时，可使用 64 MiB 内存和最多 4 GiB 临时磁盘进行外部聚合或排序；临时文件随查询清理。没有通用 JOIN spill 或生产容量达标承诺。

验收只用新建临时数据：

```sh
OPENDB_TEST_LIBRARY=/absolute/path/library go test -count=1 ./...
PLOST_TEST_BACKEND=opendb OPENDB_TEST_LIBRARY=/absolute/path/library go test -race -count=1 ./internal/plost
```

自动测试默认仍跑在 SQLite 上（不需要原生库）；指定后端时完整业务测试运行于 OpenDB。SQLite 页布局专用迁移用例继续明确创建 SQLite 测试库；原生迁移、丢失库拒绝初始化、失败恢复和长事件另有独立验收。

## 部署验收与最终同步

离线转换完成后，独立核对工具比较全部公开表的全部字段与主键顺序摘要，不输出事件正文、会话或密码。`-sync` 只写入尚未发布的目标，要求源实例已停止，补齐转换期间的新增、修改、删除及自增水位。同安装最终同步保留源会话和两步验证状态；普通备份恢复仍清理它们。

```sh
go build -o plost-opendb-audit ./cmd/plost-opendb-audit
./plost-opendb-audit -source /absolute/path/source/plost.db -target /absolute/path/candidate/plost.odb -opendb-library /absolute/path/library -sync -reports -at 2026-12-01T00:00:00Z
```

`-reports` 比较每个站点的全历史、近 28 天、近 24 小时小时趋势和国家筛选报告；使用同一事件水位和固定时间点。仅排除墙上时钟产生的热力图当前小时与实时在线数，实时采集需另行验收。迁移验收、容量测试与回滚演练全部通过前不得切换线上。该文档不表示线上已迁移。

原 SQLite 只读参考计算使用与实际报表相同的读连接数及缓存设置。大库的离线参考计算可显式设置 `-reference-timeout 15m`（最多 30 分钟）；它不改变任何线上接口或 OpenDB 候选报表的三分钟限制。结果分别记录 SQLite 参考和 OpenDB 的耗时，证明文件记录参考预算。`-reports-only` 仅用于诊断报表，不能替代逐字段核对、完整性检查或切换证明。`-query-timings` 仅记录查询摘要、代码调用位置与分项耗时，不记录 SQL、参数或事件内容。

停止原生实例后，`-export-sqlite /absolute/path/new-rollback/plost.db` 可以导出新的回滚 SQLite 数据库，包括切换之后已提交的数据。它不覆盖既有文件，逐表核对全部字段、自增水位并同步到磁盘；核对成功后才可配置服务使用该文件所在目录。原 SQLite 与 OpenDB 文件均保留。

## 缩短最终切换窗口

`plost-opendb-cutover` 只适用于已审计的 Plost 追加事件日志。它先从仍在运行的 SQLite 创建固定副本，在线下候选上完成同步、全字段比较、原生完整性检查及完整报表核对，再记录候选的 UUID、提交代次和动态库摘要。源实例停止并取得独占锁后，只核对新增事件的全部字段及其余可变表的全部字段；旧事件前缀引用此前的完整核对记录。

这一流程要求运行代码只追加事件，没有外部 SQL 更新旧事件、在线导入或其他写入者。工具固定源文件身份、程序摘要和结构版本，并补充检查程序中没有直接更新/删除事件的 SQL；源文件被替换、结构或程序变动、旧前缀行数变化、候选提交代次或库摘要改变都会拒绝切换。它不能作为任意可变表的增量迁移工具；不满足这些条件时需重新执行完整同步。

`prove` 在同一组源库与候选锁内完成全字段、深度完整性和完整报表矩阵检查，全部成功后才发布证明；`finalize` 命令拒绝缺少固定报表核验记录的证明。

```sh
go build -o plost-opendb-cutover ./cmd/plost-opendb-cutover
./plost-opendb-cutover -action snapshot -source /absolute/path/source/plost.db -snapshot /absolute/path/private-snapshot/plost.db -source-binary /absolute/path/current/plost
./plost-opendb-cutover -action prove -snapshot /absolute/path/private-snapshot/plost.db -target /absolute/path/candidate/plost.odb -opendb-library /absolute/path/library -proof /absolute/path/private-proof.json -append-only-events -reports-at 2026-12-02T00:00:00Z
# Stop the source only after proof and all deployment gates pass.
./plost-opendb-cutover -action finalize -source /absolute/path/source/plost.db -target /absolute/path/candidate/plost.odb -opendb-library /absolute/path/library -proof /absolute/path/private-proof.json -append-only-events
```

百万条以上的 Linux 合成测试应将 `TMPDIR` 设置为新建、权限 700 的磁盘测试目录；某些服务器的 `/tmp` 为小容量 tmpfs。每次测试仍只生成临时合成数据，不复用生产实例。

设置 `PLOST_OPENDB_KEEP_SCALE_ARTIFACTS=1` 可保留本次新生成的合成库及 `synthetic-only.json`。后续用 `PLOST_OPENDB_SYNTHETIC_DIAGNOSIS=/absolute/path/plost-synthetic-scale-...` 运行 `TestOpenDBSyntheticReportDiagnosis`，逐项定位查询；它只接受这种带标记的合成目录，不输出事件字段值。另设 `PLOST_OPENDB_DIAGNOSIS_GATE=1` 会先清理上一次并发测试追加的合成行，再重新核对全部表、字段和原生完整性，最后执行与容量关卡相同的报表对照、并发写入及完整性检查。诊断本身通过不等于容量关卡通过。

并发阶段开始前先计算独立 SQLite 参考值，避免把离线验证器的另一引擎内存、调度和临时磁盘负载混入待部署的原生服务负载。随后在全部原生报表期间持续写入另一个合成站点；每份原生报表仍限三分钟，每笔持久写入同时检查上下文与实际耗时（五秒），写入失败立即取消报表。最后重新计数并做深度完整性检查。

Go SDK 的 `RefreshColumnSnapshot` 是显式、同步的维护接口，不能在采集请求中调用。它保留原生事务页数限制；大型构建可能被拒绝并回滚，不能用小型列快照测试推断百万条构建可用。当前 Plost 部署关卡仍验证原生 Heap/索引路径，不自动构建列快照或放宽事务限制。

## 变长写入与重启验收

当前内核使用 CAT6 事务插入游标（必需功能位 `0x200`），避免变长记录在旧页之间反复从表头扫描，并在重启后恢复已提交的插入位置。目录、页归属、CRC、可达性与回滚都进行检查；旧版原生库不能直接打开新文件，部署或回退必须使用匹配的库，跨引擎回退先导出并核对新增数据。百万条综合测试还要求三个冷重开周期中的不同大小记录逐次持久写入均不超过五秒。该测试与完整报表、并发写入及全部字段核对一起通过，才形成本轮验收证据。

## 分阶段证明与在线追平

完整数据与深度检查成功后，`prove` 先生成 `<proof>.data-verified.json`。这只是数据阶段证明，不能用于切换。如果后续只读报表检查失败，可修复查询后用 `-action complete-proof -data-proof ... -snapshot ... -target ... -opendb-library ... -proof ... -reports-at ...` 重做完整报表矩阵。工具在报表前后核对固定源文件摘要、原生 UUID、提交代次和库摘要；只有全部报表通过才生成最终证明。任何数据或库变化都要求重新核验。

最终证明完成后，可再从仍在运行的原 SQLite 创建一个新的固定副本，使用 `-action advance -snapshot ... -target ... -opendb-library ... -proof ... -checkpoint ... -append-only-events` 在线追平。检查点绑定原最终证明，逐字段核对新事件后缀及所有可变表，再记录新的原生提交代次。停止源服务后，`finalize` 使用相同 `-checkpoint` 补齐最后一小段数据。不能跳过停止源服务、独占锁或原事件前缀的身份检查。

切换后的真实 HTTP 验收使用 `-action verify-http` 对照停止的 SQLite 与原生服务的已结束时间段报表。热力图沿用产品的最近七天范围，需要另经真实 `/parts` 接口使用固定 `asOf` 比较全部单元格，不能把切换后的自然新增流量误判为迁移差异，也不能直接忽略热力图。

## 运维对账接口

`GET /api/v1/metrics?from=<Unix秒>&to=<Unix秒>` 返回半开区间 `[from,to)` 的浏览量、独立访客、访问次数、单页访问次数和非浏览事件数，以及该站点最新事件时间。必须使用 `Authorization: Bearer <站点只读 API Key>`；管理员会话和分享凭证不能代替 API Key。可选 `domain` 必须与凭证站点一致。

对账任务应读取该接口，跟随实例选择的存储引擎，避免迁移后继续读取停止更新的 SQLite。请求通过统一事件水位保持多项指标一致，沿用产品的访客与会话口径，不将逐日去重人数相加。凭证由运维保存在仓库外的私有配置中，不写入脚本、命令行、日志或导出的对账结果。

本轮 Linux 合成验收覆盖百万条全字段、深度完整性、四组完整报告、并发持久写入及三个冷重开周期。冷缓存测试只驱逐带合成标记且独占的测试库文件缓存，不清空主机或生产文件缓存。CAT6 之前的库不兼容当前文件；相同 CAT6 格式的回退也必须先验证新写入、重开和完整性，不能用版本号推断兼容性。

完整报表的会话统计优先流式读取会话标识与时间，按会话精确累计次数、最早和最晚时间，并在同一固定水位的报表内供概览与趋势共享。该临时分组按保守估算限制在 512 MiB；超限时释放读连接，在输出任何分组之前回退到原生 SQL 聚合。它不持久缓存历史指标，也不改变跨日会话、空会话标识或时间边界的口径。

日、周、月趋势也可用一次流式扫描计算每个既定日历区间的浏览量和去重访客，保留夏令时产生的 23／25 小时日期边界。访客在不同日期可分别计入，小时趋势仍按范围内首次出现的访客计算。临时去重集合按保守估算限制在 512 MiB，超限时在返回结果前回退到原来的逐区间 SQL 查询。

完整报表还会在同一固定水位下共享来源、国家、浏览器、操作系统、设备、语言、屏幕、页面浏览量和事件次数的一次原生读取。每个维度分别去重、排序和截断；仅在这一份报表中共享结果。访客标识暂时映射为整数，维度集合按保守估算限制在 768 MiB，超限后先关闭共享读取，再使用原来的独立 SQL。单独加载标签页或其他站点、时间段、筛选条件时不会复用这份临时结果。所有共享读取仍使用原来的四个读取连接，失败和取消均等待本次生产协程退出。

当完整报表包含 UI 详情时，同一临时读取还会提供页面访客、标题、主机名三个独立去重榜单，分别排除空标签并保留原来的前 200 条限制。概览的独立访客数复用同一水位下的归一化访客集合；前一时间段不会复用当前范围。结果截断时复制所需的少量行，避免报表缓存继续持有未显示的大型分组数组。

运维指标接口在 OpenDB 上复用原报表的序列元数据水位，避免为最大事件 ID 扫描整库；五项指标通过一次原生行流和独立访客／会话集合精确计算。两组集合合计按保守估算限制在 768 MiB，超限返回错误，不返回部分结果。最新事件时间是独立的当前观测：先扫描最近五分钟，若为空再流式扫描该站点历史，始终只保留一个最大时间值。


## Linux 连续查询的内存验收

Go 的 `GOMEMLIMIT` 不覆盖原生库分配，查询集合的估算预算也不是进程总内存上限。Linux 部署必须在相同服务内存上限下，依次验证完整 UI 报表、多次全历史对账和原定时任务；记录每轮峰值、空闲匿名内存、真实采集是否继续，以及自动重启次数。单次请求或健康检查通过不足以证明连续运行稳定。

本次 Linux 环境还验证原生分配器的回收策略。系统已有 jemalloc 时，候选配置如下；先在临时数据验证与当前原生库兼容，再进行保留当前原生数据的服务更新和连续负载验收：

```ini
[Service]
Environment=LD_PRELOAD=/lib/x86_64-linux-gnu/libjemalloc.so.2
Environment=MALLOC_CONF=narenas:4,background_thread:true,dirty_decay_ms:1000,muzzy_decay_ms:1000
```

路径必须取本机实际安装位置，并检查运行进程确实加载该库。该示例不代表其他机器已验收，不应只增加内存上限或放宽报表三分钟、持久写入五秒的门槛。配置变更只重启当前 OpenDB 文件；原 SQLite 在切换后停止更新，不能直接作为线上回退库。旧验证会话与失败核验记录不构成最终通过证据。
