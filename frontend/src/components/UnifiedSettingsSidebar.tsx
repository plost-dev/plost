import { Link, useLocation } from "@tanstack/react-router"
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react"
import { usePlugins, available } from "~/lib/plugins"
import { DropdownChevron } from "./DropdownPanel"
import { SettingsNav } from "./SettingsLayout"
import { UIIcon as TabIcon } from "./UIIcon"
import { useT } from "~/lib/i18n"
import {
  SYSTEM_SETTINGS_PAGES,
  resolveSidebarGroup,
  stepSidebarGroup,
  type SidebarGroupId,
} from "~/lib/sidebar-accordion"

export { SYSTEM_SETTINGS_PAGES, resolveSidebarGroup, stepSidebarGroup, type SidebarGroupId }

export const SITE_SETTINGS_PAGES = [
  { to: "/sites/$domain/settings", label: "常规" },
  { to: "/sites/$domain/settings/visibility", label: "可见性" },
  { to: "/sites/$domain/settings/installation", label: "安装脚本" },
  { to: "/sites/$domain/settings/seo", label: "搜索引擎与 SEO" },
  { to: "/sites/$domain/settings/danger-zone", label: "危险操作" },
] as const

export const ACCOUNT_SETTINGS_PAGES = [
  { to: "/settings", label: "个人资料" },
  { to: "/settings/security", label: "安全" },
  { to: "/settings/api", label: "API" },
] as const

function SidebarGroup({
  title,
  icon,
  isOpen,
  isRouteGroup,
  onSelect,
  children,
}: {
  title: string
  icon: string
  isOpen: boolean
  isRouteGroup: boolean
  onSelect: () => void
  children: ReactNode
}) {
  const { t } = useT()
  const panelId = useId()
  return (
    <section className="settings-nav-group" data-open={String(isOpen)} data-active={String(isRouteGroup)}>
      <h3 className="settings-nav-group-heading">
        <button
          type="button"
          className="squircle settings-nav-group-toggle"
          aria-expanded={isOpen}
          aria-controls={panelId}
          onClick={onSelect}
        >
          <TabIcon name={icon} />
          <span className="settings-nav-group-label">{t(title)}</span>
          {!isOpen && isRouteGroup ? <span className="settings-nav-group-dot" aria-hidden="true" /> : null}
          <DropdownChevron open={isOpen} className="settings-nav-group-chevron" />
        </button>
      </h3>
      <div id={panelId} className="t-acc-panel">
        <div className="t-acc-panel-inner" inert={!isOpen}>
          <div className="settings-nav-group-body">{children}</div>
        </div>
      </div>
    </section>
  )
}

