import { UIIcon } from "~/components/UIIcon"
import { SiteSparkline } from "~/components/SiteSparkline"
import { Surface } from "~/components/Surface"
import { SiteFavicon } from "~/components/SiteFavicon"
import { SortableSites } from "~/components/SortableSites"
import { redirect, Link, createFileRoute } from "@tanstack/react-router"
import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react"
import { Shell } from "~/components/Shell"
import { meFn, sitesFn } from "~/lib/actions"
import { OverviewHero } from "~/components/OverviewHero"
import { numberShort } from "~/lib/format"
import { useT } from "~/lib/i18n"
import { readSiteLayout, setSiteLayout, subscribeSiteLayout, type SiteLayout } from "~/lib/site-layout-preference"
import { useRouterAutoRefresh } from "~/lib/router-refresh"
import { NumberPop } from "~/components/NumberPop"
import { prefetchOverview } from "~/lib/overview-prefetch"

export const Route = createFileRoute("/dashboard")({
  // Everything the page needs leaves at once: who is signed in, the sites, and the overview's figures and map.
  loader: async () => {
    const sites = sitesFn()
    sites.catch(() => {})
    prefetchOverview()
    const me = await meFn()
    if (!me) throw redirect({ to: "/login" })
    return { me, sites: await sites }
  },
  component: DashboardPage,
})

function DashboardPage() {
  const { me, sites } = Route.useLoaderData()
  const { t } = useT()
  const [q, setQ] = useState("")
  const layout = useSyncExternalStore(subscribeSiteLayout, readSiteLayout, (): SiteLayout => "compact")
  const [layoutSaveFailed, setLayoutSaveFailed] = useState(false)
  // The figures update once a minute; new visits pushed by the server move only the live dots on the overview's map.
  useRouterAutoRefresh({ intervalMs: 60_000 })
  function changeLayout(value: SiteLayout) {
    setLayoutSaveFailed(!setSiteLayout(value))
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
    if (!s) return sites
    return sites.filter((site) => site.domain.toLowerCase().includes(s) || (site.name && site.name.toLowerCase().includes(s)))
  }, [q, sites])

  return (
    <Shell user={me} headerSearch={
      <div className="management-search relative">
        <div className="pointer-events-none absolute inset-y-0 start-0 flex items-center ps-3 text-gray-800">
          <UIIcon name="search" className="size-4" />
        </div>
        <input
          ref={searchRef}
          className="squircle input ps-9"
          aria-label={t("搜索站点")}
          placeholder={searching ? t("搜索站点") : t("按 / 搜索")}
          value={q}
          onFocus={() => setSearching(true)}
          onBlur={() => setSearching(false)}
          onChange={(e) => setQ(e.target.value)}
        />
      </div>
    }>
      <div>
        <OverviewHero sites={sites} layout={layout} onLayout={changeLayout} />
        {layoutSaveFailed ? <p className="text-xs text-gray-500" role="status">{t("已切换，当前浏览器无法保存显示方式。")}</p> : null}

        {q && filtered.length === 0 ? (
          <p className="mt-4 text-center text-gray-900">{t("没有找到站点，换个关键词试试。")}</p>
        ) : null}

        {sites.length === 0 ? (
          <div className="mx-auto flex max-w-md flex-col items-center justify-center py-12">
            <h3 className="text-center text-base font-medium text-gray-900">{t("添加第一个个人站点")}</h3>
            <p className="mt-1 text-center text-sm text-pretty text-gray-500">{t("用简洁、保护隐私的统计，更好地了解你的受众。")}</p>
            <Link to="/sites/new" className="squircle btn btn-primary mt-6">
              {t("添加网站")}</Link>
          </div>
        ) : (
          <SortableSites sites={sites} visibleIds={filtered.map(site => site.id)}>{site => (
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
                          <span className="h-12 max-w-sm text-indigo-500 sm:max-w-none">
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

