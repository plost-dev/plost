import { Link, useRouter } from "@tanstack/react-router"
import { useCallback, useEffect, useRef, useState } from "react"
import { UIIcon } from "~/components/UIIcon"
import { TooltipGroup } from "~/components/TooltipGroup"
import type { OverviewPlace } from "~/components/OverviewGlobe"
import { OverviewMap } from "~/components/OverviewMap"
import { overviewMapFn, type OverviewMapConfig } from "~/lib/map-usage-actions"
import { NumberPop } from "~/components/NumberPop"
import { replayNumberAnimations } from "~/lib/number-animation-signal"
import { useLiveChanges } from "~/lib/live-changes"
import { takeOverviewPrefetch } from "~/lib/overview-prefetch"
import { overviewChartsFn, overviewLiveFn, type OverviewCharts, type sitesFn } from "~/lib/actions"
import { numberShort } from "~/lib/format"
import { useT } from "~/lib/i18n"
import type { SiteLayout } from "~/lib/site-layout-preference"

type OverviewSite = Awaited<ReturnType<typeof sitesFn>>[number]

const change = (now: number, before: number) => before ? Math.round((now - before) / before * 100) : 0

export function OverviewHero({ sites, layout, onLayout }: { sites: OverviewSite[], layout: SiteLayout, onLayout: (value: SiteLayout) => void }) {
  const { t } = useT()
  const router = useRouter()
  const [places, setPlaces] = useState<OverviewPlace[]>([])
  const [charts, setCharts] = useState<OverviewCharts | null>(null)
  const [mapConfig, setMapConfig] = useState<OverviewMapConfig | null>(null)
  const [updatedAt, setUpdatedAt] = useState(() => Date.now())
  const [now, setNow] = useState(() => Date.now())
  const [refreshing, setRefreshing] = useState(false)
  // Bumped by the refresh button: the live dots on the map appear again one by one.
  const [replay, setReplay] = useState(0)
  const [loading, setLoading] = useState(0)
  const loadingRef = useRef<Promise<void> | null>(null)
  const mapConfigAsked = useRef(false)

  // The figures and the globe, once at a time; the refresh icon turns while they load.
  const load = useCallback(() => loadingRef.current ??= (async () => {
    setLoading(n => n + 1)
    try {
      // The first load uses what the page's loader already asked for.
      const early = takeOverviewPrefetch()
      if (early) {
        mapConfigAsked.current = true
        void early.map.then(setMapConfig, () => setMapConfig({ service: "" }))
      }
      const [rows, figures] = await Promise.all([(early?.live ?? overviewLiveFn()).catch(() => null), (early?.charts ?? overviewChartsFn()).catch(() => null)])
      if (rows) setPlaces(rows)
      if (figures) setCharts(figures)
      if (rows || figures) setUpdatedAt(Date.now())
      setNow(Date.now())
    } finally {
      setLoading(n => n - 1)
      loadingRef.current = null
    }
  })(), [])
  // Each loader refresh, by hand or by the minute timer, hands over a new list; the figures follow it.
  useEffect(() => { void load() }, [sites, load])
  // New visits are pushed by the server and only move the live dots, quietly: the figures wait for the minute.
  useLiveChanges(() => { void overviewLiveFn().then(setPlaces).catch(() => {}) })
  // Which map to draw, as the visitor map settings say; the built-in globe shows until it is known.
  // The load above takes it from the loader's prefetch when there is one; otherwise it is asked for here.
  useEffect(() => {
    if (mapConfigAsked.current) return
    mapConfigAsked.current = true
    void overviewMapFn().then(setMapConfig).catch(() => setMapConfig({ service: "" }))
  }, [])
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1_000)
    return () => window.clearInterval(timer)
  }, [])

  const seconds = Math.floor(Math.max(0, now - updatedAt) / 1000)
  // The number sits in a fixed two-digit box in a monospaced face, and the whole note keeps one width, so neither the
  // text nor the refresh button beside it shifts as the seconds go by.
  const age = (template: string, n: number) => {
    const [before, after] = t(template).split("{n}")
    return <>{before}<span className="overview-hero-age">{n}</span>{after}</>
  }
  // Counts every second from 1 up to the minute refresh, which starts it again at 1; minutes only if a refresh is late.
  const updated = seconds <= 60 ? age("{n} 秒前更新", Math.max(1, seconds)) : age("{n} 分钟前更新", Math.floor(seconds / 60))
  async function refresh() {
    setRefreshing(true)
    setReplay(n => n + 1)
    // Kept turning for a moment at least, so a fast reload still shows that it happened.
    try { await Promise.all([router.invalidate(), load(), new Promise(resolve => setTimeout(resolve, 600))]) } finally {
      setRefreshing(false)
      // Replay the number feedback once the refreshed figures are in.
      replayNumberAnimations()
    }
  }
  const spinning = refreshing || loading > 0
  return (
    <section className="squircle overview-hero" aria-labelledby="overview-hero-title">
      <div className="overview-hero-head">
        <div className="overview-hero-heading">
          <span className="squircle overview-hero-badge" aria-hidden="true"><UIIcon name="globe" /></span>
          <h1 id="overview-hero-title" className="overview-hero-title">{t("nav.sites")}</h1>
          {/* A quiet chip counts the sites; the green dot says the page updates by itself. */}
          <div className="overview-hero-meta">
            <span className="overview-hero-chip">{t("footer.sites").replace("{n}", numberShort(sites.length))}</span>
            <TooltipGroup className="overview-hero-live">
              <i aria-hidden="true" />
              <span role="status" className="overview-hero-updated">{updated}</span>
              <button type="button" className="overview-hero-refresh" disabled={refreshing} onClick={refresh} aria-label={t("刷新")} data-tooltip={t("刷新")}>
                <UIIcon name="refresh" className={spinning ? "is-spinning" : undefined} />
              </button>
            </TooltipGroup>
          </div>
        </div>
        <TooltipGroup className="overview-hero-tools">
          <div className="squircle overview-hero-seg" role="group" aria-label={t("站点显示方式")}>
            <button type="button" className="squircle" aria-pressed={layout === "grid"} onClick={() => onLayout("grid")} aria-label={t("卡片")} data-tooltip={t("卡片视图")}><UIIcon name="grid" /></button>
            <button type="button" className="squircle" aria-pressed={layout === "compact"} onClick={() => onLayout("compact")} aria-label={t("紧凑")} data-tooltip={t("紧凑视图")}><UIIcon name="list" /></button>
          </div>
          <Link to="/sites/new" className="squircle overview-hero-icon is-primary" aria-label={t("添加网站")} data-tooltip={t("添加网站")}><UIIcon name="plus" /></Link>
        </TooltipGroup>
      </div>
      <div className="overview-hero-body">
        {charts ? <MetricsChart charts={charts} /> : <div className="overview-hero-loading" aria-hidden="true" />}
        {/* What the figures cover, said once and quietly; it comes forward while the card is hovered. */}
        <p className="overview-hero-footnote"><UIIcon name="info" />{t("数据为全部站点最近 24 小时的统计")}</p>
      </div>
      <OverviewMap places={places} config={mapConfig} replay={replay} />
    </section>
  )
}

