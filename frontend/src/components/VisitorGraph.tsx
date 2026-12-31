import { RevenueCurrencyPicker } from "./RevenueCurrencyPicker"
import { Surface } from "~/components/Surface"
import { UIIcon } from "~/components/UIIcon"
import { ActionButton } from "~/components/ActionButton"
import { DropdownPanel, useOutsidePress } from "~/components/DropdownPanel"
import { intlLocale, useT } from "~/lib/i18n"
import { TrendChart, type TrendAnnotation } from "~/components/TrendChart"
import { TRAFFIC_METRICS, type TrafficMetric } from "~/lib/traffic-metrics"
import type { ChartType } from "~/lib/chart-type-preference"
import { formatDuration, numberShort } from "~/lib/format"
import { delta, type Interval } from "~/lib/range"
import type { RevenueReport } from "~/lib/actions"
import type { MetricKey, Overview, Point, SeriesBy } from "~/lib/ch"
import { useState, type CSSProperties } from "react"

// Bars stand in front of each other in one hue, so the shown metrics take depths from the front (visitors, the
// smallest) to the back: one is solid, two are dark and light, three dark, mid and light. The tooltip is dark, so its
// shades are mixed towards its own background.
const BAR_SHADES = [[100], [100, 30], [100, 60, 30]]
const TOOLTIP_SHADES = [[100], [100, 58], [100, 80, 58]]
function barShades(hidden: ReadonlyArray<TrafficMetric>): CSSProperties {
  const shown = TRAFFIC_METRICS.map(metric => metric.key).filter(key => !hidden.includes(key))
  const n = Math.max(1, shown.length) - 1
  const style: Record<string, string> = {}
  shown.forEach((key, i) => {
    if (key === "visitors") return
    style[`--bar-${key}`] = `${BAR_SHADES[n][i]}%`
    style[`--bar-${key}-tooltip`] = `${TOOLTIP_SHADES[n][i]}%`
  })
  return style
}

const SUMMARY_METRICS: ReadonlyArray<{
  key: MetricKey
  label: string
  format?: (value: number) => string
  invertChange?: boolean
}> = [
  ...TRAFFIC_METRICS,
  {key: "views_per_visit", label: "每次访问浏览量", format: value => value.toFixed(2)},
  {key: "bounce_rate", label: "跳出率", format: value => `${Math.round(value * 10) / 10}%`, invertChange: true},
  {key: "visit_duration", label: "访问时长", format: formatDuration},
]

