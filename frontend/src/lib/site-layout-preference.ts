import { createBrowserPreference } from "./browser-preference"

export type SiteLayout = "grid" | "compact"

const layoutValue = (value: unknown): SiteLayout => value === "grid" ? "grid" : "compact"

export function readSiteLayout(): SiteLayout {
  return typeof document === "undefined" ? "compact" : layoutValue(document.documentElement.dataset.siteLayout)
}

export const { set: setSiteLayout, subscribe: subscribeSiteLayout } = createBrowserPreference("litestats:site-layout", layout => {
  document.documentElement.dataset.siteLayout = layout
}, layoutValue)
