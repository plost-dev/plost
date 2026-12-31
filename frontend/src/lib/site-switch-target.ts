export type ActivityWindow = "30m" | "24h" | "7d"
export type ActivityRouteTo =
  | "/sites/$domain/activity/30m"
  | "/sites/$domain/activity/24h"
  | "/sites/$domain/activity/7d"
export type SiteSettingsRouteTo =
  | "/sites/$domain/settings"
  | "/sites/$domain/settings/visibility"
  | "/sites/$domain/settings/installation"
  | "/sites/$domain/settings/seo"
  | "/sites/$domain/settings/danger-zone"

export function normalizeActivityWindow(value: unknown): ActivityWindow {
  if (value === "30m" || value === "7d") return value
  return "24h"
}

export function activityRouteTo(window: ActivityWindow = "24h"): ActivityRouteTo {
  if (window === "30m") return "/sites/$domain/activity/30m"
  if (window === "7d") return "/sites/$domain/activity/7d"
  return "/sites/$domain/activity/24h"
}

/** Menu links and shortcuts must use the same destination for the current surface. */
export function siteSwitchTarget(domain: string, activityWindow?: ActivityWindow, settingsRoute?: SiteSettingsRouteTo) {
  if (settingsRoute) return { to: settingsRoute, params: { domain } }
  if (activityWindow) return { to: activityRouteTo(activityWindow), params: { domain } }
  return { to: "/sites/$domain" as const, params: { domain } }
}