export function VisitorGraph({
  computedAt,
  timezone,
  overview,
  compare,
  seriesBy,
  compareSeriesBy,
  compareEnabled = false,
  onToggleCompare,
  interval = "day",
  realtime = false,
  chartType = "line",
  hiddenSeries = [],
  revenue,
  onCurrency,
  revenueSeries,
  showRevenue = false,
  onToggleRevenue,
  annotations,
  onAddAnnotation,
  onDeleteAnnotation,
  onToggleSeries,
  onZoom,
}: {
  computedAt?: string
  timezone?: string
  overview: Overview
  compare: Partial<Overview>
  seriesBy: SeriesBy
  compareSeriesBy?: SeriesBy
  compareEnabled?: boolean
  onToggleCompare?: () => void
  interval?: Interval
  realtime?: boolean
  chartType?: ChartType
  hiddenSeries?: ReadonlyArray<TrafficMetric>
  revenue?: RevenueReport | null
  onCurrency?: (currency: string) => void
  revenueSeries?: ReadonlyArray<Point>
  showRevenue?: boolean
  onToggleRevenue?: () => void
  annotations?: ReadonlyArray<TrendAnnotation>
  onAddAnnotation?: (date: string, note: string) => Promise<void>
  onDeleteAnnotation?: (id: string) => Promise<void>
  onToggleSeries?: (key: TrafficMetric) => void
  onZoom?: (date: string) => void
}) {
  const { t, locale } = useT()
  const [notesOpen, setNotesOpen] = useState(false)
  const notesBoundary = useOutsidePress(notesOpen, () => setNotesOpen(false))
  const [noteDate, setNoteDate] = useState(() => new Intl.DateTimeFormat("sv-SE", { timeZone: timezone || undefined, year: "numeric", month: "2-digit", day: "2-digit" }).format(new Date()))
  const [noteText, setNoteText] = useState("")
  const [noteSaving, setNoteSaving] = useState(false)
  const [noteError, setNoteError] = useState("")
  const hasRevenue = !!(revenue && revenue.totalRevenue > 0)
  const revenueActive = hasRevenue && showRevenue
  const activePlotCount = TRAFFIC_METRICS.filter(m => !hiddenSeries.includes(m.key)).length + (revenueActive ? 1 : 0)

  async function submitAnnotation() {
    if (!onAddAnnotation || noteSaving || !noteText.trim()) return
    setNoteSaving(true); setNoteError("")
    try {
      await onAddAnnotation(noteDate, noteText.trim())
      setNoteText("")
    } catch (err) {
      setNoteError(err instanceof Error ? err.message : "保存失败")
    } finally {
      setNoteSaving(false)
    }
  }

  return (
    <Surface className="visitor-graph traffic-overview analytics-panel col-span-full" data-chart={chartType} style={chartType === "bar" ? barShades(hiddenSeries) : undefined}>
      <dl className="metric-grid traffic-summary" data-has-revenue={hasRevenue || undefined}>
        {SUMMARY_METRICS.map(({ key, label, format, invertChange }) => {
          const value = overview[key]
          const change = delta(value, compare[key])
          const improved = change && (invertChange ? change.diff < 0 : change.diff > 0)
          const text = format ? format(value) : numberShort(value)
          const plotted = TRAFFIC_METRICS.some(metric => metric.key === key)
          const hidden = plotted && hiddenSeries.includes(key as TrafficMetric)
          return (
            <div key={key} className="metric-item traffic-summary-item" data-metric={key} data-hidden={hidden || undefined}>
              <dt className="traffic-summary-label">{plotted ? <span className="traffic-series-dot" aria-hidden="true" /> : null}{t(label)}</dt>
              <dd className="metric-value-row traffic-summary-values">
                <p className="metric-value" title={format ? text : value.toLocaleString(intlLocale(locale))}>{text}</p>
                {change ? <span className="metric-change">
                  {change.diff !== 0 ? <UIIcon name={change.diff > 0 ? "arrow-up-right" : "arrow-down-right"} className={`mb-0.5 me-0.5 inline-block size-2.5 ${improved ? "text-green-500" : "text-red-500"}`} /> : null}
                  {Math.abs(change.pct)}%
                </span> : null}
              </dd>
            </div>
          )
        })}
        {hasRevenue ? (
          <div className="metric-item traffic-summary-item" data-metric="revenue" data-hidden={!revenueActive || undefined}>
            <dt className="traffic-summary-label"><span className="traffic-series-dot" aria-hidden="true" />{t("收入")}<RevenueCurrencyPicker report={revenue} onChange={onCurrency} compact /></dt>
            <dd className="metric-value-row traffic-summary-values">
              <p className="metric-value" title={`${revenue.totalRevenue.toFixed(2)} ${revenue.currency}`}>
                {revenue.totalRevenue.toLocaleString(intlLocale(locale), { maximumFractionDigits: 2, notation: revenue.totalRevenue >= 10000 ? "compact" : "standard" })}{revenue.byCurrency?.length > 1 ? "" : " " + revenue.currency}
              </p>
              <span className="metric-change">{revenue.orders} {t("单")}</span>
            </dd>
          </div>
        ) : null}
      </dl>
      <div className="trend-section">
        <div className="analytics-heading">
          <div className="flex flex-wrap items-baseline gap-x-2">
            <h3><UIIcon name="activity" className="analytics-title-icon"/>{t("访问趋势")}</h3>
            {computedAt ? <time dateTime={computedAt} className="text-xs text-gray-500">{t("更新于 {0}", {0:new Date(computedAt).toLocaleTimeString(intlLocale(locale), {timeZone:timezone})})}</time> : null}
          </div>
          <ul className="traffic-legend">{TRAFFIC_METRICS.map(({key, label}) => {
            const off = hiddenSeries.includes(key)
            const last = !off && activePlotCount <= 1
            return <li key={key} data-metric={key}>
              <button type="button" className="traffic-legend-item" aria-pressed={!off} disabled={last || !onToggleSeries} title={last ? undefined : t("点击显示或隐藏")} onClick={() => onToggleSeries?.(key)}><span className="traffic-series-dot" aria-hidden="true" />{t(label)}</button>
            </li>
          })}
            {hasRevenue ? (
              <li data-metric="revenue">
                <button
                  type="button"
                  className="traffic-legend-item"
                  aria-pressed={revenueActive}
                  disabled={revenueActive && activePlotCount <= 1}
                  title={revenueActive && activePlotCount <= 1 ? undefined : t("点击显示或隐藏")}
                  onClick={() => onToggleRevenue?.()}
                >
                  <span className="traffic-series-dot" aria-hidden="true" />
                  <span>{t("收入")}</span>
                </button>
              </li>
            ) : null}
            {onToggleCompare && chartType === "line" ? (
              <li>
                <button type="button" className="traffic-legend-item" aria-pressed={compareEnabled} onClick={onToggleCompare}>
                  <span className="traffic-compare-dash" aria-hidden="true" />
                  <span>{t("对比上期")}</span>
                </button>
              </li>
            ) : null}
            {onAddAnnotation ? (
              <li>
                <div className="relative" ref={notesBoundary}>
                  <button
                    type="button"
                    className="traffic-legend-item"
                    aria-haspopup="menu"
                    aria-expanded={notesOpen}
                    onClick={() => { setNoteError(""); setNotesOpen(open => !open) }}
                  >
                    <UIIcon name="tag" className="size-3" />
                    <span>{t("趋势备注")}{annotations?.length ? ` (${annotations.length})` : ""}</span>
                  </button>
                  <DropdownPanel
                    open={notesOpen}
                    onClose={() => setNotesOpen(false)}
                    motion="menu"
                    origin="top-right"
                    className="absolute top-full end-0 z-50 mt-2.5 w-[min(24rem,calc(100vw-2rem))]"
                    surfaceClassName="squircle trend-notes-dropdown"
                  >
                    <div className="mb-2.5 flex items-center justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-1.5 text-sm font-medium text-gray-900">
                        <UIIcon name="tag" className="size-3.5 text-gray-500" />
                        <span>{t("趋势备注")}{annotations?.length ? ` (${annotations.length})` : ""}</span>
                      </div>
                      <button
                        type="button"
                        className="squircle ui-icon-button text-gray-400 hover:text-gray-600"
                        aria-label={t("关闭")}
                        onClick={() => setNotesOpen(false)}
                      >
                        <UIIcon name="close" className="size-3.5" />
                      </button>
                    </div>
                    <form className="flex flex-col gap-2" onSubmit={event => { event.preventDefault(); void submitAnnotation() }}>
                      <input type="date" aria-label={t("日期")} className="squircle input w-full" value={noteDate} required onChange={e => setNoteDate(e.target.value)} />
                      <div className="flex items-center gap-2">
                        <input type="text" aria-label={t("备注内容")} className="squircle input min-w-0 flex-1" value={noteText} maxLength={140} placeholder={t("例如：发布新版本、首页改版")} required onChange={e => setNoteText(e.target.value)} />
                        <ActionButton type="submit" className="btn btn-primary btn-sm shrink-0" loading={noteSaving} disabled={!noteText.trim() || !noteDate}>{t("添加备注")}</ActionButton>
                      </div>
                    </form>
                    {noteError ? <p role="alert" className="mt-2 text-xs text-red-600">{t(noteError)}</p> : null}
                    <div className="mt-3 max-h-56 overflow-y-auto border-t border-gray-100 pt-2.5">
                      {annotations?.length ? (
                        <ul className="divide-y divide-gray-100 text-xs">
                          {annotations.map(item => (
                            <li key={item.id} className="flex items-center justify-between gap-3 py-1.5">
                              <div className="flex min-w-0 items-baseline gap-2">
                                <span className="shrink-0 tabular-nums text-gray-500">{item.date}</span>
                                <span className="text-gray-900 [overflow-wrap:anywhere]">{item.note}</span>
                              </div>
                              {onDeleteAnnotation ? (
                                <button type="button" className="squircle ui-icon-button shrink-0 text-gray-400 hover:text-red-600" aria-label={t("删除")} onClick={() => void onDeleteAnnotation(item.id).catch(err => setNoteError(err instanceof Error ? err.message : "删除失败"))}>
                                  <UIIcon name="close" className="size-3.5" />
                                </button>
                              ) : null}
                            </li>
                          ))}
                        </ul>
                      ) : <p className="py-1.5 text-xs text-gray-500">{t("暂无趋势备注，可在图表对应日期标注版本发布或推广活动。")}</p>}
                    </div>
                  </DropdownPanel>
                </div>
              </li>
            ) : null}
          </ul>
        </div>
        <TrendChart series={seriesBy} compareSeries={compareEnabled ? compareSeriesBy : undefined} revenueSeries={revenueActive ? revenueSeries : undefined} revenueCurrency={revenue?.currency} interval={interval} realtime={realtime} type={chartType} hidden={hiddenSeries} annotations={annotations} onZoom={onZoom} />
      </div>
    </Surface>
  )
}
