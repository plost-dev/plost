import { UIIcon } from "~/components/UIIcon"
import { Select } from "~/components/Select"
import { SiteSparkline } from "~/components/SiteSparkline"
import { Surface } from "~/components/Surface"
import { SiteFavicon } from "~/components/SiteFavicon"
import { SortableSites } from "~/components/SortableSites"
import { redirect, Link, createFileRoute } from "@tanstack/react-router"
import { useEffect, useMemo, useRef, useState, useSyncExternalStore, type RefObject } from "react"
import { createPortal } from "react-dom"
import { Shell, useHeaderPortal } from "~/components/Shell"
import { meFn, sitesFn } from "~/lib/actions"
import { OverviewHero } from "~/components/OverviewHero"
import { numberShort } from "~/lib/format"
import { useT } from "~/lib/i18n"
import { readSiteLayout, setSiteLayout, subscribeSiteLayout, type SiteLayout } from "~/lib/site-layout-preference"
import { useRouterAutoRefresh } from "~/lib/router-refresh"
import { NumberPop } from "~/components/NumberPop"
import { EmptySites } from "~/components/EmptySites"
import { prefetchOverview } from "~/lib/overview-prefetch"
import { seedSiteDomainsCache } from "~/lib/site-domains-cache"

export const Route = createFileRoute("/dashboard")({
  // Everything the page needs leaves at once: who is signed in, the sites, and the overview's figures and map.
  loader: async () => {
    const sites = sitesFn()
    sites.catch(() => {})
    prefetchOverview()
    const me = await meFn()
    if (!me) throw redirect({ to: "/login" })
    const list = await sites
    seedSiteDomainsCache(list)
    return { me, sites: list }
  },
  component: DashboardPage,
})

type SiteSort = "custom" | "visitors" | "pageviews" | "live" | "change"
const SITE_SORT_KEY = "litestats:site-sort"
function readSiteSort(): SiteSort {
  try {
    const v = localStorage.getItem(SITE_SORT_KEY)
    if (v === "visitors" || v === "pageviews" || v === "live" || v === "change" || v === "custom") return v
  } catch {}
  return "custom"
}

function DashboardHeaderControls({
  showSiteFilters,
  onlineOnly,
  onOnlineOnly,
  sort,
  onSort,
  q,
  onQ,
  searching,
  onSearching,
  searchRef,
}: {
  showSiteFilters: boolean
  onlineOnly: boolean
  onOnlineOnly: (value: boolean) => void
  sort: SiteSort
  onSort: (value: SiteSort) => void
  q: string
  onQ: (value: string) => void
  searching: boolean
  onSearching: (value: boolean) => void
  searchRef: RefObject<HTMLInputElement | null>
}) {
  const { t } = useT()
  const portal = useHeaderPortal()
  if (!portal.right) return null
  return createPortal(
    <div className="dashboard-header-controls">
      {showSiteFilters ? (
        <>
          <div className="squircle dashboard-header-filter" role="group" aria-label={t("筛选站点")}>
            <button type="button" className="squircle" aria-pressed={!onlineOnly} onClick={() => onOnlineOnly(false)}>{t("全部")}</button>
            <button type="button" className="squircle" aria-pressed={onlineOnly} onClick={() => onOnlineOnly(true)}>{t("仅看在线")}</button>
          </div>
          <Select aria-label={t("站点排序")} className="squircle control-trigger dashboard-header-sort" fixedWidth value={sort} onValueChange={v => onSort(v as SiteSort)}>
            <option value="custom">{t("自定义顺序")}</option>
            <option value="visitors">{t("访客最多")}</option>
            <option value="pageviews">{t("浏览量最多")}</option>
            <option value="live">{t("在线最多")}</option>
            <option value="change">{t("涨跌幅")}</option>
          </Select>
        </>
      ) : null}
      <div className="dashboard-header-search management-search relative">
        <div className="pointer-events-none absolute inset-y-0 start-0 flex items-center ps-3 text-gray-800">
          <UIIcon name="search" className="size-4" />
        </div>
        <input
          ref={searchRef}
          className="squircle input ps-9"
          aria-label={t("搜索站点")}
          placeholder={searching ? t("搜索站点") : t("按 / 搜索")}
          value={q}
          onFocus={() => onSearching(true)}
          onBlur={() => onSearching(false)}
          onChange={(e) => onQ(e.target.value)}
        />
      </div>
    </div>,
    portal.right,
  )
}

