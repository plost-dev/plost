import { useEffect, useRef } from "react"
import { useRouter } from "@tanstack/react-router"

type RefreshOptions = {
  intervalMs?: number
  onError?: () => void
  scheduler?: Pick<Window, "setInterval" | "clearInterval">
  visibility?: Pick<Document, "visibilityState">
}

function startRouterRefresh(refresh: () => Promise<unknown>, {
  intervalMs = 30_000,
  onError,
  scheduler = window,
  visibility = document,
}: RefreshOptions = {}) {
  let disposed = false
  let refreshing = false
  const timer = scheduler.setInterval(() => {
    if (disposed || refreshing || visibility.visibilityState !== "visible") return
    refreshing = true
    void refresh().catch(() => onError?.()).finally(() => { refreshing = false })
  }, intervalMs)
  return () => {
    disposed = true
    scheduler.clearInterval(timer)
  }
}

/** `skip` holds a tick back while data a loader handed over is still loading, so slow refreshes never pile up. */
export function useRouterAutoRefresh({enabled = true, intervalMs, onError, skip}: {enabled?: boolean; intervalMs?: number; onError?: () => void; skip?: () => boolean} = {}) {
  const router = useRouter()
  const errorRef = useRef(onError)
  errorRef.current = onError
  const skipRef = useRef(skip)
  skipRef.current = skip
  useEffect(() => {
    if (!enabled) return
    return startRouterRefresh(async () => { if (!skipRef.current?.()) await router.invalidate() }, {intervalMs, onError: () => errorRef.current?.()})
  }, [router, enabled, intervalMs])
}

/** Check just after the server's next minute. If a generation is still computing,
 * retry with backoff. Long ranges and filters use a regular minute interval. */
export function reportRefreshDelay(asOf: number | undefined, now: number, retries: number) {
  const minute = 60_000
  if (asOf === undefined) return minute
  const untilPublish = (asOf + 60) * 1000 + 1500 - now
  if (untilPublish > 0) return Math.min(untilPublish, minute)
  return Math.min(3000 * 2 ** Math.min(retries, 5), minute)
}

export function useMinuteReportRefresh(refresh: () => Promise<void>, asOf: number | undefined, loading: boolean) {
  const callback = useRef(refresh)
  callback.current = refresh
  const pending = useRef(loading)
  pending.current = loading
  useEffect(() => {
    let disposed = false
    let retries = 0
    let checking = false
    let timer: number
    function schedule() {
      window.clearTimeout(timer)
      if (!disposed && document.visibilityState === "visible") {
        timer = window.setTimeout(check, reportRefreshDelay(asOf, Date.now(), retries))
      }
    }
    async function check() {
      if (disposed || checking || document.visibilityState !== "visible") return
      if (pending.current) { schedule(); return }
      checking = true
      try {
        await callback.current()
      } catch {
        // A transient error leaves the previous result available until the next check.
      } finally {
        checking = false
        retries++
        schedule()
      }
    }
    function visibilityChanged() {
      window.clearTimeout(timer)
      if (document.visibilityState === "visible") void check()
    }
    schedule()
    document.addEventListener("visibilitychange", visibilityChanged)
    return () => {
      disposed = true
      window.clearTimeout(timer)
      document.removeEventListener("visibilitychange", visibilityChanged)
    }
  }, [asOf])
}
