import { useSyncExternalStore } from "react"

const revisions = new Map<string,number>()
const listeners = new Set<() => void>()
/** Resolves once the browser holds the image, so swapping to it does not show an empty frame. */
export function preloadFavicon(src: string) {
  return new Promise<void>(resolve => {
    const image = new Image()
    image.onload = image.onerror = () => resolve()
    image.referrerPolicy = "no-referrer"
    image.src = src
  })
}
export async function refreshFavicon(domain: string) {
  const next = (revisions.get(domain) || 0) + 1
  await preloadFavicon(faviconSourceURL(domain, 0, next))
  revisions.set(domain, next)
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
