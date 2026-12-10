import { useEffect, useState } from "react"
import { siteCheckFn } from "~/lib/actions"
import { useT } from "~/lib/i18n"
import type { SiteCheckReport } from "~/lib/site-checks"

const healthCache = new Map<string, SiteCheckReport>()

/** Renders a cached, jitter-free site uptime status pill inside the shared header across stats and activity views. */
export function SiteHealthPill({
  domain,
  health,
  readonly = false,
}: {
  domain: string
  health?: SiteCheckReport | null
  readonly?: boolean
}) {
  const { t } = useT()
  const [fetched, setFetched] = useState<{ domain: string; report: SiteCheckReport | null }>(() => ({
    domain,
    report: healthCache.get(domain) ?? null,
  }))

  useEffect(() => {
    if (health) {
      healthCache.set(domain, health)
      setFetched({ domain, report: health })
    }
  }, [domain, health])

  useEffect(() => {
    if (readonly || health !== undefined) return
    setFetched({ domain, report: healthCache.get(domain) ?? null })
    let active = true
    void siteCheckFn({ data: { domain } }).then(
      ({ report }) => {
        healthCache.set(domain, report)
        if (active) setFetched({ domain, report })
      },
      () => {},
    )
    return () => {
      active = false
    }
  }, [domain, health, readonly])

  if (readonly) return null
  const activeReport = health ?? (fetched.domain === domain ? fetched.report : (healthCache.get(domain) ?? null))
  if (!activeReport?.enabled) return null

  const latest = activeReport.latest
  const fresh = !!latest && Date.parse(activeReport.now) - Date.parse(latest.checkedAt) <= 10 * 60_000
  const healthState = !fresh ? "unknown" : latest?.ok ? "good" : "bad"
  const httpLabel = fresh
    ? (activeReport.content && latest?.status === 200 ? t(latest.ok ? "页面正常" : "页面异常") : `HTTP ${latest?.status ?? "—"}`)
    : t("等待检查")

  return (
    <span
      className="squircle dashboard-health-inline hidden md:flex"
      title={latest?.error ? `${t("网站可用性")}: ${t(latest.error)}` : t("网站可用性")}
    >
      <span className={`health-inline-state is-${healthState}`}><i />{httpLabel}</span>
    </span>
  )
}
