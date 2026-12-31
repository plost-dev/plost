import { useEffect, useState, type ReactNode } from "react"
import { createPortal } from "react-dom"
import { readLastSiteDomain, useHeaderPortal } from "~/components/Shell"
import { SiteSwitcher } from "~/components/SiteSwitcher"
import { UIIcon } from "~/components/UIIcon"
import { useT } from "~/lib/i18n"
import { getCachedSiteDomains, refreshSiteDomains, type CachedSiteIdentity } from "~/lib/site-domains-cache"
import type { SiteSettingsRouteTo } from "~/lib/site-switch-target"

/** Resolves the active or last-visited site domain for settings header navigation and sidebar links. */
export function useSettingsSiteDomain(currentDomain?: string): string {
  const [sites, setSites] = useState<CachedSiteIdentity[]>(getCachedSiteDomains)

  useEffect(() => {
    let active = true
    void refreshSiteDomains()
      .then((list) => {
        if (active) setSites(list)
      })
      .catch(() => {})
    return () => {
      active = false
    }
  }, [currentDomain])

  const lastDomain = readLastSiteDomain()
  const hasLast = lastDomain && sites.some(site => site.domain === lastDomain)
  return currentDomain || (hasLast ? lastDomain : sites[0]?.domain || "")
}

/** Header contract for management pages; analytics keeps its own toolbar. */
export function ManagementHeader({title,description,icon,children}: {title:ReactNode;description?:string;icon?:string;children?:ReactNode}) {
  return <header className="squircle management-heading"><div><h1 className="management-heading-title">{icon ? <UIIcon name={icon}/> : null}{title}</h1>{description ? <p>{description}</p> : null}</div>{children ? <div className="management-heading-actions">{children}</div> : null}</header>
}

export function SettingsHeader({
  title,
  back,
  siteDomain,
  siteName,
  iconVersion,
  settingsRoute,
}: {
  title: string
  back: ReactNode
  siteDomain?: string
  siteName?: string
  /** When the site's uploaded icon last changed, so the top-bar icon is current. */
  iconVersion?: number
  settingsRoute?: SiteSettingsRouteTo
}) {
  const { t } = useT()
  const portal = useHeaderPortal()
  return (
    <>
      {portal.left && siteDomain
        ? createPortal(
            <>
              <span className="site-header-sep" aria-hidden="true">/</span>
              <SiteSwitcher
                domain={siteDomain}
                siteName={siteName}
                iconVersion={iconVersion}
                settingsRoute={settingsRoute || "/sites/$domain/settings"}
              />
            </>,
            portal.left,
          )
        : null}
      <ManagementHeader icon="settings" title={t(title || "")}>{back}</ManagementHeader>
    </>
  )
}
