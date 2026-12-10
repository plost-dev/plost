import { useEffect, useState } from "react"
import { reportValueLabel } from "~/lib/report-values"
import { ReportDialog } from "./ReportDialog"
import { recentVisitorsFn } from "~/lib/actions"
import { countryName } from "~/lib/countries"
import { formatDuration } from "~/lib/format"
import { isDirectSource } from "~/lib/source-icons"
import { useT, intlLocale } from "~/lib/i18n"
import { ActionButton } from "./ActionButton"
import { CountryFlag } from "./icons"
import { UIIcon } from "./UIIcon"
import { ReportValue } from "./ReportValue"
import { HelpHint } from "./HelpHint"

type Result = Awaited<ReturnType<typeof recentVisitorsFn>>
type VisitorWindow = "30m" | "24h" | "7d" | "30d"

export function RecentVisitors({domain,onClose}:{domain:string;onClose:()=>void}) {
  const {t,locale}=useT()
  const [data,setData]=useState<Result|null>(null)
  const [error,setError]=useState(false)
  const [busy,setBusy]=useState(true)
  const [refresh,setRefresh]=useState(0)
  const [windowSpan,setWindowSpan]=useState<VisitorWindow>("30m")
  const [onlyActive,setOnlyActive]=useState(false)
  useEffect(()=>{
    let disposed=false, pending=false
    async function load(){
      if(pending)return
      pending=true;setBusy(true)
      try {const result=await recentVisitorsFn({data:{domain,window:windowSpan}}); if(!disposed){setData(result);setError(false)}}
      catch {if(!disposed)setError(true)}
      finally {pending=false;if(!disposed)setBusy(false)}
    }
    void load()
    const timer=setInterval(()=>{if(document.visibilityState==="visible")void load()},30000)
    return()=>{disposed=true;clearInterval(timer)}
  },[domain,windowSpan,refresh])
  const format=(value:string)=>new Intl.DateTimeFormat(intlLocale(locale),{timeZone:data?.timezone || "UTC",hour:"2-digit",minute:"2-digit",second:"2-digit",hourCycle:"h23"}).format(new Date(value))
  const rows=data?.rows.filter(row=>!onlyActive || row.active) || []
  return <ReportDialog className="recent-visitors-dialog" labelledBy="recent-visitors-title" onClose={onClose}>
    <header><div className="flex min-w-0 items-center gap-2"><h2 id="recent-visitors-title">{t("最近访客")}</h2><HelpHint><p>{t("近 5 分钟有事件上报视为活跃，不代表持续连接在线。")}</p><p>{t("全站最近访客，不受统计页日期和筛选影响；每 30 秒刷新。")}</p><p>{t("匿名标识用于区分访客，不包含姓名或原始 IP。")}</p></HelpHint></div><ActionButton className="ui-icon-button" aria-label={t("关闭")} onClick={onClose}><UIIcon name="close"/></ActionButton></header>
    <div className="recent-visitors-controls">
      <div className="squircle segmented-control" role="group" aria-label={t("访客范围")}>
        <button type="button" className="squircle" aria-pressed={windowSpan==="30m"&&!onlyActive} onClick={()=>{setWindowSpan("30m");setOnlyActive(false)}}>{t("近 30 分钟")} <strong>{windowSpan==="30m"?(data?.total??"—"):""}</strong></button>
        <button type="button" className="squircle" aria-pressed={onlyActive} onClick={()=>{setWindowSpan("30m");setOnlyActive(true)}}>{t("当前活跃")} <strong>{data?.online??"—"}</strong></button>
        <button type="button" className="squircle" aria-pressed={windowSpan==="24h"&&!onlyActive} onClick={()=>{setWindowSpan("24h");setOnlyActive(false)}}>{t("近 24 小时")}</button>
        <button type="button" className="squircle" aria-pressed={windowSpan==="7d"&&!onlyActive} onClick={()=>{setWindowSpan("7d");setOnlyActive(false)}}>{t("近 7 天")}</button>
        <button type="button" className="squircle" aria-pressed={windowSpan==="30d"&&!onlyActive} onClick={()=>{setWindowSpan("30d");setOnlyActive(false)}}>{t("近 30 天")}</button>
      </div>
      <ActionButton disabled={busy} onClick={()=>setRefresh(n=>n+1)}>{t(busy ? "刷新中…" : "刷新")}</ActionButton>
    </div>
    {data && data.rows.length > 0 ? (
      <div className="recent-visitors-summary">
        <div><strong>{data.returnRate}%</strong><span>{t("回访率")}</span></div>
        <div><strong>{data.returningCount}</strong><span>{t("老访客")}</span></div>
        <div><strong>{data.newCount}</strong><span>{t("新访客")}</span></div>
        <div><strong>{data.online}</strong><span>{t("当前在线")}</span></div>
        <div><strong>{data.avgScroll >= 0 ? `${Math.round(data.avgScroll)}%` : "—"}</strong><span>{t("平均滚动")}</span></div>
      </div>
    ) : null}
    {error ? <p role="alert" className="squircle settings-feedback is-error">{t("刷新失败，请重试")}</p> : null}
    <div className="recent-visitors-list">
      {!rows.length ? <div className="activity-empty"><UIIcon name="user"/><strong>{t(busy && !data ? "加载中…" : error && !data ? "暂时无法读取访客" : "这个时间范围内没有访客")}</strong></div> : rows.map(row=>{
        const scrollPct = row.maxScroll != null && row.maxScroll >= 0 ? row.maxScroll : null
        return <details key={row.id} className="recent-visitor"><summary><span className={`recent-visitor-dot ${row.active ? "is-active" : ""}`}/><div><div className="flex flex-wrap items-center gap-1.5"><strong>{t("匿名访客")} · {row.id.slice(-8)}</strong><span className={`visitor-type-pill ${row.returning ? "is-returning" : ""}`}>{t(row.returning ? "回访" : "新访客")}</span>{row.likelyBot ? <span className="visitor-bot-pill">{t("疑似爬虫")}</span> : null}</div><span>{row.pathname || "/"} · {row.visits || 1} {t("次访问")} · {row.daysVisited || 1} {t("天")}{scrollPct !== null ? ` · ${t("滚动")} ${scrollPct}%` : ""}</span></div><div className="recent-visitor-device"><strong>{(row.device ? reportValueLabel("device", row.device, locale) : t("未知设备"))}</strong><span>{row.browser} · {row.os}</span></div><time dateTime={row.lastSeen}>{format(row.lastSeen)}</time></summary><dl className="activity-record-details">
      {[[t("状态"),t(row.active ? "近 5 分钟活跃" : "近 30 分钟访问过")],[t("浏览器"),row.browser],[t("操作系统"),row.os],[t("设备"),row.device ? reportValueLabel("device", row.device, locale) : ""],[t("屏幕分辨率"),row.screen],[t("语言"),row.language],[t("来源"),isDirectSource(row.source) ? t("直接访问") : row.source],[t("访问次数"),String(row.visits || 1)],[t("来访天数"),String(row.daysVisited || 1)],[t("停留时长"),formatDuration(row.durationSec || 0)],[t("滚动深度"),scrollPct !== null ? `${scrollPct}%` : "—"],[t("首次出现（本时间段）"),format(row.firstSeen)],[t("最后活动"),format(row.lastSeen)],[t("页面浏览"),String(row.pageviews)],[t("事件数"),String(row.events)]].map(([label,value])=>{const kind=label===t("语言") ? "language" : label===t("浏览器") ? "browser" : label===t("操作系统") ? "os" : label===t("来源") ? "source" : undefined; return <div key={label}><dt>{label}</dt><dd>{kind ? <ReportValue kind={kind} name={kind==="source" ? row.source : value} wrap/> : value || "—"}</dd></div>})}
      <div><dt>{t("国家/地区")}</dt><dd>{row.country ? <CountryFlag code={row.country}/> : null} {countryName(row.country,locale)}</dd></div>
      <div className="recent-visitor-pages"><dt>{t("访问页面（最多 20 个，不按访问顺序）")}</dt><dd>{row.pages.map(page=><span key={page}>{page || "/"}</span>)}</dd></div>
    </dl></details>})}
    </div>
    <footer><span>{data && data.total>200 ? t("仅显示最近 200 位访客。") : ""}</span><span>{data ? `${t("更新于")} ${format(data.fetchedAt)} · ${data.timezone}` : ""}</span></footer>
  </ReportDialog>
}
