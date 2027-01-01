import { usePlugins } from "~/lib/plugins"
import { Select } from "~/components/Select"
import { useCallback, useEffect, useState } from "react"
import { ActionButton } from "./ActionButton"
import { ConfirmModal, Field, FormActions, SettingsForm } from "./SettingsForm"
import { Tile } from "./Tile"
import { UIIcon } from "./UIIcon"
import { API_DOCS_URL } from "~/lib/api-docs"
import { type Site } from "~/lib/actions"
import { createApiKeyFn, removeApiKeyFn, type ApiKey, type ApiKeyScope } from "~/lib/api-key-actions"
import { formatTimestamp } from "~/lib/format"
import { useT } from "~/lib/i18n"
import { readSettings, useCachedState } from "~/lib/settings-cache"
import { useClipboardFeedback } from "~/lib/use-clipboard-feedback"

export { API_DOCS_URL }

export function ApiKeyPanel() {
  const { t, locale } = useT()
  const [listed, setListed] = useCachedState<{ keys: ApiKey[] } | null>("apiKeys", null)
  const keys = listed?.keys ?? null
  const [sites, setSites] = useCachedState<Site[]>("siteDomains", [])
  const [domain, setDomain] = useState(() => sites[0]?.domain || "")
  const [name, setName] = useState("")
  const [scope, setScope] = useState<ApiKeyScope>("read")
  const [created, setCreated] = useState("")
  const { copied, copy } = useClipboardFeedback(2000)
  const [removing, setRemoving] = useState<ApiKey | null>(null)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState("")
  const [selectedTab, setSnippetTab] = useState<"claude" | "cursor" | "worker" | "revenue">("claude")
  const { copied: copiedSnippet, copy: copySnippet } = useClipboardFeedback(2000)

  const origin = typeof window === "undefined" ? "https://your-plost.example" : window.location.origin
  const {config}=usePlugins()
  const activeDomain = domain || sites[0]?.domain || "example.com"
  const tabs = [
    {id:"claude",label:"Claude MCP",enabled:config.enabled.mcp},
    {id:"cursor",label:"Cursor MCP",enabled:config.enabled.mcp},
    {id:"worker",label:"Cloudflare Worker (AI Bot)",enabled:config.sites[activeDomain]?.includes("bots")},
    {id:"revenue",label:"Revenue API",enabled:config.sites[activeDomain]?.includes("revenue")},
  ].filter(item=>item.enabled)
  const snippetTab=tabs.find(item=>item.id===selectedTab)?.id || tabs[0]?.id
  const snippetCode = snippetTab === "claude"
    ? JSON.stringify({
        mcpServers: {
          plost: {
            command: "npx",
            args: ["-y", "mcp-remote", `${origin}/api/v1/mcp`, "--header", "Authorization:Bearer YOUR_PLOST_API_KEY"],
          },
        },
      }, null, 2)
    : snippetTab === "cursor"
      ? JSON.stringify({
          mcpServers: {
            plost: {
              url: `${origin}/api/v1/mcp`,
              headers: { Authorization: "Bearer YOUR_PLOST_API_KEY" },
            },
          },
        }, null, 2)
      : snippetTab === "worker"
        ? `// Cloudflare Worker snippet: forward AI crawler hits cleanly to Plost\nexport default {\n  async fetch(req, env, ctx) {\n    const res = await fetch(req);\n    const ua = req.headers.get("user-agent") || "";\n    if (/GPTBot|OAI-SearchBot|ChatGPT-User|ClaudeBot|Claude-User|Perplexity|Google-Extended|Bytespider/i.test(ua)) {\n      ctx.waitUntil(fetch("${origin}/api/v1/bot-hit", {\n        method: "POST",\n        headers: { "Authorization": "Bearer YOUR_PLOST_API_KEY", "Content-Type": "application/json" },\n        body: JSON.stringify({ ua, path: new URL(req.url).pathname, status: res.status, ip: req.headers.get("cf-connecting-ip") || "" }),\n      }));\n    }\n    return res;\n  }\n};`
        : `curl -X POST ${origin}/api/v1/revenue \\\n  -H "Authorization: Bearer YOUR_PLOST_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{"amount":29,"currency":"USD","order_id":"ord_1001","pathname":"/${activeDomain === "example.com" ? "pricing" : "checkout"}","referrer":"https://chatgpt.com/"}'`

  const load = useCallback(() => readSettings<{ keys: ApiKey[] }>("apiKeys").then(setListed, err => setError(err instanceof Error ? err.message : "加载失败，请刷新页面重试")), [setListed])
  useEffect(() => {
    void load()
    void readSettings<Site[]>("siteDomains").then(list => { setSites(list); setDomain(d => d || list[0]?.domain || "") }, () => {})
  }, [load, setSites])

  return <>
    <Tile icon="key" title="API Key" subtitle={t("每个密钥仅适用于一个站点，可按用途限制为只读统计或仅数据上报。")}
      titleAddon={<a className="settings-heading-link" href={API_DOCS_URL} target="_blank" rel="noreferrer">{t("查看 API 文档")}</a>}>
      {created ? <div className="space-y-4">
        <p role="status" className="text-sm font-medium text-gray-900">{t("API Key 已创建，请现在复制保存，关闭后无法再次查看。")}</p>
        <input className="squircle input font-mono" type="text" value={created} readOnly autoComplete="off" spellCheck={false} aria-label="API Key" onFocus={e => e.currentTarget.select()} />
        <FormActions>
          <ActionButton className="btn btn-primary" icon="copy" onClick={() => void copy(created, () => setError("无法复制，请选中上面的 Key 手动复制。"))}>{t(copied ? "已复制" : "复制 API Key")}</ActionButton>
          <ActionButton className="btn btn-secondary" onClick={() => { setCreated(""); setError("") }}>{t("完成")}</ActionButton>
        </FormActions>
      </div> : sites.length ? <SettingsForm onSubmit={async () => {
        const result = await createApiKeyFn({ domain, name: name.trim(), scope })
        setCreated(result.key); setName("")
        await load()
      }}>
        <Field label="站点"><Select aria-label={t("站点")}  className="squircle input" value={domain} onValueChange={value => setDomain(value)}>
          {sites.map(site => <option key={site.domain} value={site.domain}>{site.name && site.name !== site.domain ? `${site.name}（${site.domain}）` : site.domain}</option>)}
        </Select></Field>
        <Field label="权限范围"><Select aria-label={t("权限范围")} className="squircle input" value={scope} onValueChange={value => setScope(value as ApiKeyScope)}>
          <option value="read">{t("只读（统计与 MCP）")}</option>
          <option value="ingest">{t("仅上报（收入与 AI 爬虫）")}</option>
          <option value="all">{t("完整（只读与上报）")}</option>
        </Select></Field>
        <Field label="名称" hint="写清用途，例如「博客侧栏」，以后便于识别和删除。">
          <input className="squircle input" value={name} maxLength={100} required autoComplete="off" onChange={e => setName(e.target.value)} />
        </Field>
        <FormActions><ActionButton type="submit" className="btn btn-primary" disabled={!name.trim()}>{t("申请 API Key")}</ActionButton></FormActions>
      </SettingsForm> : keys ? <div className="settings-empty"><UIIcon name="key" /><span>{t("还没有站点，请先在站点列表中添加网站。")}</span></div> : null}
      {error ? <p role="alert" className="mt-3 text-sm text-red-600">{t(error)}</p> : null}
    </Tile>
    <Tile icon="lock" title="已申请的 API Key">
      {keys && keys.length === 0 ? <div className="settings-empty"><UIIcon name="key" /><span>{t("还没有申请 API Key。")}</span></div> : null}
      {keys && keys.length ? <ul className="divide-y divide-gray-100 text-sm">
        {keys.map(key => {
          const scopeLabel = key.scope === "read" ? t("只读") : key.scope === "ingest" ? t("仅上报") : t("完整")
          return <li key={key.id} className="settings-list-row flex min-w-0 flex-wrap items-center justify-between gap-3 py-2">
          <span className="min-w-0 flex-1">
            <span className="flex flex-wrap items-center gap-2 [overflow-wrap:anywhere]"><span>{key.name}</span><span className="text-gray-500">· {key.domain}</span><span className="squircle settings-badge">{scopeLabel}</span></span>
            <span className="block text-xs text-gray-500"><code>plst_…{key.hint}</code> · {t("创建于 {0}", { 0: formatTimestamp(key.createdAt * 1000, locale) })} · {key.lastUsedAt ? t("最近使用 {0}", { 0: formatTimestamp(key.lastUsedAt * 1000, locale) }) : t("从未使用")}</span>
          </span>
          <ActionButton className="shrink-0 text-red-600 hover:text-red-700" onClick={() => { setError(""); setRemoving(key) }}>{t("删除")}</ActionButton>
        </li>})}
      </ul> : null}
    </Tile>
    <ConfirmModal open={!!removing} title={t("删除这个 API Key")} confirmLabel={t("删除")} danger pending={pending} onClose={() => setRemoving(null)} onSubmit={async () => {
      if (!removing) return
      setPending(true)
      try { await removeApiKeyFn(removing.id); setRemoving(null); await load() } finally { setPending(false) }
    }}>
      <p>{t("删除后，使用 {0} 的程序会立即无法读取统计。", { 0: removing?.name || "" })}</p>
    </ConfirmModal>
    {tabs.length>0 && <Tile icon="sparkles" title={t("AI 助手与开发者集成")}>
      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="report-tabs flex flex-wrap gap-1">
            {tabs.map(item => (
              <button
                key={item.id}
                type="button"
                className={`squircle report-tab-trigger rounded-md ${snippetTab === item.id ? "bg-gray-100 text-gray-900" : ""}`}
                onClick={() => setSnippetTab(item.id as typeof selectedTab)}
              >
                <span>{item.label}</span>
              </button>
            ))}
          </div>
          <ActionButton
            type="button"
            className="btn btn-secondary"
            icon={copiedSnippet ? "check" : "copy"}
            onClick={() => void copySnippet(snippetCode, () => setError("无法复制，请选中上面的 Key 手动复制。"))}
          >
            {t(copiedSnippet ? "已复制" : "复制代码")}
          </ActionButton>
        </div>
        <pre className="squircle overflow-x-auto rounded-xl border border-gray-200 bg-gray-50 p-3 font-mono text-xs text-gray-800">{snippetCode}</pre>
      </div>
    </Tile>}
  </>
}
