import { usePlugins } from "~/lib/plugins"
import { useEffect, useState, type ReactNode } from "react"
import { Link } from "@tanstack/react-router"
import { TrackingSnippet } from "./TrackingSnippet"
import { useT } from "~/lib/i18n"

/** One numbered chapter. Every chapter keeps the same order inside: code first, then tables, then the row list. */
function Chapter({ step, title, children }: { step: number; title: string; children: ReactNode }) {
  return (
    <section className="install-doc-chapter">
      <span className="install-doc-step" aria-hidden="true">{step}</span>
      <h3>{title}</h3>
      <div className="install-doc-body">{children}</div>
    </section>
  )
}

/** A bordered list of "name — what it means" lines. `code` draws the name in the monospace face. */
function Rows({ rows }: { rows: { name: string; code?: boolean; value: ReactNode }[] }) {
  return (
    <dl className="squircle install-doc-rows">
      {rows.map(row => (
        <div key={row.name}>
          <dt>{row.code ? <code className="squircle">{row.name}</code> : row.name}</dt>
          <dd>{row.value}</dd>
        </div>
      ))}
    </dl>
  )
}

function Table({ head, rows }: { head: string[]; rows: ReactNode[][] }) {
  return (
    <div className="squircle api-doc-table">
      <table>
        <thead><tr>{head.map(cell => <th key={cell}>{cell}</th>)}</tr></thead>
        <tbody>{rows.map((row, index) => <tr key={index}>{row.map((cell, column) => <td key={column}>{cell}</td>)}</tr>)}</tbody>
      </table>
    </div>
  )
}

const Code = ({ children }: { children: string }) => <code className="squircle">{children}</code>

