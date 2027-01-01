import { Link } from "@tanstack/react-router"
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react"
import { ActionButton, ActionLink } from "./ActionButton"
import { AIAnalyzeButton, AISparkleBadge } from "./AIIndicators"
import { BotDefensePanel, loadSavedBotTarget } from "./BotDefensePanel"
import { RevenueCurrencyPicker } from "./RevenueCurrencyPicker"
import { ReportDialog } from "./ReportDialog"
import { ReportValue } from "./ReportValue"
import { SeoWorkspaceTab } from "./SeoWorkspaceTab"
import { Surface } from "./Surface"
import { CountryFlag } from "./icons"
import { BrandIcon, UIIcon, type BrandName } from "./UIIcon"
import {
  analyzeSiteBotsFn,
  recentVisitorsFn,
  runSiteGEOAuditFn,
  siteAIBotsFn,
  siteAIInsightsFn,
  siteAISummaryFn,
  siteGEOAuditFn,
  siteGEOFixFn,
  siteRevenueFn,
  siteSEOOverviewFn,
  siteVitalsFn,
  type AIBotsReport,
  type AIInsightsReport,
  type AISummaryResult,
  type BotAnalysisResult,
  type GEOAuditReport,
  type GEOFixAssets,
  type RevenueBreakdown,
  type RevenueCustomer,
  type RevenueReport,
  type SEOKeywordRow,
  type SEOOverviewResponse,
  type VitalsReport,
} from "~/lib/actions"
import type { RecentVisitor } from "~/lib/ch"
import { SEO_DOCS_URL } from "~/lib/api-docs"
import { countryName } from "~/lib/countries"
import { formatDuration, numberShort } from "~/lib/format"
import { intlLocale, useT } from "~/lib/i18n"
import type { DashSearch } from "~/lib/range"
import { reportValueLabel } from "~/lib/report-values"
import { isDirectSource } from "~/lib/source-icons"
import { showToast } from "~/lib/toast"
import { useClipboardFeedback } from "~/lib/use-clipboard-feedback"

type HubTab = "ai" | "bots" | "geo" | "vitals" | "revenue" | "visitors" | "seo"
type HubDialog =
  | null
  | "summary"
  | "botDefense"
  | "aiDetail"
  | "botsDetail"
  | "geoDetail"
  | "geoFix"
  | "vitalsDetail"
  | "revenueDetail"
  | "visitorsDetail"
  | "seoWorkspace"

type GEOFixTab = "llms" | "jsonld" | "robots" | "prompt"
type VisitorsSnapshot = Awaited<ReturnType<typeof recentVisitorsFn>>

type CompactRow = {
  key: string
  label: string
  pct: number
  mono?: boolean
  meta?: ReactNode
  badge?: ReactNode
  onClick?: () => void
}

const TABS: ReadonlyArray<{ id: HubTab; label: string }> = [
  { id: "ai", label: "AI 流量" },
  { id: "bots", label: "AI 爬虫" },
  { id: "geo", label: "GEO" },
  { id: "vitals", label: "性能" },
  { id: "revenue", label: "收入" },
  { id: "visitors", label: "访客" },
  { id: "seo", label: "SEO" },
]

const STATUS_DOT: Record<string, string> = {
  good: "bg-green-500",
  "needs-improvement": "bg-amber-500",
  poor: "bg-red-500",
  unknown: "bg-gray-300",
}

const GEO_ISSUE_LABEL: Record<string, string> = {
  homepage_error: "首页返回非 200 状态码，AI 检索与爬虫无法正常抓取。",
  redirect_chain: "存在多跳重定向链，部分 AI Agent 可能提前放弃抓取。",
  missing_meta: "缺少完整的 title、description 或 H1 语义结构。",
  robots_missing: "未检测到 /robots.txt，无法明确声明 AI 爬虫策略。",
  search_bot_blocked: "robots.txt 屏蔽了 AI 搜索爬虫（如 OAI-SearchBot / PerplexityBot），将影响实时引用曝光。",
  missing_llms_txt: "缺少 /llms.txt，大模型无法快速索引站点核心内容目录。",
  missing_sitemap: "未检测到可用 sitemap.xml，全站索引覆盖率可能偏低。",
  missing_schema: "首页缺少 JSON-LD 结构化数据，难以向 AI 明确品牌与内容实体。",
}

const MIN_SPIN_MS = 550

function ensureMinSpin(startedAt: number) {
  const remaining = MIN_SPIN_MS - (Date.now() - startedAt)
  return remaining > 0 ? new Promise<void>(resolve => setTimeout(resolve, remaining)) : Promise.resolve()
}

function SplitActionPair({
  builtinLabel,
  builtinBusy,
  aiLabel,
  aiBusyLabel,
  aiBusy,
  onBuiltin,
  onAI,
}: {
  builtinLabel: string
  builtinBusy: boolean
  aiLabel: string
  aiBusyLabel: string
  aiBusy: boolean
  onBuiltin: () => void
  onAI?: () => void
}) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <ActionButton
        type="button"
        className="btn btn-secondary btn-sm"
        loading={builtinBusy}
        disabled={aiBusy}
        onClick={onBuiltin}
      >
        {builtinLabel}
      </ActionButton>
      {onAI && <AIAnalyzeButton
        label={aiLabel}
        busyLabel={aiBusyLabel}
        busy={aiBusy}
        disabled={builtinBusy}
        onClick={onAI}
      />}
    </div>
  )
}

function CompactBarList({ rows }: { rows: CompactRow[] }) {
  return (
    <div className="space-y-1">
      {rows.map(row => {
        const inner = (
          <div className="relative flex items-center justify-between gap-2 px-2.5 py-1.5 text-xs">
            <div
              className="squircle report-bar pointer-events-none absolute inset-y-0 start-0 rounded-sm"
              style={{ width: `${Math.max(4, Math.min(100, row.pct))}%` }}
            />
            <div className="relative z-9 flex min-w-0 flex-1 items-center gap-1.5">
              <span className={`truncate font-medium text-gray-800 ${row.mono ? "font-mono" : ""}`}>{row.label}</span>
              {row.badge}
            </div>
            {row.meta ? <span className="relative z-9 shrink-0 text-gray-600 tabular-nums">{row.meta}</span> : null}
          </div>
        )
        if (row.onClick) {
          return (
            <button
              key={row.key}
              type="button"
              className="squircle block w-full rounded-sm text-start hover:bg-gray-100/60"
              onClick={row.onClick}
            >
              {inner}
            </button>
          )
        }
        return (
          <div key={row.key} className="squircle rounded-sm">
            {inner}
          </div>
        )
      })}
    </div>
  )
}

function CompactStatCell({ label, value, sub }: { label: string; value: ReactNode; sub?: ReactNode }) {
  return (
    <div className="squircle rounded-lg border border-gray-200 px-3 py-2">
      <div className="truncate text-[11px] text-gray-500">{label}</div>
      <div className="mt-0.5 truncate text-base font-semibold text-gray-900 tabular-nums">{value}</div>
      {sub ? <div className="mt-0.5 truncate text-[11px] text-gray-500 tabular-nums">{sub}</div> : null}
    </div>
  )
}

function VitalsMetricGrid({ vitals }: { vitals: VitalsReport }) {
  return (
    <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
      {[
        { key: "LCP", item: vitals.lcp, fmt: (v: number | null) => v === null ? "—" : `${Math.round(v)} ms`, target: "≤ 2.5s" },
        { key: "INP", item: vitals.inp, fmt: (v: number | null) => v === null ? "—" : `${Math.round(v)} ms`, target: "≤ 200ms" },
        { key: "CLS", item: vitals.cls, fmt: (v: number | null) => v === null ? "—" : v.toFixed(3), target: "≤ 0.1" },
        { key: "TTFB", item: vitals.ttfb, fmt: (v: number | null) => v === null ? "—" : `${Math.round(v)} ms`, target: "≤ 800ms" },
      ].map(m => (
        <div key={m.key} className="squircle rounded-lg border border-gray-200 px-3 py-2">
          <div className="flex items-center justify-between gap-1 text-[11px] text-gray-500">
            <span>{m.key} (P75)</span>
            <span className={`size-2 shrink-0 rounded-full ${STATUS_DOT[m.item.status] || STATUS_DOT.unknown}`} />
          </div>
          <div className="mt-0.5 text-base font-semibold text-gray-900 tabular-nums">{m.fmt(m.item.p75)}</div>
          <div className="text-[11px] text-gray-400 tabular-nums">{m.target}</div>
        </div>
      ))}
    </div>
  )
}

const PROVIDER_COLORS: Record<string, string> = {
  polar: "#0062ff",
  stripe: "#635bff",
  lemonsqueezy: "#eab308",
  custom: "#10b981",
}

function providerLabel(name: string, t: (k: string) => string) {
  switch (name) {
    case "polar": return "Polar"
    case "stripe": return "Stripe"
    case "lemonsqueezy": return "Lemon Squeezy"
    case "custom": return t("自定义")
    default: return name
  }
}

function formatTimeToBuy(sec: number, t: (k: string, params?: Record<string, string | number>) => string) {
  if (sec < 0) return "—"
  const days = Math.floor(sec / 86400)
  if (days >= 1) return t("{0} 天", { 0: days })
  return t("当天")
}

