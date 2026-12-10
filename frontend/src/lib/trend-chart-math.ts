import { curveMonotoneX, line as chartLine } from "d3"
import { axisScale, formatAxisTick } from "~/lib/axis"
import type { Point } from "~/lib/ch"
import type { ChartType } from "~/lib/chart-type-preference"
import { formatClock, formatDayLong, formatDayShort, formatMonthYYYY, parseStamp } from "~/lib/format"
import { translate, type Locale } from "~/lib/i18n"
import type { Interval } from "~/lib/range"
import { TRAFFIC_METRICS, type TrafficMetric } from "~/lib/traffic-metrics"

export type TrafficSeries = Record<TrafficMetric, Point[]>
export type TrafficPoint = {date: string; values: Record<TrafficMetric, number>}
export type HoverPoint = {index: number; x: number; persistent: boolean}
export type TrendAnnotation = {id: string; date: string; note: string}
export type RevenueChartLayout = {
  ticks: Array<{ value: number; label: string; y: number }>
  bars: Array<{ index: number; value: number; path: string }>
  byIndex: number[]
}

export function formatCurrencyTick(value: number, currency = "USD") {
  const sym = currency === "USD" ? "$" : currency === "EUR" ? "€" : currency === "GBP" ? "£" : currency === "JPY" || currency === "CNY" ? "¥" : `${currency} `
  if (value >= 1_000_000) return `${sym}${(value / 1_000_000).toFixed(value % 1_000_000 === 0 ? 0 : 1)}M`
  if (value >= 1_000) return `${sym}${(value / 1_000).toFixed(value % 1_000 === 0 ? 0 : 1)}k`
  return `${sym}${Math.round(value)}`
}

/** Computes right-axis ticks and emerald rounded bar paths aligned with traffic buckets. */
export function computeRevenueBars({
  points,
  revenueSeries,
  x,
  baseline,
  innerH,
  slot,
  currency = "USD",
}: {
  points: ReadonlyArray<TrafficPoint>
  revenueSeries?: ReadonlyArray<Point>
  x: (index: number) => number
  baseline: number
  innerH: number
  slot: number
  currency?: string
}): RevenueChartLayout {
  if (!points.length || !revenueSeries?.length) {
    return { ticks: [], bars: [], byIndex: points.map(() => 0) }
  }
  const byDate = new Map<string, number>()
  for (const pt of revenueSeries) {
    byDate.set(pt.date, (byDate.get(pt.date) || 0) + pt.value)
  }
  const values = points.map(pt => byDate.get(pt.date) ?? 0)
  const highest = values.reduce((m, v) => Math.max(m, v), 0)
  if (highest <= 0) {
    return { ticks: [], bars: [], byIndex: values }
  }
  const scale = axisScale(highest)
  const maxVal = Math.max(1, scale.max)
  const yOf = (v: number) => baseline - (v / maxVal) * innerH
  const ticks = [0, maxVal / 2, maxVal].map(v => ({
    value: v,
    label: formatCurrencyTick(v, currency),
    y: yOf(v),
  }))
  const width = Math.max(4, Math.min(slot * 0.56, 26))
  const bars: Array<{ index: number; value: number; path: string }> = []
  values.forEach((value, index) => {
    if (value <= 0) return
    const top = Math.min(yOf(value), baseline - 2)
    bars.push({
      index,
      value,
      path: barPath(x(index) - width / 2, width, top, baseline),
    })
  })
  return { ticks, bars, byIndex: values }
}

// Each metric keeps the original soft line and fading area treatment.
// The areas overlap transparently rather than stacking or offsetting values.
// Visitors is drawn last so the headline metric is on top where it equals visits.
export const DRAW_ORDER: TrafficMetric[] = ["pageviews", "visits", "visitors"]
export const BAR_MAX_WIDTH = 40
export const NONE: ReadonlyArray<TrafficMetric> = []
// Point rings use their own outer-to-inner order so the surface-filled outer
// circle cannot cover the other two metrics when all values match.
export const POINT_ORDER: TrafficMetric[] = ["pageviews", "visitors", "visits"]
export const POINT_RADIUS: Record<TrafficMetric, number> = {pageviews: 7, visitors: 5, visits: 3}
export const HEIGHT = 264
export const MARGIN = { top: 16, bottom: 32 }
export const AXIS_FONT_SIZE = 10
export const LABEL_LIFT = 4 // line chart: value labels sit just above their gridline, inside the plot
export const LABEL_GAP = 4 // bar chart: room between the right-aligned value labels and the plot; the first bar adds its own half-slot margin
export const EDGE_ROOM = 4 // bar chart: the value labels may reach into the card padding up to this far from the card edge
export const LABEL_CHAR_WIDTH = 6.2 // tabular digits at AXIS_FONT_SIZE, enough to size the gutter and label backings

