import { Select } from "~/components/Select"
import { faviconSourceURL, preloadFavicon, refreshFavicon } from "~/lib/favicon"
import { ActionButton, ActionLink, ActionUpload } from "~/components/ActionButton"
import { SiteFavicon } from "~/components/SiteFavicon"
import { SettingsForm, Field, FormActions } from "~/components/SettingsForm"
import { createFileRoute, getRouteApi, useRouter } from "@tanstack/react-router"
import { useEffect, useMemo, useState } from "react"
import { Toggle } from "~/components/Toggle"
import { Tile } from "~/components/Tile"
import { SiteInfoPanel, WhoGaCredit } from "~/components/SiteHealthPanel"
import { useT } from "~/lib/i18n"
import { usePlugins } from "~/lib/plugins"
import { showToast } from "~/lib/toast"
import { timezoneOptions } from "~/lib/timezones"
import { cleanDomainInput } from "~/lib/domain-input"
import { refreshSiteIconFn, removeSiteIconFn, saveSettingsFn, saveSiteCheckFn, saveSiteTrafficRulesFn, siteTrafficRulesFn, uploadSiteIconFn } from "~/lib/actions"
import { clearSettingsCache } from "~/lib/settings-cache"

const settings = getRouteApi("/sites/$domain/settings")

export const Route = createFileRoute("/sites/$domain/settings/")({ component: GeneralPage })

function GeneralPage() {
  const { data } = settings.useLoaderData()
  const { domain } = settings.useParams()
  const router = useRouter()
  const { t } = useT()
  const [name, setName] = useState(data.site.name || "")
  const [timezone, setTimezone] = useState(data.site.timezone)
  const ZONES = useMemo(() => timezoneOptions(timezone), [timezone])
  const [newDomain, setNewDomain] = useState(domain)
  const [healthEnabled, setHealthEnabled] = useState(data.health?.enabled || false)
  const [healthPath, setHealthPath] = useState(data.health?.path || "/")

  const [healthContent, setHealthContent] = useState(data.health?.content || "")

  return <>
    <Tile icon="globe" title={t("站点详情")}>
      <SettingsForm onSubmit={async event => {
        event.preventDefault()
        const saved = await saveSettingsFn({data:{domain,name,timezone,newDomain,public:data.site.public}})
        clearSettingsCache()
        // The checks follow the site, so they are saved under its new address if it was renamed.
        if (data.health) await saveSiteCheckFn({data:{domain:saved.domain,enabled:healthEnabled,path:healthPath || "/",content:healthContent}})
        if (saved.domain !== domain) await router.navigate({to:"/sites/$domain/settings",params:{domain:saved.domain}})
        else await router.invalidate()
        showToast("设置已保存")
      }}>
        <Field label={t("站点名称")}><input className="squircle input" title={t("在站点列表中显示，留空则默认使用域名。")} placeholder={domain} value={name} onChange={event => setName(event.target.value)} /></Field>
        <Field label={t("站点域名")}><input className="squircle input font-mono" value={newDomain} onChange={event => setNewDomain(event.target.value)}
          onPaste={event => { event.preventDefault(); setNewDomain(cleanDomainInput(event.clipboardData.getData("text"))) }}
          onBlur={() => setNewDomain(cleanDomainInput(newDomain))} required /></Field>
        <Field label={t("报表时区")}><Select aria-label={t("报表时区")}  className="squircle input" value={timezone} onValueChange={value => setTimezone(value)}>
          {ZONES.some(zone => zone.value === timezone) ? null : <option value={timezone}>{timezone}</option>}
          {ZONES.map(zone => <option key={zone.value} value={zone.value}>{t(zone.label)}</option>)}
        </Select></Field>
        {data.health ? <div className="settings-field"><span className="settings-label">{t("站点检查")}</span><Toggle checked={healthEnabled} onChange={setHealthEnabled}>{t("开启检查")}</Toggle></div> : null}
        {data.health && healthEnabled ? <Field label={t("检查路径")}><input className="squircle input font-mono" required maxLength={2048} value={healthPath} onChange={event=>setHealthPath(event.target.value)} placeholder="/" autoCapitalize="none" autoCorrect="off" spellCheck={false}/></Field> : null}
        {data.health && healthEnabled ? <Field label={t("页面必须包含")} hint={t("留空只检查 HTTP 状态；匹配服务器返回的内容，不执行 JavaScript")}><input className="squircle input" maxLength={512} value={healthContent} onChange={event=>setHealthContent(event.target.value)} /></Field> : null}
        <FormActions><ActionButton className="btn btn-primary" type="submit">{t("保存设置")}</ActionButton></FormActions>
      </SettingsForm>
    </Tile>
    {data.health ? <Tile icon="shield" title={t("站点信息")} actions={<WhoGaCredit/>}><SiteInfoPanel report={data.health}/></Tile> : null}
    <SiteTrafficRulesTile domain={domain} />
    <SitePluginsTile domain={domain} />
    <SiteIconTile domain={domain} initial={data.iconVersion || 0} />
  </>
}

