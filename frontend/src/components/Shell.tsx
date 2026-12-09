import { DropdownPanel, useOutsidePress } from "~/components/DropdownPanel"
import { PageScrollbar } from "~/components/PageScrollbar"
import { UserAvatar } from "./UserAvatar"
import { UIIcon } from "./UIIcon"
import { Link, useRouter, useRouterState } from "@tanstack/react-router"
import { useState } from "react"
import { BrandMark } from "./BrandMark"
import { SiteFooter, type ShellUser } from "./SiteFooter"
import { logoutFn } from "~/lib/actions"
import { clearSettingsCache } from "~/lib/settings-cache"
import { useT } from "~/lib/i18n"

export { SiteFooter }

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
  // The URL changes before the next loader completes; keep the visible page's
  // layout until its component is replaced instead of styling it as the target.
  return (
    <div className={`flex min-h-full flex-col${layout === "management" ? " management-shell" : ""}`}>
      <SiteHeader user={user} search={headerSearch} />
      {/* The space under the last card equals the space between the header and the first one. */}
      <main className={`container-ls flex-1 ${layout === "management" ? "pb-8" : "pb-4"}`}>{children}</main>
      <SiteFooter user={user} />
      <PageScrollbar />
    </div>
  )
}

function headerNav(t: (key: string) => string): HeaderNavItem[] {
  const items: HeaderNavItem[] = [
    { key: "sites", to: "/dashboard", label: t("nav.sites") },
    { key: "account", to: "/settings", label: t("settings.title") },
  ]
  return items
}

function navActive(key: string, pathname: string) {
  if (key === "sites") return pathname === "/dashboard" || pathname.startsWith("/sites/") || pathname === "/sites" || pathname.startsWith("/share/")
  if (key === "account") return pathname === "/settings" || pathname.startsWith("/settings/")
  if (key === "api") return pathname === "/docs/api"
  return false
}

type HeaderNavItem = {
  key: string
  to: "/dashboard" | "/settings" | "/docs/api"
  label: string
}

function HeaderNav({
  items,
  pathname,
}: {
  items: HeaderNavItem[]
  pathname: string
}) {
  const { t } = useT()
  return (
    <nav className="site-header-nav" aria-label={t("主导航")}>
      {items.map((item) => (
        <Link
          key={item.key}
          to={item.to}
          aria-current={navActive(item.key, pathname) ? "page" : undefined}
          className={`squircle site-header-nav-link${navActive(item.key, pathname) ? " is-active" : ""}`}
        >
          {t(item.label)}
        </Link>
      ))}
    </nav>
  )
}

function SiteHeader({ user, search }: { user?: ShellUser, search?: React.ReactNode }) {
  const { t } = useT()
  const location = useRouterState({ select: (s) => s.location })
  const pathname = location.pathname
  const items = user ? headerNav(t) : []

  return (
    <header className="site-header">
      <div className="container-ls">
        <div className="site-header-bar">
          <Link to={user ? "/dashboard" : "/"} className="site-header-brand">
            <BrandMark />
          </Link>
          {user ? <HeaderNav items={items} pathname={pathname} /> : <span className="hidden md:block" />}
          <div className="site-header-actions">
            {user ? (
              <>
                {search ? <div className="site-header-search">{search}</div> : null}
                <UserMenu user={user} items={items} pathname={pathname} />
              </>
            ) : (
              <Link to="/login" className="squircle site-header-link">{t("nav.login")}</Link>
            )}
          </div>
        </div>
      </div>
    </header>
  )
}

// Icons for the pages the account menu carries on narrow screens.
const NAV_ICONS: Record<string, string> = { sites: "globe", api: "code" }

function UserMenu({
  user,
  items,
  pathname,
}: {
  user: NonNullable<ShellUser>
  items: HeaderNavItem[]
  pathname: string
}) {
  const router = useRouter()
  const { t } = useT()
  const [open, setOpen] = useState(false)
  const menuRef = useOutsidePress(open, () => setOpen(false))
  const item = "squircle site-header-menu-item menu-material-item"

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
          {/* The menu bar is hidden on narrow screens, so its pages move in here; settings is the profile link below. */}
          <div className="site-header-menu-mobile">
            {items.filter(item => item.key !== "account").map((entry) => (
              <Link
                key={entry.key}
                to={entry.to}
                aria-current={navActive(entry.key, pathname) ? "page" : undefined}
                className={`${item}${navActive(entry.key, pathname) ? " is-active" : ""}`}
                onClick={() => setOpen(false)}
              >
                <UIIcon name={NAV_ICONS[entry.key] || "circle"} /><span className="menu-material-label">{t(entry.label)}</span>
              </Link>
            ))}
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