/** Merge sparse metric series into date-sorted points with zero-filled missing metrics. */
export function normalizeTrafficPoints(series: TrafficSeries): TrafficPoint[] {
  const byDate = new Map<string, TrafficPoint>()
  for (const {key} of TRAFFIC_METRICS) {
    for (const {date, value} of series[key]) {
      let point = byDate.get(date)
      if (!point) {
        point = {date, values: {visitors: 0, visits: 0, pageviews: 0}}
        byDate.set(date, point)
      }
      point.values[key] = value
    }
  }
  return [...byDate.keys()].sort().map(date => byDate.get(date)!)
}

/** A bar with rounded top corners that sits on the baseline. */
export function barPath(x: number, width: number, top: number, bottom: number) {
  const r = Math.min(3, width / 2, bottom - top)
  return `M${x},${bottom}V${top + r}Q${x},${top} ${x + r},${top}H${x + width - r}Q${x + width},${top} ${x + width},${top + r}V${bottom}Z`
}

export function axisLabel(date: string, interval: Interval, withYear: boolean, locale: string) {
  if (interval === "month") return formatMonthYYYY(date, locale)
  if (interval === "hour") return formatClock(date)
  if (interval === "minute") return formatClock(date, true)
  return formatDayShort(date, withYear, locale)
}

/**
 * Which points get a time label: every step-th one at a fixed step, never evenly spread with rounding, which leaves
 * uneven gaps such as 0:00 2:00 3:00 5:00. Hours and minutes line up with the clock (0:00, 3:00, 6:00 …); days, weeks
 * and months count from the first point. The step is the smallest that fits within the room for labels.
 */
const TICK_STEPS: Record<Interval, number[]> = {
  minute: [1, 2, 5, 10, 15, 30, 60, 120],
  hour: [1, 2, 3, 4, 6, 12, 24],
  day: [1, 2, 3, 7, 14, 28, 56],
  week: [1, 2, 4, 8, 13, 26, 52],
  month: [1, 2, 3, 6, 12, 24],
}

export function tickIndices(dates: ReadonlyArray<string>, interval: Interval, maxTicks: number): number[] {
  if (!dates.length) return []
  const clockPositions = interval === "hour" || interval === "minute" ? dates.map(date => {
    const d = parseStamp(date)
    return interval === "hour" ? d.getHours() : d.getHours() * 60 + d.getMinutes()
  }) : undefined
  const steps = TICK_STEPS[interval] ?? [1]
  let picked: number[] = []
  for (const step of steps) {
    picked = dates.flatMap((_, i) => (clockPositions?.[i] ?? i) % step === 0 ? [i] : [])
    if (picked.length <= maxTicks) break
  }
  return picked.length ? picked : [0]
}

export function tooltipLabel(date: string, interval: Interval, withYear: boolean, index: number, total: number, realtime: boolean, locale: string) {
  if (interval === "month") return formatMonthYYYY(date, locale)
  if (interval === "week") return translate(locale as Locale, "{0} 当周", {0: formatDayShort(date, withYear, locale)})
  if (interval === "day") return formatDayLong(date, withYear, locale)
  if (interval === "minute" && realtime) {
    const ago = total - index
    return translate(locale as Locale, ago === 1 ? "1 分钟前" : "{0} 分钟前", {0: ago})
  }
  return `${formatDayLong(date, withYear, locale)}, ${formatClock(date, interval === "minute")}`
}

function addDaysYMD(ymd: string, days: number) {
  const d = parseStamp(ymd)
  d.setDate(d.getDate() + days)
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, "0")
  const day = String(d.getDate()).padStart(2, "0")
  return `${y}-${m}-${day}`
}