function Delta({ value }: { value: number }) {
  const { t } = useT()
  return (
    <span className={`overview-hero-delta${value > 0 ? " is-up" : value < 0 ? " is-down" : ""}`} title={t("与前一周期相比")}>
      {value > 0 ? <UIIcon name="arrow-up-right" /> : value < 0 ? <UIIcon name="arrow-down-right" /> : null}<NumberPop text={`${Math.abs(value)}%`} />
    </span>
  )
}

function MetricsChart({ charts }: { charts: OverviewCharts }) {
  const { t } = useT()
  const { totals, previous } = charts
  const tiles: Array<{ label: string, value: number, delta?: number }> = [
    { label: t("访客"), value: totals.visitors, delta: change(totals.visitors, previous.visitors) },
    { label: t("访问次数"), value: totals.visits, delta: change(totals.visits, previous.visits) },
    { label: t("浏览量"), value: totals.pageviews, delta: change(totals.pageviews, previous.pageviews) },
    { label: t("当前在线"), value: totals.online },
  ]
  return (
    <>
      <div className="overview-hero-tiles">
        {tiles.map(tile => (
          <div key={tile.label} className={`overview-hero-tile${tile.delta === undefined ? " is-online" : ""}`}>
            <span className="label">{tile.delta === undefined ? <i /> : null}{tile.label}</span>
            <strong><NumberPop text={numberShort(tile.value)} /></strong>
            {tile.delta === undefined ? <span className="overview-hero-note">{t("实时，5 分钟内")}</span> : <Delta value={tile.delta} />}
          </div>
        ))}
      </div>
    </>
  )
}
