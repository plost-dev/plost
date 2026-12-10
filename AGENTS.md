# Plost Go 单人自托管版

这里只放自动检查拦不住的判断。逐功能的用户决定（尺寸、文案、接口、取舍原因）记在 `docs/agent-decisions-log.md`，按日期排列、后条取代前条；改某个功能前先用功能名或文件名在里面搜索。新的用户决定追加到那份日志；只有跨功能适用的规则才加到这里。

## 自动检查

- `tools/verify.sh`：go vet、go test、`-race`、`CGO_ENABLED=0` 构建、导入器 `go mod tidy -diff`、前端 typecheck / check:unused / check:locales / check:zh-tw / check:icons。报告完成前运行。
- `internal/plost/agent_rules_test.go`：密码框只用 `PasswordInput`、禁止 `.blob()`、设置页静态路径、界面不出现 allow-outbound、界面语言前后端同步、设置页服务端白名单、禁止 `count(DISTINCT user_id)`。
- `keys_storage_test.go`、`backup_cloud_test.go`：页面保存的 Key 只进 env 文件、不进数据库；新增可在页面保存的 Key 时加进这两个测试。
- `bot_test.go`：新增爬虫规则前先加真实浏览器样本（如 Pinterest、Instagram 内置浏览器），避免误伤。
- `.claude/hooks/guard-bash.py`：拦截启动 Safari、打印 env 与备份文件、`git add -A` / `commit -a`。

## 范围与授权

- 本目录是独立产品（公开仓库 `plost-dev/plost`），不连带修改云版、官网、macOS、iOS。不自动提交、推送或发布。
- 不读取、重置或迁移现有实例，除非用户另行授权。自动化测试只用新建的临时合成数据。2026-11-10 授权的本地真实数据副本（记录在仓库外 `~/.local/share/plost-development/self-hosted-go/current.json`）只用于样式开发，不同步回生产。
- 生产实例以仓库外 `~/.local/share/plost-operations/go-instance-current.json` 为准，Umami 看同目录的 `umami-instance-current.json`。生产自动备份保持关闭；用户购买备份服务器之前，不创建生产备份，也不配置异地备份。

## 安全与隐私

- 只允许空实例首次创建一个管理员（事务串行，不覆盖已有账号）；公开注册始终关闭，多个站点都归这个管理员。
- 所有管理操作必须认证。分享链接和 API Key 只授权对应站点的只读报告，不能访问活动明细、账号、系统或备份。
- 原始 IP 不持久化。访客哈希和国家查询共用 `visitorKnown` 判断；频率限制等安全判断只用严格的 `clientIP`，不要改成自动读取代理头，否则伪造头就能绕过限制。
- 出站连接（站点检查、云备份、GeoIP、cnip、who.ga）只连公网地址，并检查实际解析到的地址。`-allow-outbound` 只能由启动参数设置，不放开 0.0.0.0/0。会把访客 IP 发出本机的选项，要在选项旁写明。
- 凭据只存 env 文件，不进数据库、不打印。计划备份密码不得含引号、反斜杠、`$`、换行或首尾空格，因为 systemd 读 env 文件时会改写这些字符。
- 测试不访问真实网络，用本地假服务器；Umami 导入的集成测试只用一次性 PostgreSQL，连接串只从环境变量读取。
- 备份：新 SQLite 版与旧 PostgreSQL/ClickHouse `.lsb` 格式要明确区分，不得声称能互相恢复。大备份必须分块加密、流式处理并保护磁盘余量。恢复须确认管理员密码并输入 `RESTORE`，同时保留恢复前快照和当前 env 密钥。

## 统计口径（改动前先跟用户确认）

- 访客 = HMAC(site|IP|UA|UTC 月份)，访问 = 闲置 30 分钟后重新计，跳出 = 只有一个 pageview 的访问，浏览量每次刷新都算。只保留这一种数法，不加可选模式。查询用 `visitors.go` 的 `visitorSQL`/`visitSQL`，不要每个会话只取一个摘要（`any()`）。
- 追踪脚本保持 `litestats:visitor-id`、`window.litestats`、`window.plost` 兼容；请求 1:1 模仿 Umami 的 `/api/send`。fetch 失败时改发 `/e`，并按事件编号去重：不要改回「失败就放弃」，也不要去掉去重。统计准确优先，不做无 Cookie 模式。
- 来源报表写访客实际来自的网站域名，utm_source 不得顶替引荐网站。

