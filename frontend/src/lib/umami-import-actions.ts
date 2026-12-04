import { rpc } from "~/lib/rpc"

export type UmamiWebsite = { id: string; name: string; domain: string; events: number; first: number; last: number }
export type UmamiTarget = { websiteId: string; domain: string }
export type UmamiJobSite = {
  websiteId: string; name: string; domain: string; created: boolean; until?: number
  total: number; read: number; inserted: number; alreadyImported: number; skipped: number; otherTypes: number; days: number
  problems?: string[]
}
export type UmamiJob = {
  kind: "import" | "remove"; state: "running" | "done" | "failed" | "cancelled"; phase: "read" | "verify" | "cleanup"
  startedAt: number; finishedAt?: number; sites: UmamiJobSite[]; removed?: number; error?: string
}
export type UmamiImported = { domain: string; name: string; events: number }

export const umamiStatusFn = () => rpc<{ job: UmamiJob | null }>("/api/import/umami")
export const umamiImportedFn = () => rpc<{ sites: UmamiImported[] }>("/api/import/umami/sites")
export const umamiConnectFn = (url: string) => rpc<{ websites: UmamiWebsite[] }>("/api/import/umami/connect", "POST", { url })
export const umamiStartFn = (url: string, timezone: string, sites: UmamiTarget[]) => rpc<{ job: UmamiJob }>("/api/import/umami/start", "POST", { url, timezone, sites })
export const umamiCancelFn = () => rpc<{ ok: boolean }>("/api/import/umami/cancel", "POST")
export const umamiRemoveFn = (domain: string) => rpc<{ job: UmamiJob }>("/api/import/umami/sites/" + encodeURIComponent(domain), "DELETE")
