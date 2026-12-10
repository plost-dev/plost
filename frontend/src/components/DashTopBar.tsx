import { BrandDot } from "./BrandMark"
import { DropdownPanel, DropdownChevron, useOutsidePress } from "~/components/DropdownPanel"
import { UIIcon } from "~/components/UIIcon"
import { useT } from "~/lib/i18n"
import { useEffect, useState, type ReactNode } from "react"
import { createPortal } from "react-dom"
import { useHeaderPortal } from "./Shell"
import { SiteHealthPill } from "./SiteHealthPill"
import { SiteSwitcher } from "~/components/SiteSwitcher"
import { SiteViewTabs } from "./SiteViewTabs"
import { ReportFilter } from "./ReportFilter"
import { PeriodPicker } from "./PeriodPicker"
import { rawEventsCsvUrl } from "~/lib/actions"
import type { SiteCheckReport } from "~/lib/site-checks"
import { CHART_TYPES, CHART_TYPE_LABEL, type ChartType } from "~/lib/chart-type-preference"
import { TRAFFIC_METRICS, type TrafficMetric } from "~/lib/traffic-metrics"
import { INTERVAL_LABEL, availableIntervals, intervalStorageKey, periodLabel, type DashSearch, type Interval, type Period } from "~/lib/range"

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

const FILTERS: Array<{ key: keyof DashSearch, label: string, icon: string }> = [
  { key: "page", label: "页面", icon: "file" },
  { key: "hostname", label: "主机名", icon: "globe" },
  { key: "title", label: "标题", icon: "heading" },
  { key: "source", label: "来源", icon: "link" },
  { key: "channel", label: "渠道", icon: "share" },
  { key: "utm_source", label: "UTM 来源", icon: "compass" },
  { key: "utm_medium", label: "UTM 媒介", icon: "tag" },
  { key: "utm_campaign", label: "UTM 活动", icon: "bullhorn" },
  { key: "country", label: "国家/地区", icon: "flag" },
  { key: "region", label: "地区", icon: "map" },
  { key: "city", label: "城市", icon: "location" },
  { key: "language", label: "语言", icon: "language" },
  { key: "device", label: "设备", icon: "device-laptop" },
  { key: "screen", label: "屏幕", icon: "device-ultrawide" },
  { key: "browser", label: "浏览器", icon: "browser" },
  { key: "os", label: "操作系统", icon: "os" },
]

export function DashTopBar({
  domain,
  siteName,
  timezone,
  filters,
  search,
  onPeriod,
  readonly,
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
  siteName?: string | null
  timezone?: string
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
  const [filterKey, setFilterKey] = useState<keyof DashSearch>("source")
  useEffect(() => { onFilterOption?.(open === "filter" ? filterKey : null) }, [open,filterKey,onFilterOption])
  const closeMenu = () => setOpen(null)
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
        return
      }
      onPeriod({ period: hit[0] })
      setOpen(null)
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [onPeriod, search.period, search.interval, search.from, search.to, domain])

  const portal = useHeaderPortal()
  const label = periodLabel(search.period, { from: search.from, to: search.to })

  const actionsContent = (
    <div className="dash-actions relative flex shrink-0 items-center gap-x-1.5" ref={box}>
      <div className="relative">
        <button
          type="button"
          className="squircle control-trigger flex items-center gap-x-1.5 rounded-md px-2.5 text-sm font-medium text-gray-700 hover:bg-gray-150/80"
          aria-expanded={open === "filter"}
          onClick={() => setOpen(open === "filter" ? null : "filter")}
        >
          <UIIcon name="funnel" className="size-3.5 text-gray-500" />
          <span>{t("筛选")}</span>
          <DropdownChevron open={open === "filter"} />
        </button>
        <DropdownPanel open={open === "filter"} onClose={closeMenu} className="absolute top-full end-0 z-20 mt-2 w-80 origin-top-right" surfaceClassName="squircle dashboard-popover">
          <div className="grid grid-cols-2 gap-1 p-1">
            {FILTERS.map((f) => (
              <button
                key={f.key}
                type="button"
                aria-pressed={filterKey === f.key}
                data-selected={filterKey === f.key}
                className="squircle control-menu-item filter-dimension-item rounded-md text-start text-sm hover:bg-gray-100"
                onClick={() => setFilterKey(f.key)}
              >
                <UIIcon name={f.icon} className="filter-dimension-icon" />
                <span className="min-w-0 flex-1 truncate">{t(f.label)}</span>
                {filterKey === f.key ? <BrandDot className="select-indicator" /> : null}
              </button>
            ))}
          </div>
          <p className="px-3 pt-1 text-xs text-gray-500">{t("精确匹配；可选择已有值或输入完整值。")}</p>
          {filterStatus}
          <ReportFilter key={`${filterKey}:${String(search[filterKey] || "")}:${open === "filter"}`} kind={filterKey} options={filterOptions[filterKey] || []} initialValue={String(search[filterKey] || "")} onApply={name => { onPeriod({ [filterKey]: name }); setOpen(null) }} />
        </DropdownPanel>
      </div>

      <div className="relative">
        <button
          type="button"
          className="squircle control-trigger flex items-center gap-x-1.5 rounded-md px-2.5 text-sm font-medium text-gray-700 hover:bg-gray-150/80"
          aria-expanded={open === "period"}
          onClick={() => setOpen(open === "period" ? null : "period")}
        >
          <UIIcon name="calendar" className="size-3.5 text-gray-500" />
          <span className="truncate">{t(label || "")}</span>
          <DropdownChevron open={open === "period"} />
        </button>
        <DropdownPanel
          open={open === "period"}
          onClose={closeMenu}
          className="period-picker-popover absolute top-full end-0 z-20 mt-2 origin-top-right"
          surfaceClassName="squircle dashboard-popover period-picker-surface"
        >
          <PeriodPicker
            open={open === "period"}
            period={search.period}
            from={search.from}
            to={search.to}
            timezone={timezone}
            hints={HINT}
            onSelectPreset={(id) => {
              onPeriod({ period: id })
              setOpen(null)
            }}
            onApplyCustom={(from, to) => {
              onPeriod({ period: "custom", from, to })
              setOpen(null)
            }}
            onClose={closeMenu}
          />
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
  )

  if (portal.left && portal.right) {
    return (
      <>
        {createPortal(
          <>
            <span className="site-header-sep" aria-hidden="true">/</span>
            <SiteSwitcher domain={domain} siteName={siteName} readonly={readonly} />
            {!readonly ? <SiteViewTabs domain={domain} active="stats" /> : null}
            <SiteHealthPill domain={domain} health={health} readonly={readonly} />
          </>,
          portal.left,
        )}
        {createPortal(actionsContent, portal.right)}
        {portal.sub && filters
          ? createPortal(<div className="site-header-filter-bar"><div className="container-ls">{filters}</div></div>, portal.sub)
          : null}
      </>
    )
  }

  return (
    <div className="squircle dash-toolbar col-span-full flex w-full min-w-0 flex-wrap items-center gap-x-1 gap-y-2 md:gap-x-2.5">
      <div className="dash-identity">
        <SiteSwitcher domain={domain} siteName={siteName} readonly={readonly} />
        {!readonly ? <SiteViewTabs domain={domain} active="stats" /> : null}
        {filters}
        <SiteHealthPill domain={domain} health={health} readonly={readonly} />
      </div>
      <div className="ms-auto">{actionsContent}</div>
    </div>
  )
}
