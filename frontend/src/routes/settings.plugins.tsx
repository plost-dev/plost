import { createFileRoute } from "@tanstack/react-router"
import { useState } from "react"
import { Select } from "~/components/Select"
import { Toggle } from "~/components/Toggle"
import { Tile } from "~/components/Tile"
import { useT } from "~/lib/i18n"
import { ActionButton, ActionLink } from "~/components/ActionButton"
import { usePlugins, type PluginChange } from "~/lib/plugins"
import { showToast } from "~/lib/toast"

export const Route = createFileRoute("/settings/plugins")({
  validateSearch: (search: Record<string, unknown>): { site?: string } => ({
    site: typeof search.site === "string" && search.site.trim() ? search.site.trim() : undefined,
  }),
  component: Plugins,
})

function Plugins() {
  const {t} = useT()
  const {config,save} = usePlugins()
  const {site: initialSite} = Route.useSearch()
  const [domain,setDomain] = useState(() => initialSite && Object.hasOwn(config.sites, initialSite) ? initialSite : "")
  const [busy,setBusy] = useState(false)
  const [error,setError] = useState("")
  const reports = [
    ["revenue",t("收入分析"),t("按币种查看订单、收入趋势和渠道归因")],
    ["product",t("产品分析"),t("转化目标、漏斗、留存、访问路径和访客详情")],
    ["pulse",t("异常与标注"),t("检测流量波动，在趋势图上记录重要变化")],
    ["events",t("自动事件"),t("记录按钮点击、表单提交和滚动深度")],
    ["vitals",t("网站性能"),t("采集并分析 Core Web Vitals")],
    ["ai",t("AI 分析"),t("AI 流量洞察、报表摘要和对话")],
    ["bots",t("AI 爬虫与 GEO"),t("爬虫分析、GEO 体检和 Cloudflare Worker 接入（启用 AI 分析可解锁深度诊断）")],
    ["seo",t("搜索引擎与 SEO"),t("搜索平台同步、关键词导入和链接推送")],
  ]
  const integrations = [
    ["notifications",t("通知推送"),t("通过邮件、Telegram 或 Webhook 发送简报和告警（可与 AI 分析、异常与标注联动）")],
    ["maps",t("第三方地图"),t("使用 Mapbox 或 Google Maps 替换内置地图")],
    ["import",t("数据导入"),t("从 Umami 或 CSV 迁移访问记录")],
    ["cloud",t("云备份"),t("通过 S3 或 Cloudflare R2 上传和恢复备份")],
    ["mcp","MCP",t("在 Claude 或 Cursor 中查询站点报表")],
  ]
  const installed = (id:string) => Object.hasOwn(config.enabled,id)
  const catalog = [...reports,...integrations]
  const active = (domain ? reports : catalog).filter(([id])=>installed(id))
  const available = catalog.filter(([id])=>!installed(id))
  const links:Record<string,"/settings/ai"|"/settings/notifications"|"/settings/map"|"/settings/backup"|"/settings/import"|"/settings/api"> = {
    ai:"/settings/ai", notifications:"/settings/notifications", maps:"/settings/map",
    cloud:"/settings/backup", import:"/settings/import", mcp:"/settings/api",
  }
  async function update(id:string,change:PluginChange) {
    setBusy(true)
    setError("")
    try {
      await save(id,change,domain)
      showToast("设置已保存")
    } catch (e) {
      setError(e instanceof Error ? e.message : t("保存失败"))
    } finally { setBusy(false) }
  }
  function rows(items:string[][]) {
    return <div className="divide-y divide-gray-200">
      {items.map(([id,name,description])=>{
        const locked = !!domain && !config.enabled[id]
        const checked = domain ? config.sites[domain]?.includes(id) : config.enabled[id]
        return <div key={id} className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
          <div className="min-w-0 flex-1 basis-48">
            <div className="text-sm font-medium text-gray-900">{name}</div>
            <p className="mt-1 text-xs leading-5 text-gray-500">{description}</p>
          </div>
          {installed(id) ? <div className="flex items-center gap-3">
            {checked && !domain && links[id] && <ActionLink className="btn btn-ghost" to={links[id]}>{t("设置")}</ActionLink>}
            {checked && domain && id==="seo" && <ActionLink className="btn btn-ghost" to="/sites/$domain/settings/seo" params={{domain}}>{t("设置")}</ActionLink>}
            {!domain && <ActionButton className="btn btn-ghost" disabled={busy} aria-label={t("卸载")+" "+name} onClick={()=>void update(id,"uninstall")}>{t("卸载")}</ActionButton>}
            <Toggle checked={!!checked} disabled={busy || locked} onChange={next=>void update(id,next)} hideLabel>{name}</Toggle>
          </div> : <ActionButton className="btn btn-secondary" disabled={busy} aria-label={t("安装并启用")+" "+name} onClick={()=>void update(id,"install")}>{t("安装并启用")}</ActionButton>}
        </div>
      })}
    </div>
  }
  const hasScoped = reports.some(([id])=>installed(id))
  return <>
    {error && <p role="alert" className="settings-feedback is-error">{t(error)}</p>}
    {active.length>0 && <Tile title={t("已安装")} subtitle={domain ? t("只能调整已为全部站点开启的插件。") : t("默认关闭。开启后应用到所有站点，可单独关闭。关闭后保留历史数据。")}
      actions={hasScoped && <Select className="squircle input" aria-label={t("选择站点")} value={domain} onValueChange={next=>{setDomain(next);setError("")}} disabled={busy}>
        <option value="">{t("全部站点")}</option>
        {Object.keys(config.sites).map(site=><option key={site} value={site}>{site}</option>)}
      </Select>}>
      {rows(active)}
    </Tile>}
    {!domain && available.length>0 && <Tile title={t("可安装插件")} subtitle={t("插件随个人版提供，无需下载。安装并启用后，所有站点默认可用。")}>
      {rows(available)}
    </Tile>}
  </>
}
