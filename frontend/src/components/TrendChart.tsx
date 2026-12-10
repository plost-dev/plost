import { intlLocale, useT } from "~/lib/i18n"
import { useEffect, useId, useMemo, useRef, useState } from "react"
import type { Interval } from "~/lib/range"
import { INTERVAL_VIEW } from "~/lib/range"
import type { ChartType } from "~/lib/chart-type-preference"
import { formatAxisTick } from "~/lib/axis"
import type { Point } from "~/lib/ch"
import { TRAFFIC_METRICS, type TrafficMetric } from "~/lib/traffic-metrics"
import {
  AXIS_FONT_SIZE,
  DRAW_ORDER,
  EDGE_ROOM,
  HEIGHT,
  LABEL_CHAR_WIDTH,
  LABEL_GAP,
  LABEL_LIFT,
  MARGIN,
  NONE,
  POINT_ORDER,
  POINT_RADIUS,
  computeRevenueBars,
  computeTrendLayout,
  groupAnnotationsByIndex,
  normalizeTrafficPoints,
  tooltipLabel,
  type HoverPoint,
  type TrafficPoint,
  type TrafficSeries,
  type TrendAnnotation,
} from "~/lib/trend-chart-math"

export { TRAFFIC_METRICS, type TrafficMetric, type TrafficSeries, type TrendAnnotation }

const TOOLTIP_ACTION_CLASS = "squircle min-h-8 rounded-md border border-gray-600 bg-gray-700 px-3 text-xs font-medium text-gray-100 hover:bg-gray-600"

