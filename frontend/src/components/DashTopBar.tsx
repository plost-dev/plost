import { DropdownPanel, DropdownChevron, useOutsidePress } from "~/components/DropdownPanel"
import { isCalendarDate, isDateRange } from "~/lib/date-time"
import { Link } from "@tanstack/react-router"
import { UIIcon } from "~/components/UIIcon"
import { useT } from "~/lib/i18n"
import { useEffect, useState, type ReactNode } from "react"
import { SiteSwitcher } from "~/components/SiteSwitcher"
import { ReportFilter } from "./ReportFilter"
import { ActionButton, ActionLink } from "./ActionButton"
import { rawEventsCsvUrl } from "~/lib/actions"
import type { SiteCheckReport } from "~/lib/site-checks"
import { CHART_TYPES, CHART_TYPE_LABEL, type ChartType } from "~/lib/chart-type-preference"
import { TRAFFIC_METRICS, type TrafficMetric } from "~/lib/traffic-metrics"
import { INTERVAL_LABEL, PERIOD_LABEL, availableIntervals, intervalStorageKey, periodLabel, type DashSearch, type Interval, type Period } from "~/lib/range"

const GROUPS: Period[][] = [
  ["today", "yesterday", "realtime"],
  ["24h", "7d", "28d", "91d"],
  ["month", "last_month"],
  ["year", "12mo"],
  ["all", "custom"],
]

const HINT: Partial<Record<Period, string>> = {
  today: "D",
  yesterday: "E",
  realtime: "R",
  "24h": "H",
  "7d": "W",
  "28d": "F",
  "91d": "N",
  month: "M",
  last_month: "P",
  year: "Y",
  "12mo": "L",
  all: "A",
  custom: "C",
}

const FILTERS: Array<{ key: keyof DashSearch, label: string }> = [
  { key: "page", label: "页面" },
  { key: "hostname", label: "主机名" },
  { key: "title", label: "标题" },
  { key: "source", label: "来源" },
  { key: "channel", label: "渠道" },
  { key: "utm_source", label: "UTM 来源" },
  { key: "utm_medium", label: "UTM 媒介" },
  { key: "utm_campaign", label: "UTM 活动" },
  { key: "country", label: "国家/地区" },
  { key: "region", label: "地区" },
  { key: "city", label: "城市" },
  { key: "language", label: "语言" },
  { key: "device", label: "设备" },
  { key: "screen", label: "屏幕" },
  { key: "browser", label: "浏览器" },
  { key: "os", label: "操作系统" },
]

