import { Link, useLocation, useRouter } from "@tanstack/react-router"
import { useEffect, useState } from "react"
import { Select } from "./Select"
import { SettingsNav } from "./SettingsLayout"
import { readLastSiteDomain, saveLastSiteDomain } from "./Shell"
import { UIIcon as TabIcon } from "./UIIcon"
import { getCachedSiteDomains, refreshSiteDomains, type CachedSiteIdentity } from "~/lib/site-domains-cache"
import { useT } from "~/lib/i18n"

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

export const SYSTEM_SETTINGS_PAGES = [
  { to: "/settings/appearance", label: "界面外观" },
  { to: "/settings/map", label: "访客地图" },
  { to: "/settings/geoip", label: "IP 数据库" },
  { to: "/settings/notifications", label: "通知推送" },
  { to: "/settings/ai", label: "AI 模型" },
  { to: "/settings/backup", label: "备份与恢复" },
  { to: "/settings/import", label: "数据导入" },
  { to: "/settings/system", label: "系统状态" },
] as const

/** Shared settings sidebar combining Current Site, System, and Account sections in one workspace. */
export function UnifiedSettingsSidebar({ currentDomain }: { currentDomain?: string }) {
  const { t } = useT()
  const router = useRouter()
  const pathname = useLocation({ select: location => location.pathname.replace(/\/+$/, "") || "/" })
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
  const hasLast = lastDomain && sites.some(s => s.domain === lastDomain)
  const selectedDomain = currentDomain || (hasLast ? lastDomain : sites[0]?.domain || "")
  const activeSiteItem = currentDomain
    ? SITE_SETTINGS_PAGES.find(item => pathname === item.to.replace("$domain", encodeURIComponent(currentDomain))) ?? SITE_SETTINGS_PAGES[0]
    : null

  return (
    <>
      {selectedDomain ? (
        <div className="mb-6">
          <h3 className="settings-nav-group-title">
            <TabIcon name="globe" />
            {t("当前站点")}
          </h3>
          {sites.length > 1 ? (
            <Select
              aria-label={t("选择站点")}
              className="squircle input settings-site-picker"
              value={selectedDomain}
              onValueChange={(next) => {
                saveLastSiteDomain(next)
                void router.navigate({
                  to: activeSiteItem ? activeSiteItem.to : "/sites/$domain/settings",
                  params: { domain: next },
                })
              }}
            >
              {sites.map(site => (
                <option key={site.domain} value={site.domain}>
                  {site.name && site.name.toLowerCase() !== site.domain.toLowerCase()
                    ? `${site.name} (${site.domain})`
                    : site.domain}
                </option>
              ))}
            </Select>
          ) : null}
          <SettingsNav label={t("站点设置")}>
            {SITE_SETTINGS_PAGES.map((item) => {
              const active = !!currentDomain && activeSiteItem?.to === item.to
              return (
                <Link
                  key={item.to}
                  to={item.to}
                  params={{ domain: selectedDomain }}
                  aria-current={active ? "page" : undefined}
                  className={`squircle settings-nav-link${active ? " is-active" : ""}`}
                >
                  {t(item.label)}
                </Link>
              )
            })}
          </SettingsNav>
        </div>
      ) : null}

      <div>
        <h3 className="settings-nav-group-title">
          <TabIcon name="grid" />
          {t("系统设置")}
        </h3>
        <SettingsNav label={t("系统设置")}>
          {SYSTEM_SETTINGS_PAGES.map((item) => {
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
      </div>

      <div className="mt-6">
        <h3 className="settings-nav-group-title">
          <TabIcon name="user" />
          {t("账户")}
        </h3>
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
      </div>
    </>
  )
}