export function TrackingDocs({ domain }: { domain: string }) {
  const { t } = useT()
  const {config}=usePlugins()
  const plugins=config.sites[domain] || []
  const [baseUrl, setBaseUrl] = useState("https://stats.example.com")
  useEffect(() => { setBaseUrl(window.location.origin) }, [])

  const required = <span className="squircle tag-required">{t("必须")}</span>
  const optional = <span className="squircle tag-optional">{t("可选")}</span>
  const field = (short: string, long?: string) => long ? <><Code>{short}</Code> / <Code>{long}</Code></> : <Code>{short}</Code>

  return (
    <div className="install-docs">
      <Chapter step={1} title={t("安装网页脚本")}>
        <TrackingSnippet code={`<script defer data-domain="${domain}" src="${baseUrl}/script.js"></script>`} language="HTML" />
        <Rows rows={[
          { name: t("放置位置"), value: t("每个页面的 <head> 内，只放一次。") },
          { name: t("站点域名"), value: t("data-domain 要与在 Plost 中添加的域名一致，带不带 www. 都算同一个站点。") },
          { name: t("加载方式"), value: t("defer 让脚本与页面并行下载，页面加载完成后记录第一次浏览。") },
          { name: t("缓存"), value: t("script.js 最多缓存 5 分钟。") },
        ]} />
      </Chapter>

      <Chapter step={2} title={t("脚本属性")}>
        <Table
          head={[t("属性"), t("必须"), t("作用")]}
          rows={[
            [<Code>data-domain</Code>, required, t("站点域名。")],
            [<Code>src</Code>, required, t("Plost 服务地址下的 /script.js，事件默认发回同一个服务。")],
            [<Code>data-api</Code>, optional, t("自定义上报地址，用于经自己的域名转发到 /api/event。")],
            [<Code>data-outbound</Code>, optional, t("设为 false 时不记录外链点击，默认记录。")],
            [<Code>data-file-downloads</Code>, optional, t("设为 false 时不记录文件下载，默认记录。")],
            ...(plugins.includes("events") ? [
            [<Code>data-buttons</Code>, optional, t("设为 false 时不自动记录按钮点击，默认记录。")],
            [<Code>data-forms</Code>, optional, t("设为 false 时不自动记录表单提交，默认记录。")],
            [<Code>data-scroll</Code>, optional, t("设为 false 时不采集页面滚动深度，默认采集。")],
            ] : []),
            ...(plugins.includes("vitals") ? [
            [<Code>data-vitals</Code>, optional, t("设为 false 时不采集页面 Core Web Vitals 性能指标，默认采集。")],
            ] : []),
          ]}
        />
      </Chapter>

      <Chapter step={3} title={t("自动记录的事件")}>
        <Table
          head={[t("事件名称"), t("触发时机"), t("附带属性")]}
          rows={[
            [<Code>pageview</Code>, t("页面加载完成；单页应用通过 pushState、replaceState 或前进后退改变地址；从往返缓存恢复页面。"), "—"],
            [<Code>404</Code>, t("页面标题包含 404 或 not found。"), <Code>path</Code>],
            [<Code>Outbound Link: Click</Code>, t("点击指向其他域名的链接（自动忽略 www. 前缀差异）。"), <Code>url</Code>],
            [<Code>File Download</Code>, t("点击 pdf、zip、csv、doc、xls、ppt、rar、7z、mp4、mp3、dmg、pkg、exe、msi、apk、deb、rpm、tgz、gz、epub 文件的链接。"), <Code>url</Code>],
            ...(plugins.includes("events") ? [
            [<Code>Button Click</Code>, t("点击页面中的按钮或带有 data-plost-button 属性的链接，无需手动埋点。"), <Code>label, path</Code>],
            [<Code>Form Submit</Code>, t("提交页面中的表单，仅记录表单名称与路径，不读取任何输入内容。"), <Code>form, path</Code>],
            [<Code>Scroll Depth</Code>, t("离开或隐藏页面时上报最大阅读滚动百分比（10%–100%）。"), <Code>depth, path</Code>],
            ] : []),
          ]}
        />
        <Rows rows={[
          { name: t("同一地址"), value: t("地址不变或只改变 # 锚点时，不重复记录浏览。") },
          { name: t("预渲染页面"), value: t("实际打开后才记录。") },
          { name: t("自动化浏览器"), value: t("navigator.webdriver 为真时不发送任何事件。") },
          { name: t("来源"), value: t("单页应用内切换页面时，沿用进入网站时的来源。") },
        ]} />
      </Chapter>

      <Chapter step={4} title={t("自定义事件")}>
        <TrackingSnippet
          code={plugins.includes("revenue") ? `// Record an event
window.plost?.track("Signup")

// Record an event with properties (include revenue/currency for ROI attribution)
window.plost?.track("Purchase", { plan: "pro", revenue: 29, currency: "USD" })

// Read the anonymous visitor id to attach to Stripe / Polar / Lemon Squeezy checkout metadata
const visitorId = window.plost?.visitorId?.()` : `window.plost?.track("Signup", { plan: "pro" })`}
          language="JavaScript"
        />
        <Rows rows={[
          { name: t("事件名称"), value: t("最长 255 字节。") },
          { name: t("属性数量"), value: t("每个事件最多 32 个。") },
          { name: t("属性名"), value: t("最长 300 字节。") },
          { name: t("属性值"), value: !plugins.includes("revenue") ? t("字符串、数字、布尔值或 null，字符串最多 2000 字节。") : t("字符串、数字、布尔值或 null；字符串超过 2000 字节会被截断（传 revenue 与 currency 可自动计入收入归因）。") },
          { name: t("旧名称"), value: t("window.litestats.track 与 window.plost.track 相同。") },
        ]} />
      </Chapter>

      <Chapter step={5} title={t("访客识别与送达")}>
        <Rows rows={[
          { name: t("访客标识"), value: t("保存在 localStorage 的随机匿名 ID，不使用 Cookie；localStorage 不可用时，按 IP、浏览器和日期生成每日匿名标识。") },
          { name: t("发送方式"), value: t("fetch keepalive 请求；请求被拦截或网络失败时改用图片请求，再失败改用 Beacon。") },
          { name: t("重试"), value: t("服务端返回缓冲区已满时，隔 1 秒和 2 秒各重试一次，最多两次。") },
          { name: t("去重"), value: t("每个事件带随机编号，15 分钟内重复送达的同一事件只记一次。") },
          { name: t("访问时长"), value: t("按同一次访问内各次浏览的时间估算，最后一次浏览之后的停留无法测量。") },
          { name: t("忽略自己"), value: <>{t("访问")} <Code>{`https://${domain}/?plost_ignore=1`}</Code> {t("后当前浏览器不再上报；访问")} <Code>{`https://${domain}/?plost_ignore=0`}</Code> {t("恢复。")}</> },
          { name: t("可能缺失"), value: t("广告拦截、隐私设置、断网、页面过快关闭或服务中断。") },
        ]} />
      </Chapter>

      <Chapter step={6} title={t("服务端上报")}>
        <div className="squircle api-endpoint-badge">
          <span className="squircle method-post">POST</span>
          <code>{baseUrl}/api/event</code>
        </div>
        <Rows rows={[
          { name: "Content-Type", code: true, value: t("application/json，请求体最大 64 KB。") },
          { name: "User-Agent", code: true, value: t("必须是真实浏览器的标识；为空，或是 curl、python-requests 这类程序标识时，请求按机器人忽略。") },
          { name: "Origin", code: true, value: t("可以不带；带上时必须与站点域名一致。") },
        ]} />
        <Table
          head={[t("字段"), t("类型"), t("必须"), t("说明")]}
          rows={[
            [field("u", "url"), "string", required, t("页面完整地址，http 或 https，最长 8192 个字符；地址里的 utm_source、utm_medium、utm_campaign 会一并记录。")],
            [field("d", "domain"), "string", optional, t("站点域名，需与 u 的主机名一致或已在站点「流量过滤」allowedHosts 中放行；省略时取 u 的主机名。")],
            [field("n", "name"), "string", optional, t("事件名称，默认 pageview。")],
            [field("r", "referrer"), "string", optional, t("来源地址；查询参数和锚点不保存。")],
            [field("w", "width"), "number", optional, t("视口宽度（像素），小于 768 记为移动设备。")],
            [field("s", "screen"), "string", optional, t("屏幕分辨率，如 1440x900。")],
            [field("l", "language"), "string", optional, t("浏览器语言，如 zh-CN。")],
            [field("t", "title"), "string", optional, t("页面标题，最长 500 字节。")],
            [field("v", "visitor"), "string", optional, t("匿名访客 ID，8 到 64 位字母、数字、_ 或 -；省略时按 IP、User-Agent 和日期生成。")],
            [field("i"), "string", optional, t("事件编号，8 到 40 位，用于 15 分钟内去重。")],
            [field("p", "props"), "object", optional, t("自定义属性，限制与自定义事件相同。")],
          ]}
        />
        <TrackingSnippet
          code={`curl -X POST ${baseUrl}/api/event \\
  -H "Content-Type: application/json" \\
  -H "User-Agent: Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36" \\
  -d '{
    "d": ${JSON.stringify(domain)},
    "n": "pageview",
    "u": ${JSON.stringify(`https://${domain}/docs`)},
    "r": "https://google.com",
    "w": 1440,
    "p": { "plan": "pro" }
  }'`}
          language="cURL"
        />
        <Table
          head={[t("状态码"), t("含义")]}
          rows={[
            [<Code>202</Code>, t("已接收。有效事件写入数据库后返回；机器人、域名不匹配或尚未添加的站点也返回 202，但不计入统计。")],
            [<Code>400</Code>, t("请求格式、页面地址、访客标识、事件名称或属性无效。")],
            [<Code>413</Code>, t("请求体超过 64 KB。")],
            [<Code>503</Code>, t("缓冲区已满（error 为 event_buffer_full，Retry-After 为 1 秒），或服务正在关闭。")],
          ]}
        />
      </Chapter>

      <Chapter step={7} title={t("读取统计数据")}>
        <Rows rows={[
          { name: t("认证"), value: <>{t("请求头带 Authorization: Bearer 加 API Key。")} <Link to="/settings/api" className="install-doc-link">{t("管理 API Key")}</Link></> },
          { name: t("接口"), value: <><Code>/api/v1/stats</Code> <Code>/api/v1/metrics</Code> <Code>/api/v1/pages</Code> <Code>/api/v1/top</Code> <Code>/api/v1/badge.svg</Code> {plugins.includes("bots") && <Code>/api/v1/bot-hit</Code>} {plugins.includes("revenue") && <Code>/api/v1/revenue</Code>} {config.enabled.mcp && <Code>/api/v1/mcp</Code>} <Code>/api/v1/openapi.json</Code></> },
          { name: t("能力说明"), value: t("/api/v1/top 支持 15 个维度（含 channels、ai_sources、UTM 等）与看板筛选条件；详见 /api/v1/openapi.json。") },
        ]} />
      </Chapter>
    </div>
  )
}
