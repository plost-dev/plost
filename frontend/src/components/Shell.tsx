import { DropdownPanel, useOutsidePress } from "~/components/DropdownPanel"
import { PageScrollbar } from "~/components/PageScrollbar"
import { UserAvatar } from "./UserAvatar"
import { UIIcon } from "./UIIcon"
import { Link, useRouter, useRouterState } from "@tanstack/react-router"
import { createContext, useContext, useEffect, useMemo, useState } from "react"
import { BrandMark } from "./BrandMark"
import { SiteFooter, type ShellUser } from "./SiteFooter"
import { logoutFn } from "~/lib/actions"
import { clearSettingsCache } from "~/lib/settings-cache"
import { useT } from "~/lib/i18n"

export { SiteFooter }

const LAST_SITE_STORAGE_KEY = "plost:last-site"

export type HeaderPortalSlots = {
  left: HTMLDivElement | null
  right: HTMLDivElement | null
  sub: HTMLDivElement | null
}

const HeaderPortalContext = createContext<HeaderPortalSlots>({ left: null, right: null, sub: null })

/** Provides header slots for site analytics and activity pages to mount toolbar controls directly in the sticky header. */
export function useHeaderPortal() {
  return useContext(HeaderPortalContext)
}

export function readLastSiteDomain(): string {
  try {
    return sessionStorage.getItem(LAST_SITE_STORAGE_KEY) || ""
  } catch {
    return ""
  }
}

export function saveLastSiteDomain(domain: string): void {
  if (!domain) return
  try {
    sessionStorage.setItem(LAST_SITE_STORAGE_KEY, domain)
  } catch {}
}

function activeSiteFromPathname(pathname: string): string {
  const match = /^\/sites\/([^/]+)(?:\/|$)/.exec(pathname)
  if (!match || match[1] === "new") return ""
  try {
    return decodeURIComponent(match[1])
  } catch {
    return match[1]
  }
}

export function Shell({
  user,
  children,
  layout = "management",
  headerSearch,
}: {
  user?: ShellUser
  children: React.ReactNode
  layout?: "management" | "analytics"
  /** Page-owned search field shown in the header, left of the account menu. */
  headerSearch?: React.ReactNode
}) {
  const [leftSlot, setLeftSlot] = useState<HTMLDivElement | null>(null)
  const [rightSlot, setRightSlot] = useState<HTMLDivElement | null>(null)
  const [subSlot, setSubSlot] = useState<HTMLDivElement | null>(null)
  const portalSlots = useMemo(() => ({ left: leftSlot, right: rightSlot, sub: subSlot }), [leftSlot, rightSlot, subSlot])

  // The URL changes before the next loader completes; keep the visible page's
  // layout until its component is replaced instead of styling it as the target.
  return (
    <HeaderPortalContext.Provider value={portalSlots}>
      <div className={`flex min-h-full flex-col${layout === "management" ? " management-shell" : ""}`}>
        <SiteHeader
          user={user}
          search={headerSearch}
          setLeftSlot={setLeftSlot}
          setRightSlot={setRightSlot}
          setSubSlot={setSubSlot}
        />
        {/* The space under the last card equals the space between the header and the first one. */}
        <main className={`container-ls flex-1 ${layout === "management" ? "pb-8" : "pb-4"}`}>{children}</main>
        <SiteFooter user={user} />
        <PageScrollbar />
      </div>
    </HeaderPortalContext.Provider>
  )
}