function DashboardPage() {
  const { me, sites } = Route.useLoaderData()
  const { t } = useT()
  const [q, setQ] = useState("")
  const [onlineOnly, setOnlineOnly] = useState(false)
  const [sort, setSort] = useState<SiteSort>(readSiteSort)
  const layout = useSyncExternalStore(subscribeSiteLayout, readSiteLayout, (): SiteLayout => "compact")
  const [layoutSaveFailed, setLayoutSaveFailed] = useState(false)
  // The figures update once a minute; new visits pushed by the server move only the live dots on the overview's map.
  useRouterAutoRefresh({ intervalMs: 60_000 })
  function changeLayout(value: SiteLayout) {
    setLayoutSaveFailed(!setSiteLayout(value))
  }
  function changeSort(next: SiteSort) {
    setSort(next)
    try { localStorage.setItem(SITE_SORT_KEY, next) } catch {}
  }
  const [searching, setSearching] = useState(false)
  const searchRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key !== "/") return
      const tag = (e.target as HTMLElement)?.tagName
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return
      e.preventDefault()
      searchRef.current?.focus()
      searchRef.current?.select()
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [])

  const filtered = useMemo(() => {
    const s = q.trim().toLowerCase()
    return sites.filter((site) => {
      if (onlineOnly && (site.live || 0) <= 0) return false
      if (!s) return true
      return site.domain.toLowerCase().includes(s) || (site.name && site.name.toLowerCase().includes(s))
    })
  }, [q, sites, onlineOnly])
  const orderedSites = useMemo(() => {
    if (sort === "custom") return sites
    const copy = [...sites]
    copy.sort((a, b) => {
      if (sort === "visitors") return (b.visitors || 0) - (a.visitors || 0)
      if (sort === "pageviews") return (b.pageviews || 0) - (a.pageviews || 0)
      if (sort === "live") return (b.live || 0) - (a.live || 0)
      return (b.change || 0) - (a.change || 0)
    })
    return copy
  }, [sites, sort])
  const sortDisabled = sort !== "custom" || onlineOnly || q.trim() !== ""

  return (
    <Shell user={me}>
      <DashboardHeaderControls
        showSiteFilters={sites.length > 1}
        onlineOnly={onlineOnly}
        onOnlineOnly={setOnlineOnly}
        sort={sort}
        onSort={changeSort}
        q={q}
        onQ={setQ}
        searching={searching}
        onSearching={setSearching}
        searchRef={searchRef}
      />
      <div>
        <OverviewHero sites={sites} layout={layout} onLayout={changeLayout} />
        {layoutSaveFailed ? <p className="text-xs text-gray-500" role="status">{t("已切换，当前浏览器无法保存显示方式。")}</p> : null}

        {(q || onlineOnly) && filtered.length === 0 ? (
          <p className="mt-4 text-center text-gray-900">{t(onlineOnly && !q ? "当前没有在线访客的站点。" : "没有找到站点，换个关键词试试。")}</p>
        ) : null}

        {sites.length === 0 ? (
          <EmptySites />
        ) : (
          <SortableSites sites={orderedSites} visibleIds={filtered.map(site => site.id)} disableSort={sortDisabled}>{site => (
                <div className="management-site-content">
                  <Link to="/sites/$domain" params={{ domain: site.domain }} className="block" draggable={false}>
                    <Surface className="management-site-row">
                      <div className="management-site-identity flex w-full items-center gap-x-2.5">
                        <SiteFavicon domain={site.domain} version={site.iconVersion} className="size-[18px]" />
                        <div className="management-site-name min-w-0 flex-1">
                          <div className="management-site-heading">
                            <h3 title={site.name || site.domain} className="management-site-title text-base leading-6 font-semibold text-gray-900">{site.name || site.domain}</h3>
                          </div>
                        </div>
                        {layout === "grid" ? <p className="management-site-online"><i aria-hidden="true"/>{t("当前在线")} <NumberPop text={String(site.live || 0)} /></p> : null}
                      </div>
                      <div className="management-site-data">
                        {layout === "compact" ? <CompactMetrics site={site}/> : <>
                          <span className="h-12 max-w-sm management-grid-spark sm:max-w-none">
                            <SiteSparkline values={site.sparkline || []} />
                          </span>
                          <div className="management-site-summary">
                            <div className="management-site-visitors">
                              <strong className="management-site-visitors-value"><NumberPop text={numberShort(site.visitors || 0)} /></strong>
                              <span className="management-site-visitors-label">{t("位访客（近 24 小时）")}</span>
                            </div>
                            <span className="management-site-change">
                              {site.change > 0 ? (
                                <UIIcon name="arrow-up-right" className="me-0.5 inline-block h-3 w-3 text-green-500" />
                              ) : site.change < 0 ? (
                                <UIIcon name="arrow-down-right" className="me-0.5 inline-block h-3 w-3 text-red-500" />
                              ) : null}
                              <NumberPop text={`${Math.abs(site.change || 0)}%`} />
                            </span>
                          </div>
                        </>}
                      </div>
                    </Surface>
                  </Link>

                </div>
            )}</SortableSites>
        )}
      </div>
    </Shell>
  )
}

type OverviewSite = Awaited<ReturnType<typeof sitesFn>>[number]

function CompactMetrics({site}: {site: OverviewSite}) {
  const {t} = useT()
  const metrics: Array<[string, number]> = [
    [t("访客"), site.visitors],
    [t("访问次数"), site.visits],
    [t("浏览量"), site.pageviews],
    [t("当前在线"), site.live],
  ]
  return <>
    <span className="management-compact-spark"><SiteSparkline values={site.sparkline}/></span>
    <div className="management-compact-metrics">{metrics.map(([label,value]) => <div key={label} className={label === t("当前在线") ? "is-online" : ""}><strong><NumberPop text={numberShort(value)} /></strong><span>{label}</span></div>)}</div>
  </>
}

