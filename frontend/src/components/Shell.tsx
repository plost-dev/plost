import { DropdownPanel, useOutsidePress } from "~/components/DropdownPanel"
import { UserAvatar } from "./UserAvatar"
import { UIIcon } from "./UIIcon"
import { Link, useRouter, useRouterState, type AnyRouter } from "@tanstack/react-router"
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react"
import { BrandMark } from "./BrandMark"
import { GithubGlyph, LanguageGlyph, MoonGlyph, SunGlyph } from "./FooterGlyphs"
import { logoutFn, trafficPulseFn, updateProfileFn } from "~/lib/actions"
import { clearSettingsCache } from "~/lib/settings-cache"
import { numberShort } from "~/lib/format"
import { LOCALES, useT, type Locale } from "~/lib/i18n"
import { CountryFlag } from "./icons"
import { SuccessCheck } from "./SuccessCheck"
import { createThemeUpdate } from "~/lib/theme-update"
import { showToast } from "~/lib/toast"
import { TooltipGroup } from "./TooltipGroup"

type ShellUser = {
  isAdmin?: boolean
  name: string
  email: string
  avatar?: string | null
  gravatarUrl?: string
  theme?: string
  locale?: string
} | null | undefined

type TrafficPulse = {
  sites: { count: number, visitors: number, visits: number, pageviews: number }
}

function fill(template: string, n: number) {
  return template.replace("{n}", numberShort(n))
}

function FooterPulse({ user, visible }: { user?: ShellUser, visible: boolean }) {
  const { t } = useT()
  const [pulse, setPulse] = useState<TrafficPulse | null>(null)
  const signedIn = Boolean(user)

  useEffect(() => {
    if (!signedIn || !visible) return
    let alive = true
    const load = () => {
      void trafficPulseFn().then((data) => {
        if (alive && data) setPulse(data)
      }).catch(() => {})
    }
    load()
    const timer = window.setInterval(load, 30_000)
    return () => {
      alive = false
      window.clearInterval(timer)
    }
  }, [signedIn, visible])

  if (!user || !pulse) return <span />

  return (
    <Link to="/dashboard" className="site-footer-pulse">
      <span>{fill(t("footer.sites"), pulse.sites.count)}</span>
      <span className="site-footer-pulse-dot" aria-hidden="true">·</span>
      <span>{fill(t("footer.today_visitors"), pulse.sites.visitors)}</span>
      <span className="site-footer-pulse-dot" aria-hidden="true">·</span>
      <span>{fill(t("footer.today_visits"), pulse.sites.visits)}</span>
      <span className="site-footer-pulse-dot" aria-hidden="true">·</span>
      <span>{fill(t("footer.today_views"), pulse.sites.pageviews)}</span>
    </Link>
  )
}

export function SiteFooter({ user }: { user?: ShellUser }) {
  const { t } = useT()
  const footer = useRef<HTMLElement>(null)
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    if (!footer.current) return
    if (!("IntersectionObserver" in window)) {
      setVisible(true)
      return
    }
    const observer = new IntersectionObserver(([entry]) => setVisible(entry.isIntersecting))
    observer.observe(footer.current)
    return () => observer.disconnect()
  }, [])
  return (
    <footer className="site-footer" ref={footer}>
      <div className="container-ls site-footer-inner">
        <p className="site-footer-meta">
          <span className="footer-copyright">© {new Date().getFullYear()} Plost</span>
          <span aria-hidden="true">·</span>
          <span>{t("footer.own")}</span>
        </p>
        <FooterPulse user={user} visible={visible} />
        <TooltipGroup className="site-footer-links" anchorSelector=".site-footer">
          <FooterLanguage user={user} />
          {user ? <FooterTheme user={user} /> : null}
          <a href="https://github.com/plost-dev/plost" target="_blank" rel="noopener noreferrer" className="squircle site-footer-tool site-footer-github" aria-label={t("GitHub 仓库")} data-tooltip={t("GitHub 仓库")}>
            <GithubGlyph />
          </a>
          <a href="https://plo.st" target="_blank" rel="noopener noreferrer" className="squircle site-footer-tool site-footer-brand" aria-label={t("Plost 官网")} data-tooltip={t("Plost 官网")}>
            <BrandMark />
          </a>
        </TooltipGroup>
      </div>
    </footer>
  )
}

/** Opens on hover with a mouse and on click or tap otherwise; signed in, the choice is saved to the account,
 *  signed out it is kept on this device (plost:locale, read by rootPreferencesFn). */