const SITE_PLUGIN_LABELS: ReadonlyArray<readonly [string, string]> = [
  ["revenue", "收入分析"],
  ["product", "产品分析"],
  ["pulse", "异常与标注"],
  ["events", "自动事件"],
  ["vitals", "网站性能"],
  ["ai", "AI 分析"],
  ["bots", "AI 爬虫与 GEO"],
  ["seo", "搜索引擎与 SEO"],
]

function SitePluginsTile({ domain }: { domain: string }) {
  const { t } = useT()
  const { config, save } = usePlugins()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const installed = SITE_PLUGIN_LABELS.filter(([id]) => Object.hasOwn(config.enabled, id))
  if (installed.length === 0) return null
  async function toggle(id: string, next: boolean) {
    setBusy(true)
    setError("")
    try {
      await save(id, next, domain)
      showToast("设置已保存")
    } catch (err) {
      setError(err instanceof Error ? err.message : t("保存失败"))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Tile
      icon="plug"
      title={t("站点插件")}
      actions={<ActionLink className="btn btn-secondary" to="/settings/plugins" search={{ site: domain }}>{t("插件管理")}</ActionLink>}
    >
      {error ? <p role="alert" className="mb-3 text-sm text-red-600">{t(error)}</p> : null}
      <div className="divide-y divide-gray-200">
        {installed.map(([id, label]) => {
          const locked = !config.enabled[id]
          const checked = !!config.sites[domain]?.includes(id)
          return (
            <div key={id} className="flex items-center justify-between gap-3 py-2.5 first:pt-0 last:pb-0 text-sm">
              <span className="text-gray-900">{t(label)}{locked ? <span className="ms-2 text-xs text-gray-500">({t("全局已暂停")})</span> : null}</span>
              <Toggle checked={checked} disabled={busy || locked} onChange={next => void toggle(id, next)} hideLabel>{t(label)}</Toggle>
            </div>
          )
        })}
      </div>
    </Tile>
  )
}

function splitRuleLines(text: string) {
  return text.split(/\r?\n|,/).map(line => line.trim()).filter(Boolean)
}

function SiteTrafficRulesTile({ domain }: { domain: string }) {
  const { t } = useT()
  const [loaded, setLoaded] = useState(false)
  const [excludeIPs, setExcludeIPs] = useState("")
  const [excludePaths, setExcludePaths] = useState("")
  const [excludeReferrers, setExcludeReferrers] = useState("")
  const [allowedHosts, setAllowedHosts] = useState("")
  const [currentIP, setCurrentIP] = useState("")

  useEffect(() => {
    let active = true
    setLoaded(false)
    void siteTrafficRulesFn(domain).then(res => {
      if (!active) return
      setExcludeIPs((res.rules.excludeIPs || []).join("\n"))
      setExcludePaths((res.rules.excludePaths || []).join("\n"))
      setExcludeReferrers((res.rules.excludeReferrers || []).join("\n"))
      setAllowedHosts((res.rules.allowedHosts || []).join("\n"))
      setCurrentIP(res.currentIP || "")
      setLoaded(true)
    }, () => { if (active) setLoaded(true) })
    return () => { active = false }
  }, [domain])

  const ipLines = splitRuleLines(excludeIPs)
  const hasCurrentIP = Boolean(currentIP) && ipLines.includes(currentIP)

  return <Tile icon="funnel" title={t("流量过滤与域名")}>
    <SettingsForm onSubmit={async () => {
      const saved = await saveSiteTrafficRulesFn(domain, {
        excludeIPs: splitRuleLines(excludeIPs),
        excludePaths: splitRuleLines(excludePaths),
        excludeReferrers: splitRuleLines(excludeReferrers),
        allowedHosts: splitRuleLines(allowedHosts),
      })
      setExcludeIPs(saved.rules.excludeIPs.join("\n"))
      setExcludePaths(saved.rules.excludePaths.join("\n"))
      setExcludeReferrers(saved.rules.excludeReferrers.join("\n"))
      setAllowedHosts(saved.rules.allowedHosts.join("\n"))
      showToast("设置已保存")
    }}>
      <Field wide label={t("排除 IP 或网段")} hint={t("每行一个 IP 或 CIDR 网段，仅在采集时于内存匹配，不保存原始 IP")}>
        <textarea className="squircle input font-mono" rows={3} disabled={!loaded} placeholder="192.0.2.1&#10;198.51.100.0/24" value={excludeIPs} onChange={e => setExcludeIPs(e.target.value)} autoCapitalize="none" spellCheck={false} />
      </Field>
      {currentIP ? (
        <div className="settings-field wide is-wide flex flex-wrap items-center gap-2 text-xs text-gray-500">
          <span>{t("当前访问 IP")}：<code className="squircle bg-gray-100 px-1.5 py-0.5 text-gray-800">{currentIP}</code></span>
          <ActionButton type="button" className="btn btn-secondary" disabled={!loaded || hasCurrentIP} onClick={() => setExcludeIPs(prev => prev.trim() ? `${prev.trim()}\n${currentIP}` : currentIP)}>
            {t(hasCurrentIP ? "已加入当前 IP" : "加入排除列表")}
          </ActionButton>
        </div>
      ) : null}
      <Field wide label={t("排除路径前缀")} hint={t("每行一个以 / 开头的路径前缀，如 /admin 或 /preview")}>
        <textarea className="squircle input font-mono" rows={3} disabled={!loaded} placeholder="/admin&#10;/preview" value={excludePaths} onChange={e => setExcludePaths(e.target.value)} autoCapitalize="none" spellCheck={false} />
      </Field>
      <Field wide label={t("排除来源域名")} hint={t("每行一个垃圾引荐域名，来自这些域名的访问将直接忽略")}>
        <textarea className="squircle input font-mono" rows={3} disabled={!loaded} placeholder="spam-referrer.example" value={excludeReferrers} onChange={e => setExcludeReferrers(e.target.value)} autoCapitalize="none" spellCheck={false} />
      </Field>
      <Field wide label={t("允许的子域名或别名域名")} hint={t("每行一个主机名或 *.example.com 通配符，合并统计到当前站点")}>
        <textarea className="squircle input font-mono" rows={3} disabled={!loaded} placeholder={`blog.${domain}&#10;*.${domain}`} value={allowedHosts} onChange={e => setAllowedHosts(e.target.value)} autoCapitalize="none" spellCheck={false} />
      </Field>
      <FormActions><ActionButton className="btn btn-primary" type="submit" disabled={!loaded}>{t("保存设置")}</ActionButton></FormActions>
    </SettingsForm>
  </Tile>
}

/** The site's icon: the one favicon.la finds by default, or one uploaded here, which shows everywhere the site does. */
function SiteIconTile({ domain, initial }: { domain: string, initial: number }) {
  const router = useRouter()
  const { t } = useT()
  const [version, setVersion] = useState(initial)
  useEffect(() => setVersion(initial), [initial])
  const [pending, setPending] = useState<"" | "refresh" | "upload" | "remove">("")
  const [error, setError] = useState("")
  // The new image is loaded before it is shown, and the page's data is renewed in the background.
  const show = async (next: number, message: string) => {
    if (next) await preloadFavicon(faviconSourceURL(domain, next))
    else await refreshFavicon(domain)
    setVersion(next)
    void router.invalidate()
    showToast(message)
  }
  const run = async (kind: "refresh" | "upload" | "remove", action: () => Promise<void>, failed: string) => {
    setPending(kind); setError("")
    try { await action() }
    catch (error) { setError(error instanceof Error ? error.message : failed) }
    finally { setPending("") }
  }
  return <Tile icon="globe" title={t("站点图标")} titleAddon={<span className="squircle settings-badge">{t(version ? "正在使用上传的图标" : "正在使用自动获取的图标")}</span>}>
    <div className="settings-avatar-row">
      <SiteFavicon domain={domain} version={version} className="squircle settings-site-icon-preview" />
      <div className="settings-avatar-controls flex min-w-0 flex-wrap gap-2">
        {!version ? <ActionButton type="button" className={`btn btn-secondary${pending === "refresh" ? " is-spinning" : ""}`} loading={pending === "refresh"} disabled={!!pending} onClick={() => run("refresh", async () => {
          await refreshSiteIconFn(domain)
          await show(0, "图标已验证并缓存")
        }, "暂未获取到可验证的图标")}>{t("重新获取图标")}</ActionButton> : null}
        <ActionUpload className="btn-secondary" accept="image/png,image/jpeg,image/gif,image/webp,image/x-icon,.ico" loading={pending === "upload"} disabled={!!pending} onChange={event => {
          const file = event.target.files?.[0]
          event.target.value = ""
          if (file) void run("upload", async () => show((await uploadSiteIconFn(domain, file)).iconVersion, "站点图标已更新"), "上传失败")
        }}>{t("上传图标")}</ActionUpload>
        {version ? <ActionButton type="button" className={`btn btn-secondary${pending === "remove" ? " is-spinning" : ""}`} loading={pending === "remove"} disabled={!!pending} onClick={() => run("remove", async () => {
          await removeSiteIconFn(domain)
          await show(0, "已恢复默认图标")
        }, "暂时无法完成操作，请重试")}>{t("恢复默认")}</ActionButton> : null}
      </div>
    </div>
    {error ? <p role="alert" className="mt-2 text-sm text-red-600">{t(error)}</p> : null}
  </Tile>
}
