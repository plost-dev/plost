import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react"
import { ActionButton, ActionLink } from "./ActionButton"
import { BotDefensePanel, loadSavedBotTarget } from "./BotDefensePanel"
import { ReportDialog } from "./ReportDialog"
import { SeoWorkspaceTab } from "./SeoWorkspaceTab"
import { Surface } from "./Surface"
import { BrandIcon, UIIcon, type BrandName } from "./UIIcon"
import {
  analyzeSiteBotsFn,
  runSiteGEOAuditFn,
  siteAIBotsFn,
  siteAIInsightsFn,
  siteAISummaryFn,
  siteGEOAuditFn,
  siteRevenueFn,
  siteSEOOverviewFn,
  siteVitalsFn,
  type AIBotsReport,
  type AIInsightsReport,
  type AISummaryResult,
  type BotAnalysisResult,
  type GEOAuditReport,
  type RevenueReport,
  type SEOKeywordRow,
  type SEOOverviewResponse,
  type VitalsReport,
} from "~/lib/actions"
import { SEO_DOCS_URL } from "~/lib/api-docs"
import { formatDuration, numberShort } from "~/lib/format"
import { intlLocale, useT } from "~/lib/i18n"
import type { DashSearch } from "~/lib/range"
import { reportValueLabel } from "~/lib/report-values"
import { showToast } from "~/lib/toast"

