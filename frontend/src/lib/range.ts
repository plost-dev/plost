import { isCalendarDate, isDateRange } from "./date-time"

export type Range = { from: string, to: string, timezone?: string }

const PERIODS = ["realtime", "today", "yesterday", "24h", "7d", "28d", "91d", "month", "last_month", "year", "12mo", "all", "custom"] as const
export type Period = typeof PERIODS[number]

function pad(n: number) {
  return String(n).padStart(2, "0")
}

export function isoDate(d: Date) {
  return `${String(d.getFullYear()).padStart(4, "0")}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

export function parseDate(s: string) {
  if (!isCalendarDate(s)) throw new RangeError("日期无效，请使用 YYYY-MM-DD 格式的真实日期")
  const [year, month, day] = s.split("-").map(Number)
  const date = new Date(0)
  date.setFullYear(year, month - 1, day)
  date.setHours(0, 0, 0, 0)
  return date
}

/** Today's YYYY-MM-DD date in the configured site timezone, falling back to local browser date. */
export function siteTodayIso(timezone?: string, now = new Date()): string {
  if (timezone) {
    try {
      const formatted = new Intl.DateTimeFormat("en-CA", {
        timeZone: timezone,
        year: "numeric",
        month: "2-digit",
        day: "2-digit",
      }).format(now)
      if (isCalendarDate(formatted)) return formatted
    } catch {
      // Ignore unknown IANA zones and fall back to local date.
    }
  }
  return isoDate(now)
}

/** Concrete YYYY-MM-DD bounds for a period selection so inline calendars can highlight it directly. */
export function calendarRangeForPeriod(
  period: Period,
  from?: string,
  to?: string,
  todayIso = isoDate(new Date()),
): { from: string; to: string } {
  const safeTodayIso = isCalendarDate(todayIso) ? todayIso : isoDate(new Date())
  const today = parseDate(safeTodayIso)
  if (period === "realtime") {
    return { from: safeTodayIso, to: safeTodayIso }
  }
  if (period === "24h") {
    const yesterday = new Date(today)
    yesterday.setDate(yesterday.getDate() - 1)
    return { from: isoDate(yesterday), to: safeTodayIso }
  }
  const range = rangeFromPeriod(period, from, to, today)
  return { from: range.from, to: range.to }
}

export type MonthCell = { iso: string; day: number } | null

/** Builds a Sunday-first calendar grid for a 0-indexed month. */
export function buildMonthGrid(year: number, month: number): MonthCell[] {
  const firstDow = new Date(year, month, 1).getDay()
  const days = new Date(year, month + 1, 0).getDate()
  const prefix = `${String(year).padStart(4, "0")}-${String(month + 1).padStart(2, "0")}`
  const cells: MonthCell[] = Array.from({ length: firstDow }, () => null)
  for (let day = 1; day <= days; day++) {
    cells.push({ iso: `${prefix}-${String(day).padStart(2, "0")}`, day })
  }
  return cells
}

function presetRange(days: number, now = new Date()): Range {
  const to = new Date(now)
  const from = new Date(now)
  from.setDate(from.getDate() - (Math.max(1, days) - 1))
  return { from: isoDate(from), to: isoDate(to) }
}

function rangeFromPeriod(period: Period, from?: string, to?: string, now = new Date()): Range {
  if (period === "realtime") return { from: "realtime", to: "realtime" }
  if (period === "24h") return { from: "last24h", to: "last24h" }
  if (period === "today") return { from: isoDate(now), to: isoDate(now) }
  if (period === "yesterday") {
    const y = new Date(now)
    y.setDate(y.getDate() - 1)
    return { from: isoDate(y), to: isoDate(y) }
  }
  if (period === "7d") return presetRange(7, now)
  if (period === "28d") return presetRange(28, now)
  if (period === "91d") return presetRange(91, now)
  if (period === "month") return { from: isoDate(new Date(now.getFullYear(), now.getMonth(), 1)), to: isoDate(now) }
  if (period === "last_month") {
    const start = new Date(now.getFullYear(), now.getMonth() - 1, 1)
    const end = new Date(now.getFullYear(), now.getMonth(), 0)
    return { from: isoDate(start), to: isoDate(end) }
  }
  if (period === "year") return { from: isoDate(new Date(now.getFullYear(), 0, 1)), to: isoDate(now) }
  if (period === "12mo") {
    const start = new Date(now)
    start.setFullYear(start.getFullYear() - 1)
    start.setDate(start.getDate() + 1)
    return { from: isoDate(start), to: isoDate(now) }
  }
  if (period === "all") return { from: "2018-01-01", to: isoDate(now) }
  if (from && to && isDateRange(from, to)) {
    return { from, to }
  }
  return presetRange(7, now)
}

export const PERIOD_LABEL: Record<Period, string> = {
  realtime: "实时",
  today: "今天",
  yesterday: "昨天",
  "24h": "近 24 小时",
  "7d": "近 7 天",
  "28d": "近 28 天",
  "91d": "近 91 天",
  month: "本月至今",
  last_month: "上个月",
  year: "今年至今",
  "12mo": "近 12 个月",
  all: "全部时间",
  custom: "自定义范围",
}

export function periodLabel(period: Period, range: Range) {
  if (period === "custom") return `${range.from} – ${range.to}`
  return PERIOD_LABEL[period]
}

function searchPeriod(s: { period?: string, from?: string, to?: string, days?: number }): Period {
  return PERIODS.includes(s.period as Period) ? s.period as Period : inferPeriod(s)
}

function inferPeriod(s: { from?: string, to?: string, days?: number }): Period {
  if (s.from === "realtime" || s.days === -1) return "realtime"
  if (s.from === "last24h") return "24h"
  if (s.days === 1) return "today"
  if (s.days === 7) return "7d"
  if (s.days === 28) return "28d"
  if (s.days === 30) return "28d"
  if (s.days === 90 || s.days === 91) return "91d"
  if (s.from && s.to) return "custom"
  return "24h"
}

export type Interval = "minute" | "hour" | "day" | "week" | "month"

export const INTERVAL_LABEL: Record<Interval, string> = {
  minute: "分钟",
  hour: "小时",
  day: "天",
  week: "周",
  month: "月",
}

export const INTERVAL_VIEW: Record<Interval, string> = {
  minute: "这一分钟",
  hour: "这一小时",
  day: "当天",
  week: "当周",
  month: "当月",
}

const VALID_INTERVALS: Record<Period, Interval[]> = {
  realtime: ["minute"],
  today: ["minute", "hour"],
  yesterday: ["minute", "hour"],
  "24h": ["minute", "hour"],
  "7d": ["hour", "day"],
  "28d": ["day", "week"],
  "91d": ["day", "week", "month"],
  month: ["day", "week"],
  last_month: ["day", "week"],
  year: ["day", "week", "month"],
  "12mo": ["day", "week", "month"],
  all: ["week", "month"],
  custom: ["day", "week", "month"],
}

export function availableIntervals(period: Period, range: Range): Interval[] {
  if (period === "custom" || period === "all") {
    if (range.from.startsWith("20") && range.to.startsWith("20")) {
      const days = Math.round((parseDate(range.to).getTime() - parseDate(range.from).getTime()) / 86400000)
      if (days < 1) return ["minute", "hour"]
      if (days < 7) return ["hour", "day"]
      if (days < 31) return ["day", "week"]
      if (days < 366) return ["day", "week", "month"]
      return ["week", "month"]
    }
  }
  return VALID_INTERVALS[period]
}

function defaultInterval(period: Period, range: Range): Interval {
  const available = availableIntervals(period, range)
  if (period === "today" || period === "yesterday" || period === "24h") return "hour"
  if (period === "7d") return "day"
  if (period === "year" || period === "12mo") return "month"
  if (period === "all") return available.includes("day") ? "day" : "month"
  if (period === "custom" && range.from.startsWith("20") && range.to.startsWith("20")) {
    const days = Math.round((parseDate(range.to).getTime() - parseDate(range.from).getTime()) / 86400000)
    if (days < 1) return "hour"
    if (days < 30) return "day"
    if (days < 180) return "week"
    return "month"
  }
  return available[0]
}

export function intervalStorageKey(domain: string, period: Period) {
  return `interval__${period}__${domain}`
}

export type DashSearch = {
  period: Period
  from: string
  to: string
  interval: Interval
  source: string
  channel: string
  utm_source: string
  utm_medium: string
  utm_campaign: string
  page: string
  hostname: string
  title: string
  country: string
  region: string
  city: string
  language: string
  browser: string
  os: string
  device: string
  screen: string
}

export function parseDashSearch(s: Record<string, unknown>): DashSearch {
  let period = searchPeriod({period: String(s.period || ""), from: String(s.from || ""), to: String(s.to || ""), days: Number(s.days)})
  // Tolerate malformed bookmarks; direct server requests use strict validation.
  if (period === "custom" && !isDateRange(s.from, s.to)) period = "7d"
  const range = rangeFromPeriod(period, String(s.from || ""), String(s.to || ""))
  const available = availableIntervals(period, range)
  const rawInterval = String(s.interval || "") as Interval
  const interval = available.includes(rawInterval) ? rawInterval : defaultInterval(period, range)
  return {
    period,
    from: range.from,
    to: range.to,
    interval,
    source: String(s.source || ""),
    channel: String(s.channel || ""),
    utm_source: String(s.utm_source || ""),
    utm_medium: String(s.utm_medium || ""),
    utm_campaign: String(s.utm_campaign || ""),
    page: String(s.page || ""),
    hostname: String(s.hostname || ""),
    title: String(s.title || ""),
    country: String(s.country || ""),
    region: String(s.region || ""),
    city: String(s.city || ""),
    language: String(s.language || ""),
    browser: String(s.browser || ""),
    os: String(s.os || ""),
    device: String(s.device || ""),
    screen: String(s.screen || ""),
  }
}

/** URL representation only; loaders still receive the complete validated defaults. */
export function compactDashSearch<T extends Record<string, unknown>>(input: T): T {
  const parsed = parseDashSearch(input)
  const result: Record<string, unknown> = {...input}
  delete result.days
  delete result.tab
  delete result.prop
  delete result.funnel
  delete result.utm
  delete result.goal
  if (parsed.period === "24h") delete result.period
  else result.period = parsed.period
  if (parsed.period !== "custom") { delete result.from; delete result.to }
  if (parsed.interval === defaultInterval(parsed.period, parsed)) delete result.interval
  for (const key of ["source","channel","utm_source","utm_medium","utm_campaign","page","hostname","title","country","region","city","language","browser","os","device","screen"]) {
    if (result[key] === "" || result[key] == null) delete result[key]
  }
  return result as T
}

export function delta(now: number, prev?: number | null) {
  if (prev == null) return null
  const diff = now - prev
  const pct = prev ? Math.round((diff / prev) * 100) : (now ? 100 : 0)
  return { diff, pct }
}
