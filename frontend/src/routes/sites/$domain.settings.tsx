import { Surface } from "~/components/Surface"
import { ActionLink } from "~/components/ActionButton"
import { SettingsLayout } from "~/components/SettingsLayout"
import { Outlet, createFileRoute, redirect, useLocation } from "@tanstack/react-router"
import { PluginProvider, PluginOutlet } from "~/lib/plugins"
import { SettingsHeader } from "~/components/SettingsChrome"
import { Shell } from "~/components/Shell"
import { SITE_SETTINGS_PAGES, UnifiedSettingsSidebar } from "~/components/UnifiedSettingsSidebar"
import { useT } from "~/lib/i18n"
import { meFn, siteSettingsFn } from "~/lib/actions"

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
  const page = SITE_SETTINGS_PAGES.find(item => pathname === item.to.replace("$domain", encodeURIComponent(domain))) ?? SITE_SETTINGS_PAGES[0]

  return (
    <Shell user={me}>
      <Surface radius="large" className="site-settings-workspace">
        <SettingsHeader
          title={t("settings.site_for")}
          siteDomain={domain}
          siteName={data.site.name || ""}
          iconVersion={data.iconVersion || 0}
          settingsRoute={page.to}
          back={(
            <ActionLink to="/sites/$domain" params={{ domain }} className="btn-secondary settings-back">
              {t("settings.back_stats")}
            </ActionLink>
          )}
        />
        <PluginProvider><SettingsLayout navigationTitle={t(page.label)} sidebar={<UnifiedSettingsSidebar currentDomain={domain} />}>
          <PluginOutlet path={pathname} domain={domain}><Outlet /></PluginOutlet>
        </SettingsLayout></PluginProvider>
      </Surface>
    </Shell>
  )
}