export function DashTopBar({
  domain,
  filters,
  search,
  onPeriod,
  readonly,
  canManage = !readonly,
  onExport,
  exporting,
  onFilterOption,
  filterStatus,
  chartType = "line",
  onChartType,
  hiddenSeries = [],
  onToggleSeries,
  filterOptions = {},
  health = null,
}: {
  domain: string
  filters?: ReactNode
  search: DashSearch
  onPeriod: (next: Partial<DashSearch>) => void
  readonly?: boolean
  canManage?: boolean
  filterOptions?: Partial<Record<keyof DashSearch, Array<{name:string;label?:string;code?:string}>>>
  exporting?: boolean
  onFilterOption?: (key:keyof DashSearch|null) => void
  filterStatus?: ReactNode
  onExport?: () => void
  chartType?: ChartType
  onChartType?: (next: ChartType) => void
  hiddenSeries?: ReadonlyArray<TrafficMetric>
  onToggleSeries?: (key: TrafficMetric) => void
  health?: SiteCheckReport | null
}) {
  const { t } = useT()
  const [open, setOpen] = useState<"filter" | "period" | "more" | null>(null)
  const [custom, setCustom] = useState(false)
  const [customFrom, setCustomFrom] = useState("")
  const [customTo, setCustomTo] = useState("")
  useEffect(() => {
    if(custom) {setCustomFrom(isCalendarDate(search.from) ? search.from : "");setCustomTo(isCalendarDate(search.to) ? search.to : "")}
  }, [custom])
  const [filterKey, setFilterKey] = useState<keyof DashSearch>("source")
  useEffect(() => { onFilterOption?.(open === "filter" ? filterKey : null) }, [open,filterKey,onFilterOption])
  const closeMenu = () => {
    setOpen(null)
    setCustom(false)
  }
  const box = useOutsidePress(open !== null, closeMenu)

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.isComposing || e.keyCode === 229 || document.querySelector('dialog[open], [aria-modal="true"]')) return
      if (e.key === "Escape") return
      const tag = (e.target as HTMLElement)?.tagName
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || (e.target as HTMLElement)?.isContentEditable) return
      if (e.metaKey || e.ctrlKey || e.altKey) return
      if (e.key.toLowerCase() === "i" && search.period !== "realtime") {
        const options = availableIntervals(search.period, { from: search.from, to: search.to })
        if (options.length > 1) {
          e.preventDefault()
          const idx = options.indexOf(search.interval)
          const next = options[(idx >= 0 ? idx + 1 : 1) % options.length]
          localStorage.setItem(intervalStorageKey(domain, search.period), next)
          onPeriod({ interval: next })
        }
        return
      }
      const hit = (Object.entries(HINT) as Array<[Period, string]>).find(([, k]) => k === e.key.toUpperCase())
      if (!hit) return
      e.preventDefault()
      if (hit[0] === "custom") {
        setOpen("period")
        setCustom(true)
        return
      }
      onPeriod({ period: hit[0] })
      setOpen(null)
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [onPeriod, search.period, search.interval, search.from, search.to, domain])

  const label = periodLabel(search.period, { from: search.from, to: search.to })
  const latest = health?.latest
  const fresh = !!latest && Date.parse(health!.now) - Date.parse(latest.checkedAt) <= 10 * 60_000
  const healthState = !health?.enabled || !fresh ? "unknown" : latest?.ok ? "good" : "bad"
  const httpLabel = !health?.enabled ? t("已暂停") : fresh ? (health?.content && latest?.status === 200 ? t(latest.ok ? "页面正常" : "页面异常") : `HTTP ${latest?.status ?? "—"}`) : t("等待检查")

  return (
    <div className="squircle dash-toolbar col-span-full flex w-full min-w-0 flex-wrap items-center gap-x-1 gap-y-2 md:gap-x-2.5">
      <div className="dash-identity">
        <SiteSwitcher domain={domain} readonly={readonly} />
        {filters}
        {!readonly && health?.enabled ? <span className="squircle dashboard-health-inline" title={latest?.error ? `${t("网站可用性")}: ${t(latest.error)}` : t("网站可用性")}>
          <span className={`health-inline-state is-${healthState}`}><i/>{httpLabel}</span>
        </span> : null}
      </div>
      <div className="dash-actions relative ms-auto flex shrink-0 items-center gap-x-1 md:gap-x-2.5" ref={box}>
        {!readonly ? <ActionLink to="/dashboard">{t("返回站点")}</ActionLink> : null}
        {!readonly && canManage ? <ActionLink to="/sites/$domain/settings" params={{domain}}>{t("站点设置")}</ActionLink> : null}
        {!readonly ? <Link to="/sites/$domain/activity" params={{domain}} search={{window:"24h"}} className="squircle activity-entry">{t("活动日志")}</Link> : null}
        <div>
          <button
            type="button"
            className="squircle control-trigger flex items-center gap-x-1.5 rounded-md px-2.5 text-sm font-medium text-gray-700 hover:bg-gray-150/80"
            aria-expanded={open === "filter"}
            onClick={() => setOpen(open === "filter" ? null : "filter")}
          >
            
            <span>{t("筛选")}</span>
            <DropdownChevron open={open === "filter"} />
          </button>
          <DropdownPanel open={open === "filter"} onClose={closeMenu} className="absolute top-full end-0 z-20 mt-2 w-72 origin-top-right" surfaceClassName="squircle dashboard-popover">
              <div className="grid grid-cols-2 gap-0.5 p-1">
                {FILTERS.map((f) => (
                  <button
                    key={f.key}
                    type="button"
                    aria-pressed={filterKey === f.key}
                    data-selected={filterKey === f.key}
                    className="squircle control-menu-item rounded-md px-3 py-2 text-start text-sm hover:bg-gray-100"
                    onClick={() => setFilterKey(f.key)}
                  >
                    {t(f.label)}
                  </button>
                ))}
              </div>
              <p className="px-3 pt-1 text-xs text-gray-500">{t("精确匹配；可选择已有值或输入完整值。")}</p>
              {filterStatus}
              <ReportFilter key={`${filterKey}:${String(search[filterKey] || "")}:${open === "filter"}`} kind={filterKey} options={filterOptions[filterKey] || []} initialValue={String(search[filterKey] || "")} onApply={name=>{onPeriod({[filterKey]:name});setOpen(null)}}/>
            </DropdownPanel>
        </div>

        <div className="relative">
          <button
            type="button"
            className="squircle control-trigger flex items-center gap-x-1.5 rounded-md px-2.5 text-sm font-medium text-gray-700 hover:bg-gray-150/80"
            aria-expanded={open === "period"}
            onClick={() => { setOpen(open === "period" ? null : "period"); setCustom(false) }}
          >
            
            <span className="truncate">{t(label || "")}</span>
            <DropdownChevron open={open === "period"} />
          </button>
          <DropdownPanel open={open === "period"} onClose={closeMenu} className="absolute top-full end-0 z-20 mt-2 w-56 origin-top-right" surfaceClassName="squircle dashboard-popover">
              {custom ? (
                <form className="space-y-2 p-2" onSubmit={event=>{event.preventDefault();if(!isDateRange(customFrom,customTo))return;onPeriod({period:"custom",from:customFrom,to:customTo});setOpen(null);setCustom(false)}}>
                  <label className="block text-xs">{t("开始日期")}<input required aria-label={t("开始日期")} className="squircle input mt-1" type="date" value={customFrom} onInput={e=>setCustomFrom(e.currentTarget.value)} onChange={e=>setCustomFrom(e.target.value)} /></label>
                  <label className="block text-xs">{t("结束日期")}<input required aria-label={t("结束日期")} className="squircle input mt-1" type="date" min={customFrom || undefined} value={customTo} onInput={e=>setCustomTo(e.currentTarget.value)} onChange={e=>setCustomTo(e.target.value)} /></label>
                  {customFrom && customTo && customFrom>customTo ? <p role="alert" className="text-xs text-red-600">{t("结束日期不能早于开始日期")}</p> : null}
                  <ActionButton type="submit" className="btn btn-primary w-full" disabled={!isDateRange(customFrom,customTo)}>{t("应用日期")}</ActionButton>
                </form>
              ) : GROUPS.map((group, i) => (
                <div key={i}>
                  {i > 0 ? <div className="my-1 h-px bg-gray-200" /> : null}
                  {group.map((id) => (
                    <button
                      key={id}
                      type="button"
                      aria-pressed={search.period === id}
                      data-selected={search.period === id}
                      className="squircle control-menu-item flex w-full items-center justify-between rounded-md px-4 py-2.5 text-start text-sm leading-tight hover:bg-gray-100 hover:text-gray-900"
                      onClick={() => {
                        if (id === "custom") { setCustom(true); return }
                        onPeriod({ period: id })
                        setOpen(null)
                      }}
                    >
                      {t(PERIOD_LABEL[id])}
                      {HINT[id] ? <kbd className="text-xs font-normal text-gray-400">{HINT[id]}</kbd> : null}
                    </button>
                  ))}
                </div>
              ))}
            </DropdownPanel>
        </div>

        {search.period === "realtime" ? null : (
          <div className="relative">
            <button
              type="button"
              className="squircle ui-icon-button flex items-center justify-center rounded-md text-gray-700 hover:bg-gray-150/80"
              aria-label={t("更多选项")}
              aria-expanded={open === "more"}
              onClick={() => setOpen(open === "more" ? null : "more")}
            >
              <UIIcon name="ellipsis-vertical" className="size-5" />
            </button>
            <DropdownPanel open={open === "more"} onClose={closeMenu} className="absolute top-full end-0 z-20 mt-2 w-72" surfaceClassName="squircle dashboard-popover">
                {(() => {
                  const options = availableIntervals(search.period, { from: search.from, to: search.to })
                  if (options.length <= 1) return null
                  return (
                    <div className="flex w-full items-center justify-between gap-x-2 py-1 pe-2 ps-4">
                      <span className="shrink-0 text-sm font-medium text-gray-700">{t("图表间隔")}</span>
                      <div className="squircle segmented-control flex rounded-md bg-gray-100">
                        {options.map((id) => (
                          <button
                            key={id}
                            type="button"
                            aria-pressed={search.interval === id}
                            className="squircle rounded px-2 py-1 text-xs font-medium text-gray-600 hover:text-gray-900"
                            onClick={() => {
                              localStorage.setItem(intervalStorageKey(domain, search.period), id)
                              onPeriod({ interval: id })
                            }}
                          >
                            {t(INTERVAL_LABEL[id as Interval])}
                          </button>
                        ))}
                      </div>
                    </div>
                  )
                })()}

                {onChartType ? (
                  <div className="flex w-full items-center justify-between gap-x-2 py-1 pe-2 ps-4">
                    <span className="shrink-0 text-sm font-medium text-gray-700">{t("图表类型")}</span>
                    <div className="squircle segmented-control flex rounded-md bg-gray-100">
                      {CHART_TYPES.map((id) => (
                        <button
                          key={id}
                          type="button"
                          aria-pressed={chartType === id}
                          className="squircle rounded px-2 py-1 text-xs font-medium text-gray-600 hover:text-gray-900"
                          onClick={() => onChartType(id)}
                        >
                          {t(CHART_TYPE_LABEL[id])}
                        </button>
                      ))}
                    </div>
                  </div>
                ) : null}

                {onToggleSeries ? (
                  <div className="flex w-full items-center justify-between gap-x-2 py-1 pe-2 ps-4">
                    <span className="shrink-0 text-sm font-medium text-gray-700">{t("显示数据")}</span>
                    <div className="squircle segmented-control series-toggle flex rounded-md bg-gray-100">
                      {TRAFFIC_METRICS.map(({ key, label }) => {
                        const on = !hiddenSeries.includes(key)
                        return (
                          <button
                            key={key}
                            type="button"
                            aria-pressed={on}
                            // One series always stays on, otherwise the chart would be empty.
                            disabled={on && hiddenSeries.length >= TRAFFIC_METRICS.length - 1}
                            className="squircle rounded px-2 py-1 text-xs font-medium text-gray-600 hover:text-gray-900 disabled:cursor-default"
                            onClick={() => onToggleSeries(key)}
                          >
                            {t(label)}
                          </button>
                        )
                      })}
                    </div>
                  </div>
                ) : null}

                <button
                  type="button"
                  className="squircle control-menu-item flex w-full items-center justify-between rounded-md px-4 py-2.5 text-sm leading-tight hover:bg-gray-100 hover:text-gray-900"
                  disabled={exporting || !onExport}
                  onClick={() => {
                    onExport?.()
                    setOpen(null)
                  }}
                >
                  <span className="text-sm">{t(exporting ? "加载中…" : "导出统计")}</span>
                  
                </button>
                {!readonly ? (
                  <button
                    type="button"
                    className="squircle control-menu-item flex w-full items-center justify-between rounded-md px-4 py-2.5 text-sm leading-tight hover:bg-gray-100 hover:text-gray-900"
                    onClick={() => {
                      setOpen(null)
                      window.location.assign(rawEventsCsvUrl(domain, search))
                    }}
                  >
                    <span className="text-sm">{t("导出原始事件 CSV")}</span>
                  </button>
                ) : null}
              </DropdownPanel>
          </div>
        )}
      </div>
    </div>
  )
}
