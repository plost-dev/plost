import { Surface } from "~/components/Surface"
import { UIIcon } from "~/components/UIIcon"
import { intlLocale, useT } from "~/lib/i18n"
import { TRAFFIC_METRICS, TrendChart, type TrafficMetric } from "~/components/TrendChart"
import type { ChartType } from "~/lib/chart-type-preference"
import { formatDuration, numberShort } from "~/lib/format"
import { delta, type Interval } from "~/lib/range"
import type { MetricKey, Overview, SeriesBy } from "~/lib/ch"
import type { CSSProperties } from "react"
import "~/styles/traffic-overview.css"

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
  interval = "day",
  realtime = false,
  chartType = "line",
  hiddenSeries = [],
  onToggleSeries,
  onZoom,
}: {
  computedAt?: string
  timezone?: string
  overview: Overview
  compare: Partial<Overview>
  seriesBy: SeriesBy
  interval?: Interval
  realtime?: boolean
  chartType?: ChartType
  hiddenSeries?: ReadonlyArray<TrafficMetric>
  onToggleSeries?: (key: TrafficMetric) => void
  onZoom?: (date: string) => void
}) {
  const { t, locale } = useT()
  return (
    <Surface className="visitor-graph traffic-overview analytics-panel col-span-full" data-chart={chartType} style={chartType === "bar" ? barShades(hiddenSeries) : undefined}>
      <dl className="metric-grid traffic-summary">
        {SUMMARY_METRICS.map(({ key, label, format, invertChange }) => {
          const value = overview[key]
          const change = delta(value, compare[key])
          const improved = change && (invertChange ? change.diff < 0 : change.diff > 0)
          const text = format ? format(value) : numberShort(value)
          const plotted = TRAFFIC_METRICS.some(metric => metric.key === key)
          return <div key={key} className="metric-item traffic-summary-item" data-metric={key} data-hidden={hiddenSeries.includes(key as TrafficMetric) || undefined}>
            <dt className="traffic-summary-label">{plotted ? <span className="traffic-series-dot" aria-hidden="true" /> : null}{t(label)}</dt>
            <dd className="metric-value-row traffic-summary-values">
              <p className="metric-value" title={format ? text : value.toLocaleString(intlLocale(locale))}>{text}</p>
              {change ? <span className="metric-change">
                {change.diff !== 0 ? <UIIcon name={change.diff > 0 ? "arrow-up-right" : "arrow-down-right"} className={`mb-0.5 me-0.5 inline-block size-2.5 ${improved ? "text-green-500" : "text-red-500"}`} /> : null}
                {Math.abs(change.pct)}%
              </span> : null}
            </dd>
          </div>
        })}
      </dl>
      <div className="trend-section">
        <div className="analytics-heading">
          <div className="flex flex-wrap items-baseline gap-x-2">
            <h3><UIIcon name="activity" className="analytics-title-icon"/>{t("访问趋势")}</h3>
            {computedAt ? <time dateTime={computedAt} className="text-xs text-gray-500">{t("更新于 {0}", {0:new Date(computedAt).toLocaleTimeString(intlLocale(locale), {timeZone:timezone})})}</time> : null}
          </div>
          <ul className="traffic-legend">{TRAFFIC_METRICS.map(({key, label}) => {
            const off = hiddenSeries.includes(key)
            // One series always stays on, otherwise the chart would be empty.
            const last = !off && hiddenSeries.length >= TRAFFIC_METRICS.length - 1
            return <li key={key} data-metric={key}>
              <button type="button" className="traffic-legend-item" aria-pressed={!off} disabled={last || !onToggleSeries} title={last ? undefined : t("点击显示或隐藏")} onClick={() => onToggleSeries?.(key)}><span className="traffic-series-dot" aria-hidden="true" />{t(label)}</button>
            </li>
          })}</ul>
        </div>
        <TrendChart series={seriesBy} interval={interval} realtime={realtime} type={chartType} hidden={hiddenSeries} onZoom={onZoom} />
      </div>
    </Surface>
  )
}
