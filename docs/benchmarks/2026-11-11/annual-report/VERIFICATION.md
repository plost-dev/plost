# 验证记录

- `tools/dbbench: go test -tags duckdb_bench ./...`：通过。
- `tools/dbbench: go test -race -tags duckdb_bench ./...`：通过。
- `tools/dbbench: go vet -tags duckdb_bench ./...`：通过。
- 新增正确性测试：混合访客/访问、空哈希回退、时间戳并列、非 pageview、空数据、顺序扫描等价、完整快照读取等价、修订变化未命中：通过。
- 全量 220 万输入：两个引擎输入 SHA-256 一致、四个总基数一致、15 查询族所有返回行与基线一致（浮点规范化到 6 位）。主实验、顺序扫描与单线程补充均完成。
- `PLOST_ANNUAL_SYNTHETIC_DIR=... go test -tags annual_bench -run TestAnnualSyntheticApplicationReport -v -count=1 ./internal/plost`：通过；调用现有应用函数、核对年度四个基数并记录执行计划。
- 主模块 `go vet ./...`：通过。
- `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ... ./cmd/plost`：通过，已生成 Linux amd64 静态 ELF。Go 模块统计缓存有一条权限告警，但命令退出码为 0 且输出文件存在。
- 主模块 `go test ./...`：**未完成**。既有 HTTP 测试 `TestAPIKeys` 创建 httptest server 时被当前沙箱禁止绑定本机端口：`listen tcp6 [::1]:0: bind: operation not permitted`。它不是断言失败；没有修改现有测试来绕过环境权限。原顺序命令后续的全量 `go test -race ./...` 因此前项失败而未执行，不能声称通过。新增隔离工具的 race 测试单独通过。
- 没有修改个人版运行时查询/采集/存储逻辑，没有生产实例操作、提交、推送或部署。
