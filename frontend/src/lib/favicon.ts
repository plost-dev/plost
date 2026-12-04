import { useSyncExternalStore } from "react"

const revisions = new Map<string,number>()
const listeners = new Set<() => void>()
export function refreshFavicon(domain: string) {
  revisions.set(domain, (revisions.get(domain) || 0) + 1)
  listeners.forEach(listener => listener())
}
export function useFaviconRevision(domain: string) {
  return useSyncExternalStore(listener => { listeners.add(listener); return () => { listeners.delete(listener) } }, () => revisions.get(domain) || 0, () => 0)
}
/** The cache epoch also bypasses redirects saved by the old browser-to-service route. */
export function faviconSourceURL(name: string, version = 0, refresh = 0) {
  const query = new URLSearchParams({ cache: "local-v1" })
  if (version) query.set("v", String(version))
  else if (refresh) query.set("refresh", String(refresh))
  return `/favicon/sources/${encodeURIComponent(name)}?${query}`
}