/** Group annotation markers onto the rendered chart point index matching each date bucket. */
export function groupAnnotationsByIndex(annotations: ReadonlyArray<TrendAnnotation> | undefined, points: ReadonlyArray<TrafficPoint>, interval: Interval) {
  const map = new Map<number, TrendAnnotation[]>()
  if (!annotations?.length || !points.length) return map
  for (const ann of annotations) {
    let match = -1
    if (interval === "month") {
      const ym = ann.date.slice(0, 7)
      match = points.findIndex(p => p.date.slice(0, 7) === ym)
    } else if (interval === "week") {
      for (let i = 0; i < points.length; i++) {
        const start = points[i].date.slice(0, 10)
        const end = i + 1 < points.length ? points[i + 1].date.slice(0, 10) : addDaysYMD(start, 7)
        if (ann.date >= start && ann.date < end) { match = i; break }
      }
    } else {
      match = points.findIndex(p => p.date.slice(0, 10) === ann.date)
    }
    if (match >= 0) {
      const bucket = map.get(match)
      if (bucket) bucket.push(ann)
      else map.set(match, [ann])
    }
  }
  return map
}

/** Compute chart scales, SVG path geometry, bar polygons, and axis ticks for the current viewport. */
export function computeTrendLayout({
  points,
  comparePoints,
  width,
  reach,
  interval,
  withYear,
  locale,
  type,
  visible,
}: {
  points: TrafficPoint[]
  comparePoints?: ReadonlyArray<TrafficPoint>
  width: number
  reach: number
  interval: Interval
  withYear: boolean
  locale: string
  type: ChartType
  visible: TrafficMetric[]
}) {
  let highest = 0
  for (const point of points) {
    for (const key of visible) highest = Math.max(highest, point.values[key])
  }
  if (comparePoints?.length && type !== "bar") {
    for (const point of comparePoints) {
      for (const key of visible) highest = Math.max(highest, point.values[key])
    }
  }
  const scale = axisScale(highest)
  const yMax = scale.max
  const yTickVals = scale.ticks
  const bars = type === "bar"
  // Bars keep their value labels in a gutter left of the plot, beside each gridline (2026-11-04); the gutter uses the
  // card padding first, so the bars keep the same room on both sides unless the labels are long. A line chart keeps
  // them inside the plot just above their gridlines, so it spans the card's padding evenly on both sides.
  const labelWidth = Math.ceil(Math.max(...yTickVals.map(value => formatAxisTick(value).length)) * LABEL_CHAR_WIDTH)
  const left = bars ? Math.max(0, labelWidth + LABEL_GAP - reach) : 0
  const right = 0
  const innerW = Math.max(1, width - left - right)
  const innerH = HEIGHT - MARGIN.top - MARGIN.bottom
  const baseline = MARGIN.top + innerH
  // Bars own a slot each and are centred in it; a line starts and ends on the plot's edges.
  const slot = innerW / Math.max(points.length, 1)
  const x = (i: number) => bars ? left + slot * (i + 0.5) : left + (points.length <= 1 ? innerW / 2 : (i / (points.length - 1)) * innerW)
  const y = (v: number) => MARGIN.top + innerH - (v / yMax) * innerH
  const lines = bars ? [] : visible.map(key => ({key, path: chartLine<TrafficPoint>().x((_, i) => x(i)).y(point => y(point.values[key])).curve(curveMonotoneX)(points) || ""}))
  const compareSlice = !bars && comparePoints?.length && points.length ? comparePoints.slice(0, points.length) : []
  const compareLines = compareSlice.length >= 2
    ? visible.map(key => ({key, path: chartLine<TrafficPoint>().x((_, i) => x(i)).y(point => y(point.values[key])).curve(curveMonotoneX)(compareSlice) || ""}))
    : []
  const areas = lines.map(({key, path}) => {
    return {key, path: points.length ? `${path} L${x(points.length - 1)},${baseline} L${x(0)},${baseline} Z` : ""}
  })
  const barWidth = Math.max(2, Math.min(slot * 0.72, BAR_MAX_WIDTH))
  const columns = !bars ? [] : points.flatMap((point, i) => visible.map(key => {
    const value = point.values[key]
    const top = value > 0 ? Math.min(y(value), baseline - 1) : baseline
    return {key, i, path: value > 0 ? barPath(x(i) - barWidth / 2, barWidth, top, baseline) : ""}
  }))
  const maxTicks = Math.min(Math.max(2, Math.floor(innerW / (withYear ? 110 : 76))), 8)
  const xTicks = tickIndices(points.map(point => point.date), interval, maxTicks)
    .map(index => ({ index, x: x(index), label: axisLabel(points[index].date, interval, withYear, locale) }))
  return { left, right, innerW, slot, bars, baseline, x, y, lines, compareLines, areas, columns, xTicks, yTickVals }
}