type HubTab = "ai" | "bots" | "geo" | "vitals" | "revenue" | "seo"
type HubDialog =
  | null
  | "summary"
  | "botDefense"
  | "aiDetail"
  | "botsDetail"
  | "geoDetail"
  | "vitalsDetail"
  | "revenueDetail"
  | "seoWorkspace"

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
  aiBusy,
  onBuiltin,
  onAI,
}: {
  builtinLabel: string
  builtinBusy: boolean
  aiLabel: string
  aiBusy: boolean
  onBuiltin: () => void
  onAI: () => void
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
      <ActionButton
        type="button"
        className="btn btn-primary btn-sm"
        loading={aiBusy}
        disabled={builtinBusy}
        onClick={onAI}
      >
        {aiLabel}
      </ActionButton>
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
    <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
      <CompactStatCell
        label={`${t("累计收入")} (${revenue.currency})`}
        value={revenue.totalRevenue.toLocaleString(intlLocale(locale), { minimumFractionDigits: 2, maximumFractionDigits: 2 })}
      />
      <CompactStatCell
        label={t("成交笔数 / 付费访客")}
        value={`${number.format(revenue.orders)} / ${number.format(revenue.payingVisitors)}`}
      />
      <CompactStatCell label={t("单访客价值 (RPV)")} value={`${revenue.rpv.toFixed(2)} ${revenue.currency}`} />
      <CompactStatCell label={t("平均客单价 (AOV)")} value={`${revenue.aov.toFixed(2)} ${revenue.currency}`} />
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
  base,
  domain,
  search,
  asOf,
  readonly,
  onPickPage,
}: {
  base: string
  domain: string
  search: DashSearch
  asOf: number
  readonly: boolean
  onPickPage?: (pathname: string) => void
}) {
  const { t, locale } = useT()
  const number = useMemo(() => new Intl.NumberFormat(intlLocale(locale)), [locale])
  const dialogTitleId = useId()
  const tabsElement = useRef<HTMLDivElement>(null)

  const [tab, setTab] = useState<HubTab>("ai")
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")

  const [dialog, setDialog] = useState<HubDialog>(null)
  const [dialogError, setDialogError] = useState("")

  const [aiInsights, setAiInsights] = useState<AIInsightsReport | null>(null)
  const [aiBots, setAiBots] = useState<AIBotsReport | null>(null)
  const [geoAudit, setGeoAudit] = useState<GEOAuditReport | null>(null)
  const [geoRunning, setGeoRunning] = useState(false)
  const [vitals, setVitals] = useState<VitalsReport | null>(null)
  const [revenue, setRevenue] = useState<RevenueReport | null>(null)
  const [seo, setSeo] = useState<SEOOverviewResponse | null>(null)
  const [seoReload, setSeoReload] = useState(0)

  const [summary, setSummary] = useState<AISummaryResult | null>(null)
  const [summaryBusy, setSummaryBusy] = useState(false)
  const [aiSummaryBusy, setAiSummaryBusy] = useState(false)

  const [botAnalysis, setBotAnalysis] = useState<BotAnalysisResult | null>(null)
  const [botAnalyzing, setBotAnalyzing] = useState(false)
  const [botAIAnalyzing, setBotAIAnalyzing] = useState(false)

  const queryKey = JSON.stringify(search)

  useEffect(() => {
    setSummary(null)
    setBotAnalysis(null)
    setAiInsights(null)
    setAiBots(null)
    setVitals(null)
    setRevenue(null)
    setSeo(null)
    setDialog(null)
    setDialogError("")
  }, [base, queryKey])

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError("")
    const fail = (err: unknown) => {
      if (controller.signal.aborted) return
      setError(err instanceof Error ? err.message : "加载失败")
      setLoading(false)
    }
    if (tab === "ai") {
      void siteAIInsightsFn(base, search, controller.signal).then(res => {
        if (!controller.signal.aborted) { setAiInsights(res); setLoading(false) }
      }, fail)
    } else if (tab === "bots") {
      void siteAIBotsFn(base, search, controller.signal).then(res => {
        if (!controller.signal.aborted) { setAiBots(res); setLoading(false) }
      }, fail)
    } else if (tab === "geo") {
      void siteGEOAuditFn(base, controller.signal).then(res => {
        if (!controller.signal.aborted) { setGeoAudit(res.report); setLoading(false) }
      }, fail)
    } else if (tab === "vitals") {
      void siteVitalsFn(base, search, controller.signal).then(res => {
        if (!controller.signal.aborted) { setVitals(res); setLoading(false) }
      }, fail)
    } else if (tab === "revenue") {
      void siteRevenueFn(base, search, controller.signal).then(res => {
        if (!controller.signal.aborted) { setRevenue(res); setLoading(false) }
      }, fail)
    } else {
      void siteSEOOverviewFn(base, search, controller.signal).then(res => {
        if (!controller.signal.aborted) { setSeo(res); setLoading(false) }
      }, fail)
    }
    return () => controller.abort()
  }, [tab, base, queryKey, asOf, seoReload])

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
      showToast("GEO 体检已完成")
    } catch (err) {
      const msg = err instanceof Error ? err.message : "体检失败"
      if (dialog !== null) setDialogError(msg)
      else showToast(msg, "error")
    } finally {
      setGeoRunning(false)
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

  const aiCardRows = useMemo<CompactRow[]>(() => {
    if (!aiInsights) return []
    if (aiInsights.aiLandingPages.length) {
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
    }
    const topCh = aiInsights.channels.slice(0, 5)
    const max = topCh.reduce((m, r) => Math.max(m, r.visitors), 1)
    return topCh.map(c => ({
      key: c.channel,
      label: reportValueLabel("channel", c.channel, locale),
      pct: (c.visitors / max) * 100,
      meta: `${numberShort(c.visitors)} · ${c.conversionRate.toFixed(1)}%`,
    }))
  }, [aiInsights, locale, number, onPickPage])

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

  const revenueCardRows = useMemo<CompactRow[]>(() => {
    if (!revenue) return []
    const items = revenue.byChannel.length ? revenue.byChannel : revenue.bySource
    const kind = revenue.byChannel.length ? "channel" : "source"
    const top = items.slice(0, 5)
    const max = top.reduce((m, r) => Math.max(m, r.revenue), 1)
    return top.map(item => ({
      key: item.name,
      label: reportValueLabel(kind, item.name, locale),
      pct: (item.revenue / max) * 100,
      meta: `${item.revenue.toFixed(2)} ${revenue.currency} · ${item.orders} ${t("单")}`,
    }))
  }, [revenue, locale, t])

  const seoSummaryInfo = useMemo(() => {
    if (!seo) return { connectedCount: 0, engines: [] as Array<{ id: string; brand: BrandName; label: string; connected: boolean; visitors: number }>, rows: [] as CompactRow[] }
    const connectedCount = [seo.connected.google, seo.connected.bing, seo.connected.yandex, seo.connected.baidu, seo.connected.indexNow].filter(Boolean).length
    const organicByEngine = new Map(seo.organicEngines.map(e => [e.engine, e]))
    const engines: Array<{ id: string; brand: BrandName; label: string; connected: boolean; visitors: number }> = [
      { id: "google", brand: "google", label: "Google", connected: seo.connected.google, visitors: organicByEngine.get("google")?.visitors ?? 0 },
      { id: "bing", brand: "bing", label: "Bing", connected: seo.connected.bing, visitors: organicByEngine.get("bing")?.visitors ?? 0 },
      { id: "yandex", brand: "yandex", label: "Yandex", connected: seo.connected.yandex, visitors: organicByEngine.get("yandex")?.visitors ?? 0 },
      { id: "baidu", brand: "baidu", label: t("百度"), connected: seo.connected.baidu, visitors: organicByEngine.get("baidu")?.visitors ?? 0 },
      { id: "duckduckgo", brand: "duckduckgo", label: "DuckDuckGo", connected: seo.duckDuckGo.bingConnected || seo.duckDuckGo.indexNowConnected, visitors: seo.duckDuckGo.visitors ?? 0 },
    ]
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
    let rows: CompactRow[]
    if (kws.length) {
      const top = kws.slice(0, 5)
      const max = top.reduce((m, r) => Math.max(m, r.clicks || r.impressions || 0), 1)
      rows = top.map(k => ({
        key: k.query,
        label: k.query,
        pct: ((k.clicks || k.impressions || 0) / max) * 100,
        meta: `#${k.position !== null ? k.position.toFixed(1) : "—"} · ${k.impressions !== null ? `${number.format(k.impressions)} ${t("展现")}` : number.format(k.clicks)}`,
      }))
    } else {
      const topEng = seo.organicEngines.slice(0, 5)
      const max = topEng.reduce((m, e) => Math.max(m, e.visitors), 1)
      rows = topEng.map(e => ({
        key: e.engine,
        label: e.engine,
        pct: (e.visitors / max) * 100,
        meta: `${number.format(e.visitors)} ${t("访客")} · ${e.conversionRate.toFixed(1)}%`,
      }))
    }
    return { connectedCount, engines, rows }
  }, [seo, number, t])

  const activeDataMissing =
    (tab === "ai" && !aiInsights) ||
    (tab === "bots" && !aiBots) ||
    (tab === "geo" && !geoAudit) ||
    (tab === "vitals" && !vitals) ||
    (tab === "revenue" && !revenue) ||
    (tab === "seo" && !seo)

  const canExpandTab =
    (tab === "ai" && !!aiInsights) ||
    (tab === "bots" && !!aiBots) ||
    (tab === "geo" && !!geoAudit) ||
    (tab === "vitals" && !!vitals) ||
    (tab === "revenue" && !!revenue) ||
    (tab === "seo" && !!seo)

  const currentDialogTitle = (() => {
    switch (dialog) {
      case "summary": return summary?.mode === "llm" ? `${t("AI 诊断摘要")} · ${summary.model || "LLM"}` : t("智能数据分析摘要")
      case "botDefense": return t("AI 爬虫拦截方案")
      case "aiDetail": return t("AI 流量质量详情")
      case "botsDetail": return t("AI 爬虫详情")
      case "geoDetail": return t("GEO 完整体检报告")
      case "vitalsDetail": return t("Web Vitals 详情")
      case "revenueDetail": return t("收入归因详情")
      case "seoWorkspace": return t("SEO 与关键词")
      default: return ""
    }
  })()

  return (
    <Surface inset as="section" className="report-card intelligence-hub relative flex min-w-0 w-full flex-col bg-white">
      <div className="report-heading flex w-full justify-between border-b border-gray-200">
        <div ref={tabsElement} className="report-tabs flex items-baseline gap-x-3.5 text-xs font-medium text-gray-500" role="tablist" aria-label={t("AI 与全栈洞察")}>
          {TABS.map(item => {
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
        <div className="flex shrink-0 items-start gap-x-3">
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
          <div className="flex flex-1 flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              {summary ? (
                <button
                  type="button"
                  className="squircle inline-flex items-center gap-1.5 rounded-md bg-gray-100 px-2.5 py-1 text-xs font-medium text-gray-700 hover:text-gray-900"
                  onClick={() => openDialog("summary")}
                >
                  <UIIcon name="sparkles" className="size-3.5" />
                  <span>{t("查看摘要")}</span>
                </button>
              ) : (
                <span className="text-xs font-medium text-gray-500">{t("AI 流量质量")}</span>
              )}
              {!readonly ? (
                <SplitActionPair
                  builtinLabel={t(summary ? "重新生成洞察" : "生成智能洞察")}
                  builtinBusy={summaryBusy}
                  aiLabel={t("AI 分析")}
                  aiBusy={aiSummaryBusy}
                  onBuiltin={() => void runAISummary("builtin")}
                  onAI={() => void runAISummary("llm")}
                />
              ) : null}
            </div>

            <div className="grid grid-cols-3 gap-2">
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
                sub={`${t("活跃 AI 入口")} ${aiInsights.aiSources.length}`}
              />
            </div>

            {aiCardRows.length ? (
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">
                  {t(aiInsights.aiLandingPages.length ? "AI 最常推荐的落地页" : "各渠道流量质量对比")}
                </div>
                <CompactBarList rows={aiCardRows} />
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center text-xs text-gray-500">{t("暂无 AI 推荐落地页记录")}</div>
            )}

            <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
              <button type="button" className="text-xs font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("aiDetail")}>
                {t("查看详情")}
              </button>
            </div>
          </div>
        ) : null}

        {tab === "bots" && aiBots ? (
          <div className="flex flex-1 flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              {botAnalysis ? (
                <button
                  type="button"
                  className="squircle inline-flex items-center gap-1.5 rounded-md bg-gray-100 px-2.5 py-1 text-xs font-medium text-gray-700 hover:text-gray-900"
                  onClick={() => openDialog("botDefense")}
                >
                  <UIIcon name="shield" className="size-3.5" />
                  <span>{t("查看方案")}</span>
                </button>
              ) : (
                <span className="text-xs font-medium text-gray-500">{t("AI 爬虫")}</span>
              )}
              {!readonly ? (
                <SplitActionPair
                  builtinLabel={t(botAnalysis ? "重新生成拦截方案" : "生成拦截方案")}
                  builtinBusy={botAnalyzing}
                  aiLabel={t("AI 分析")}
                  aiBusy={botAIAnalyzing}
                  onBuiltin={() => void runBotAnalyze("builtin")}
                  onAI={() => void runBotAnalyze("llm")}
                />
              ) : null}
            </div>

            <div className="grid grid-cols-3 gap-2">
              <CompactStatCell label={t("总抓取")} value={number.format(aiBots.totalHits)} />
              <CompactStatCell label={t("已核验")} value={number.format(aiBots.verifiedHits)} />
              <CompactStatCell label={t("存疑")} value={number.format(aiBots.spoofHits)} />
            </div>

            {botCardRows.length ? (
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">{t("爬虫与 Agent 分布")}</div>
                <CompactBarList rows={botCardRows} />
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center px-3 text-center text-xs text-gray-500">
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
          <div className="flex flex-1 flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-gray-500">{t("GEO 体检")}</span>
              <div className="flex flex-wrap items-center gap-2">
                {geoAudit ? (
                  <ActionButton type="button" className="btn btn-secondary btn-sm" onClick={() => openDialog("geoDetail")}>
                    {t("完整报告")}
                  </ActionButton>
                ) : null}
                {!readonly ? (
                  <ActionButton type="button" className="btn btn-primary btn-sm" loading={geoRunning} onClick={() => void runGeoAudit()}>
                    {t("立即体检")}
                  </ActionButton>
                ) : null}
              </div>
            </div>

            {geoAudit ? (
              <>
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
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

                {geoAudit.issues.length ? (
                  <div className="space-y-1.5">
                    <div className="text-xs font-medium text-gray-500">{t("诊断建议")}</div>
                    <ul className="space-y-1.5 text-xs text-gray-700">
                      {geoAudit.issues.slice(0, 3).map(issue => (
                        <li key={issue.code} className="flex items-start gap-2">
                          <span className={`mt-1.5 size-1.5 shrink-0 rounded-full ${issue.severity === "high" ? "bg-red-500" : issue.severity === "medium" ? "bg-amber-500" : "bg-gray-400"}`} />
                          <span>{t(GEO_ISSUE_LABEL[issue.code] || issue.code)}</span>
                        </li>
                      ))}
                    </ul>
                  </div>
                ) : (
                  <p className="text-xs text-green-600">{t("站点对各大 AI 搜索引擎与 Agent 非常友好，关键信号齐全。")}</p>
                )}

                <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
                  <button type="button" className="text-xs font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("geoDetail")}>
                    {t("完整报告")}
                  </button>
                </div>
              </>
            ) : !loading ? (
              <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
                <p className="max-w-sm text-sm leading-relaxed text-gray-500">
                  {t("尚未运行 GEO 健康体检。点击「立即体检」，自动检测 /llms.txt、AI 爬虫 robots.txt 策略、重定向链与结构化数据。")}
                </p>
              </div>
            ) : null}
          </div>
        ) : null}

        {tab === "vitals" && vitals ? (
          <div className="flex flex-1 flex-col gap-3">
            <VitalsMetricGrid vitals={vitals} />

            {vitals.byPage.length ? (
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">{t("页面性能明细 (P75)")}</div>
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
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center text-xs text-gray-500">{t("暂无真实用户性能样本")}</div>
            )}

            <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
              <button type="button" className="text-xs font-medium text-gray-600 hover:text-gray-900" onClick={() => openDialog("vitalsDetail")}>
                {t("查看详情")}
              </button>
            </div>
          </div>
        ) : null}

        {tab === "revenue" && revenue ? (
          <div className="flex flex-1 flex-col gap-3">
            <RevenueMetricGrid revenue={revenue} locale={locale} number={number} t={t} />

            {revenueCardRows.length ? (
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">{t(revenue.byChannel.length ? "按渠道归因收入" : "按具体来源归因")}</div>
                <CompactBarList rows={revenueCardRows} />
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center px-3 text-center text-xs text-gray-500">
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

        {tab === "seo" && seo ? (
          <div className="flex flex-1 flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-gray-500 tabular-nums">
                {t("已接入 {0} 个平台", { 0: seoSummaryInfo.connectedCount })}
              </span>
              <div className="flex flex-wrap items-center gap-2">
                {!readonly ? (
                  <ActionLink className="btn btn-secondary btn-sm" to="/sites/$domain/settings/seo" params={{ domain }}>
                    {t("配置搜索引擎")}
                  </ActionLink>
                ) : null}
                <ActionButton type="button" className="btn btn-primary btn-sm" onClick={() => openDialog("seoWorkspace")}>
                  {t("打开工作台")}
                </ActionButton>
              </div>
            </div>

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

            {seoSummaryInfo.rows.length ? (
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-gray-500">{t("关键词")}</div>
                <CompactBarList rows={seoSummaryInfo.rows} />
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center px-3 text-center text-xs text-gray-500">
                {t("点击展开完整关键词表、SEO 机会词、CSV 导入与 URL 推送。")}
              </div>
            )}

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
          className={`report-details-dialog ${dialog === "botDefense" || dialog === "seoWorkspace" ? "is-wide" : ""}`}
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
                    aiBusy={aiSummaryBusy}
                    onBuiltin={() => void runAISummary("builtin")}
                    onAI={() => void runAISummary("llm")}
                  />
                ) : dialog === "botDefense" && !readonly ? (
                  <SplitActionPair
                    builtinLabel={t("重新生成拦截方案")}
                    builtinBusy={botAnalyzing}
                    aiLabel={t("AI 分析")}
                    aiBusy={botAIAnalyzing}
                    onBuiltin={() => void runBotAnalyze("builtin")}
                    onAI={() => void runBotAnalyze("llm")}
                  />
                ) : dialog === "geoDetail" && !readonly ? (
                  <ActionButton type="button" className="btn btn-primary btn-sm" loading={geoRunning} onClick={() => void runGeoAudit()}>
                    {t("立即体检")}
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

            {dialogError ? <p role="alert" className="mb-3 text-xs text-red-600">{t(dialogError)}</p> : null}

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

              {dialog === "revenueDetail" && revenue ? (
                <div className="space-y-4">
                  <RevenueMetricGrid revenue={revenue} locale={locale} number={number} t={t} />

                  <div className="grid gap-4 lg:grid-cols-2">
                    {[
                      { key: "channel", title: "按渠道归因收入", rows: revenue.byChannel, kind: "channel" as const },
                      { key: "source", title: "按具体来源归因", rows: revenue.bySource, kind: "source" as const },
                      { key: "campaign", title: "按 UTM 活动归因", rows: revenue.byCampaign, kind: undefined },
                      { key: "page", title: "按落地页归因收入", rows: revenue.byPage, kind: undefined },
                    ].map(panel => (
                      <div key={panel.key} className="squircle rounded-xl border border-gray-200 p-4">
                        <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t(panel.title)}</h4>
                        {panel.rows.length ? (
                          <ul className="divide-y divide-gray-100 text-xs tabular-nums">
                            {panel.rows.map(r => (
                              <li key={r.name} className="flex items-center justify-between gap-2 py-1.5">
                                {panel.key === "page" && onPickPage ? (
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
                                <span className="shrink-0 text-gray-700">{r.revenue.toFixed(2)} {revenue.currency} · {r.orders} {t("单")}</span>
                              </li>
                            ))}
                          </ul>
                        ) : <p className="text-xs text-gray-500">{t("暂无数据")}</p>}
                      </div>
                    ))}
                  </div>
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