## 界面

- 与原单人版保持 1:1：复用原版的组件、CSS、图标和布局，不重新设计；保留方圆 O 品牌、深浅色和移动端。页脚只写「© 年份 Plost」，不出现公司名。
- 判断 Go 版缺哪些功能时，要对照原版界面和代码，不能只看 README。关键词页（搜索平台、CSV 导入、AI SEO）需要用户另行确认。
- 成功提示用 `showToast()`，错误提示留在表单内。开关用 `Toggle`，下拉用共享的 `Select`/`DropdownPanel` 和 `motion.css` 里的 Accordion 动效；组件清单见 `frontend/UI-COMPONENTS.md`。
- 第三方品牌、浏览器、系统、平台及搜索引擎 SVG Logo 缺失时，统一从 `https://github.com/glincker/thesvg`（`public/icons/{slug}/{variant}.svg`）下载原版 SVG 到 `frontend/public/brands/`（核验无脚本与外链并记入 `THIRD-PARTY.md`），不自行手画品牌 Logo。
- 交互动效优先复用本地 `frontend/transitions/`（通过 `npx transitions-dev add --pro` 同步的 `transitions.dev` 免费与 Pro 配方），原参数与 `prefers-reduced-motion` 守卫归入 `motion.css`。
- 任何 UI 改版或交互 Demo 必须直接构建到唯一本地预览端口 `http://127.0.0.1:3313` 提供可打开的真实页面预览，不用聊天截图或示意图替代。
- 尺寸统一用 `design-tokens.css`：后台控件 40px，卡片内边距 16px。卡片用 1px gray-200 边框、无阴影、20px 圆角；卡片标题不加图标，设置页不加使用说明卡片。
- 带纵轴的图表用 `lib/axis.ts` 的 `axisScale`/`formatAxisTick`（整千取整），精确值只在悬浮时显示。
- 账号密码最少 8 个字符，不加复杂度规则（上限是 bcrypt 能处理的 72 字节）；备份密码至少 12 个字符。
- 文案以简体中文原文为键。改文案后运行 `bun run check:locales`；繁体只改 `scripts/build-zh-tw.ts` 后重新生成；日文、韩文、俄文为人工翻译，译文要和英文差不多短。德、法、西、印尼、泰、越语还在翻译中（`PARTIAL_LOCALES`），缺的文字显示英文，翻完一种就从这个集合移除，检查随之变严。样式用逻辑方向（`ms-`/`pe-`/`inset-inline`），所有语言的数字都用 0–9。
- 本机核对：多个实例同在 localhost 时 Cookie 会互相覆盖，要用 `127.0.0.1:端口`（Passkey 例外，必须用 localhost）。无界面 Chrome 要用 `--user-agent` 换成普通标识，否则会被机器人过滤。
- 本地预览单一端口：本机预览始终只保留一个监听端口（默认固定 `127.0.0.1:3313`；只要已开了 `3313` 就绝不再另开 `3311`，也不同时开 Vite 与 Go 双端口）。直接用单二进制 `plost-dev` 监听该唯一端口；每次改动前端或后端后，先编译前端资源与二进制，再原地重启这同一个端口进程，保证用户刷新同一个浏览器页面永远是最新版本。

## 架构

- 单个可执行文件内嵌网页资源；前端只在开发时用 React/Vite（bun），运行时不依赖 Node 或外部数据库。新安装默认 OpenDB（原生库 `libopendb_ffi` 放在程序旁边，找不到就报错，不退回别的引擎），已有数据目录沿用原引擎；自动测试默认仍跑 SQLite。可选 SQLite、PostgreSQL（`-configure` 按预计规模推荐，并保留用户的选择）；源码、报表口径和加密备份格式两种存储共用。数据与备份放在程序之外。
- 新增设置页：加静态路由文件 `routes/settings.<页>.tsx`，同时加入 `http.go` 的白名单。
- GeoIP 文件一律改名替换，不原地改写；替换后删掉旧版本和未完成的下载。