function FooterLanguage({ user }: { user?: ShellUser }) {
  const { locale, setLocale, t } = useT()
  const router = useRouter()
  const [open, setOpen] = useState(false)
  // Set synchronously: a click can arrive before React re-renders after the pointerenter that opened the menu.
  const openedByHover = useRef(false)
  const [focusChecked, setFocusChecked] = useState(false)
  // Closing because the pointer went to a neighbouring control skips the slide-away.
  const [instant, setInstant] = useState(false)
  const [pending, setPending] = useState(false)
  const close = () => setOpen(false)
  const boxRef = useOutsidePress(open, close)
  const checked = useRef<HTMLButtonElement>(null)
  const leaveTimer = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearTimeout(leaveTimer.current), [])
  const choose = async (next: Locale) => {
    setOpen(false)
    if (next === locale) return
    setPending(true)
    try {
      if (user) await updateProfileFn({ data: { locale: next } })
      else localStorage.setItem("plost:locale", next)
      await setLocale(next)
      if (user) await router.invalidate()
    } catch {
      showToast("保存失败", "error")
    } finally {
      setPending(false)
    }
  }
  const label = t("语言")
  return <div className="site-footer-language" ref={boxRef}
    onPointerEnter={event => { if (event.pointerType !== "mouse") return; window.clearTimeout(leaveTimer.current); if (!open) { openedByHover.current = true; setFocusChecked(false) } setInstant(false); setOpen(true) }}
    onPointerLeave={event => {
      if (event.pointerType !== "mouse") return
      // Straight onto a neighbouring footer control: close at once. Otherwise wait, so the pointer can cross the
      // gap up to the card.
      const to = event.relatedTarget instanceof Element ? event.relatedTarget.closest(".site-footer-tool") : null
      if (to) { window.clearTimeout(leaveTimer.current); setInstant(true); close(); return }
      leaveTimer.current = window.setTimeout(close, 180)
    }}>
    <button type="button" className="squircle site-footer-tool" disabled={pending} aria-label={label}
      aria-haspopup="menu" aria-expanded={open} onClick={event => {
        // The first mouse click after hovering keeps the menu the hover opened; later clicks and keys toggle it.
        const keep = openedByHover.current && event.detail > 0
        openedByHover.current = false
        setFocusChecked(true)
        setInstant(false)
        if (!keep) setOpen(value => !value)
      }}>
      <LanguageGlyph />
    </button>
    <DropdownPanel open={open} initialFocusRef={focusChecked ? checked : undefined} onClose={close} motion="panel" className={`language-menu-panel${instant ? " is-instant" : ""}`} surfaceClassName="squircle choice-menu language-menu"><div role="menu" aria-label={label} className="language-menu-grid">
      {LOCALES.map(item => <button key={item.code} ref={item.code === locale ? checked : undefined} type="button" role="menuitemradio" aria-checked={item.code === locale}
        className={`squircle choice-menu-item language-menu-item${item.code === locale ? " is-active" : ""}`} onClick={() => void choose(item.code)}>
        <CountryFlag code={item.flag} shape="square" className="language-menu-flag" />
        <span className="choice-menu-name" lang={item.code}>{item.name}</span>
        {item.code === locale ? <SuccessCheck key={String(open)} tone="accent" animate={open} className="language-menu-check" /> : null}
      </button>)}
    </div></DropdownPanel>
  </div>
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
  // The URL changes before the next loader completes; keep the visible page's
  // layout until its component is replaced instead of styling it as the target.
  return (
    <div className={`flex min-h-full flex-col${layout === "management" ? " management-shell" : ""}`}>
      <SiteHeader user={user} search={headerSearch} />
      {/* The space under the last card equals the space between the header and the first one. */}
      <main className={`container-ls flex-1 ${layout === "management" ? "pb-8" : "pb-4"}`}>{children}</main>
      <SiteFooter user={user} />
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

function subscribeSystemTheme(onChange: () => void) {
  const media = window.matchMedia("(prefers-color-scheme: dark)")
  media.addEventListener("change", onChange)
  return () => media.removeEventListener("change", onChange)
}

function systemIsDark() {
  return window.matchMedia("(prefers-color-scheme: dark)").matches
}

function ThemeSwitch({ dark, onChange, disabled }: { dark: boolean, disabled?: boolean, onChange: (next: string) => void }) {
  const { t } = useT()
  return <button type="button" className={`squircle site-footer-tool theme-toggle${dark ? " is-dark" : ""}`} disabled={disabled}
    aria-label={t(dark ? "切换到浅色模式" : "切换到深色模式")}
    data-tooltip={t(dark ? "切换到浅色模式" : "切换到深色模式")}
    onClick={() => onChange(dark ? "light" : "dark")}>
    <SunGlyph className="theme-toggle-sun"/>
    <MoonGlyph className="theme-toggle-moon"/>
  </button>
}

const themeUpdates = new WeakMap<AnyRouter, ReturnType<typeof createThemeUpdate>>()
function themeUpdateFor(router: AnyRouter) {
  let update = themeUpdates.get(router)
  if (!update) {
    update = createThemeUpdate(
      theme => updateProfileFn({data: {theme}}),
      async () => { router.clearCache(); await router.invalidate({sync: true}) },
    )
    themeUpdates.set(router, update)
  }
  return update
}

// A failed appearance save is reported once, even if the page is remounted while the failure is still the current state.
const reportedFailures = new WeakSet<object>()

function FooterTheme({ user }: { user: NonNullable<ShellUser> }) {
  const update = themeUpdateFor(useRouter())
  const snapshot = useSyncExternalStore(update.subscribe, update.getSnapshot, () => undefined)
  const change = snapshot?.email === user.email ? snapshot : undefined
  const theme = change?.theme || user.theme || "system"
  const systemDark = useSyncExternalStore(subscribeSystemTheme, systemIsDark, () => false)
  const dark = theme === "dark" || (theme === "system" && systemDark)
  // Applied before the first paint, and remembered for public/theme.js, so a reload opens in the account's theme
  // instead of flashing the browser's last one first.
  useLayoutEffect(() => {
    document.documentElement.dataset.theme = dark ? "dark" : "light"
    if (!change?.pending) try { localStorage.setItem("plost:theme", theme) } catch {}
  }, [dark, theme, change?.pending])
  useEffect(() => {
    if (change?.failed && !reportedFailures.has(change)) {
      reportedFailures.add(change)
      showToast("外观保存失败，请重试", "error")
    }
  }, [change])
  return <ThemeSwitch dark={dark} disabled={change?.pending} onChange={next => { void update.change(user.email, theme, next) }} />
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
