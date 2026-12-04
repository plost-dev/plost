import { DropdownPanel, DropdownChevron, useOutsidePress } from "~/components/DropdownPanel"
import { Link, useRouter } from "@tanstack/react-router"
import { useEffect, useState } from "react"
import { siteDomainsFn } from "~/lib/actions"
import { SiteFavicon } from "./SiteFavicon"
import { siteSwitchTarget, type ActivityWindow } from "~/lib/site-switch-target"

export function SiteSwitcher({
  domain,
  readonly,
  activityWindow,
}: {
  domain: string
  readonly?: boolean
  activityWindow?: ActivityWindow
}) {
  const router = useRouter()
  const [open, setOpen] = useState(false)
  const [sites, setSites] = useState<Array<{ domain: string, name?: string | null, iconVersion?: number }>>([])
  const box = useOutsidePress(open, () => setOpen(false))

  useEffect(() => {
    if (readonly) return
    void siteDomainsFn().then(setSites).catch(() => setSites([]))
  }, [readonly])

  useEffect(() => {
    if (readonly) return
    function onKey(e: KeyboardEvent) {
      const tag = (e.target as HTMLElement)?.tagName
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return
      if (e.metaKey || e.ctrlKey || e.altKey) return
      const n = Number(e.key)
      if (n >= 1 && n <= 8 && sites[n - 1]) {
        e.preventDefault()
        setOpen(false)
        void router.navigate(siteSwitchTarget(sites[n - 1].domain, activityWindow))
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [readonly, sites, activityWindow, router])

  const currentSite = sites.find((s) => s.domain === domain)
  const displayName = currentSite?.name || domain
  const fullTitle = currentSite?.name && currentSite.name.toLowerCase() !== domain.toLowerCase() ? `${currentSite.name} (${domain})` : domain

  if (readonly) {
    return (
      <div className="squircle control-trigger flex items-center gap-x-1.5 rounded-md pe-2.5 ps-0 text-sm font-medium text-gray-700" title={fullTitle}>
        <SiteFavicon domain={domain} version={currentSite?.iconVersion} className="size-4" />
        <span className="hidden truncate font-semibold sm:mr-1 sm:block lg:mr-0">{displayName}</span>
      </div>
    )
  }

  return (
    <div className="relative site-switcher" ref={box}>
      <button
        type="button"
        title={fullTitle}
        aria-expanded={open}
        className={activityWindow ? "squircle input select-trigger site-switcher-trigger" : "squircle control-trigger site-switcher-trigger flex items-center gap-x-1.5 rounded-md !ps-1.5 pe-2.5 text-sm font-medium text-gray-700 hover:bg-gray-150/80"}
        onClick={() => setOpen((v) => !v)}
      >
        <SiteFavicon domain={domain} version={currentSite?.iconVersion} className="size-4" />
        <span className="site-switcher-name hidden truncate font-semibold sm:mr-1 sm:block lg:mr-0">{displayName}</span>
        <DropdownChevron open={open} className="site-switcher-chevron hidden lg:block" />
      </button>
      <DropdownPanel open={open} onClose={() => setOpen(false)} className="site-switcher-menu absolute top-full start-0 z-20 mt-2 origin-top-left rtl:origin-top-right" surfaceClassName="squircle dashboard-popover">
          {sites.map((site, index) => (
            <Link
              key={site.domain}
              {...siteSwitchTarget(site.domain, activityWindow)}
              data-selected={site.domain === domain}
              aria-current={site.domain === domain ? "page" : undefined}
              className="squircle control-menu-item flex items-center justify-between rounded-md px-4 py-2.5 text-sm leading-tight hover:bg-gray-100 hover:text-gray-900"
              onClick={() => setOpen(false)}
            >
              <span className="flex min-w-0 flex-1 items-center">
                <SiteFavicon domain={site.domain} version={site.iconVersion} className="me-2 size-4 shrink-0" />
                <span className="truncate">{site.name || site.domain}</span>
                {site.name && site.name.toLowerCase() !== site.domain.toLowerCase() ? (
                  <span className="selection-detail ms-2 text-xs font-normal text-gray-400 truncate">{site.domain}</span>
                ) : null}
              </span>
              {sites.length > 1 && index < 8 ? <kbd className="ms-2 text-xs font-normal text-gray-400">{index + 1}</kbd> : null}
            </Link>
          ))}
        </DropdownPanel>
    </div>
  )
}