/** Shared settings sidebar combining Current Site, System, and Account sections as a single-open accordion. */
export function UnifiedSettingsSidebar({ currentDomain, selectedDomain }: { currentDomain?: string; selectedDomain?: string }) {
  const { t } = useT()
  const { config } = usePlugins()
  const pathname = useLocation({ select: location => location.pathname.replace(/\/+$/, "") || "/" })
  const rootRef = useRef<HTMLDivElement>(null)

  const resolvedDomain = currentDomain || selectedDomain || ""
  const hasSite = !!resolvedDomain
  const groups = useMemo<readonly SidebarGroupId[]>(
    () => hasSite ? ["site", "system", "account"] : ["system", "account"],
    [hasSite],
  )
  const routeGroup = resolveSidebarGroup(pathname, !!currentDomain)
  const [openGroup, setOpenGroup] = useState<SidebarGroupId>(() => groups.includes(routeGroup) ? routeGroup : groups[0])
  const openRef = useRef(openGroup)
  const groupsRef = useRef(groups)
  openRef.current = openGroup
  groupsRef.current = groups

  useEffect(() => {
    const allowed: readonly SidebarGroupId[] = hasSite ? ["site", "system", "account"] : ["system", "account"]
    setOpenGroup(allowed.includes(routeGroup) ? routeGroup : allowed[0])
  }, [routeGroup, hasSite])

  function activateGroup(next: SidebarGroupId) {
    setOpenGroup(next)
    const scroller = rootRef.current?.closest<HTMLElement>(".settings-sidebar")
    if (scroller) scroller.scrollTop = 0
  }

  useEffect(() => {
    const root = rootRef.current
    if (!root) return
    let accum = 0
    let lastDir = 0
    let lastWheelAt = 0
    let cooldownUntil = 0

    function onWheel(event: WheelEvent) {
      if (window.innerWidth < 1024 || event.ctrlKey || event.deltaY === 0 || Math.abs(event.deltaY) <= Math.abs(event.deltaX)) return

      const dy = event.deltaMode === 1 ? event.deltaY * 16 : event.deltaMode === 2 ? event.deltaY * 240 : event.deltaY
      const dir: 1 | -1 = dy > 0 ? 1 : -1
      const scroller = root?.closest<HTMLElement>(".settings-sidebar")
      if (scroller) {
        const canScrollDown = scroller.scrollTop + scroller.clientHeight < scroller.scrollHeight - 2
        const canScrollUp = scroller.scrollTop > 2
        if ((dir > 0 && canScrollDown) || (dir < 0 && canScrollUp)) {
          accum = 0
          return
        }
      }

      const next = stepSidebarGroup(groupsRef.current, openRef.current, dir)
      if (!next) {
        accum = 0
        return
      }

      event.preventDefault()
      const now = Date.now()
      if (now < cooldownUntil) {
        accum = 0
        return
      }
      if (dir !== lastDir || now - lastWheelAt > 180) accum = 0
      lastDir = dir
      lastWheelAt = now
      accum += dy
      if (Math.abs(accum) >= 44) {
        accum = 0
        cooldownUntil = now + 420
        setOpenGroup(next)
        if (scroller) scroller.scrollTop = 0
      }
    }

    root.addEventListener("wheel", onWheel, { passive: false })
    return () => root.removeEventListener("wheel", onWheel)
  }, [])

  const activeSiteItem = currentDomain
    ? SITE_SETTINGS_PAGES.find(item => pathname === item.to.replace("$domain", encodeURIComponent(currentDomain))) ?? SITE_SETTINGS_PAGES[0]
    : null

  return (
    <div ref={rootRef} className="settings-nav-groups">
      {resolvedDomain ? (
        <SidebarGroup
          title="当前站点"
          icon="globe"
          isOpen={openGroup === "site"}
          isRouteGroup={routeGroup === "site"}
          onSelect={() => activateGroup("site")}
        >
          <SettingsNav label={t("站点设置")}>
            {SITE_SETTINGS_PAGES.filter(item => available(config, item.to, resolvedDomain)).map((item) => {
              const active = !!currentDomain && activeSiteItem?.to === item.to
              return (
                <Link
                  key={item.to}
                  to={item.to}
                  params={{ domain: resolvedDomain }}
                  aria-current={active ? "page" : undefined}
                  className={`squircle settings-nav-link${active ? " is-active" : ""}`}
                >
                  {t(item.label)}
                </Link>
              )
            })}
          </SettingsNav>
        </SidebarGroup>
      ) : null}

      <SidebarGroup
        title="系统设置"
        icon="grid"
        isOpen={openGroup === "system"}
        isRouteGroup={routeGroup === "system"}
        onSelect={() => activateGroup("system")}
      >
        <SettingsNav label={t("系统设置")}>
          {SYSTEM_SETTINGS_PAGES.filter(item => available(config, item.to, resolvedDomain)).map((item) => {
            const active = pathname === item.to
            return (
              <Link
                key={item.to}
                to={item.to}
                aria-current={active ? "page" : undefined}
                className={`squircle settings-nav-link${active ? " is-active" : ""}`}
              >
                {t(item.label)}
              </Link>
            )
          })}
        </SettingsNav>
      </SidebarGroup>

      <SidebarGroup
        title="账户"
        icon="user"
        isOpen={openGroup === "account"}
        isRouteGroup={routeGroup === "account"}
        onSelect={() => activateGroup("account")}
      >
        <SettingsNav label={t("账户设置")}>
          {ACCOUNT_SETTINGS_PAGES.map((item) => {
            const active = pathname === item.to
            return (
              <Link
                key={item.to}
                to={item.to}
                aria-current={active ? "page" : undefined}
                className={`squircle settings-nav-link${active ? " is-active" : ""}`}
              >
                {t(item.label)}
              </Link>
            )
          })}
        </SettingsNav>
      </SidebarGroup>
    </div>
  )
}
