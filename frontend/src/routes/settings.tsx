import { createFileRoute, Outlet, redirect, useLocation } from "@tanstack/react-router"
import { PluginProvider, PluginOutlet } from "~/lib/plugins"
import { ActionLink } from "~/components/ActionButton"
import { SettingsHeader, useSettingsSiteDomain } from "~/components/SettingsChrome"
import { SettingsLayout } from "~/components/SettingsLayout"
import { Shell } from "~/components/Shell"
import { Surface } from "~/components/Surface"
import { ACCOUNT_SETTINGS_PAGES, SYSTEM_SETTINGS_PAGES, UnifiedSettingsSidebar } from "~/components/UnifiedSettingsSidebar"
import { accountSettingsFn } from "~/lib/actions"
import { useT } from "~/lib/i18n"

export const Route = createFileRoute("/settings")({
  // The pages share this loader, so switching between them neither waits for the server nor remounts the layout; each
  // page loads its own data. Switching pages keeps the account for a minute; saving calls router.invalidate().
  staleTime: 60_000,
  preloadStaleTime: 60_000,
  loader: async () => {
    try {
      return { data: await accountSettingsFn() }
    } catch {
      throw redirect({ to: "/login" })
    }
  },
  component: SettingsPage,
})

function SettingsPage() {
  const { data } = Route.useLoaderData()
  const pathname = useLocation({ select: location => location.pathname.replace(/\/+$/, "") || "/" })
  const { t } = useT()
  const selectedDomain = useSettingsSiteDomain()

  const activeItem = [...ACCOUNT_SETTINGS_PAGES, ...SYSTEM_SETTINGS_PAGES].find(item => item.to === pathname)

  return (
    <Shell user={data.user}>
      <Surface radius="large" className="site-settings-workspace">
        <SettingsHeader
          title={t("settings.title")}
          siteDomain={selectedDomain || undefined}
          settingsRoute="/sites/$domain/settings"
          back={(
            <ActionLink to="/dashboard" className="btn-secondary settings-back">
              {t("settings.back_sites")}
            </ActionLink>
          )}
        />
        <PluginProvider><SettingsLayout navigationTitle={t(activeItem?.label || "设置")} sidebar={<UnifiedSettingsSidebar selectedDomain={selectedDomain} />}>
          <PluginOutlet path={pathname}><Outlet /></PluginOutlet>
        </SettingsLayout></PluginProvider>
      </Surface>
    </Shell>
  )
}
