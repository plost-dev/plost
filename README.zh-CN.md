[English](README.md) · **简体中文**

<p align="center">
  <a href="https://plo.st"><img src="docs/assets/plost-logo.svg" width="240" alt="Plost"></a>
</p>

<p align="center"><b>好看、轻巧、只属于你的网站统计。</b></p>

<p align="center">
  <a href="https://go.dev/"><img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-18181b?style=flat-square&logo=go&logoColor=white&labelColor=27272a"></a>
  <a href="https://github.com/gentpan/OpenDB"><img alt="OpenDB" src="https://img.shields.io/badge/OpenDB-Embedded-18181b?style=flat-square&labelColor=27272a"></a>
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/License-MIT-18181b?style=flat-square&labelColor=27272a"></a>
</p>

<p align="center">
  <a href="https://plo.st">官网</a> ·
  <a href="https://github.com/plost-dev/plost">源码</a> ·
  <a href="docs/guide.md">使用与部署指南</a>
</p>

谁来过、从哪来、看了什么。Plost 是一个 Go 程序，界面和追踪脚本都在里面。新安装把数据存进 [OpenDB](https://github.com/gentpan/OpenDB)：一个嵌入式数据库，Plost 从程序旁边的一个原生库文件加载它。也可以用内置的 SQLite（不用另装任何东西）或 PostgreSQL。三种方式都不需要在服务器上装 Node.js、Bun 或 Go 运行环境。空实例第一次启动时创建唯一的管理员，之后公开注册关闭。一个管理员可以管多个网站。

统计口径靠近 Umami，两边的数字可以对着看。原始 IP 不保存。

<p align="center">
  <img src="docs/screenshots/sites-zh.png" alt="站点首页：访客、访问次数、浏览量和当前在线" width="880">
</p>

<p align="center">
  <img src="docs/screenshots/site-zh.png" alt="站点报表：访问趋势和访客分布" width="880">
</p>

## 功能

- **流量。** 访客、访问次数、浏览量、每次访问浏览量、跳出率、访问时长，以及近 5 分钟在线人数。
- **趋势。** 默认同时画访客和浏览量，曲线或柱形。访问次数在图例里打开，选择留在浏览器里。
- **拆分。** 来源网站、推广标记、页面、国家、地区、城市、浏览器、操作系统、设备、语言、屏幕。每一类只能选一个值，不同类可以叠在一起。
- **首页。** 全部站点近 24 小时的数字，以及近 5 分钟在线位置。
- **事件。** 脚本自己记录外链点击和文件下载。`plost.track()` 记录你自己命名的事件。
- **站点检查。** 可选的 HTTP 检查、近 90 天在线、证书和域名到期（RDAP，`.cn` 再查 CNNIC WHOIS，还没有日期才查 [who.ga](https://who.ga)）。
- **通知。** 后台配置 SMTP 或 Resend 每日邮件汇总、Telegram 持续异常与恢复告警；站点检查可指定响应必须包含的内容。入口为「设置 → 通知推送」。
- **分享。** 公开仪表盘开关，以及每个站点一条可关闭的只读链接。只读 API Key 读同一组数字。
- **登录。** 密码、验证器两步验证和恢复码、Passkey。
- **备份。** 加密的 `.plostbk`（scrypt 与 AES-256-GCM），手动或定时，可选上传到 Cloudflare R2 或 S3。恢复前先留一份当前数据库。
- **界面。** 十二种语言、深色和浅色、四种强调色，手机上同样可用。语言按钮在页脚：未登录记在浏览器，登录后记在账号。

默认界面保持精简；收入分析、转化目标与漏斗、留存与路径、异常与标注、自动事件、Web Vitals、AI 分析、AI 爬虫与 GEO、搜索引擎与 SEO、通知推送、第三方地图、数据导入、云备份和 MCP 作为内置可选插件默认关闭，可在「设置 → 插件管理」按需启用。没有多账号团队。

## 三步开始

编译 Plost 需要 Go 1.27 或更新版本，编译 OpenDB 原生库需要稳定版 Rust。仓库里已经带上构建好的网页。

```sh
# 1. OpenDB 原生库
git clone https://github.com/gentpan/OpenDB.git
(cd OpenDB && cargo build --release -p opendb-ffi)

# 2. Plost，把库放在程序旁边（Linux 是 .so，macOS 是 .dylib）
git clone https://github.com/plost-dev/plost.git
cd plost
go build -trimpath -ldflags='-s -w' -o plost ./cmd/plost
cp ../OpenDB/target/release/libopendb_ffi.* .

# 3. 首次在本机安装
./plost -install -listen 127.0.0.1:3101 -data ./data -env-file ./plost.env
```

按所有网站的日均浏览量合计，**不超过 10,000 PV 推荐 OpenDB，超过 10,000 PV 推荐 PostgreSQL**。不确定可以留空，默认选中 OpenDB，也可以手动改选。以后启动用 `./plost -data ./data -env-file ./plost.env`，去掉 `-install`。

使用 OpenDB 升级时，请同时更新 Plost 程序和配套原生库。Plost 会在打开 SQL 数据库前检查 `odb_read_snapshot_with_budget` 接口。旧库缺少该接口时无法限制读快照保留的内存，程序会停止启动。

不想装 Rust 的话，`./plost -database sqlite -listen 127.0.0.1:3101 -data ./data` 用内置的 SQLite，只需要上面的 Go 编译。

打开 <http://127.0.0.1:3101/install>，选择数据库，创建管理员，再添加网站。密码至少 8 个字符，不限制字符类型，最长 72 字节（bcrypt 的上限）。这个账号创建之后，`/setup` 就不再开放。

仓库不提供预编译的发布包。[从源码构建](#从源码构建)是取得程序的方式，`./build.sh` 会打出 Linux 和 macOS 的二进制。

## 安装

### 选择数据库

| 引擎 | 怎么选 | 需要什么 | 数据在哪 |
| --- | --- | --- | --- |
| **OpenDB**（新安装的默认值） | 不用写，或 `-database opendb` | 原生库 `libopendb_ffi.so`（macOS 是 `.dylib`），从 [gentpan/OpenDB](https://github.com/gentpan/OpenDB) 构建 | 数据目录里的 `plost.odb` |
| **SQLite** | `-database sqlite` | 不需要，驱动已编进程序 | 数据目录里的 `plost.db` |
| **PostgreSQL** | `PLOST_DATABASE_DRIVER=postgres` 加 `PLOST_DATABASE_URL` | 你自己运行的专用数据库 | 那个数据库里 |

没有指定引擎时，Plost 看数据目录：目录里已经有安装的，继续用原来的引擎，所以已有的 SQLite 安装照原命令启动，不会被自动切换或迁移；空目录则建成 OpenDB 安装。

OpenDB 的库放在 `plost` 程序旁边或当前目录就能找到。放在别处时用 `-opendb-library /绝对路径/libopendb_ffi.so` 或 `PLOST_OPENDB_LIBRARY` 指定。找不到库时程序停止并说明原因，不会悄悄改用别的引擎。库请从 OpenDB 的 `main` 分支构建，并和 Plost 一起更新：旧库可能打不开新库写出的数据库文件。

`-install` 仅限可信本机回环地址，需使用新数据目录和未创建的配置文件。选 PostgreSQL 时请准备专用空数据库。服务器或需要高级连接选项时，可用终端向导 `./plost -configure -env-file ./plost.env -data ./data`。两个向导都会把选择写入私有配置文件，之后用相同的 `-env-file` 和 `-data` 启动。

更换引擎不会搬数据。请用新的数据目录再导入备份，或用 `plost-migrate-opendb` 把 SQLite 安装转成 OpenDB。详见[数据库指南](docs/guide.md#选择数据库)和 [OpenDB 部署与迁移](docs/opendb.md)。

### 反向代理

Plost 听在本机，TLS 放在前面。`-origin` 写成对外的地址，登录 Cookie 才会带 `Secure`，并且拒绝其他 Host。

```sh
./plost \
  -listen 127.0.0.1:3101 \
  -data /var/lib/plost \
  -origin https://stats.example.com \
  -env-file /etc/plost/plost.env
```

[`deploy/plost.service`](deploy/plost.service) 是 systemd 单元（用户 `plost`，数据目录 `/var/lib/plost`，env 文件 `/etc/plost/plost.env`）。[`deploy/Caddyfile`](deploy/Caddyfile) 是对应的 Caddy 配置。nginx 或其他代理同样可用：把站点转过去，并原样转发 `/api/send`、`/api/event` 和 `/e`，追踪请求才到得了。

仓库不发布预构建 Docker 镜像；官方支持的方式是二进制加反向代理。二进制是静态链接（`CGO_ENABLED=0`），如需自行构建 SQLite 容器，可参考 [deploy/Dockerfile](deploy/Dockerfile) 与 [deploy/docker-compose.yml](deploy/docker-compose.yml)（使用 OpenDB 需同时将原生库打入镜像）。

### 访客 IP 与代理

不加参数时，Plost 自己找访客地址，顺序和 Umami 一样：CDN 的单一地址头（`CF-Connecting-IP`、`True-Client-IP`、`Ali-CDN-Real-IP`、`EO-Connecting-IP`、`Fastly-Client-IP`），然后 `X-Forwarded-For` 里第一个公网地址，然后 `Forwarded`，然后 `X-Real-IP`，最后是连接方。国家优先用 `CF-IPCountry` 或 `CloudFront-Viewer-Country`。

伪造这些头只影响伪造者自己的去重和国家。登录、恢复等频率限制始终按真实连接方计算，绕不过去。

`-trusted-proxies` 改成严格规则：只相信列出的代理，`X-Forwarded-For` 从右往左读，跳过受信任的地址。可以写 `loopback`、`private`（内网和 Docker）、`cloudflare`、网段或单个地址，或 `@文件`（每行一个，`#` 后是注释）。不接受 `0.0.0.0/0`。`-client-ip-header` 指定 CDN 自己的单一地址头，必须和 `-trusted-proxies` 一起用。`-trust-proxy` 等于 `-trusted-proxies loopback`。

## 配置

### 启动参数

| 参数 | 默认 | |
| --- | --- | --- |
| `-install` | `false` | 在本机浏览器中选择数据库，然后创建管理员 |
| `-configure` | `false` | 选择数据库、写入配置后退出 |
| `-database` | 空 | `opendb`、`sqlite` 或 `postgres`。留空时，已有数据目录沿用原引擎，新目录用 `opendb` |
| `-opendb-library` | 空 | OpenDB 原生库的路径。留空时用程序旁边的那一个 |
| `-listen` | `127.0.0.1:3101` | HTTP 监听地址 |
| `-data` | `./data` | 数据目录 |
| `-origin` | 空 | 对外地址，例如 `https://stats.example.com`。Cookie 加 `Secure`，并拒绝其他 Host |
| `-trusted-proxies` | 空 | 哪些代理的转发头算数，见上一节 |
| `-trust-proxy` | `false` | 等于 `-trusted-proxies loopback` |
| `-client-ip-header` | 空 | 受信任代理用来单独放置访客地址的头 |
| `-geoip-db` | 空 | 自己维护的 MaxMind 格式库。指定后不再下载 |
| `-env-file` | `$PLOST_ENV_FILE` | 设置页要写入的 env 文件，进程必须能写 |
| `-allow-outbound` | 空 | 站点检查和云备份额外允许连接的网段，例如本机代理的 `198.18.0.0/15`。界面里没有开关，也不能写成 `0.0.0.0/0` |
| `-memory` | `64` | Go 运行时的软内存上限，单位 MiB，不是整个进程的硬限制 |
| `-version` | | 打印版本后退出 |

### 环境变量

密钥从环境变量或 env 文件读取，不写入应用数据库。设置了 `-env-file` 时，设置页会改写对应的一行并立即生效，不用重启。输入框留空表示保持原值。

| 变量 | |
| --- | --- |
| `PLOST_DATABASE_DRIVER` | `opendb`、`sqlite` 或 `postgres`。不设置时，已有数据目录沿用原引擎，新目录用 `opendb` |
| `PLOST_DATABASE_URL` | PostgreSQL 专用数据库连接地址 |
| `PLOST_OPENDB_LIBRARY` | OpenDB 原生库的绝对路径，库不在程序旁边时使用 |
| `PLOST_ENV_FILE` | 没有 `-env-file` 时使用的 env 文件路径 |
| `PLOST_MAPBOX_TOKEN` | Mapbox 公开 Token（`pk.`）。`sk.` 私密密钥会被拒绝 |
| `PLOST_GOOGLE_MAPS_KEY` | Google Maps JavaScript API 的 Key（`AIza`） |
| `PLOST_BACKUP_ACCESS_KEY` | R2 或 S3 的 Access Key |
| `PLOST_BACKUP_SECRET_KEY` | R2 或 S3 的 Secret Key |
| `PLOST_BACKUP_PASSWORD` | 计划备份密码，12 到 256 字节。不能含引号、反斜杠、`$`、换行或首尾空格，systemd 会改写这些字符 |
| `UMAMI_DATABASE_URL` | 只给 `plost-import-umami` 用，不是启动参数 |

地图 Key 或备份密码格式不对时，程序启动即退出，并指出是哪一项。

### 数据目录

| 路径 | |
| --- | --- |
| `plost.odb` | OpenDB 数据库，新安装的默认值。`.plost-opendb` 标记这个目录。程序运行时不要删除它的 WAL |
| `plost.db` | 使用 SQLite 时的数据库。旁边可能有 `plost.db-wal` 和 `plost.db-shm` |
| `plost.lock` | 进程运行时占用 |
| `backups/` | 手动导出、定时备份，以及恢复前留下的快照 |
| `geoip/GeoLite2.mmdb` | Plost 自己下载的城市库 |

不要提交或公开这个目录。里面有账号、会话和统计。

## 可选插件

在**设置 → 插件管理**安装并启用随程序提供的扩展模块。全新安装以及此前未保存插件选择的升级，默认不安装任何插件。升级后请检查既有集成配置，尤其是定时云备份上传、通知推送与收入上报；本地备份与基础流量统计始终可用。暂停或卸载插件会保留已有配置与历史数据。站点监控属于站点设置中的独立开关。

如需通过站点 API 接入外部工具或贡献内置插件，见[插件开发指南](docs/plugin-development.md)。

## 加上追踪脚本

放进网站的 `<head>`，只放一次：

```html
<script defer data-domain="example.com" src="https://stats.example.com/script.js"></script>
```

站点的安装页会生成实际地址。`/js/script.js` 和 `/tracker.js` 是同一个文件。`window.plost` 和 `window.litestats` 是同一个对象，匿名编号存在被统计网站的 `litestats:visitor-id`。

```html
<script>
  window.addEventListener("DOMContentLoaded", () => {
    // 在访客实际完成注册时发送此事件。
    plost.track("Signup", { plan: "pro" });
  });
</script>
```

`data-outbound="false"` 和 `data-file-downloads="false"` 关掉自动的外链和下载事件。`data-api` 把旧格式发到另一个地址。

第一次浏览要等 `document.readyState` 变成 `complete`。`navigator.webdriver` 为真的浏览器什么都不发。服务端丢掉空的浏览器标识，以及自报为爬虫、预览、监控或脚本客户端的请求。正常请求是 JSON `POST` 到 `/api/send`（`{"type":"event","payload":{...}}`），Umami 自己的脚本发来的也能收。浏览器里 `fetch` 被拒绝时，同一事件改发到 `/e`（先是 1×1 图片，再是 Beacon）。服务器按编号记住 15 分钟，重复的不再存。

追踪脚本不设置 Cookie。后台登录会设置会话 Cookie。

## 怎么计数

- **访客。** 站点、IP、浏览器标识和 UTC 月份的 HMAC。换 IP 就是新访客，换月也是。原始 IP 不留下。拿不到真实地址时改用浏览器标识，避免反代把所有人合成一个。
- **访问。** 同一访客一直活动，闲置 30 分钟后重新计。
- **浏览量。** 每次打开都算，刷新也算。
- **跳出。** 只有一个浏览量的访问。
- **访问时长。** 一次访问里第一次浏览到最后一次浏览。没有心跳，最后一页上停留的时间量不到。
- **在线。** 近 5 分钟里出现过事件的不同访客。

## HTTP API

在**设置 → API** 申请 Key。形式是 `plst_` 加 48 位十六进制，只存哈希，完整内容只显示一次。一把 Key 只读一个站点。启用收入分析或 AI 爬虫插件后，站点 Key 也可用于提交对应记录。

```sh
curl --fail-with-body 'https://stats.example.com/api/v1/stats?period=summary' \
  -H "Authorization: Bearer $PLOST_TOKEN"
```

`period` 可以是 `summary`（默认）、`live`、`today`、`yesterday`。可选的 `domain` 必须就是这把 Key 的站点。每个凭证每分钟最多 60 次。以前的分享链接凭证仍可作为 Bearer 使用。响应保留 `apiVersion`、`site`、`period`、`generatedAt`、`onlineWindowSeconds` 和 `data`。

`GET /api/v1/openapi.json` 描述全部只读 v1 接口：`/api/v1/stats`、`/api/v1/metrics`（精确秒级窗口）、`/api/v1/pages`、`/api/v1/top`（15 个维度，含 `channels`、`ai_sources`、`utm_*` 与看板筛选参数）、`/api/v1/badge.svg` 以及 `/api/v1/mcp`（JSON-RPC 2.0 MCP 工具）。完整说明在官网：<https://plo.st/self-hosted-docs.html#api>。登录后打开 `/docs/api` 会到**设置 → API**，未登录则转到官网文档。

分享链接和公开仪表盘只能看报表（含趋势备注与已配置的转化目标/漏斗），不能看活动明细、账号、备份或站点检查。

已登录的管理员可导出聚合报表（`GET /api/export/{domain}`）或原始事件 CSV（`GET /api/sites/{domain}/events.csv`），导入历史 Plost/Plausible CSV（`POST /api/import/csv`），配置转化目标与漏斗、趋势备注、数据保留策略、系统状态监控，并通过 SMTP/Resend、Telegram 或 Webhook（自动适配 Discord / 飞书 / 钉钉 / Bark / 自定义 JSON）接收每日汇总、离线、证书/域名到期、无流量与流量突增告警。容器部署参见 [deploy/Dockerfile](deploy/Dockerfile) 与 [deploy/docker-compose.yml](deploy/docker-compose.yml)。

## 备份

**设置 → 备份与恢复**下载 `.plostbk`。备份密码和账号密码分开，至少 12 字节，不会写在文件旁边。恢复需要账号密码、备份密码，以及确认文字 `RESTORE`。Plost 先保留恢复前快照，再恢复数据库。三种存储引擎均在 `backups/before-restore-*.db` 保存本地可移植 SQLite 快照。会话全部失效，用备份里的账号重新登录。

定时备份用同一格式，放在 `backups/scheduled/`，可以上传到公网 HTTPS 上的 R2 或 S3。程序不会删除桶里的旧对象。

OpenDB、SQLite 与 PostgreSQL 共用 `.plostbk` 格式。网页下载、本地备份及恢复使用流式处理，不设 1 GiB 固定上限，并检查可用磁盘空间；云上传当前使用单次 S3 PUT，单独受 5 GB 边界限制。

旧版 PostgreSQL + ClickHouse 的 `.lsb` 不能直接恢复到 Go 版。两种格式不能混用。

## IP 数据库

没有 `-geoip-db` 时，Plost 从 <https://ipdata.plost.io/> 下载 GeoLite2-City，核对公布的 SHA-256，再改名换成 `geoip/GeoLite2.mmdb`。每天看一次有没有新版本。**设置 → IP 数据库**显示版本和「更新」按钮。

中国大陆访客的省份和城市来自 [cnip.io](https://cnip.io)（ip2region）。这次查询会把访客 IP 发给 cnip.io，同一个地址一天最多查一次。设置页写明了这一点。下载数据库本身不包含访客地址。已经存下的事件不会再补查，因为原始 IP 从未保存。

`-geoip-db /路径/GeoLite2-City.mmdb` 改用你自己的文件，程序不再下载。更新时先写好新文件，再改名覆盖，不要原地改写。

## 从 Umami 搬迁

最简单的办法是在后台打开**设置 → 数据导入**，填入 Umami 的 PostgreSQL 地址，选择要导入的网站和对应的 Plost 网站，点「开始导入」。Plost 不用停止，导入在后台分批写入，实时采集照常进行。已经有 Plost 自己采集数据的网站，只导入第一条实时数据之前的 Umami 记录，不会重复计数。写完按天和 Umami 对账，对不上就撤回本次写入的数据。重复导入会跳过已有的事件；导入的数据可以在同一页按网站删除，Plost 自己采集的数据不受影响。

下面的命令行程序适合不方便在网页里填写数据库地址的情况。

`plost-import-umami` 是单独的离线程序；服务本身也包含可选 PostgreSQL 存储的驱动。它只读 Umami，支持 OpenDB、SQLite 和 PostgreSQL 目标实例，通过 `-env-file` 读取目标数据库配置，应用导入前必须停止 Plost。`import` 在加上 `-apply` 之前只做预演。写入之后按天对账，有一项对不上就整批撤回。

```sh
export UMAMI_DATABASE_URL='postgres://umami@db.example.com/umami?sslmode=require'
./plost-import-umami list
./plost-import-umami import -data /var/lib/plost -site <umami-id>=example.com -create-sites -timezone Asia/Shanghai
# 先停止 Plost，再：
./plost-import-umami import -data /var/lib/plost -site <umami-id>=example.com -apply
```

不带参数运行会用英文和中文打印选项。过程中的进度仍是中文。连接地址只能放在环境变量里。不搬哪些内容，写在[使用指南](docs/guide.md)里。

## 从源码构建

界面是 React、Vite 和 Tailwind，编译进二进制。只有改界面时才需要 Bun。直接编译检出的仓库只需要 Go，因为 `internal/plost/web` 已经构建过。

```sh
cd frontend
bun install --frozen-lockfile
bun run build
bun run typecheck
bun run check:locales
cd ..
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o plost ./cmd/plost
```

- **安装与升级脚本**：`sh deploy/install.sh` 可自动识别 Linux（`amd64`/`arm64`）或 macOS（`arm64`），核验 `SHA256SUMS.txt` 后原子安装/升级 `plost` 与配套 `libopendb_ffi` 动态库。
- **离线账号恢复**：先停止 Plost，再运行 `./plost -reset-password -data /var/lib/plost -env-file /etc/plost/plost.env` 或 `./plost -disable-2fa -data /var/lib/plost -env-file /etc/plost/plost.env`。支持 OpenDB、SQLite 和 PostgreSQL，会清空现有会话并写入不含原始 IP 的 CLI 安全记录。
- **API Key 权限拆分**：支持 `read`（只读统计、徽章、对账与 MCP）、`ingest`（仅限收入与 AI 爬虫上报）和 `all`（兼容旧密钥）三种作用域。

`./build.sh` 用 `CGO_ENABLED=0` 交叉编译 `plost` 和 `plost-import-umami`，目标是 `darwin/arm64`、`linux/amd64`、`linux/arm64`，并通过 `-X main.version` 注入 Git 版本号。先设 `PLOST_REBUILD_UI=1` 会在编译前重建界面。

```sh
go test ./...
go test -race ./...
go vet ./...
```

测试只用新建的临时数据库，不会打开已有数据库。默认跑在不需要库的 SQLite 上；`PLOST_TEST_BACKEND=opendb OPENDB_TEST_LIBRARY=/绝对路径/libopendb_ffi.so go test ./internal/plost` 在 OpenDB 上跑同一批测试。Umami 导入工具的集成测试仅在 `UMAMI_TEST_DATABASE_URL` 指向一个空的一次性 PostgreSQL 时运行。

## 技术栈

- **服务。** Go 1.27，通过 C ABI 调用 OpenDB（用 `purego` 加载，不用 cgo），`modernc.org/sqlite`，Passkey 用 `go-webauthn`，HTTP 用标准库。
- **界面。** React 19、TanStack Router、Vite、Tailwind CSS 4。构建结果用 `go:embed` 嵌进程序。
- **地图。** 内置世界地图。可以改用 Mapbox GL 或 Google 地图，最多开一个。
- **存储。** 新安装用 OpenDB，也可以用 SQLite 文件或专用 PostgreSQL 数据库。统计、账号、会话、分享、API Key 的哈希、站点检查和图标都在里面。地图和备份的密钥不在里面。

## 和 Plausible、Umami 的差别

| | Plost | Umami | Plausible |
| --- | --- | --- | --- |
| 进程 | 一个 Go 程序加 OpenDB 库文件，也可改用 SQLite 或 PostgreSQL | 应用加 PostgreSQL | 应用加 PostgreSQL 和 ClickHouse |
| 访客 | 站点、IP、浏览器标识和月份的哈希 | 同一思路 | 不用 Cookie，算法不同 |
| 访问 | 闲置 30 分钟 | 闲置 30 分钟 | 自己的会话算法 |
| 账号 | 一个管理员，没有公开注册 | 多个用户 | 多个用户 |
| 追踪 | 与 Umami 同形的 `POST /api/send`，失败再重发 | Umami 脚本 | Plausible 脚本 |

Plost 是小的那一种：一个程序、一个数据库、一个主人。口径和历史数据搬迁更接近 Umami。Plausible 是另一套产品和另一套计数方法。

## 界面语言

界面提供十二种语言：简体中文、繁体中文、英文、日文、韩文、俄文、德文、法文、西班牙文、印尼文、泰文、越南文。简体中文是原文，英文和其他语言文件翻译它。什么都没保存时，按浏览器语言选择（读的是 `navigator.languages`，不看 `Accept-Language` 头）。英文浏览器进英文，中文浏览器进中文，认不出的语言用简体中文。页脚的语言按钮马上切换。创建管理员时，当时屏幕上的语言会写进账号，进入后台后不会跳回中文。繁体中文用 OpenCC 生成，不要手改 `frontend/src/locales/zh-TW.json`。

## 许可证

[MIT](LICENSE)。Copyright 2026 gentpan。

`frontend/public/` 里部分图标、字体和地图预览另有许可，见旁边的 `LICENSE` 和 `SOURCES` 文件。
