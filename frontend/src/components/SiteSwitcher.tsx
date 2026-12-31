import { DropdownPanel, DropdownChevron, useOutsidePress } from "~/components/DropdownPanel"
import { Link, useRouter } from "@tanstack/react-router"
import { useEffect, useState } from "react"
import { getCachedSiteDomains, refreshSiteDomains, type CachedSiteIdentity } from "~/lib/site-domains-cache"
import { saveLastSiteDomain } from "./Shell"
import { SiteFavicon } from "./SiteFavicon"
import { siteSwitchTarget, type ActivityWindow, type SiteSettingsRouteTo } from "~/lib/site-switch-target"

export function SiteSwitcher({
  domain,
  siteName,
  iconVersion,
  readonly,
  activityWindow,
  settingsRoute,
}: {
  domain: string
  siteName?: string | null
  iconVersion?: number
  readonly?: boolean
  activityWindow?: ActivityWindow
  settingsRoute?: SiteSettingsRouteTo
}) {
  const router = useRouter()
  const [open, setOpen] = useState(false)
  const [sites, setSites] = useState<CachedSiteIdentity[]>(getCachedSiteDomains)
  const currentSite = sites.find((s) => s.domain === domain)
  const hasKnownIdentity = Boolean(currentSite || siteName)
  const [loaded, setLoaded] = useState(() => Boolean(readonly || hasKnownIdentity))
  const box = useOutsidePress(open, () => setOpen(false))

  useEffect(() => {
    if (readonly) return
    let active = true
    void refreshSiteDomains()
      .then((list) => {
        if (active) setSites(list)
      }, () => {})
      .finally(() => {
        if (active) setLoaded(true)
      })
    return () => { active = false }
  }, [readonly, domain])

  useEffect(() => {
    if (readonly) return
    function onKey(e: KeyboardEvent) {
      const tag = (e.target as HTMLElement)?.tagName
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || (e.target as HTMLElement)?.isContentEditable) return
      if (e.metaKey || e.ctrlKey || e.altKey) return
      const n = Number(e.key)
      if (n >= 1 && n <= 8 && sites[n - 1]) {
        e.preventDefault()
        setOpen(false)
        saveLastSiteDomain(sites[n - 1].domain)
        void router.navigate(siteSwitchTarget(sites[n - 1].domain, activityWindow, settingsRoute))
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [readonly, sites, activityWindow, settingsRoute, router])

  const resolvedName = siteName || currentSite?.name || ""
  const resolvedIconVersion = iconVersion !== undefined ? iconVersion : currentSite?.iconVersion
  const displayName = resolvedName || domain
  const fullTitle = resolvedName && resolvedName.toLowerCase() !== domain.toLowerCase() ? `${resolvedName} (${domain})` : domain
  const resolvingName = !readonly && !hasKnownIdentity && !loaded

  if (readonly) {
    return (
      <div className="squircle control-trigger site-switcher-trigger flex items-center gap-x-1.5 rounded-md px-2 text-sm font-medium text-gray-700" title={fullTitle}>
        <SiteFavicon domain={domain} version={resolvedIconVersion} className="size-4 shrink-0" />
        <span className="site-switcher-name max-w-[140px] truncate font-semibold sm:max-w-[210px]">{displayName}</span>
      </div>
    )
  }

  return (
    <div className="relative site-switcher min-w-0" ref={box}>
      <button
        type="button"
        title={fullTitle}
        aria-expanded={open}
        className="squircle control-trigger site-switcher-trigger flex items-center gap-x-1.5 rounded-md px-2 text-sm font-medium text-gray-700 hover:bg-gray-150/80"
        onClick={() => setOpen((v) => !v)}
      >
        <SiteFavicon domain={domain} version={resolvedIconVersion} className="size-4 shrink-0" />
        {resolvingName
          ? <span className="skeleton skeleton-line site-switcher-name-loading" aria-hidden="true" />
          : <span className="site-switcher-name max-w-[130px] truncate font-semibold sm:max-w-[200px]">{displayName}</span>}
        <DropdownChevron open={open} className="site-switcher-chevron shrink-0" />
      </button>
      <DropdownPanel open={open} onClose={() => setOpen(false)} className="site-switcher-menu absolute top-full start-0 z-20 mt-2 origin-top-left rtl:origin-top-right" surfaceClassName="squircle dashboard-popover">
        <div className="flex flex-col gap-1">
          {sites.map((site, index) => {
            const isCurrent = site.domain === domain
            const itemName = isCurrent ? resolvedName : site.name || ""
            const itemIconVersion = isCurrent ? resolvedIconVersion : site.iconVersion
            return (
              <Link
                key={site.domain}
                {...siteSwitchTarget(site.domain, activityWindow, settingsRoute)}
                data-selected={isCurrent}
                aria-current={isCurrent ? "page" : undefined}
                className="squircle control-menu-item flex items-center justify-between rounded-md px-4 py-2.5 text-sm leading-tight hover:bg-gray-100 hover:text-gray-900"
                onClick={() => {
                  saveLastSiteDomain(site.domain)
                  setOpen(false)
                }}
              >
                <span className="flex min-w-0 flex-1 items-center">
                  <SiteFavicon domain={site.domain} version={itemIconVersion} className="me-2 size-4 shrink-0" />
                  <span className="truncate">{itemName || site.domain}</span>
                  {itemName && itemName.toLowerCase() !== site.domain.toLowerCase() ? (
                    <span className="selection-detail ms-2 truncate text-xs font-normal text-gray-400">{site.domain}</span>
                  ) : null}
                </span>
                {sites.length > 1 && index < 8 ? <kbd className="ms-2 text-xs font-normal text-gray-400">{index + 1}</kbd> : null}
              </Link>
            )
          })}
        </div>
      </DropdownPanel>
    </div>
  )
}
