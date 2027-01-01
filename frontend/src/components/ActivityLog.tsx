import { useMemo, useState, type ReactNode } from "react"
import { useT, intlLocale } from "~/lib/i18n"
import { CountryFlag } from "./icons"
import { UIIcon } from "./UIIcon"
import { ReportValue } from "./ReportValue"
import { Surface } from "./Surface"
import { ActionButton } from "./ActionButton"
import { TooltipGroup } from "./TooltipGroup"
import { countryName } from "~/lib/countries"
import { isDirectSource } from "~/lib/source-icons"
import { isBuiltInEvent, reportValueLabel } from "~/lib/report-values"
import type { RecentEvent } from "~/lib/ch"
import { activityTimestamp, orderActivityRows, type ActivityOrder } from "~/lib/activity-order"

const EVENT_ICONS: Record<string, string> = { pageview: "eye", session: "user", "Outbound Link: Click": "external", "File Download": "download", "Button Click": "direct", "Form Submit": "check", "Scroll Depth": "arrow-down", "404": "warn" }

export function ActivityLog({
  rows,
  timezone,
  footerStatus,
  kind: controlledKind,
  onKindChange,
  query: controlledQuery,
  onQueryChange,
  hasMore = false,
  loadingMore = false,
  searching = false,
  onLoadMore,
  onExportCsv,
}: {
  rows: RecentEvent[]
  timezone: string
  footerStatus?: ReactNode
  kind?: string
  onKindChange?: (next: string) => void
  query?: string
  onQueryChange?: (next: string) => void
  hasMore?: boolean
  loadingMore?: boolean
  searching?: boolean
  onLoadMore?: () => void
  onExportCsv?: () => void
}) {
  const {t, locale} = useT()
  const [innerQuery, setInnerQuery] = useState("")
  const [innerKind, setInnerKind] = useState("all")
  const [page, setPage] = useState(0)
  const [order, setOrder] = useState<ActivityOrder>("desc")
  const kind = controlledKind ?? innerKind
  const query = controlledQuery ?? innerQuery
  const setKind = (next: string) => {
    if (onKindChange) onKindChange(next)
    else setInnerKind(next)
    setPage(0)
  }
  const setQuery = (next: string) => {
    if (onQueryChange) onQueryChange(next)
    else setInnerQuery(next)
    setPage(0)
  }
  const serverFiltered = Boolean(onKindChange || onQueryChange)
  const types = [{id:"all",label:"全部记录"}, {id:"pageview",label:"页面浏览"}, {id:"custom",label:"自定义事件"}]
  const matchesKind = (row: RecentEvent, value: string) => value === "all" || (value === "custom" ? row.name !== "pageview" : row.name === value)
  const eventLabel = (name: string) => reportValueLabel("event", name, locale)
  const deviceLabel = (name: string) => name ? reportValueLabel("device", name, locale) : ""
  const filtered = useMemo(()=>{
    if (serverFiltered) return rows
    return rows.filter(row=>matchesKind(row,kind) && [row.name,eventLabel(row.name),isBuiltInEvent(row.name) ? "" : t("自定义事件"),row.pathname,row.source,isDirectSource(row.source) ? t("直接访问") : "",row.channel || "",row.channel ? reportValueLabel("channel", row.channel, locale) : "",countryName(row.country,locale),row.region || "",row.region ? reportValueLabel("region", row.region, locale, undefined, row.country) : "",row.city || "",row.cityLabel || "",row.city ? reportValueLabel("city", row.city, locale, row.cityLabel, row.country) : "",row.utmSource || "",row.utmMedium || "",row.utmCampaign || "",row.browser,row.os,row.device,deviceLabel(row.device),row.screen || ""].join(" ").toLowerCase().includes(query.trim().toLowerCase()))
  },[rows,kind,query,locale,t,serverFiltered])
  const lastPage = Math.max(0, Math.ceil(filtered.length/20)-1)
  const currentPage = Math.min(page,lastPage)
  const ordered = useMemo(()=>orderActivityRows(filtered,order),[filtered,order])
  const visible = ordered.slice(currentPage*20,(currentPage+1)*20)
  const dateFormat = new Intl.DateTimeFormat(intlLocale(locale), {timeZone:timezone,month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",second:"2-digit",hourCycle:"h23"})
  return <Surface className="activity-log-panel">
    <div className="activity-log-tools">
      <div className="activity-type-tabs" role="group" aria-label={t("事件类型")}>
        {types.map(type=><button className="squircle" key={type.id} type="button" aria-pressed={kind===type.id} onClick={()=>setKind(type.id)}><span className="activity-type-label">{t(type.label)}</span>{!serverFiltered || kind===type.id ? <span className="squircle activity-type-count">{rows.filter(row=>matchesKind(row,type.id)).length}{serverFiltered && hasMore && kind===type.id ? "+" : ""}</span> : null}</button>)}
      </div>
      <label className="activity-search"><UIIcon name="search" /><span className="sr-only">{t("搜索活动记录")}</span><input type="search" className="squircle input" placeholder={t("搜索页面、来源、国家或设备")} value={query} onChange={event=>setQuery(event.target.value)} /></label>
    </div>
    <div className="activity-log-caption">
      <span>{searching ? t("加载中…") : hasMore ? t("已加载 {0} 条，仍有更早记录", {0: filtered.length}) : t("匹配 {0} 条记录",{0:filtered.length})}</span>
      <TooltipGroup className="flex items-center gap-2">
        {onExportCsv ? <ActionButton icon="download" aria-label={t("导出原始 CSV")} data-tooltip={t("导出原始 CSV")} onClick={onExportCsv} /> : null}
        <ActionButton
          icon={order === "desc" ? "sort-desc" : "sort-asc"}
          aria-label={t(order === "desc" ? "从新到旧" : "从旧到新")}
          data-tooltip={t(order === "desc" ? "从新到旧" : "从旧到新")}
          onClick={() => { setOrder(order === "desc" ? "asc" : "desc"); setPage(0) }}
        />
      </TooltipGroup>
    </div>
    <div className="activity-columns" aria-hidden="true"><span>{t("时间")}</span><span>{t("事件与页面")}</span><span>{t("国家/地区")}</span><span>{t("来源与设备")}</span></div>
    {visible.length ? <ol className="activity-records">{visible.map((row,index)=>{
      const date=activityTimestamp(row.time)
      const time=Number.isNaN(date.getTime()) ? row.time : dateFormat.format(date)
      const label=eventLabel(row.name)
      const country=countryName(row.country,locale)
      const region=row.region ? reportValueLabel("region", row.region, locale, undefined, row.country) : ""
      const city=row.city ? reportValueLabel("city", row.city, locale, row.cityLabel, row.country) : ""
      const subLocation=city || region
      const locationLabel=subLocation && subLocation !== country ? `${country} · ${subLocation}` : country
      const locationTitle=[country, region, city].filter((part, i, arr) => part && arr.indexOf(part) === i).join(" · ")
      const utmParts=[
        row.utmSource ? `utm_source=${row.utmSource}` : "",
        row.utmMedium ? `utm_medium=${row.utmMedium}` : "",
        row.utmCampaign ? `utm_campaign=${row.utmCampaign}` : "",
      ].filter(Boolean)
      const utmLabel=row.utmCampaign || row.utmMedium || row.utmSource || ""
      const deviceSummary=[row.browser,row.os,deviceLabel(row.device),row.screen].filter(Boolean).join(" · ") || t("未知设备")
      const pathname=row.pathname || "/"
      return <li key={`${row.id ?? index}-${row.time}-${row.name}-${row.pathname}`}><div className="activity-record">
        <time className="activity-time" dateTime={Number.isNaN(date.getTime()) ? undefined : date.toISOString()}>{time}</time>
        <div className="activity-event"><span className="squircle activity-event-icon"><UIIcon name={EVENT_ICONS[row.name] || "code"}/></span><div><strong title={label}>{label}</strong><span title={pathname}>{pathname}</span></div></div>
        <span className="activity-country" title={locationTitle}>{row.country ? <CountryFlag code={row.country}/> : <UIIcon name="globe"/>}<span>{locationLabel}</span></span>
        <div className="activity-device">
          <div className="activity-source">
            <strong><ReportValue kind="source" name={row.source} interactive={false}/></strong>
            {utmParts.length ? <span className="squircle activity-utm-pill" title={utmParts.join(" · ")}>{utmLabel}</span> : null}
          </div>
          <span className="activity-device-meta" title={deviceSummary}>{deviceSummary}</span>
        </div>
      </div></li>
    })}</ol> : <div className="activity-empty"><UIIcon name="activity"/><strong>{t(rows.length || query || kind !== "all" ? "没有匹配的活动记录" : "所选时间范围内没有活动")}</strong><p>{t(rows.length || query || kind !== "all" ? "尝试调整关键词或事件类型。" : "网站收到访问或自定义事件后，将在这里显示。")}</p>{query || kind !== "all" ? <ActionButton onClick={()=>{setQuery("");setKind("all")}}>{t("清除筛选")}</ActionButton> : null}</div>}
    <footer className="activity-pagination"><div className="activity-pagination-meta">{footerStatus}</div><div>{hasMore && onLoadMore ? <ActionButton className="btn-sm" loading={loadingMore} disabled={loadingMore || searching} onClick={onLoadMore}>{t("加载更早记录")}</ActionButton> : null}<ActionButton className="btn-sm" disabled={currentPage===0} onClick={()=>setPage(currentPage-1)}>{t("上一页")}</ActionButton><span>{currentPage+1} / {lastPage+1}</span><ActionButton className="btn-sm" disabled={currentPage>=lastPage} onClick={()=>setPage(currentPage+1)}>{t("下一页")}</ActionButton></div></footer>
  </Surface>
}
