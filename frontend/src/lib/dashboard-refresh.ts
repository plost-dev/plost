import {useRef, useState} from "react"
import {dashboardQuery, dashboardSummary, meFn} from "./actions"
import {useMinuteReportRefresh} from "./router-refresh"
import {settle, useSettled, type Settled} from "./settled"
import type {DashSearch} from "./range"

type Summary = Promise<Settled<Awaited<ReturnType<typeof dashboardSummary>>>>
type Viewer = Awaited<ReturnType<typeof meFn>>

/** A refresh only reads the current report and its viewer. Routing and user
 * preferences have their own loaders. A new navigation owns its own result. */
export function useDashboardRefresh(initial: Summary, base: string, search: DashSearch, viewer?: Viewer) {
  const [latest, setLatest] = useState<{initial: Summary, data: Summary, me?: Viewer} | null>(null)
  const active = useRef(initial)
  active.current = initial
  const current = latest?.initial === initial ? latest : {data: initial, me: viewer}
  const view = useSettled(current.data, JSON.stringify(search))
  const result = view.result
  const published = result?.ok && dashboardQuery(search) === "period=24h&interval=hour" ? result.value.asOf : undefined
  useMinuteReportRefresh(async () => {
    const data = settle(dashboardSummary(base, search))
    // A public share has no member controls. For a site, also recheck the session
    // so leaving an open page after logout cannot keep owner controls enabled.
    const [me] = await Promise.all([viewer === undefined ? undefined : meFn().catch(() => null), data])
    if (active.current === initial) setLatest({initial, data, me})
  }, published, view.pending)
  return {view, me:current.me}
}
