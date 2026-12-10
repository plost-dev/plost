import { siteDomainsFn } from "./actions"

export type CachedSiteIdentity = {
  domain: string
  name?: string | null
  iconVersion?: number
}

const STORAGE_KEY = "plost:site-identities"

function readStoredDomains(): CachedSiteIdentity[] {
  if (typeof localStorage === "undefined") return []
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed.filter((item): item is CachedSiteIdentity => item && typeof item.domain === "string")
  } catch {
    return []
  }
}

function writeStoredDomains(list: ReadonlyArray<CachedSiteIdentity>): void {
  if (typeof localStorage === "undefined") return
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(list))
  } catch {}
}

let cachedDomains: CachedSiteIdentity[] = readStoredDomains()
let inflight: Promise<CachedSiteIdentity[]> | null = null

/** Returns the most recently fetched site identity list so route transitions and hard reloads render immediately without flashing raw domains. */
export function getCachedSiteDomains(): CachedSiteIdentity[] {
  return cachedDomains
}

/** Replaces the shared site identity cache from the dashboard list loader. */
export function seedSiteDomainsCache(list: ReadonlyArray<CachedSiteIdentity>): void {
  const normalized = list.map((item) => ({
    domain: item.domain,
    name: item.name ?? null,
    iconVersion: item.iconVersion || 0,
  }))
  cachedDomains = normalized
  writeStoredDomains(normalized)
}

/** Merges one site's resolved name and optional iconVersion into the shared cache. */
export function upsertSiteDomainCache(item: CachedSiteIdentity): void {
  if (!item.domain) return
  const index = cachedDomains.findIndex((entry) => entry.domain === item.domain)
  const next = [...cachedDomains]
  if (index >= 0) {
    next[index] = {
      domain: item.domain,
      name: item.name !== undefined ? item.name : next[index].name,
      iconVersion: item.iconVersion !== undefined ? item.iconVersion : next[index].iconVersion,
    }
  } else {
    next.push({
      domain: item.domain,
      name: item.name ?? null,
      iconVersion: item.iconVersion || 0,
    })
  }
  cachedDomains = next
  writeStoredDomains(next)
}

/** Fetches the current site identity list and updates the shared in-memory + persistent cache. */
export async function refreshSiteDomains(): Promise<CachedSiteIdentity[]> {
  if (!inflight) {
    inflight = siteDomainsFn()
      .then((list) => {
        cachedDomains = list
        writeStoredDomains(list)
        return list
      })
      .finally(() => {
        inflight = null
      })
  }
  return inflight
}