export function TrendChart({
  series,
  compareSeries,
  revenueSeries,
  revenueCurrency = "USD",
  interval = "day",
  realtime = false,
  type = "line",
  hidden = NONE,
  annotations,
  onZoom,
}: {
  series: TrafficSeries
  compareSeries?: TrafficSeries
  revenueSeries?: ReadonlyArray<Point>
  revenueCurrency?: string
  interval?: Interval
  realtime?: boolean
  type?: ChartType
  /** Series left out of the drawing, the tooltip and the scale; the data itself is untouched. */
  hidden?: ReadonlyArray<TrafficMetric>
  annotations?: ReadonlyArray<TrendAnnotation>
  onZoom?: (date: string) => void
}) {
  const { t, locale } = useT()
  const gradientId = useId()
  const box = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(320)
  // How far the bar chart's value labels may hang into the card padding, so the bars sit as far from the left edge as from the right.
  const [reach, setReach] = useState(24 - EDGE_ROOM)
  const [hover, setHover] = useState<HoverPoint | null>(null)
  const hoverRef = useRef<HoverPoint | null>(null)
  hoverRef.current = hover
  const pointerIndex = useRef<number | null>(null)
  const dismissedIndex = useRef<number | null>(null)
  const points = useMemo<TrafficPoint[]>(() => normalizeTrafficPoints(series), [series])
  const comparePoints = useMemo<TrafficPoint[]>(() => compareSeries ? normalizeTrafficPoints(compareSeries) : [], [compareSeries])
  const firstDate = points[0]?.date
  const lastDate = points[points.length - 1]?.date

  useEffect(() => {
    // Retain a pinned point during value-only refreshes, but never carry an
    // old index into a different date window or bucket interval.
    pointerIndex.current = null
    dismissedIndex.current = null
    setHover(null)
  }, [interval, realtime, firstDate, lastDate, points.length])

  useEffect(() => {
    const el = box.current
    if (!el) return
    const measure = () => {
      setWidth(el.clientWidth || 320)
      setReach(Math.max(0, (parseFloat(getComputedStyle(el).getPropertyValue("--ui-card-padding")) || 24) - EDGE_ROOM))
    }
    measure()
    if (typeof ResizeObserver === "undefined") {
      window.addEventListener("resize", measure)
      return () => window.removeEventListener("resize", measure)
    }
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  useEffect(() => {
    if (!hover?.persistent) return
    const closeOutside = (event: PointerEvent) => {
      if (!box.current?.contains(event.target as Node)) dismissTooltip()
    }
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === "Escape") dismissTooltip()
    }
    document.addEventListener("pointerdown", closeOutside)
    document.addEventListener("keydown", closeOnEscape)
    return () => {
      document.removeEventListener("pointerdown", closeOutside)
      document.removeEventListener("keydown", closeOnEscape)
    }
  }, [hover?.persistent])

  const withYear = firstDate?.slice(0, 4) !== lastDate?.slice(0, 4)
  const canZoom = (interval === "day" || interval === "month") && points.length > 1 && !!onZoom
  const visible = useMemo(() => DRAW_ORDER.filter(key => !hidden.includes(key)), [hidden])
  const shown = useMemo(() => TRAFFIC_METRICS.filter(({key}) => !hidden.includes(key)), [hidden])
  const rings = useMemo(() => POINT_ORDER.filter(key => !hidden.includes(key)), [hidden])
  const label = shown.map(metric => t(metric.label)).join(" / ")

  const layout = useMemo(
    () => computeTrendLayout({ points, comparePoints, width, reach, interval, withYear, locale, type, visible }),
    [points, comparePoints, width, reach, interval, withYear, locale, type, visible],
  )
  const revenueLayout = useMemo(
    () => computeRevenueBars({
      points,
      revenueSeries,
      x: layout.x,
      baseline: layout.baseline,
      innerH: HEIGHT - MARGIN.top - MARGIN.bottom,
      slot: layout.slot,
      currency: revenueCurrency,
    }),
    [points, revenueSeries, layout, revenueCurrency],
  )

  function indexFromClientX(clientX: number) {
    const rect = box.current?.getBoundingClientRect()
    if (!rect || points.length === 0) return 0
    const px = clientX - rect.left
    if (layout.bars) return Math.max(0, Math.min(points.length - 1, Math.floor((px - layout.left) / layout.slot)))
    const position = (px - layout.left) / layout.innerW
    return Math.max(0, Math.min(points.length - 1, Math.round(position * (points.length - 1))))
  }

  function dismissTooltip(index = pointerIndex.current ?? hoverRef.current?.index ?? null) {
    // Keep the just-dismissed point quiet until the pointer reaches a new
    // point or leaves the chart; a following pointermove must not reopen it.
    dismissedIndex.current = index
    setHover(null)
  }

  function pinTooltip(index: number) {
    dismissedIndex.current = null
    setHover({index, x: layout.x(index), persistent: true})
  }

  const selected = hover ? points[hover.index] : null
  const selectedCompare = hover && !layout.bars && comparePoints.length ? comparePoints[hover.index] : undefined
  const annotationsByIndex = useMemo(() => groupAnnotationsByIndex(annotations, points, interval), [annotations, points, interval])
  const selectedAnnotations = hover ? annotationsByIndex.get(hover.index) : undefined
  const tooltipWidth = Math.min(300, Math.max(0, width - 16))
  const tooltipX = hover ? Math.max(8, Math.min(hover.x + 12, width - tooltipWidth - 8)) : 0

  return (
    <div
      ref={box}
      className="trend-chart traffic-trend relative mt-4 mb-3"
      tabIndex={points.length ? 0 : undefined}
      role="group"
      aria-label={label}
      style={{ height: HEIGHT }}
      onKeyDown={event => {
        if (event.target !== event.currentTarget || !points.length) return
        if (["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) {
          event.preventDefault()
          const index = event.key === "Home" ? 0 : event.key === "End" ? points.length - 1 : Math.max(0, Math.min(points.length - 1, (hover?.index ?? 0) + (event.key === "ArrowLeft" ? -1 : 1)))
          pinTooltip(index)
        } else if (event.key === "Escape") dismissTooltip()
      }}
      onPointerMove={event => {
        if (event.pointerType === "touch") return
        const index = indexFromClientX(event.clientX)
        pointerIndex.current = index
        if (hoverRef.current?.persistent || dismissedIndex.current === index) return
        dismissedIndex.current = null
        setHover({ index, x: layout.x(index), persistent: false })
      }}
      onPointerLeave={() => {
        pointerIndex.current = null
        dismissedIndex.current = null
        if (!hoverRef.current?.persistent) setHover(null)
      }}
      onClick={event => {
        if (!points.length) return
        const index = indexFromClientX(event.clientX)
        pointerIndex.current = index
        if (hoverRef.current?.persistent) {
          dismissTooltip(index)
          return
        }
        // One click/tap pins a point; the next plot click closes it. Touch
        // uses this same event, avoiding a pointerdown+click double toggle.
        pinTooltip(index)
      }}
      onContextMenu={event => {
        event.preventDefault()
        if (!points.length) return
        const index = indexFromClientX(event.clientX)
        pointerIndex.current = index
        pinTooltip(index)
      }}
    >
      {points.length === 0 ? <p className="flex h-full items-center justify-center text-sm font-medium text-gray-500">{t("暂无数据")}</p> : (
        <svg role="img" aria-label={label} width="100%" height={HEIGHT} viewBox={`0 0 ${width} ${HEIGHT}`} className="overflow-visible">
          <defs>
            {shown.map(({key}) => <linearGradient key={key} id={`${gradientId}-${key}`} x1="0" x2="0" y1="0" y2="1">
              <stop offset="0%" stopColor={`var(--traffic-${key})`} stopOpacity="0.14" />
              <stop offset="100%" stopColor={`var(--traffic-${key})`} stopOpacity="0.01" />
            </linearGradient>)}
          </defs>
          {layout.yTickVals.map((value, i) => (
            <g key={value}>
              <line x1={layout.left} x2={width - layout.right} y1={layout.y(value)} y2={layout.y(value)} stroke={i === 0 ? "var(--color-gray-300)" : "var(--color-gray-150)"} />
            </g>
          ))}
          <line x1={layout.left} x2={width - layout.right} y1={HEIGHT - MARGIN.bottom} y2={HEIGHT - MARGIN.bottom} stroke="var(--color-gray-300)" />
          {layout.xTicks.map(tick => (
            <g key={tick.index}>
              <line x1={tick.x} x2={tick.x} y1={HEIGHT - MARGIN.bottom} y2={HEIGHT - MARGIN.bottom + 4} stroke="var(--color-gray-300)" />
              <text x={tick.x} y={HEIGHT - 10} textAnchor={layout.bars ? "middle" : tick.index === 0 ? "start" : tick.index === points.length - 1 ? "end" : "middle"} className="trend-axis-label fill-gray-500" fontSize={AXIS_FONT_SIZE} fontWeight="400">{t(tick.label)}</text>
            </g>
          ))}
          {layout.bars && hover ? <rect className="traffic-hover-band" x={layout.left + layout.slot * hover.index} y={MARGIN.top - 4} width={layout.slot} height={layout.baseline - MARGIN.top + 4} /> : null}
          {revenueLayout.bars.map(bar => <path key={`rev-${bar.index}`} className="traffic-revenue-bar" d={bar.path} />)}
          {layout.areas.map(({key, path}) => <path key={key} data-metric={key} className="traffic-series-area" d={path} fill={`url(#${gradientId}-${key})`} />)}
          {layout.compareLines.map(({key, path}) => path ? <path key={`cmp-${key}`} data-metric={key} className="traffic-series-compare" d={path} fill="none" stroke={`var(--traffic-${key})`} strokeWidth="1.75" strokeDasharray="4 4" strokeLinejoin="round" strokeLinecap="round" /> : null)}
          {layout.lines.map(({key, path}) => <g key={key}>
            <path data-metric={key} className="traffic-series-path" d={path} fill="none" stroke={`var(--traffic-${key})`} strokeWidth="2.5" strokeLinejoin="round" strokeLinecap="round" />
          </g>)}
          {layout.columns.map(({key, i, path}) => path ? <path key={`${i}-${key}`} data-metric={key} className="traffic-bar" d={path} /> : null)}
          {layout.bars
            ? layout.yTickVals.map(value => <text key={value} x={layout.left - LABEL_GAP} y={layout.y(value)} dominantBaseline="middle" textAnchor="end" className="trend-axis-label fill-gray-400" fontSize={AXIS_FONT_SIZE} fontWeight="400">{formatAxisTick(value)}</text>)
            // Drawn over the series on a surface-coloured backing so a curve or its fill passing through never touches a label.
            : layout.yTickVals.slice(1).map(value => { const text = formatAxisTick(value); return <g key={value}>
                <rect className="trend-value-backing" x={layout.left} y={layout.y(value) - LABEL_LIFT - AXIS_FONT_SIZE} width={text.length * LABEL_CHAR_WIDTH + 4} height={AXIS_FONT_SIZE + 2} rx="2" />
                <text x={layout.left} y={layout.y(value) - LABEL_LIFT} textAnchor="start" className="trend-axis-label trend-value-label fill-gray-400" fontSize={AXIS_FONT_SIZE} fontWeight="400">{text}</text>
              </g> })}
          {revenueLayout.ticks.slice(1).map(tick => (
            <g key={`rtick-${tick.value}`}>
              <rect className="trend-value-backing" x={Math.max(0, width - layout.right - (tick.label.length * LABEL_CHAR_WIDTH + 6))} y={tick.y - LABEL_LIFT - AXIS_FONT_SIZE} width={tick.label.length * LABEL_CHAR_WIDTH + 4} height={AXIS_FONT_SIZE + 2} rx="2" />
              <text x={width - layout.right - 2} y={tick.y - LABEL_LIFT} textAnchor="end" className="trend-axis-label traffic-revenue-tick" fontSize={AXIS_FONT_SIZE} fontWeight="500">{tick.label}</text>
            </g>
          ))}
          {!layout.bars && points.length === 1 ? rings.map(key => <circle key={key} data-metric={key} cx={layout.x(0)} cy={layout.y(points[0].values[key])} r={POINT_RADIUS[key]} fill={key === "pageviews" ? "var(--surface)" : "none"} stroke={`var(--traffic-${key})`} strokeWidth="2" />) : null}
          {[...annotationsByIndex.entries()].map(([index, items]) => {
            const ax = layout.x(index)
            return <g key={`ann-${index}`} className="pointer-events-none">
              <line x1={ax} x2={ax} y1={MARGIN.top} y2={layout.baseline} stroke="var(--accent-color)" strokeWidth="1.25" strokeDasharray="3 3" strokeOpacity="0.6" />
              <circle cx={ax} cy={MARGIN.top} r={items.length > 1 ? 4 : 3} fill="var(--accent-color)" />
            </g>
          })}
          {hover && selected && !layout.bars ? <>
            <line x1={hover.x} x2={hover.x} y1={MARGIN.top - 4} y2={HEIGHT - MARGIN.bottom + 4} stroke="var(--analytics-guide)" strokeWidth="1" />
            {rings.map(key => <circle key={key} data-metric={key} cx={hover.x} cy={layout.y(selected.values[key])} r={POINT_RADIUS[key]} fill={key === "pageviews" ? "var(--surface)" : "none"} stroke={`var(--traffic-${key})`} strokeWidth="2" />)}
          </> : null}
        </svg>
      )}
      {selected && hover ? (
        <div className={`trend-tooltip traffic-tooltip squircle absolute py-3 px-4 w-max ${hover.persistent ? "" : "pointer-events-none"}`} style={{ left: tooltipX, top: 8, maxWidth: tooltipWidth }}
          onPointerDown={event => event.stopPropagation()}
          onClick={event => event.stopPropagation()}
          onContextMenu={event => event.stopPropagation()}>
          <aside className="flex flex-col gap-2 text-sm font-normal text-gray-100">
            <div className="traffic-tooltip-date">{tooltipLabel(selected.date, interval, withYear, hover.index, points.length, realtime, locale)}</div>
            <dl className="traffic-tooltip-metrics">{shown.map(({key, label}) => <div key={key} data-metric={key}>
              <dt><span className="traffic-series-dot" aria-hidden="true" />{t(label)}</dt>
              <dd>{selected.values[key].toLocaleString(intlLocale(locale))}{selectedCompare ? <span className="ms-1.5 text-xs font-normal text-gray-400">({t("上期")} {selectedCompare.values[key].toLocaleString(intlLocale(locale))})</span> : null}</dd>
            </div>)}
            {revenueSeries?.length ? (
              <div data-metric="revenue">
                <dt><span className="traffic-series-dot" aria-hidden="true" />{t("收入")}</dt>
                <dd>{(revenueLayout.byIndex[hover.index] ?? 0).toLocaleString(intlLocale(locale), { minimumFractionDigits: 2, maximumFractionDigits: 2 })} {revenueCurrency}</dd>
              </div>
            ) : null}
            </dl>
            {selectedAnnotations?.length ? <>
              <hr className="my-1 border-gray-600" />
              <ul className="space-y-1 text-xs text-gray-200">
                {selectedAnnotations.map(ann => <li key={ann.id} className="break-words">{ann.date} · {ann.note}</li>)}
              </ul>
            </> : null}
            {canZoom ? <>
              <hr className="my-1 border-gray-600" />
              <div className="flex items-center justify-between gap-4">
                <button type="button" className={TOOLTIP_ACTION_CLASS} onClick={event=>{event.stopPropagation();onZoom?.(selected.date)}}>{t("点击查看")} {t(INTERVAL_VIEW[interval])}</button>
              </div>
            </> : null}
            {!hover.persistent ? <div className="text-xs text-gray-300">{t("右键固定提示")}</div> : null}
          </aside>
        </div>
      ) : null}
    </div>
  )
}
