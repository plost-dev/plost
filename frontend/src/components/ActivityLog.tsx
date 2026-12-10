import { useMemo, useState, type ReactNode } from "react"
import { useT, intlLocale } from "~/lib/i18n"
import { CountryFlag } from "./icons"
import { UIIcon } from "./UIIcon"
import { ReportValue } from "./ReportValue"
import { Surface } from "./Surface"
import { ActionButton } from "./ActionButton"
import { countryName } from "~/lib/countries"
import { isDirectSource } from "~/lib/source-icons"
import { isBuiltInEvent, reportValueLabel } from "~/lib/report-values"
import type { RecentEvent } from "~/lib/ch"
import { activityTimestamp, orderActivityRows, type ActivityOrder } from "~/lib/activity-order"

const EVENT_ICONS: Record<string, string> = { pageview: "eye", session: "user", "Outbound Link: Click": "external", "File Download": "download", "Button Click": "direct", "Form Submit": "check", "Scroll Depth": "arrow-down", "404": "warn" }

export function ActivityLog({rows, timezone, footerStatus}: {rows: RecentEvent[]; timezone: string; footerStatus?: ReactNode}) {
  const {t, locale} = useT()
  const [query, setQuery] = useState("")
  const [kind, setKind] = useState("all")
  const [page, setPage] = useState(0)
  const [order, setOrder] = useState<ActivityOrder>("desc")
  const types = [{id:"all",label:"全部记录"}, {id:"pageview",label:"页面浏览"}, {id:"custom",label:"自定义事件"}]
  const matchesKind = (row: RecentEvent, value: string) => value === "all" || (value === "custom" ? row.name !== "pageview" : row.name === value)
  const eventLabel = (name: string) => reportValueLabel("event", name, locale)
  const deviceLabel = (name: string) => name ? reportValueLabel("device", name, locale) : ""
  const filtered = useMemo(()=>rows.filter(row=>matchesKind(row,kind) && [row.name,eventLabel(row.name),isBuiltInEvent(row.name) ? "" : t("自定义事件"),row.pathname,row.source,isDirectSource(row.source) ? t("直接访问") : "",row.channel || "",row.channel ? reportValueLabel("channel", row.channel, locale) : "",countryName(row.country,locale),row.region || "",row.region ? reportValueLabel("region", row.region, locale, undefined, row.country) : "",row.city || "",row.cityLabel || "",row.city ? reportValueLabel("city", row.city, locale, row.cityLabel, row.country) : "",row.utmSource || "",row.utmMedium || "",row.utmCampaign || "",row.browser,row.os,row.device,deviceLabel(row.device),row.screen || ""].join(" ").toLowerCase().includes(query.trim().toLowerCase())),[rows,kind,query,locale,t])
  const lastPage = Math.max(0, Math.ceil(filtered.length/20)-1)
  const currentPage = Math.min(page,lastPage)
  const ordered = useMemo(()=>orderActivityRows(filtered,order),[filtered,order])
  const visible = ordered.slice(currentPage*20,(currentPage+1)*20)
  const dateFormat = new Intl.DateTimeFormat(intlLocale(locale), {timeZone:timezone,month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",second:"2-digit",hourCycle:"h23"})
  return <Surface className="activity-log-panel">
    <div className="activity-log-tools">
      <div className="activity-type-tabs" role="group" aria-label={t("事件类型")}>
        {types.map(type=><button className="squircle" key={type.id} type="button" aria-pressed={kind===type.id} onClick={()=>{setKind(type.id);setPage(0)}}><span className="activity-type-label">{t(type.label)}</span><span className="squircle activity-type-count">{rows.filter(row=>matchesKind(row,type.id)).length}</span></button>)}
      </div>
      <label className="activity-search"><UIIcon name="search" /><span className="sr-only">{t("搜索活动记录")}</span><input type="search" className="squircle input" placeholder={t("搜索页面、来源、国家或设备")} value={query} onChange={event=>{setQuery(event.target.value);setPage(0)}} /></label>
    </div>
    <div className="activity-log-caption"><span>{t("匹配 {0} 条记录",{0:filtered.length})}</span><ActionButton className="btn-sm activity-order" onClick={()=>{setOrder(order === "desc" ? "asc" : "desc");setPage(0)}}>{t(order === "desc" ? "从新到旧" : "从旧到新")}</ActionButton></div>
    <div className="activity-columns" aria-hidden="true"><span>{t("时间")}</span><span>{t("事件与页面")}</span><span>{t("国家/地区")}</span><span>{t("来源与设备")}</span></div>
    {visible.length ? <ol className="activity-records">{visible.map((row,index)=>{
      const date=activityTimestamp(row.time)
      const time=Number.isNaN(date.getTime()) ? row.time : dateFormat.format(date)
      const label=eventLabel(row.name)
      const custom=!isBuiltInEvent(row.name)
      return <li key={`${row.time}-${row.name}-${row.pathname}-${index}`}><details className="activity-record">
        <summary>
          <time className="activity-time" dateTime={Number.isNaN(date.getTime()) ? undefined : date.toISOString()}>{time}</time>
          <div className="activity-event"><span className="squircle activity-event-icon"><UIIcon name={EVENT_ICONS[row.name] || "code"}/></span><div><strong>{label}</strong><span title={row.pathname}>{row.pathname || "/"}</span></div></div>
          <span className="activity-country">{row.country ? <CountryFlag code={row.country}/> : <UIIcon name="globe"/>}<span>{countryName(row.country,locale)}</span></span>
          <div className="activity-device"><strong><ReportValue kind="source" name={row.source}/></strong><span>{[row.browser,row.os,deviceLabel(row.device)].filter(Boolean).join(" · ") || t("未知设备")}</span></div>
        </summary>
        <dl className="activity-detail-facts">
          <div className="squircle is-wide"><dt>{t("页面路径")}</dt><dd><code>{row.pathname || "/"}</code></dd></div>
          <div className="squircle"><dt>{t("来源")}</dt><dd><ReportValue kind="source" name={row.source} wrap interactive={false}/></dd></div>
          <div className="squircle"><dt>{t("时间")}</dt><dd>{time}</dd></div>
          {row.channel ? <div className="squircle"><dt>{t("渠道")}</dt><dd><ReportValue kind="channel" name={row.channel} wrap interactive={false}/></dd></div> : null}
          {([["国家/地区","country",row.country],["浏览器","browser",row.browser],["操作系统","os",row.os],["设备","device",row.device]] as const).map(([name,kind,value])=><div key={kind} className="squircle">
            <dt>{t(name)}</dt>
            <dd>{value ? <ReportValue kind={kind} name={value} wrap interactive={false}/> : <span className="activity-detail-unknown">{t("未知")}</span>}</dd>
          </div>)}
          {row.region ? <div className="squircle"><dt>{t("地区")}</dt><dd><ReportValue kind="region" name={row.region} code={row.country} wrap interactive={false}/></dd></div> : null}
          {row.city ? <div className="squircle"><dt>{t("城市")}</dt><dd><ReportValue kind="city" name={row.city} label={row.cityLabel} code={row.country} wrap interactive={false}/></dd></div> : null}
          {row.screen ? <div className="squircle"><dt>{t("屏幕分辨率")}</dt><dd><code>{row.screen}</code></dd></div> : null}
          {row.utmSource ? <div className="squircle"><dt>{t("UTM 来源")}</dt><dd><code>{row.utmSource}</code></dd></div> : null}
          {row.utmMedium ? <div className="squircle"><dt>{t("UTM 媒介")}</dt><dd><code>{row.utmMedium}</code></dd></div> : null}
          {row.utmCampaign ? <div className="squircle"><dt>{t("UTM 活动")}</dt><dd><code>{row.utmCampaign}</code></dd></div> : null}
          {custom ? <div className="squircle is-wide"><dt>{t("事件类型")}</dt><dd>{t("自定义事件")} · <code>{row.name}</code></dd></div> : null}
        </dl>
      </details></li>
    })}</ol> : <div className="activity-empty"><UIIcon name="activity"/><strong>{t(rows.length ? "没有匹配的活动记录" : "所选时间范围内没有活动")}</strong><p>{t(rows.length ? "尝试调整关键词或事件类型。" : "网站收到访问或自定义事件后，将在这里显示。")}</p>{query || kind !== "all" ? <ActionButton onClick={()=>{setQuery("");setKind("all");setPage(0)}}>{t("清除筛选")}</ActionButton> : null}</div>}
    <footer className="activity-pagination"><div className="activity-pagination-meta">{footerStatus}</div><div><ActionButton className="btn-sm" disabled={currentPage===0} onClick={()=>setPage(currentPage-1)}>{t("上一页")}</ActionButton><span>{currentPage+1} / {lastPage+1}</span><ActionButton className="btn-sm" disabled={currentPage>=lastPage} onClick={()=>setPage(currentPage+1)}>{t("下一页")}</ActionButton></div></footer>
  </Surface>
}