function SiteHeader({
  user,
  search,
  setLeftSlot,
  setRightSlot,
  setSubSlot,
}: {
  user?: ShellUser
  search?: React.ReactNode
  setLeftSlot: (el: HTMLDivElement | null) => void
  setRightSlot: (el: HTMLDivElement | null) => void
  setSubSlot: (el: HTMLDivElement | null) => void
}) {
  const { t } = useT()
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const activeDomain = activeSiteFromPathname(pathname)
  const settingsActive =
    pathname === "/settings" ||
    pathname.startsWith("/settings/") ||
    /^\/sites\/[^/]+\/settings(?:\/|$)/.test(pathname)

  useEffect(() => {
    if (activeDomain) saveLastSiteDomain(activeDomain)
  }, [activeDomain])

  const settingsClass = `squircle ui-icon-button site-header-tool${settingsActive ? " is-active" : ""}`

  return (
    <header className="site-header">
      <div className="container-ls">
        <div className="site-header-bar">
          <div className="site-header-left">
            <Link
              to={user ? "/dashboard" : "/"}
              className="site-header-brand"
              title={user ? t("全部站点") : undefined}
              aria-label={user ? t("全部站点") : "Plost"}
            >
              <BrandMark />
            </Link>
            <div ref={setLeftSlot} className="site-header-left-slot" />
          </div>
          <div ref={setRightSlot} className="site-header-right-slot" />
          <div className="site-header-actions">
            {user ? (
              <>
                {search ? <div className="site-header-search">{search}</div> : null}
                {activeDomain ? (
                  <Link
                    to="/sites/$domain/settings"
                    params={{ domain: activeDomain }}
                    className={settingsClass}
                    aria-label={t("设置")}
                    title={t("设置")}
                    aria-current={settingsActive ? "page" : undefined}
                  >
                    <UIIcon name="settings" />
                  </Link>
                ) : (
                  <Link
                    to="/settings"
                    className={settingsClass}
                    aria-label={t("设置")}
                    title={t("设置")}
                    aria-current={settingsActive ? "page" : undefined}
                  >
                    <UIIcon name="settings" />
                  </Link>
                )}
                <UserMenu user={user} pathname={pathname} />
              </>
            ) : (
              <Link to="/login" className="squircle site-header-link">{t("nav.login")}</Link>
            )}
          </div>
        </div>
      </div>
      <div ref={setSubSlot} className="site-header-sub-slot" />
    </header>
  )
}

function UserMenu({
  user,
  pathname,
}: {
  user: NonNullable<ShellUser>
  pathname: string
}) {
  const router = useRouter()
  const { t } = useT()
  const [open, setOpen] = useState(false)
  const menuRef = useOutsidePress(open, () => setOpen(false))
  const item = "squircle site-header-menu-item menu-material-item"
  const sitesActive = pathname === "/dashboard" || pathname.startsWith("/sites/")

  return (
    <div className="relative" ref={menuRef}>
      <button
        type="button"
        className="squircle site-header-account t-press"
        aria-label={t("账户菜单")}
        aria-expanded={open}
        aria-haspopup="menu"
        onClick={() => setOpen((v) => !v)}
      >
        <UserAvatar avatar={user.avatar} gravatarUrl={user.gravatarUrl} name={user.name || user.email} className="squircle site-header-avatar" />
      </button>
      <DropdownPanel open={open} onClose={() => setOpen(false)} motion="menu" origin="top-right" className="absolute top-full end-0 z-50 mt-2 w-48"
        surfaceClassName="squircle site-header-menu menu-material"
      ><div role="menu">
          <div className="site-header-menu-mobile">
            <Link
              to="/dashboard"
              aria-current={sitesActive ? "page" : undefined}
              className={`${item}${sitesActive ? " is-active" : ""}`}
              onClick={() => setOpen(false)}
            >
              <UIIcon name="globe" /><span className="menu-material-label">{t("全部站点")}</span>
            </Link>
            <div className="site-header-menu-line" />
          </div>
          <Link
            to="/settings"
            aria-current={pathname === "/settings" ? "page" : undefined}
            className={`${item}${pathname === "/settings" ? " is-active" : ""}`}
            onClick={() => setOpen(false)}
          >
            <UIIcon name="user" /><span className="menu-material-label">{t("个人资料设置")}</span>
          </Link>
          <div className="site-header-menu-line" />
          <button
            type="button"
            className={`${item} w-full text-start`}
            onClick={async () => {
              await logoutFn()
              clearSettingsCache()
              await router.navigate({ to: "/login" })
            }}
          >
            <UIIcon name="logout" /><span className="menu-material-label">{t("nav.logout")}</span>
          </button>
        </div></DropdownPanel>
    </div>
  )
}
