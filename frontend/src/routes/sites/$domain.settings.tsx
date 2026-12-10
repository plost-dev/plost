import { Surface } from "~/components/Surface"
import { ActionLink } from "~/components/ActionButton"
import { SettingsLayout } from "~/components/SettingsLayout"
import { Outlet, createFileRoute, redirect, useLocation, useRouter } from "@tanstack/react-router"
import { useEffect } from "react"
import { SettingsHeader } from "~/components/SettingsChrome"
import { Shell } from "~/components/Shell"
import { SITE_SETTINGS_PAGES, UnifiedSettingsSidebar } from "~/components/UnifiedSettingsSidebar"
import { useT } from "~/lib/i18n"
import { meFn, siteSettingsFn } from "~/lib/actions"
import { loadMapServices } from "~/lib/map-usage-actions"
import { prefetchSettings } from "~/lib/settings-cache"

export const Route = createFileRoute("/sites/$domain/settings")({
  // Switching pages keeps the site for a minute instead of asking again; saving calls router.invalidate().
  staleTime: 60_000,
  preloadStaleTime: 60_000,
  loader: async ({ params }) => {
    // Both at once: each is a round trip to the server.
    const settings = siteSettingsFn({ data: { domain: params.domain } })
    settings.catch(() => {})
    const me = await meFn()
    if (!me) throw redirect({ to: "/login" })
    return { me, data: await settings }
  },
  component: SettingsPage,
})

function SettingsPage() {
  const { me, data } = Route.useLoaderData()
  const { domain } = Route.useParams()
  const pathname = useLocation({ select: location => location.pathname.replace(/\/+$/, "") })
  const { t } = useT()
  const router = useRouter()
  // Preload site, system and account sub-pages so switching across the unified sidebar swaps immediately.
  useEffect(() => {
    void loadMapServices().catch(() => {})
    prefetchSettings()
    for (const route of Object.values(router.routesById)) {
      if (route.id.startsWith("/sites/$domain/settings/") || route.id.startsWith("/settings/")) {
        void router.loadRouteChunk(route)?.catch(() => {})
      }
    }
  }, [router])
  const page = SITE_SETTINGS_PAGES.find(item => pathname === item.to.replace("$domain", encodeURIComponent(domain))) ?? SITE_SETTINGS_PAGES[0]

  return (
    <Shell user={me}>
      <Surface radius="large" className="site-settings-workspace">
        <SettingsHeader
          title={t("settings.site_for")}
          domain={domain}
          name={data.site.name || ""}
          iconVersion={data.iconVersion || 0}
          back={(
            <ActionLink to="/sites/$domain" params={{ domain }} className="btn-secondary settings-back">
              {t("settings.back_stats")}
            </ActionLink>
          )}
        />
        <SettingsLayout navigationTitle={t(page.label)} sidebar={<UnifiedSettingsSidebar currentDomain={domain} />}>
          <Outlet />
        </SettingsLayout>
      </Surface>
    </Shell>
  )
}
