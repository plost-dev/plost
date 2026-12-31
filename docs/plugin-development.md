# Plost 个人部署版插件开发指南

如果你想把在线人数显示在团队的工具里，从[站点 API 示例](#用站点-api-读取在线人数)开始。如果要在 Plost 的站点报表里加一张卡片，按[内置插件示例](#贡献一个内置插件)接入。

| 接入方式 | 运行位置 | 用户如何使用 | 权限边界 |
| --- | --- | --- | --- |
| 外部集成 | 开发者自己的服务 | 在「设置 → API」创建站点密钥 | 只操作该密钥所属站点，各接口另有权限要求 |
| 内置插件 | 随 Plost 源码构建 | 在「设置 → 插件管理」安装并启用 | 由服务端校验登录、站点与插件状态，公开分享须单独授权 |

当前插件目录收录随程序发布的模块。开发者提交代码，经审查、测试和构建后，用户才能在目录中安装。管理页面不接受上传脚本、动态库或远程安装地址。内置 Go 代码和主程序共享进程，合并前应像审查核心代码一样审查插件。

## 用站点 API 读取在线人数

[online-count.mjs](examples/online-count.mjs) 只有一个导出函数。它读取过去五分钟内有活动的访客数。这个数字与 HTTP 可用率无关。示例使用 Node.js 20 或更新版本，无需安装依赖。

先在个人版仓库根目录运行离线测试。测试使用模拟响应，无需账号或正在运行的 Plost 实例。

```sh
node --test docs/examples/online-count.test.mjs
```

接入你自己的服务时，在服务端注入 PLOST_URL 和 PLOST_TOKEN。在仓库根目录创建的本地脚本可以这样调用示例。

```js
import { onlineCount } from "./docs/examples/online-count.mjs"

const online = await onlineCount(process.env.PLOST_URL, process.env.PLOST_TOKEN)
console.log(online)
```

PLOST_URL 填可信的服务根地址。示例仅对本机回环地址允许 HTTP，拒绝跟随跳转。密钥仅保存在调用者的服务端。不要写入网页、浏览器打包变量、仓库或日志。启用收入或爬虫插件后，站点密钥还可以调用相应的上报接口，向第三方授权前应确认用途。

请求为 GET /api/v1/stats?period=live，认证头为 Authorization: Bearer 加站点密钥。成功时读取 data.online，值为 0 也是有效结果。401 先检查密钥，403 检查站点范围，429 依据 Retry-After 延迟重试，网络失败或异常响应应显示暂不可用。不要把错误画成零访客。更多数据接口请查看实例上的 /api/v1/openapi.json。

## 贡献一个内置插件

下面的练习添加一个只给管理员看的「当前在线」小卡片。它复用已有统计，不建表、不新增采集、不访问外网。示例标识为 online-card，仓库默认没有安装这个练习插件。

### 1. 选择标识和范围

在 [plugins.go](../internal/plost/plugins.go) 的 pluginCatalog 增加一行。

```go
"online-card": true,
```

这里的 true 表示允许站点单独停用，false 表示仅使用全局设置。两者初始均未安装。标识是持久化键，选用稳定的小写英文，升级时不要随展示名更改。全局集成例如云备份使用站点 ID 0 检查。站点插件必须传入从服务端解析出的 site.ID。

在 [settings.plugins.tsx](../frontend/src/routes/settings.plugins.tsx) 的 reports 列表添加一行。全局插件放入 integrations。两边标识要一致。

```tsx
["online-card", t("当前在线"), t("显示近五分钟活跃的访客数")],
```

新文案用简体中文作键，补全 frontend/src/lib/ui-en.json 和 frontend/src/locales 下的语言文件。繁体由下文的命令生成。

### 2. 复用报表数据

已安装且在当前站点开启的标识由 [summary.go](../internal/plost/summary.go) 写入 plugins，预热摘要也会在返回时重新计算。不要为了判断开关在公共报表调用管理员设置接口。

在 frontend/src/components/OnlineCard.tsx 创建组件。

```tsx
import { Surface } from "./Surface"
import { useT } from "~/lib/i18n"

export function OnlineCard({ count }: { count: number }) {
  const { t } = useT()
  return <Surface className="analytics-panel col-span-full">
    <h3>{t("当前在线")}</h3>
    <strong>{count}</strong>
  </Surface>
}
```

从 [report-plugins.ts](../frontend/src/components/report-plugins.ts) 导出组件。

```ts
export { OnlineCard } from "./OnlineCard"
```

在 [AnalyticsDashboard.tsx](../frontend/src/components/AnalyticsDashboard.tsx) 顶层与其他懒加载组件一起声明组件。在包含 GoalsCard 的 Suspense 内插入下面的 JSX。关闭时不会挂载组件，已有摘要足够展示数据。

```tsx
const OnlineCard = lazy(() => import("./report-plugins").then(m => ({default:m.OnlineCard})))
```

```tsx
{!readonly && plugins.includes("online-card") && <OnlineCard count={data.overview.live} />}
```

设置面板从 [settings-plugins.ts](../frontend/src/components/settings-plugins.ts) 动态加载。新增独立设置页时，同步添加静态路由、服务端页面白名单、[侧栏](../frontend/src/components/UnifiedSettingsSidebar.tsx) 和 [路由开关](../frontend/src/lib/plugins.tsx)。路由 loader 早于组件运行，必须在请求前单独判断状态。不要在公共布局预取插件数据。

### 3. 仅在需要新数据时增加接口

上面的卡片无需新接口。若独立工具需要按需读取当前在线人数，下面展示一个仅限管理员的可选接口。把处理函数放入 internal/plost 包，导入 net/http。

```go
func (a *App) onlineCard(w http.ResponseWriter, r *http.Request) error {
    site, err := readSite(r.Context(), a.db, r.PathValue("domain"))
    if err != nil {
        return failure(404, "网站不存在")
    }
    count, err := a.onlineNow(r.Context(), site.ID, nil)
    if err != nil {
        return err
    }
    return jsonResponse(w, map[string]any{"online": count})
}
```

在 [http.go](../internal/plost/http.go) 的 Handler 中注册。withPlugin 检查插件，api 的 true 要求管理员登录，两层检查都保留。

```go
mux.HandleFunc("GET /api/sites/{domain}/online-card",
    a.withPlugin("online-card", a.api(a.onlineCard, true)))
```

- 默认不开放分享和 MCP。确需分享时通过 reportViewer 解析授权站点，只返回可公开的聚合结果。不要公开活动明细、密钥、内部错误或其他站点列表。
- 若支持站点密钥，从 authenticateV1 返回的站点确定范围，另行检查插件是否生效。MCP 工具列表和实际调用都要检查。AI 对话、摘要和通知跨插件取数时，也要逐项判断。
- 采集端先在客户端按需启用监听，再在服务端按站点复核。现有自动事件和性能采集使用首个页面浏览响应的 X-Plost-Collect 头。自定义代理需透传该头，跨域时也要允许脚本读取它。旧客户端仍可能上报，服务端必须独立拒绝或忽略。
- 后台任务执行前重新检查状态。耗时操作使用可取消的上下文并明确暂停策略。发往外网的数据、目标和触发时机应在设置页说明。复用项目的出站限制。密钥通过部署环境提供，不进入插件状态、备份或日志。

### 4. 理解安装与停用

管理接口要求管理员会话，前端使用 rpc 同源调用。外部集成只用站点 API。以下是内部接口约定。

| 操作 | 请求 | 结果 |
| --- | --- | --- |
| 读取 | GET /api/plugins | enabled 包含已安装插件，sites 按域名列出有效的站点插件 |
| 安装并启用 | PUT /api/plugins，提交 {"plugin":"online-card","action":"install"} | 全局可用，保留已有站点例外 |
| 暂停 | PUT /api/plugins，提交 {"plugin":"online-card","enabled":false} | 仍在已安装区，开启时传 true |
| 单站点暂停 | PUT /api/plugins，提交 {"plugin":"online-card","domain":"demo.example","enabled":false} | 仅这个站点关闭，传 true 取消例外 |
| 卸载 | PUT /api/plugins，提交 {"plugin":"online-card","action":"uninstall"} | 移出已安装区，保留历史数据、设置和站点例外 |

插件状态由服务端保存在 settings 的 plugins_v1 中。不要直接修改已发布的内存快照。站点例外按站点 ID 保存，域名改变后继续有效。全局暂停时不能单站点启用。安装或卸载请求不要同时传 enabled 或 domain。状态冲突返回 409，参数不合法返回 400。停用的插件报表接口返回 404。

### 5. 测试与提交

参考 [plugins_test.go](../internal/plost/plugins_test.go)。测试用临时实例和虚构数据，外部依赖使用本地替身。

1. 未安装时，首页、站点页、设置侧栏和分享页无额外入口或网络请求。直接访问受保护接口失败。
2. 管理员安装后两个站点都能使用。停用 A 后，B 仍正常。匿名访问、其他站点的密钥和分享链接不能绕过限制。
3. 依次验证暂停、重启、重新启用、卸载、再次安装与备份恢复。关闭时不产生新插件记录，重新启用时历史仍可见。
4. 检查网络失败、空数据、任务执行中暂停、移动端、深浅色和多语言。确认首屏不加载可选模块。
5. 提交说明列出支持的存储引擎、访问权限、采集字段、外部服务、迁移和回退方式，并附测试结果。不要附真实密钥、数据库或用户日志。

在个人版目录执行以下检查。先完成前端构建，再运行 Go 的嵌入资源检查。

```sh
(cd frontend && bun run locales:zh-tw && bun run build)
go test ./internal/plost -run 'TestOptionalPlugins|TestPluginCollection'
node --test docs/examples/online-count.test.mjs
./tools/verify.sh
```