function formatRevenueDate(ts: number, locale: string) {
  if (!ts) return "—"
  return new Intl.DateTimeFormat(intlLocale(locale), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(new Date(ts * 1000))
}

function RevenueMetricGrid({
  revenue,
  locale,
  number,
  t,
}: {
  revenue: RevenueReport
  locale: string
  number: Intl.NumberFormat
  t: (k: string) => string
}) {
  return (
    <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
      <CompactStatCell
        label={`${t("累计收入")} (${revenue.currency})`}
        value={revenue.totalRevenue.toLocaleString(intlLocale(locale), { minimumFractionDigits: 2, maximumFractionDigits: 2 })}
        sub={`AOV ${revenue.aov.toFixed(2)}`}
      />
      <CompactStatCell
        label={t("客户数")}
        value={number.format(revenue.customersCount || revenue.payingVisitors)}
        sub={`${number.format(revenue.orders)} ${t("单")}`}
      />
      <CompactStatCell
        label={t("人均消费")}
        value={`${(revenue.avgSpend || revenue.aov).toFixed(2)} ${revenue.currency}`}
        sub={`RPV ${revenue.rpv.toFixed(2)}`}
      />
      <CompactStatCell
        label={t("复购客户")}
        value={number.format(revenue.repeatCustomers || 0)}
      />
      <CompactStatCell
        label={t("站内归因")}
        value={number.format(revenue.attributedCustomers || 0)}
      />
    </div>
  )
}

function ProviderBreakdownStrip({
  providers,
  totalRevenue,
  currency,
  number,
  t,
}: {
  providers: RevenueBreakdown[]
  totalRevenue: number
  currency: string
  number: Intl.NumberFormat
  t: (k: string) => string
}) {
  if (!providers?.length || totalRevenue <= 0) return null
  return (
    <div className="space-y-2">
      <div className="revenue-provider-bar" role="presentation">
        {providers.map(p => {
          const share = Math.max(2, (p.revenue / totalRevenue) * 100)
          return (
            <span
              key={p.name}
              className="revenue-provider-seg"
              style={{ width: `${share}%`, background: PROVIDER_COLORS[p.name] || PROVIDER_COLORS.custom }}
            />
          )
        })}
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs">
        {providers.map(p => {
          const pct = Math.round((p.revenue / totalRevenue) * 100)
          return (
            <div key={p.name} className="inline-flex items-center gap-1.5 text-gray-700 tabular-nums">
              <span className="size-2 shrink-0 rounded-full" style={{ background: PROVIDER_COLORS[p.name] || PROVIDER_COLORS.custom }} />
              <strong className="font-medium text-gray-900">{providerLabel(p.name, t)}</strong>
              <span>{p.revenue.toFixed(2)} {currency}</span>
              <span className="text-gray-400">· {number.format(p.orders)} {t("单")} · {pct}%</span>
            </div>
          )
        })}
      </div>
    </div>
  )
}

function CustomersTable({
  customers,
  currency,
  locale,
  limit,
  t,
}: {
  customers: RevenueCustomer[]
  currency: string
  locale: string
  limit?: number
  t: (k: string, params?: Record<string, string | number>) => string
}) {
  const visible = limit ? customers.slice(0, limit) : customers
  if (!visible.length) {
    return (
      <div className="flex min-h-20 items-center justify-center rounded-lg border border-dashed border-gray-200 px-3 text-center text-xs text-gray-500">
        {t("暂无客户归因记录")}
      </div>
    )
  }
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-xs tabular-nums">
        <thead>
          <tr className="border-b border-gray-100 text-gray-500">
            <th className="py-1.5 pe-3 font-medium">{t("客户")}</th>
            <th className="py-1.5 pe-3 font-medium">{t("来源")}</th>
            <th className="py-1.5 pe-3 text-end font-medium">{t("访问次数")}</th>
            <th className="py-1.5 pe-3 font-medium">{t("转化周期")}</th>
            <th className="py-1.5 pe-3 font-medium">{t("购买项目")}</th>
            <th className="py-1.5 pe-3 text-end font-medium">{t("订单")}</th>
            <th className="py-1.5 pe-3 text-end font-medium">{t("消费")}</th>
            <th className="py-1.5 text-end font-medium">{t("最近购买")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-gray-100">
          {visible.map(c => (
            <tr key={c.id}>
              <td className="py-2 pe-3">
                <div className="flex items-center gap-1.5 font-medium text-gray-900">
                  {c.country ? <CountryFlag code={c.country} /> : null}
                  <span className="max-w-[10rem] truncate">{c.name}</span>
                </div>
                {c.email && c.email !== c.name ? <div className="max-w-[12rem] truncate text-[11px] text-gray-400">{c.email}</div> : null}
              </td>
              <td className="py-2 pe-3">
                {c.attributed ? (
                  <ReportValue kind="source" name={c.source} />
                ) : (
                  <span className="text-gray-400">{t("未归因")}</span>
                )}
              </td>
              <td className="py-2 pe-3 text-end text-gray-700">{c.attributed ? c.visits : "—"}</td>
              <td className="py-2 pe-3 text-gray-700">{formatTimeToBuy(c.timeToBuySec, t)}</td>
              <td className="py-2 pe-3">
                <span className="max-w-[9rem] truncate text-gray-700">{c.product || providerLabel(c.provider, t)}</span>
              </td>
              <td className="py-2 pe-3 text-end text-gray-700">{c.orders}</td>
              <td className="py-2 pe-3 text-end font-semibold text-gray-900">{c.spent.toFixed(2)} {currency}</td>
              <td className="py-2 text-end text-gray-500 whitespace-nowrap">{formatRevenueDate(c.lastPurchase, locale)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function VisitorsProfileTable({
  rows,
  locale,
  limit,
  t,
}: {
  rows: RecentVisitor[]
  locale: string
  limit?: number
  t: (k: string, params?: Record<string, string | number>) => string
}) {
  const visible = limit ? rows.slice(0, limit) : rows
  if (!visible.length) {
    return (
      <div className="flex min-h-24 items-center justify-center rounded-lg border border-dashed border-gray-200 px-3 text-center text-xs text-gray-500">
        {t("这个时间范围内没有访客")}
      </div>
    )
  }
  const fmtLast = (iso: string) => new Intl.DateTimeFormat(intlLocale(locale), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(new Date(iso))
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-xs tabular-nums">
        <thead>
          <tr className="border-b border-gray-100 text-gray-500">
            <th className="py-1.5 pe-3 font-medium">{t("匿名访客")}</th>
            <th className="py-1.5 pe-3 font-medium">{t("来源")}</th>
            <th className="py-1.5 pe-3 font-medium">{t("国家/地区")}</th>
            <th className="py-1.5 pe-3 font-medium">{t("类型")}</th>
            <th className="py-1.5 pe-3 text-end font-medium">{t("访问次数")}</th>
            <th className="py-1.5 pe-3 text-end font-medium">{t("来访天数")}</th>
            <th className="py-1.5 pe-3 text-end font-medium">{t("停留时长")}</th>
            <th className="py-1.5 pe-3 font-medium">{t("滚动")}</th>
            <th className="py-1.5 text-end font-medium">{t("最后活动")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-gray-100">
          {visible.map(v => {
            const scrollPct = v.maxScroll != null && v.maxScroll >= 0 ? v.maxScroll : null
            return (
              <tr key={v.id}>
                <td className="py-2 pe-3">
                  <div className="flex items-center gap-1.5">
                    <span className={`recent-visitor-dot shrink-0 ${v.active ? "is-active" : ""}`} />
                    <span className="font-mono font-medium text-gray-900">{v.id.slice(-8)}</span>
                    {v.likelyBot ? <span className="visitor-bot-pill">{t("疑似爬虫")}</span> : null}
                  </div>
                </td>
                <td className="py-2 pe-3">
                  {isDirectSource(v.source) ? (
                    <span className="text-gray-500">{t("直接访问")}</span>
                  ) : (
                    <ReportValue kind="source" name={v.source} />
                  )}
                </td>
                <td className="py-2 pe-3">
                  <span className="inline-flex items-center gap-1.5 text-gray-700">
                    {v.country ? <CountryFlag code={v.country} /> : null}
                    <span className="truncate">{countryName(v.country, locale)}</span>
                  </span>
                </td>
                <td className="py-2 pe-3">
                  <span className={`visitor-type-pill ${v.returning ? "is-returning" : ""}`}>{t(v.returning ? "回访" : "新访客")}</span>
                </td>
                <td className="py-2 pe-3 text-end text-gray-700">{v.visits || 1}</td>
                <td className="py-2 pe-3 text-end text-gray-700">{v.daysVisited || 1}</td>
                <td className="py-2 pe-3 text-end text-gray-700">{formatDuration(v.durationSec || 0)}</td>
                <td className="py-2 pe-3">
                  {scrollPct !== null ? (
                    <span className="visitor-scroll-cell">
                      <span className="visitor-scroll-bar" aria-hidden="true"><i style={{ width: `${scrollPct}%` }} /></span>
                      <span>{scrollPct}%</span>
                    </span>
                  ) : "—"}
                </td>
                <td className="py-2 text-end text-gray-500 whitespace-nowrap">
                  {v.active ? <span className="font-medium text-green-600">{t("在线")}</span> : fmtLast(v.lastSeen)}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function DialogHeader({
  titleId,
  title,
  closeLabel,
  onClose,
  extra,
}: {
  titleId: string
  title: ReactNode
  closeLabel: string
  onClose: () => void
  extra?: ReactNode
}) {
  return (
    <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
      <h2 id={titleId} className="dialog-heading min-w-0 text-gray-900">{title}</h2>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        {extra}
        <button
          type="button"
          className="squircle ui-icon-button text-gray-400 hover:text-gray-600"
          aria-label={closeLabel}
          onClick={onClose}
        >
          <UIIcon name="close" className="size-[1.125rem]" />
        </button>
      </div>
    </div>
  )
}

export function IntelligenceHub({
  plugins,
  base,
  domain,
  search,
  asOf,
  readonly,
  initialRevenue,
  onCurrency,
  onPickPage,
}: {
  base: string
  domain: string
  search: DashSearch
  asOf: number
  readonly: boolean
  plugins: string[]
  initialRevenue?: RevenueReport | null
  onCurrency?: (currency: string) => void
  onPickPage?: (pathname: string) => void
}) {
  const { t, locale } = useT()
  const number = useMemo(() => new Intl.NumberFormat(intlLocale(locale)), [locale])
  const dialogTitleId = useId()
  const tabsElement = useRef<HTMLDivElement>(null)
  const visibleTabs = useMemo(() => TABS.filter(({id})=>{
    if (id==="visitors") return !readonly && plugins.includes("product")
    return plugins.includes(id==="geo" ? "bots" : id)
  }), [readonly,plugins])

  const [tab, setTab] = useState<HubTab>(visibleTabs[0].id)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")

  const [dialog, setDialog] = useState<HubDialog>(null)
  const [dialogError, setDialogError] = useState("")

  const [aiInsights, setAiInsights] = useState<AIInsightsReport | null>(null)
  const [aiBots, setAiBots] = useState<AIBotsReport | null>(null)
  const [geoAudit, setGeoAudit] = useState<GEOAuditReport | null>(null)
  const [geoRunning, setGeoRunning] = useState(false)
  const [geoFix, setGeoFix] = useState<GEOFixAssets | null>(null)
  const [geoFixLoading, setGeoFixLoading] = useState(false)
  const [geoFixTab, setGeoFixTab] = useState<GEOFixTab>("llms")
  const { copied: copiedFix, copy: copyFix } = useClipboardFeedback(2000)
  const [vitals, setVitals] = useState<VitalsReport | null>(null)
  const [revenue, setRevenue] = useState<RevenueReport | null>(null)
  const [visitorsData, setVisitorsData] = useState<VisitorsSnapshot | null>(null)
  const [visitorWindow, setVisitorWindow] = useState<"24h" | "7d" | "30d">("7d")
  const [seo, setSeo] = useState<SEOOverviewResponse | null>(null)
  const [seoReload, setSeoReload] = useState(0)
  const activeRevenue = initialRevenue ?? revenue

  const [summary, setSummary] = useState<AISummaryResult | null>(null)
  const [summaryBusy, setSummaryBusy] = useState(false)
  const [aiSummaryBusy, setAiSummaryBusy] = useState(false)

  const [botAnalysis, setBotAnalysis] = useState<BotAnalysisResult | null>(null)
  const [botAnalyzing, setBotAnalyzing] = useState(false)
  const [botAIAnalyzing, setBotAIAnalyzing] = useState(false)

  const queryKey = JSON.stringify(search)
  const hasInitialRevenue = initialRevenue !== undefined
  const loadedScopes = useRef(new Set<string>())

  useEffect(() => {
    setSummary(null)
    setBotAnalysis(null)
    setAiInsights(null)
    setAiBots(null)
    setVitals(null)
    setRevenue(null)
    setSeo(null)
    setGeoFix(null)
    setDialog(null)
    setDialogError("")
    for (const k of [...loadedScopes.current]) {
      if (!k.startsWith("geo:") && !k.startsWith("visitors:")) loadedScopes.current.delete(k)
    }
  }, [base, queryKey])

  useEffect(() => {
    setError("")
  }, [tab, base, queryKey])

  useEffect(() => {
    const controller = new AbortController()
    const fetchKey =
      tab === "geo" ? `geo:${base}`
      : tab === "visitors" ? `visitors:${domain}|${visitorWindow}`
      : `${tab}:${base}|${queryKey}`
    const firstLoad = !loadedScopes.current.has(fetchKey)
    if (firstLoad) {
      setLoading(true)
      setError("")
    }
    const finish = () => {
      loadedScopes.current.add(fetchKey)
      setError("")
      setLoading(false)
    }
    const fail = (err: unknown) => {
      if (controller.signal.aborted) return
      if (firstLoad) setError(err instanceof Error ? err.message : "加载失败")
      setLoading(false)
    }
    if (tab === "ai") {
      void siteAIInsightsFn(base, search, controller.signal).then(res => {
        if (!controller.signal.aborted) { setAiInsights(res); finish() }
      }, fail)
    } else if (tab === "bots") {
      void siteAIBotsFn(base, search, controller.signal).then(res => {
        if (!controller.signal.aborted) { setAiBots(res); finish() }
      }, fail)
    } else if (tab === "geo") {
      void siteGEOAuditFn(base, controller.signal).then(res => {
        if (!controller.signal.aborted) { setGeoAudit(res.report); finish() }
      }, fail)
    } else if (tab === "vitals") {
      void siteVitalsFn(base, search, controller.signal).then(res => {
        if (!controller.signal.aborted) { setVitals(res); finish() }
      }, fail)
    } else if (tab === "revenue") {
      if (hasInitialRevenue) {
        setError("")
        setLoading(false)
      } else {
        void siteRevenueFn(base, search, controller.signal).then(res => {
          if (!controller.signal.aborted) { setRevenue(res); finish() }
        }, fail)
      }
    } else if (tab === "visitors") {
      if (readonly) {
        setLoading(false)
      } else {
        void recentVisitorsFn({ data: { domain, window: visitorWindow } }).then(res => {
          if (!controller.signal.aborted) { setVisitorsData(res); finish() }
        }, fail)
      }
    } else {
      void siteSEOOverviewFn(base, search, controller.signal).then(res => {
        if (!controller.signal.aborted) { setSeo(res); finish() }
      }, fail)
    }
    return () => controller.abort()
  }, [tab, base, domain, queryKey, asOf, seoReload, visitorWindow, hasInitialRevenue, readonly])

  function openDialog(next: HubDialog) {
    setDialogError("")
    setDialog(next)
  }

  function closeDialog() {
    setDialogError("")
    setDialog(null)
  }

  function openTabExpandDialog() {
    switch (tab) {
      case "ai": openDialog("aiDetail"); break
      case "bots": openDialog("botsDetail"); break
      case "geo": openDialog("geoDetail"); break
      case "vitals": openDialog("vitalsDetail"); break
      case "revenue": openDialog("revenueDetail"); break
      case "visitors": openDialog("visitorsDetail"); break
      case "seo": openDialog("seoWorkspace"); break
    }
  }

  async function runGeoAudit() {
    if (readonly || geoRunning) return
    setGeoRunning(true)
    setDialogError("")
    try {
      const res = await runSiteGEOAuditFn(domain)
      setGeoAudit(res.report)
      setGeoFix(null)
      showToast("GEO 体检已完成")
    } catch (err) {
      const msg = err instanceof Error ? err.message : "体检失败"
      if (dialog !== null) setDialogError(msg)
      else showToast(msg, "error")
    } finally {
      setGeoRunning(false)
    }
  }

  async function openGeoFixDialog() {
    if (geoFixLoading) return
    setDialogError("")
    setGeoFixLoading(true)
    try {
      const res = await siteGEOFixFn(base)
      setGeoFix(res)
      setGeoFixTab("llms")
      setDialog("geoFix")
    } catch (err) {
      const msg = err instanceof Error ? err.message : "生成失败"
      if (dialog !== null) setDialogError(msg)
      else showToast(msg, "error")
    } finally {
      setGeoFixLoading(false)
    }
  }

  async function runAISummary(mode: "builtin" | "llm") {
    if (readonly || summaryBusy || aiSummaryBusy) return
    const setBusy = mode === "llm" ? setAiSummaryBusy : setSummaryBusy
    const startedAt = Date.now()
    setDialogError("")
    setBusy(true)
    try {
      const res = await siteAISummaryFn(domain, {
        period: search.period,
        from: search.from,
        to: search.to,
        locale,
        mode,
      })
      await ensureMinSpin(startedAt)
      setSummary(res)
      setDialog("summary")
    } catch (err) {
      const msg = err instanceof Error ? err.message : "生成失败"
      if (dialog !== null) setDialogError(msg)
      else showToast(msg, "error")
    } finally {
      setBusy(false)
    }
  }

  async function runBotAnalyze(mode: "builtin" | "llm") {
    if (readonly || botAnalyzing || botAIAnalyzing) return
    const setBusy = mode === "llm" ? setBotAIAnalyzing : setBotAnalyzing
    const startedAt = Date.now()
    setDialogError("")
    setBusy(true)
    try {
      const res = await analyzeSiteBotsFn(domain, {
        period: search.period,
        from: search.from,
        to: search.to,
        target: loadSavedBotTarget(domain),
        locale,
        mode,
      })
      await ensureMinSpin(startedAt)
      setBotAnalysis(res)
      setDialog("botDefense")
    } catch (err) {
      const msg = err instanceof Error ? err.message : "分析失败"
      if (dialog !== null) setDialogError(msg)
      else showToast(msg, "error")
    } finally {
      setBusy(false)
    }
  }

  const aiChannelBarRows = useMemo<CompactRow[]>(() => {
    if (!aiInsights) return []
    const topCh = aiInsights.channels.slice(0, 5)
    const max = topCh.reduce((m, r) => Math.max(m, r.visitors), 1)
    return topCh.map(c => ({
      key: c.channel,
      label: reportValueLabel("channel", c.channel, locale),
      pct: (c.visitors / max) * 100,
      meta: `${numberShort(c.visitors)} · ${c.conversionRate.toFixed(1)}%`,
    }))
  }, [aiInsights, locale])

  const aiLandingBarRows = useMemo<CompactRow[]>(() => {
    if (!aiInsights || !aiInsights.aiLandingPages.length) return []
    const top = aiInsights.aiLandingPages.slice(0, 5)
    const max = top.reduce((m, r) => Math.max(m, r.visitors), 1)
    return top.map(p => ({
      key: p.path,
      label: p.path,
      mono: true,
      pct: (p.visitors / max) * 100,
      meta: `${number.format(p.visitors)} · ${p.conversionRate.toFixed(1)}%`,
      onClick: onPickPage ? () => onPickPage(p.path) : undefined,
    }))
  }, [aiInsights, number, onPickPage])

  const botCardRows = useMemo<CompactRow[]>(() => {
    if (!aiBots) return []
    const top = aiBots.byBot.slice(0, 5)
    const max = top.reduce((m, r) => Math.max(m, r.hits), 1)
    return top.map(b => ({
      key: b.bot,
      label: b.bot,
      pct: (b.hits / max) * 100,
      badge: (
        <>
          <span className="truncate text-[11px] text-gray-400">{b.vendor}</span>
          {b.verified > 0 ? <span className="rounded bg-green-500/10 px-1 py-0.5 text-[10px] text-green-600">{t("已核验")} {b.verified}</span> : null}
          {b.spoof > 0 ? <span className="rounded bg-amber-500/10 px-1 py-0.5 text-[10px] text-amber-600">{t("存疑")} {b.spoof}</span> : null}
        </>
      ),
      meta: number.format(b.hits),
    }))
  }, [aiBots, number, t])

  const botPageBarRows = useMemo<CompactRow[]>(() => {
    if (!aiBots) return []
    const top = aiBots.byPage.slice(0, 5)
    const max = top.reduce((m, r) => Math.max(m, r.value), 1)
    return top.map(p => ({
      key: p.name,
      label: p.name,
      mono: true,
      pct: (p.value / max) * 100,
      meta: number.format(p.value),
    }))
  }, [aiBots, number])

  const botSearchUserHits = useMemo(() => {
    if (!aiBots) return 0
    return aiBots.byCategory
      .filter(c => c.category === "search" || c.category === "user")
      .reduce((sum, c) => sum + c.hits, 0)
  }, [aiBots])

  const revenueCardRows = useMemo<CompactRow[]>(() => {
    if (!activeRevenue) return []
    const items = activeRevenue.byChannel.length ? activeRevenue.byChannel : activeRevenue.bySource
    const kind = activeRevenue.byChannel.length ? "channel" : "source"
    const top = items.slice(0, 5)
    const max = top.reduce((m, r) => Math.max(m, r.revenue), 1)
    return top.map(item => ({
      key: item.name,
      label: item.name.toLowerCase() === "unattributed" ? t("未归因") : reportValueLabel(kind, item.name, locale),
      pct: (item.revenue / max) * 100,
      meta: `${item.revenue.toFixed(2)} ${activeRevenue.currency} · ${item.orders} ${t("单")}`,
    }))
  }, [activeRevenue, locale, t])

  const revenuePageBarRows = useMemo<CompactRow[]>(() => {
    if (!activeRevenue) return []
    const top = activeRevenue.byPage.slice(0, 5)
    const max = top.reduce((m, r) => Math.max(m, r.revenue), 1)
    return top.map(item => ({
      key: item.name,
      label: item.name === "Unattributed" ? t("未归因") : item.name,
      mono: true,
      pct: (item.revenue / max) * 100,
      meta: `${item.revenue.toFixed(2)} ${activeRevenue.currency} · ${item.orders} ${t("单")}`,
      onClick: onPickPage && item.name !== "Unattributed" ? () => onPickPage(item.name) : undefined,
    }))
  }, [activeRevenue, t, onPickPage])

  const seoSummaryInfo = useMemo(() => {
    if (!seo) return { connectedCount: 0, engines: [] as Array<{ id: string; brand: BrandName; label: string; connected: boolean; visitors: number }>, rows: [] as CompactRow[], engineRows: [] as CompactRow[] }
    const connectedCount = [seo.connected.google, seo.connected.bing, seo.connected.yandex, seo.connected.baidu, seo.connected.indexNow].filter(Boolean).length
    const organicByEngine = new Map(seo.organicEngines.map(e => [e.engine, e]))
    const engines: Array<{ id: string; brand: BrandName; label: string; connected: boolean; visitors: number }> = [
      { id: "google", brand: "google", label: "Google", connected: seo.connected.google, visitors: organicByEngine.get("google")?.visitors ?? 0 },
      { id: "bing", brand: "bing", label: "Bing", connected: seo.connected.bing, visitors: organicByEngine.get("bing")?.visitors ?? 0 },
      { id: "yandex", brand: "yandex", label: "Yandex", connected: seo.connected.yandex, visitors: organicByEngine.get("yandex")?.visitors ?? 0 },
      { id: "baidu", brand: "baidu", label: t("百度"), connected: seo.connected.baidu, visitors: organicByEngine.get("baidu")?.visitors ?? 0 },
      { id: "duckduckgo", brand: "duckduckgo", label: "DuckDuckGo", connected: seo.duckDuckGo.bingConnected || seo.duckDuckGo.indexNowConnected, visitors: seo.duckDuckGo.visitors ?? 0 },
    ]
    const topEng = seo.organicEngines.slice(0, 5)
    const engMax = topEng.reduce((m, e) => Math.max(m, e.visitors), 1)
    const engineRows: CompactRow[] = topEng.map(e => ({
      key: e.engine,
      label: e.engine,
      pct: (e.visitors / engMax) * 100,
      meta: `${number.format(e.visitors)} ${t("访客")} · ${e.conversionRate.toFixed(1)}%`,
    }))
    let kws: SEOKeywordRow[] = seo.opportunities.quickWins
    if (!kws.length) {
      kws = seo.providers.google?.keywords?.length
        ? seo.providers.google.keywords
        : seo.providers.bing?.keywords?.length
          ? seo.providers.bing.keywords
          : seo.providers.yandex?.keywords?.length
            ? seo.providers.yandex.keywords
            : (seo.latestImport?.rows ?? [])
    }
    const topKws = kws.slice(0, 5)
    const kwMax = topKws.reduce((m, r) => Math.max(m, r.clicks || r.impressions || 0), 1)
    const rows: CompactRow[] = topKws.map(k => ({
      key: k.query,
      label: k.query,
      pct: ((k.clicks || k.impressions || 0) / kwMax) * 100,
      meta: `#${k.position !== null ? k.position.toFixed(1) : "—"} · ${k.impressions !== null ? `${number.format(k.impressions)} ${t("展现")}` : number.format(k.clicks)}`,
    }))
    return { connectedCount, engines, rows, engineRows }
  }, [seo, number, t])

  const activeDataMissing =
    (tab === "ai" && !aiInsights) ||
    (tab === "bots" && !aiBots) ||
    (tab === "geo" && !geoAudit) ||
    (tab === "vitals" && !vitals) ||
    (tab === "revenue" && !activeRevenue) ||
    (tab === "visitors" && !visitorsData) ||
    (tab === "seo" && !seo)

  const canExpandTab =
    (tab === "ai" && !!aiInsights) ||
    (tab === "bots" && !!aiBots) ||
    (tab === "geo" && !!geoAudit) ||
    (tab === "vitals" && !!vitals) ||
    (tab === "revenue" && !!activeRevenue) ||
    (tab === "visitors" && !!visitorsData) ||
    (tab === "seo" && !!seo)

  const currentDialogTitle = (() => {
    switch (dialog) {
      case "summary":
        return summary?.mode === "llm" ? (
          <span className="inline-flex items-center gap-2">
            <AISparkleBadge />
            <span>{t("AI 诊断摘要")}</span>
          </span>
        ) : t("智能数据分析摘要")
      case "botDefense": return t("AI 爬虫拦截方案")
      case "aiDetail": return t("AI 流量质量详情")
      case "botsDetail": return t("AI 爬虫详情")
      case "geoDetail": return t("GEO 完整体检报告")
      case "geoFix": return t("GEO 一键修复资产")
      case "vitalsDetail": return t("Web Vitals 详情")
      case "revenueDetail": return t("收入归因详情")
      case "visitorsDetail": return t("访客画像")
      case "seoWorkspace": return t("SEO 与关键词")
      default: return ""
    }
  })()

  const geoFixContent = !geoFix ? ""
    : geoFixTab === "llms" ? geoFix.llmsTxt
    : geoFixTab === "jsonld" ? geoFix.jsonLd
    : geoFixTab === "robots" ? geoFix.robotsTxt
    : geoFix.agentPrompt

  return (
    <Surface inset as="section" className="report-card intelligence-hub relative flex min-w-0 w-full flex-col bg-white">
      <div className="report-heading flex w-full justify-between border-b border-gray-200">
        <div ref={tabsElement} className="report-tabs flex items-baseline gap-x-3.5 text-xs font-medium text-gray-500" role="tablist" aria-label={t("AI 与全栈洞察")}>
          {visibleTabs.map(item => {
            const selected = tab === item.id
            return (
              <div key={item.id} className="report-tab">
                <button
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  aria-pressed={selected}
                  className="squircle report-tab-trigger group/tab relative rounded-sm"
                  onClick={() => setTab(item.id)}
                >
                  <span className={`truncate text-start text-xs uppercase ${selected ? "font-bold tracking-[-.01em] text-gray-900" : "font-semibold text-gray-500 group-hover/tab:text-gray-800"}`}>
                    {t(item.label)}
                  </span>
                </button>
              </div>
            )
          })}
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {tab === "ai" && aiInsights ? (
            <>
              {summary ? (
                <button
                  type="button"
                  className="squircle inline-flex items-center gap-1.5 rounded-md bg-gray-100 px-2.5 py-1 text-xs font-medium text-gray-700 hover:text-gray-900"
                  onClick={() => openDialog("summary")}
                >
                  <UIIcon name="sparkles" className="size-3.5" />
                  <span>{t("查看摘要")}</span>
                </button>
              ) : null}
              {!readonly ? (
                <SplitActionPair
                  builtinLabel={t(summary ? "重新生成洞察" : "生成智能洞察")}
                  builtinBusy={summaryBusy}
                  aiLabel={t("AI 分析")}
                  aiBusyLabel={t("AI 分析中")}
                  aiBusy={aiSummaryBusy}
                  onBuiltin={() => void runAISummary("builtin")}
                  onAI={() => void runAISummary("llm")}
                />
              ) : null}
            </>
          ) : tab === "bots" && aiBots ? (
            <>
              {botAnalysis ? (
                <button
                  type="button"
                  className="squircle inline-flex items-center gap-1.5 rounded-md bg-gray-100 px-2.5 py-1 text-xs font-medium text-gray-700 hover:text-gray-900"
                  onClick={() => openDialog("botDefense")}
                >
                  <UIIcon name="shield" className="size-3.5" />
                  <span>{t("查看方案")}</span>
                </button>
              ) : null}
              {!readonly ? (
                <SplitActionPair
                  builtinLabel={t(botAnalysis ? "重新生成拦截方案" : "生成拦截方案")}
                  builtinBusy={botAnalyzing}
                  aiLabel={t("AI 分析")}
                  aiBusyLabel={t("AI 分析中")}
                  aiBusy={botAIAnalyzing}
                  onBuiltin={() => void runBotAnalyze("builtin")}
                  onAI={plugins.includes("ai") ? () => void runBotAnalyze("llm") : undefined}
                />
              ) : null}
            </>
          ) : tab === "geo" ? (
            <>
              {geoAudit ? (
                <ActionButton type="button" className="btn btn-secondary btn-sm" onClick={() => openDialog("geoDetail")}>
                  {t("完整报告")}
                </ActionButton>
              ) : null}
              <ActionButton type="button" className="btn btn-secondary btn-sm" loading={geoFixLoading} onClick={() => void openGeoFixDialog()}>
                {t("生成修复文件")}
              </ActionButton>
              {!readonly ? (
                <ActionButton type="button" className="btn btn-primary btn-sm" loading={geoRunning} onClick={() => void runGeoAudit()}>
                  {t("立即体检")}
                </ActionButton>
              ) : null}
            </>
          ) : tab === "seo" && seo ? (
            <>
              {!readonly ? (
                <ActionLink className="btn btn-secondary btn-sm" to="/sites/$domain/settings/seo" params={{ domain }}>
                  {t("配置搜索引擎")}
                </ActionLink>
              ) : null}
              <ActionButton type="button" className="btn btn-primary btn-sm" onClick={() => openDialog("seoWorkspace")}>
                {t("打开工作台")}
              </ActionButton>
            </>
          ) : null}
          {canExpandTab ? (
            <button
              type="button"
              className="squircle ui-icon-button relative rounded text-gray-500 transition-colors duration-150 hover:text-gray-600"
              title={t("查看详情")}
              aria-label={t("查看详情")}
              onClick={openTabExpandDialog}
            >
              <UIIcon name="expand" className="size-4" />
            </button>
          ) : null}
        </div>
      </div>

      <div className="flex min-h-0 flex-1 flex-col pt-3">
        {error ? (
          <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
            <p role="alert" className="text-sm text-red-600">{t(error)}</p>
          </div>
        ) : loading && activeDataMissing ? (
          <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
            <p className="text-sm text-gray-500">{t("加载中…")}</p>
          </div>
        ) : null}

        {tab === "ai" && aiInsights ? (
          <div className="flex flex-1 flex-col gap-4">
            <div className="grid grid-cols-2 gap-2.5 lg:grid-cols-4">
              <CompactStatCell
                label={t("AI 访客")}
                value={number.format(aiInsights.summary.aiVisitors)}
                sub={`${aiInsights.summary.aiSharePct.toFixed(1)}%`}
              />
              <CompactStatCell
                label={t("AI 转化率")}
                value={`${aiInsights.summary.aiConversionRate.toFixed(1)}%`}
                sub={`${t("全站")} ${aiInsights.summary.overallConversionRate.toFixed(1)}%`}
              />
              <CompactStatCell
                label={t("平均停留")}
                value={formatDuration(aiInsights.summary.aiAvgDuration)}
                sub={`${t("全站")} ${formatDuration(aiInsights.summary.overallAvgDuration)}`}
              />
              <CompactStatCell
                label={t("活跃 AI 入口数")}
                value={number.format(aiInsights.aiSources.length)}
              />
            </div>

            <div className="grid gap-4 lg:grid-cols-2">
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">{t("各渠道流量质量对比")}</div>
                {aiChannelBarRows.length ? (
                  <CompactBarList rows={aiChannelBarRows} />
                ) : (
                  <div className="flex min-h-24 items-center justify-center text-xs text-gray-500">{t("暂无数据")}</div>
                )}
              </div>
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">{t("AI 最常推荐的落地页")}</div>
                {aiLandingBarRows.length ? (
                  <CompactBarList rows={aiLandingBarRows} />
                ) : (
                  <div className="flex min-h-24 items-center justify-center text-xs text-gray-500">{t("暂无 AI 推荐落地页记录")}</div>
                )}
              </div>
            </div>

            <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
              <button type="button" className="text-xs font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("aiDetail")}>
                {t("查看详情")}
              </button>
            </div>
          </div>
        ) : null}

        {tab === "bots" && aiBots ? (
          <div className="flex flex-1 flex-col gap-4">
            <div className="grid grid-cols-2 gap-2.5 lg:grid-cols-4">
              <CompactStatCell label={t("总抓取")} value={number.format(aiBots.totalHits)} />
              <CompactStatCell label={t("已核验")} value={number.format(aiBots.verifiedHits)} />
              <CompactStatCell label={t("存疑")} value={number.format(aiBots.spoofHits)} />
              <CompactStatCell label={t("AI 搜索 / 实时引用")} value={number.format(botSearchUserHits)} />
            </div>

            {botCardRows.length || botPageBarRows.length ? (
              <div className="grid gap-4 lg:grid-cols-2">
                <div className="space-y-1.5">
                  <div className="text-xs font-medium text-gray-500">{t("爬虫与 Agent 分布")}</div>
                  {botCardRows.length ? (
                    <CompactBarList rows={botCardRows} />
                  ) : (
                    <div className="flex min-h-24 items-center justify-center text-xs text-gray-500">{t("暂无数据")}</div>
                  )}
                </div>
                <div className="space-y-1.5">
                  <div className="text-xs font-medium text-gray-500">{t("最受 AI 青睐的抓取路径")}</div>
                  {botPageBarRows.length ? (
                    <CompactBarList rows={botPageBarRows} />
                  ) : (
                    <div className="flex min-h-24 items-center justify-center text-xs text-gray-500">{t("暂无数据")}</div>
                  )}
                </div>
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center px-3 py-6 text-center text-xs text-gray-500">
                {t("暂无 AI 爬虫记录，可在「设置 → API」复制 Cloudflare Worker / Nginx 推送脚本。")}
              </div>
            )}

            <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
              <button type="button" className="text-xs font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("botsDetail")}>
                {t("查看详情")}
              </button>
            </div>
          </div>
        ) : null}

        {tab === "geo" ? (
          <div className="flex flex-1 flex-col gap-4">
            {geoAudit ? (
              <>
                <div className="grid grid-cols-2 gap-2.5 lg:grid-cols-4">
                  <CompactStatCell
                    label={t("GEO AI 就绪评分")}
                    value={<span className={geoAudit.score >= 80 ? "text-green-600" : geoAudit.score >= 55 ? "text-amber-600" : "text-red-600"}>{geoAudit.score}</span>}
                    sub="/ 100"
                  />
                  <CompactStatCell
                    label="/llms.txt"
                    value={geoAudit.llmsTxt.found ? t("已就绪") : t("未部署")}
                    sub={geoAudit.llmsTxt.found ? `${geoAudit.llmsTxt.lines} ${t("行")}` : undefined}
                  />
                  <CompactStatCell
                    label="robots & sitemap"
                    value={t(geoAudit.robots.found ? "robots 正常" : "缺少 robots")}
                    sub={t(geoAudit.sitemap.found ? "sitemap 正常" : "缺少 sitemap")}
                  />
                  <CompactStatCell
                    label={t("结构化 Schema")}
                    value={geoAudit.homepage.schemaTypes?.length ? geoAudit.homepage.schemaTypes.join(", ") : t("未检测到 JSON-LD")}
                  />
                </div>

                <div className="grid gap-4 lg:grid-cols-2">
                  <div className="space-y-1.5">
                    <div className="text-xs font-medium text-gray-500">{t("robots.txt AI 爬虫策略矩阵")}</div>
                    <div className="grid grid-cols-2 gap-1.5 text-xs">
                      {geoAudit.robots.bots.slice(0, 6).map(b => (
                        <div key={b.name} className="squircle flex items-center justify-between gap-2 rounded-lg border border-gray-100 px-2.5 py-1.5">
                          <span className="truncate font-medium text-gray-800">{b.name}</span>
                          <span className={b.status === "blocked" ? "text-red-600" : b.status === "allowed" ? "text-green-600" : "text-gray-400"}>
                            {t(b.status === "blocked" ? "已拦截" : b.status === "allowed" ? "已放行" : "默认允许")}
                          </span>
                        </div>
                      ))}
                    </div>
                  </div>
                  <div className="space-y-1.5">
                    <div className="text-xs font-medium text-gray-500">{t("诊断建议")}</div>
                    {geoAudit.issues.length ? (
                      <ul className="space-y-1.5 text-xs text-gray-700">
                        {geoAudit.issues.slice(0, 4).map(issue => (
                          <li key={issue.code} className="flex items-start gap-2">
                            <span className={`mt-1.5 size-1.5 shrink-0 rounded-full ${issue.severity === "high" ? "bg-red-500" : issue.severity === "medium" ? "bg-amber-500" : "bg-gray-400"}`} />
                            <span>{t(GEO_ISSUE_LABEL[issue.code] || issue.code)}</span>
                          </li>
                        ))}
                      </ul>
                    ) : (
                      <p className="text-xs text-green-600">{t("站点对各大 AI 搜索引擎与 Agent 非常友好，关键信号齐全。")}</p>
                    )}
                  </div>
                </div>

                <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
                  <button type="button" className="text-xs font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("geoDetail")}>
                    {t("完整报告")}
                  </button>
                </div>
              </>
            ) : !loading ? (
              <div className="flex flex-1 flex-col items-center justify-center px-4 py-6 text-center">
                <p className="max-w-md text-sm leading-relaxed text-gray-500">
                  {t("尚未运行 GEO 健康体检。点击「立即体检」，自动检测 /llms.txt、AI 爬虫 robots.txt 策略、重定向链与结构化数据。")}
                </p>
              </div>
            ) : null}
          </div>
        ) : null}

        {tab === "vitals" && vitals ? (
          <div className="flex flex-1 flex-col gap-4">
            <VitalsMetricGrid vitals={vitals} />

            {vitals.byDevice.length || vitals.byPage.length ? (
              <div className="grid gap-4 lg:grid-cols-2">
                <div className="space-y-1.5">
                  <div className="text-xs font-medium text-gray-500">{t("按设备端对比 (P75)")}</div>
                  {vitals.byDevice.length ? (
                    <table className="w-full text-left text-xs tabular-nums">
                      <thead>
                        <tr className="border-b border-gray-100 text-gray-500">
                          <th className="py-1.5 font-medium">{t("设备")}</th>
                          <th className="py-1.5 text-end font-medium">{t("样本")}</th>
                          <th className="py-1.5 text-end font-medium">LCP</th>
                          <th className="py-1.5 text-end font-medium">INP</th>
                          <th className="py-1.5 text-end font-medium">CLS</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-gray-100">
                        {vitals.byDevice.slice(0, 5).map(d => (
                          <tr key={d.device}>
                            <td className="py-1.5 font-medium text-gray-800">{reportValueLabel("device", d.device, locale)}</td>
                            <td className="py-1.5 text-end text-gray-600">{d.count}</td>
                            <td className="py-1.5 text-end text-gray-800">{d.lcp !== null ? `${Math.round(d.lcp)}ms` : "—"}</td>
                            <td className="py-1.5 text-end text-gray-800">{d.inp !== null ? `${Math.round(d.inp)}ms` : "—"}</td>
                            <td className="py-1.5 text-end text-gray-800">{d.cls !== null ? d.cls.toFixed(3) : "—"}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  ) : (
                    <div className="flex min-h-24 items-center justify-center text-xs text-gray-500">{t("暂无数据")}</div>
                  )}
                </div>

                <div className="space-y-1.5">
                  <div className="text-xs font-medium text-gray-500">{t("页面性能明细 (P75)")}</div>
                  {vitals.byPage.length ? (
                    <ul className="divide-y divide-gray-100 text-xs tabular-nums">
                      {vitals.byPage.slice(0, 5).map(p => (
                        <li key={p.path} className="flex items-center justify-between gap-2 py-1.5">
                          <span className="min-w-0 truncate font-mono text-gray-800">{p.path}</span>
                          <span className="shrink-0 text-gray-600">
                            LCP {p.lcp !== null ? `${Math.round(p.lcp)}ms` : "—"} · TTFB {p.ttfb !== null ? `${Math.round(p.ttfb)}ms` : "—"}
                          </span>
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <div className="flex min-h-24 items-center justify-center text-xs text-gray-500">{t("暂无数据")}</div>
                  )}
                </div>
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center py-6 text-xs text-gray-500">{t("暂无真实用户性能样本")}</div>
            )}

            <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
              <button type="button" className="text-xs font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("vitalsDetail")}>
                {t("查看详情")}
              </button>
            </div>
          </div>
        ) : null}

        {tab === "revenue" && activeRevenue ? (
          <div className="flex flex-1 flex-col gap-4">
            <RevenueCurrencyPicker report={activeRevenue} onChange={onCurrency} />
            <RevenueMetricGrid revenue={activeRevenue} locale={locale} number={number} t={t} />
            <ProviderBreakdownStrip
              providers={activeRevenue.byProvider || []}
              totalRevenue={activeRevenue.totalRevenue}
              currency={activeRevenue.currency}
              number={number}
              t={t}
            />

            {activeRevenue.customers?.length ? (
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">{t("客户消费归因")}</div>
                <CustomersTable customers={activeRevenue.customers} currency={activeRevenue.currency} locale={locale} limit={8} t={t} />
              </div>
            ) : revenueCardRows.length || revenuePageBarRows.length ? (
              <div className="grid gap-4 lg:grid-cols-2">
                <div className="space-y-1.5">
                  <div className="text-xs font-medium text-gray-500">{t(activeRevenue.byChannel.length ? "按渠道归因收入" : "按具体来源归因")}</div>
                  {revenueCardRows.length ? (
                    <CompactBarList rows={revenueCardRows} />
                  ) : (
                    <div className="flex min-h-24 items-center justify-center text-xs text-gray-500">{t("暂无数据")}</div>
                  )}
                </div>
                <div className="space-y-1.5">
                  <div className="text-xs font-medium text-gray-500">{t("按落地页归因收入")}</div>
                  {revenuePageBarRows.length ? (
                    <CompactBarList rows={revenuePageBarRows} />
                  ) : (
                    <div className="flex min-h-24 items-center justify-center text-xs text-gray-500">{t("暂无数据")}</div>
                  )}
                </div>
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center px-3 py-6 text-center text-xs text-gray-500">
                {t("暂无收入事件，在 plost.track(\"Purchase\", { revenue: 29 }) 中传入金额或接入 /api/v1/revenue 即可归因。")}
              </div>
            )}

            <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
              <button type="button" className="text-xs font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("revenueDetail")}>
                {t("查看详情")}
              </button>
            </div>
          </div>
        ) : null}

        {tab === "visitors" && visitorsData ? (
          <div className="flex flex-1 flex-col gap-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="grid flex-1 grid-cols-2 gap-2 sm:grid-cols-5">
                <CompactStatCell label={t("回访率")} value={`${visitorsData.returnRate}%`} />
                <CompactStatCell label={t("老访客")} value={number.format(visitorsData.returningCount)} />
                <CompactStatCell label={t("新访客")} value={number.format(visitorsData.newCount)} />
                <CompactStatCell label={t("当前在线")} value={number.format(visitorsData.online)} />
                <CompactStatCell label={t("平均滚动")} value={visitorsData.avgScroll >= 0 ? `${Math.round(visitorsData.avgScroll)}%` : "—"} />
              </div>
              <div className="squircle segmented-control flex shrink-0 rounded-md bg-gray-100 p-0.5" role="group" aria-label={t("时间范围")}>
                {(["24h", "7d", "30d"] as const).map(w => (
                  <button
                    key={w}
                    type="button"
                    aria-pressed={visitorWindow === w}
                    className="squircle rounded px-2.5 py-1 text-xs font-medium text-gray-600 hover:text-gray-900"
                    onClick={() => setVisitorWindow(w)}
                  >
                    {t(w === "24h" ? "近 24 小时" : w === "7d" ? "近 7 天" : "近 30 天")}
                  </button>
                ))}
              </div>
            </div>

            <VisitorsProfileTable rows={visitorsData.rows} locale={locale} limit={8} t={t} />

            <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
              <button type="button" className="text-xs font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("visitorsDetail")}>
                {t("查看详情")}
              </button>
            </div>
          </div>
        ) : null}

        {tab === "seo" && seo ? (
          <div className="flex flex-1 flex-col gap-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                {seoSummaryInfo.engines.map(eng => (
                  <div
                    key={eng.id}
                    className="squircle inline-flex items-center gap-1.5 rounded-lg border border-gray-200 px-2 py-1 text-xs text-gray-700"
                  >
                    <BrandIcon name={eng.brand} className="size-3.5" />
                    <span className="font-medium">{eng.label}</span>
                    <span className={`size-1.5 rounded-full ${eng.connected ? "bg-green-500" : "bg-gray-300"}`} />
                    {eng.visitors > 0 ? <span className="text-[11px] text-gray-500 tabular-nums">{numberShort(eng.visitors)}</span> : null}
                  </div>
                ))}
              </div>
              <span className="text-xs font-medium text-gray-500 tabular-nums">
                {t("已接入 {0} 个平台", { 0: seoSummaryInfo.connectedCount })}
              </span>
            </div>

            <div className="grid gap-4 lg:grid-cols-2">
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">{t("关键词")}</div>
                {seoSummaryInfo.rows.length ? (
                  <CompactBarList rows={seoSummaryInfo.rows} />
                ) : (
                  <div className="flex min-h-24 items-center justify-center rounded-lg border border-dashed border-gray-200 px-3 text-center text-xs text-gray-500">
                    {t("点击展开完整关键词表、SEO 机会词、CSV 导入与 URL 推送。")}
                  </div>
                )}
              </div>
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">{t("自然搜索引擎转化对比")}</div>
                {seoSummaryInfo.engineRows.length ? (
                  <CompactBarList rows={seoSummaryInfo.engineRows} />
                ) : (
                  <div className="flex min-h-24 items-center justify-center rounded-lg border border-dashed border-gray-200 px-3 text-center text-xs text-gray-500">
                    {t("暂无数据")}
                  </div>
                )}
              </div>
            </div>

            <div className="mt-auto flex items-center justify-between gap-2 border-t border-gray-100 pt-2.5 text-xs">
              <span className="truncate text-gray-500">{t("点击展开完整关键词表、SEO 机会词、CSV 导入与 URL 推送。")}</span>
              <button type="button" className="shrink-0 font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("seoWorkspace")}>
                {t("打开工作台")}
              </button>
            </div>
          </div>
        ) : null}
      </div>

      {dialog !== null ? (
        <ReportDialog
          className={`report-details-dialog ${dialog === "botDefense" || dialog === "seoWorkspace" || dialog === "geoFix" || dialog === "revenueDetail" || dialog === "visitorsDetail" ? "is-wide" : ""}`}
          labelledBy={dialogTitleId}
          onClose={closeDialog}
        >
          <div className="report-details flex min-h-0 flex-col overflow-hidden">
            <DialogHeader
              titleId={dialogTitleId}
              title={currentDialogTitle}
              closeLabel={t("关闭")}
              onClose={closeDialog}
              extra={
                dialog === "summary" && !readonly ? (
                  <SplitActionPair
                    builtinLabel={t("重新生成洞察")}
                    builtinBusy={summaryBusy}
                    aiLabel={t("AI 分析")}
                    aiBusyLabel={t("AI 分析中")}
                    aiBusy={aiSummaryBusy}
                    onBuiltin={() => void runAISummary("builtin")}
                    onAI={() => void runAISummary("llm")}
                  />
                ) : dialog === "botDefense" && !readonly ? (
                  <SplitActionPair
                    builtinLabel={t("重新生成拦截方案")}
                    builtinBusy={botAnalyzing}
                    aiLabel={t("AI 分析")}
                    aiBusyLabel={t("AI 分析中")}
                    aiBusy={botAIAnalyzing}
                    onBuiltin={() => void runBotAnalyze("builtin")}
                    onAI={plugins.includes("ai") ? () => void runBotAnalyze("llm") : undefined}
                  />
                ) : dialog === "geoDetail" ? (
                  <>
                    <ActionButton type="button" className="btn btn-secondary btn-sm" loading={geoFixLoading} onClick={() => void openGeoFixDialog()}>
                      {t("生成修复文件")}
                    </ActionButton>
                    {!readonly ? (
                      <ActionButton type="button" className="btn btn-primary btn-sm" loading={geoRunning} onClick={() => void runGeoAudit()}>
                        {t("立即体检")}
                      </ActionButton>
                    ) : null}
                  </>
                ) : dialog === "geoFix" && geoFix ? (
                  <ActionButton
                    type="button"
                    className="btn btn-primary btn-sm"
                    onClick={() => void copyFix(geoFixContent, () => setDialogError("复制失败，请手动复制文本内容"))}
                  >
                    <UIIcon name={copiedFix ? "check" : "copy"} className="size-3.5" />
                    <span>{t(copiedFix ? "已复制" : "复制当前文件")}</span>
                  </ActionButton>
                ) : dialog === "seoWorkspace" ? (
                  <>
                    <a className="squircle ui-action btn btn-secondary btn-sm inline-flex items-center gap-1.5" href={SEO_DOCS_URL} target="_blank" rel="noreferrer">
                      <UIIcon name="external" />
                      <span>{t("配置教程")}</span>
                    </a>
                    {!readonly ? (
                      <ActionLink className="btn btn-primary btn-sm" to="/sites/$domain/settings/seo" params={{ domain }}>
                        {t("配置搜索引擎")}
                      </ActionLink>
                    ) : null}
                  </>
                ) : null
              }
            />

            {dialogError ? (
              <p role="alert" className="mb-3 text-xs text-red-600">
                {t(dialogError)}
                {dialogError.includes("AI 模型") ? (
                  <Link to="/settings/ai" className="ms-1.5 font-medium text-indigo-600 hover:underline" onClick={closeDialog}>
                    {t("前往系统设置")}
                  </Link>
                ) : null}
              </p>
            ) : null}

            <div className="report-details-scroll min-h-0 min-w-0 flex-1 overflow-auto">
              {dialog === "summary" && summary ? (
                <div className="space-y-3">
                  <div className="squircle rounded-xl border border-gray-200 bg-gray-50 p-4">
                    <p className="text-sm leading-relaxed text-gray-800">{summary.summary}</p>
                    {summary.highlights?.length ? (
                      <ul className="mt-3 space-y-1.5 text-xs text-gray-600">
                        {summary.highlights.map((h, i) => (
                          <li key={i} className="flex items-start gap-2">
                            <span className={`mt-1.5 size-1.5 shrink-0 rounded-full ${h.tone === "good" ? "bg-green-500" : h.tone === "warn" ? "bg-amber-500" : "bg-indigo-500"}`} />
                            <span>{h.text}</span>
                          </li>
                        ))}
                      </ul>
                    ) : null}
                  </div>
                </div>
              ) : null}

              {dialog === "botDefense" && botAnalysis ? (
                <BotDefensePanel domain={domain} analysis={botAnalysis} />
              ) : null}

              {dialog === "aiDetail" && aiInsights ? (
                <div className="space-y-4">
                  <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    <CompactStatCell
                      label={t("AI 访客与占比")}
                      value={number.format(aiInsights.summary.aiVisitors)}
                      sub={`${aiInsights.summary.aiSharePct.toFixed(1)}%`}
                    />
                    <CompactStatCell
                      label={t("AI 转化率 vs 全站")}
                      value={`${aiInsights.summary.aiConversionRate.toFixed(1)}%`}
                      sub={`/ ${aiInsights.summary.overallConversionRate.toFixed(1)}%`}
                    />
                    <CompactStatCell
                      label={t("AI 平均停留 vs 全站")}
                      value={formatDuration(aiInsights.summary.aiAvgDuration)}
                      sub={`/ ${formatDuration(aiInsights.summary.overallAvgDuration)}`}
                    />
                    <CompactStatCell label={t("活跃 AI 入口数")} value={aiInsights.aiSources.length} />
                  </div>

                  <div className="grid gap-4 lg:grid-cols-2">
                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("各渠道流量质量对比")}</h4>
                      {aiInsights.channels.length ? (
                        <div className="overflow-x-auto">
                          <table className="w-full text-left text-xs tabular-nums">
                            <thead>
                              <tr className="border-b border-gray-100 text-gray-500">
                                <th className="py-1.5 font-medium">{t("渠道")}</th>
                                <th className="py-1.5 text-end font-medium">{t("访客")}</th>
                                <th className="py-1.5 text-end font-medium">{t("跳出率")}</th>
                                <th className="py-1.5 text-end font-medium">{t("停留")}</th>
                                <th className="py-1.5 text-end font-medium">{t("转化率")}</th>
                              </tr>
                            </thead>
                            <tbody className="divide-y divide-gray-100">
                              {aiInsights.channels.map(c => (
                                <tr key={c.channel}>
                                  <td className="py-1.5 font-medium text-gray-800">{reportValueLabel("channel", c.channel, locale)}</td>
                                  <td className="py-1.5 text-end text-gray-700">{numberShort(c.visitors)}</td>
                                  <td className="py-1.5 text-end text-gray-600">{c.bounceRate.toFixed(1)}%</td>
                                  <td className="py-1.5 text-end text-gray-600">{formatDuration(c.avgDuration)}</td>
                                  <td className="py-1.5 text-end font-medium text-gray-900">{c.conversionRate.toFixed(1)}%</td>
                                </tr>
                              ))}
                            </tbody>
                          </table>
                        </div>
                      ) : <p className="text-xs text-gray-500">{t("暂无数据")}</p>}
                    </div>

                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("AI 最常推荐的落地页")}</h4>
                      {aiInsights.aiLandingPages.length ? (
                        <ul className="divide-y divide-gray-100 text-xs tabular-nums">
                          {aiInsights.aiLandingPages.map(p => (
                            <li key={p.path} className="flex items-center justify-between gap-2 py-1.5">
                              {onPickPage ? (
                                <button
                                  type="button"
                                  className="min-w-0 truncate font-mono text-gray-800 hover:text-gray-900"
                                  onClick={() => {
                                    onPickPage(p.path)
                                    closeDialog()
                                  }}
                                >
                                  {p.path}
                                </button>
                              ) : <span className="min-w-0 truncate font-mono text-gray-800">{p.path}</span>}
                              <span className="shrink-0 text-gray-600">{number.format(p.visitors)} {t("访客")} · {p.conversionRate.toFixed(1)}%</span>
                            </li>
                          ))}
                        </ul>
                      ) : <p className="text-xs text-gray-500">{t("暂无 AI 推荐落地页记录")}</p>}
                    </div>
                  </div>
                </div>
              ) : null}

              {dialog === "botsDetail" && aiBots ? (
                <div className="space-y-4">
                  <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    <CompactStatCell label={t("AI 爬虫总抓取")} value={number.format(aiBots.totalHits)} />
                    {aiBots.byCategory.map(c => (
                      <CompactStatCell
                        key={c.category}
                        label={t(c.category === "user" ? "用户对话实时引用" : c.category === "search" ? "AI 搜索实时索引" : c.category === "scraper" ? "恶意/通用爬虫" : "模型训练抓取")}
                        value={number.format(c.hits)}
                      />
                    ))}
                  </div>

                  <div className="grid gap-4 lg:grid-cols-2">
                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("爬虫与 Agent 分布")}</h4>
                      {aiBots.byBot.length ? (
                        <ul className="divide-y divide-gray-100 text-xs tabular-nums">
                          {aiBots.byBot.map(b => (
                            <li key={b.bot} className="flex items-center justify-between gap-2 py-1.5">
                              <div className="min-w-0">
                                <span className="font-medium text-gray-900">{b.bot}</span>
                                <span className="ms-1.5 text-gray-500">{b.vendor}</span>
                              </div>
                              <div className="flex shrink-0 items-center gap-2">
                                {b.verified > 0 ? <span className="rounded bg-green-500/10 px-1.5 py-0.5 text-[11px] text-green-600">{t("已核验")} {b.verified}</span> : null}
                                {b.spoof > 0 ? <span className="rounded bg-amber-500/10 px-1.5 py-0.5 text-[11px] text-amber-600">{t("存疑")} {b.spoof}</span> : null}
                                <span className="font-semibold text-gray-800">{number.format(b.hits)}</span>
                              </div>
                            </li>
                          ))}
                        </ul>
                      ) : <p className="text-xs text-gray-500">{t("暂无数据")}</p>}
                    </div>

                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("最受 AI 青睐的抓取路径")}</h4>
                      {aiBots.byPage.length ? (
                        <ul className="divide-y divide-gray-100 text-xs tabular-nums">
                          {aiBots.byPage.map(p => (
                            <li key={p.name} className="flex items-center justify-between gap-2 py-1.5">
                              <span className="min-w-0 truncate font-mono text-gray-800">{p.name}</span>
                              <span className="shrink-0 font-medium text-gray-700">{number.format(p.value)}</span>
                            </li>
                          ))}
                        </ul>
                      ) : <p className="text-xs text-gray-500">{t("暂无数据")}</p>}
                    </div>
                  </div>
                </div>
              ) : null}

              {dialog === "geoDetail" && geoAudit ? (
                <div className="space-y-4">
                  <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    <CompactStatCell
                      label={t("GEO AI 就绪评分")}
                      value={<span className={geoAudit.score >= 80 ? "text-green-600" : geoAudit.score >= 55 ? "text-amber-600" : "text-red-600"}>{geoAudit.score}</span>}
                      sub="/ 100"
                    />
                    <CompactStatCell
                      label="/llms.txt"
                      value={geoAudit.llmsTxt.found ? `${t("已就绪")} (${geoAudit.llmsTxt.lines} ${t("行")})` : t("未部署")}
                    />
                    <CompactStatCell
                      label="robots.txt & sitemap"
                      value={`${t(geoAudit.robots.found ? "robots 正常" : "缺少 robots")} · ${t(geoAudit.sitemap.found ? "sitemap 正常" : "缺少 sitemap")}`}
                    />
                    <CompactStatCell
                      label={t("结构化 Schema")}
                      value={geoAudit.homepage.schemaTypes?.length ? geoAudit.homepage.schemaTypes.join(", ") : t("未检测到 JSON-LD")}
                    />
                  </div>

                  <div className="grid gap-4 lg:grid-cols-2">
                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("robots.txt AI 爬虫策略矩阵")}</h4>
                      <div className="grid grid-cols-2 gap-2 text-xs">
                        {geoAudit.robots.bots.map(b => (
                          <div key={b.name} className="flex items-center justify-between gap-2 rounded-lg border border-gray-100 px-2.5 py-1.5">
                            <span className="truncate font-medium text-gray-800">{b.name}</span>
                            <span className={b.status === "blocked" ? "text-red-600" : b.status === "allowed" ? "text-green-600" : "text-gray-400"}>
                              {t(b.status === "blocked" ? "已拦截" : b.status === "allowed" ? "已放行" : "默认允许")}
                            </span>
                          </div>
                        ))}
                      </div>
                    </div>

                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("诊断建议")}</h4>
                      {geoAudit.issues.length ? (
                        <ul className="space-y-2 text-xs text-gray-700">
                          {geoAudit.issues.map(issue => (
                            <li key={issue.code} className="flex items-start gap-2">
                              <span className={`mt-1 size-1.5 shrink-0 rounded-full ${issue.severity === "high" ? "bg-red-500" : issue.severity === "medium" ? "bg-amber-500" : "bg-gray-400"}`} />
                              <span>{t(GEO_ISSUE_LABEL[issue.code] || issue.code)}</span>
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <p className="text-xs text-green-600">{t("站点对各大 AI 搜索引擎与 Agent 非常友好，关键信号齐全。")}</p>
                      )}
                    </div>
                  </div>
                </div>
              ) : null}

              {dialog === "vitalsDetail" && vitals ? (
                <div className="space-y-4">
                  <VitalsMetricGrid vitals={vitals} />

                  <div className="grid gap-4 lg:grid-cols-2">
                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("按设备端对比 (P75)")}</h4>
                      {vitals.byDevice.length ? (
                        <table className="w-full text-left text-xs tabular-nums">
                          <thead>
                            <tr className="border-b border-gray-100 text-gray-500">
                              <th className="py-1.5 font-medium">{t("设备")}</th>
                              <th className="py-1.5 text-end font-medium">{t("样本")}</th>
                              <th className="py-1.5 text-end font-medium">LCP</th>
                              <th className="py-1.5 text-end font-medium">INP</th>
                              <th className="py-1.5 text-end font-medium">CLS</th>
                            </tr>
                          </thead>
                          <tbody className="divide-y divide-gray-100">
                            {vitals.byDevice.map(d => (
                              <tr key={d.device}>
                                <td className="py-1.5 font-medium text-gray-800">{reportValueLabel("device", d.device, locale)}</td>
                                <td className="py-1.5 text-end text-gray-600">{d.count}</td>
                                <td className="py-1.5 text-end text-gray-800">{d.lcp !== null ? `${Math.round(d.lcp)}ms` : "—"}</td>
                                <td className="py-1.5 text-end text-gray-800">{d.inp !== null ? `${Math.round(d.inp)}ms` : "—"}</td>
                                <td className="py-1.5 text-end text-gray-800">{d.cls !== null ? d.cls.toFixed(3) : "—"}</td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      ) : <p className="text-xs text-gray-500">{t("暂无真实用户性能样本")}</p>}
                    </div>

                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("页面性能明细 (P75)")}</h4>
                      {vitals.byPage.length ? (
                        <ul className="divide-y divide-gray-100 text-xs tabular-nums">
                          {vitals.byPage.map(p => (
                            <li key={p.path} className="flex items-center justify-between gap-2 py-1.5">
                              <span className="min-w-0 truncate font-mono text-gray-800">{p.path}</span>
                              <span className="shrink-0 text-gray-600">LCP {p.lcp !== null ? `${Math.round(p.lcp)}ms` : "—"} · TTFB {p.ttfb !== null ? `${Math.round(p.ttfb)}ms` : "—"}</span>
                            </li>
                          ))}
                        </ul>
                      ) : <p className="text-xs text-gray-500">{t("暂无数据")}</p>}
                    </div>
                  </div>
                </div>
              ) : null}

              {dialog === "revenueDetail" && activeRevenue ? (
                <div className="space-y-4">
                  <RevenueCurrencyPicker report={activeRevenue} onChange={onCurrency} />
                  <RevenueMetricGrid revenue={activeRevenue} locale={locale} number={number} t={t} />
                  <ProviderBreakdownStrip
                    providers={activeRevenue.byProvider || []}
                    totalRevenue={activeRevenue.totalRevenue}
                    currency={activeRevenue.currency}
                    number={number}
                    t={t}
                  />

                  <div className="squircle rounded-xl border border-gray-200 p-4">
                    <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("客户消费归因")}</h4>
                    <CustomersTable customers={activeRevenue.customers || []} currency={activeRevenue.currency} locale={locale} t={t} />
                  </div>

                  <div className="grid gap-4 lg:grid-cols-2">
                    {[
                      { key: "channel", title: "按渠道归因收入", rows: activeRevenue.byChannel, kind: "channel" as const },
                      { key: "source", title: "按具体来源归因", rows: activeRevenue.bySource, kind: "source" as const },
                      { key: "campaign", title: "按 UTM 活动归因", rows: activeRevenue.byCampaign, kind: undefined },
                      { key: "page", title: "按落地页归因收入", rows: activeRevenue.byPage, kind: undefined },
                    ].map(panel => (
                      <div key={panel.key} className="squircle rounded-xl border border-gray-200 p-4">
                        <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t(panel.title)}</h4>
                        {panel.rows.length ? (
                          <ul className="divide-y divide-gray-100 text-xs tabular-nums">
                            {panel.rows.map(r => (
                              <li key={r.name} className="flex items-center justify-between gap-2 py-1.5">
                                {panel.key !== "campaign" && r.name.toLowerCase() === "unattributed" ? <span>{t("未归因")}</span> : panel.key === "page" && onPickPage ? (
                                  <button
                                    type="button"
                                    className="min-w-0 truncate font-mono text-gray-800 hover:text-gray-900"
                                    onClick={() => {
                                      onPickPage(r.name)
                                      closeDialog()
                                    }}
                                  >
                                    {r.name}
                                  </button>
                                ) : (
                                  <span className={`min-w-0 truncate font-medium text-gray-800 ${panel.key === "page" ? "font-mono" : ""}`}>
                                    {panel.kind ? reportValueLabel(panel.kind, r.name, locale) : r.name}
                                  </span>
                                )}
                                <span className="shrink-0 text-gray-700">{r.revenue.toFixed(2)} {activeRevenue.currency} · {r.orders} {t("单")}</span>
                              </li>
                            ))}
                          </ul>
                        ) : <p className="text-xs text-gray-500">{t("暂无数据")}</p>}
                      </div>
                    ))}
                  </div>
                </div>
              ) : null}

              {dialog === "visitorsDetail" && visitorsData ? (
                <div className="space-y-4">
                  <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
                    <CompactStatCell label={t("回访率")} value={`${visitorsData.returnRate}%`} />
                    <CompactStatCell label={t("老访客")} value={number.format(visitorsData.returningCount)} />
                    <CompactStatCell label={t("新访客")} value={number.format(visitorsData.newCount)} />
                    <CompactStatCell label={t("当前在线")} value={number.format(visitorsData.online)} />
                    <CompactStatCell label={t("平均滚动")} value={visitorsData.avgScroll >= 0 ? `${Math.round(visitorsData.avgScroll)}%` : "—"} />
                  </div>
                  <div className="squircle rounded-xl border border-gray-200 p-4">
                    <VisitorsProfileTable rows={visitorsData.rows} locale={locale} t={t} />
                  </div>
                </div>
              ) : null}

              {dialog === "geoFix" && geoFix ? (
                <div className="space-y-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="report-tabs flex flex-wrap gap-1">
                      {[
                        { id: "llms", label: "llms.txt" },
                        { id: "jsonld", label: "JSON-LD" },
                        { id: "robots", label: "robots.txt" },
                        { id: "prompt", label: t("AI 助手提示词") },
                      ].map(item => (
                        <button
                          key={item.id}
                          type="button"
                          className={`squircle report-tab-trigger rounded-md ${geoFixTab === item.id ? "bg-gray-100 text-gray-900" : ""}`}
                          onClick={() => setGeoFixTab(item.id as GEOFixTab)}
                        >
                          <span>{item.label}</span>
                        </button>
                      ))}
                    </div>
                    <span className="text-xs text-gray-500">
                      {t("已结合站点前 {0} 个真实页面自动生成", { 0: geoFix.samplePages.length })}
                    </span>
                  </div>
                  <pre className="squircle overflow-x-auto whitespace-pre-wrap rounded-xl border border-gray-200 bg-gray-50 p-3.5 font-mono text-xs leading-relaxed text-gray-800">{geoFixContent}</pre>
                </div>
              ) : null}

              {dialog === "seoWorkspace" && seo ? (
                <SeoWorkspaceTab
                  base={base}
                  domain={domain}
                  seo={seo}
                  readonly={readonly}
                  onReload={() => setSeoReload(n => n + 1)}
                  onPickPage={onPickPage ? path => {
                    onPickPage(path)
                    closeDialog()
                  } : undefined}
                />
              ) : null}
            </div>
          </div>
        </ReportDialog>
      ) : null}
    </Surface>
  )
}
