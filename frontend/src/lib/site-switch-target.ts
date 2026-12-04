export type ActivityWindow = "30m" | "24h" | "7d"

/** Menu links and shortcuts must use the same destination for the current surface. */
export function siteSwitchTarget(domain: string, activityWindow?: ActivityWindow) {
  if (activityWindow) return { to: "/sites/$domain/activity" as const, params: { domain }, search: { window: activityWindow } }
  return { to: "/sites/$domain" as const, params: { domain } }
}
