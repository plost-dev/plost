import { Link } from "@tanstack/react-router"
import { useEffect, useLayoutEffect, useRef } from "react"
import { useT } from "~/lib/i18n"
import type { ActivityWindow } from "~/lib/site-switch-target"

let recentSwitch: { from: "stats" | "activity"; at: number } | null = null

/** Segmented Statistics / Activity switcher mounted inside the sticky header using the transitions.dev tabs-sliding recipe. */
export function SiteViewTabs({
  domain,
  active,
  activityWindow = "24h",
}: {
  domain: string
  active: "stats" | "activity"
  activityWindow?: ActivityWindow
}) {
  const { t } = useT()
  const pillRef = useRef<HTMLSpanElement>(null)
  const statsRef = useRef<HTMLAnchorElement>(null)
  const activityRef = useRef<HTMLAnchorElement>(null)

  useLayoutEffect(() => {
    const pill = pillRef.current
    const activeEl = active === "stats" ? statsRef.current : activityRef.current
    if (!pill || !activeEl) return

    const place = (el: HTMLElement, animate: boolean) => {
      if (!animate) {
        const prev = pill.style.transition
        pill.style.transition = "none"
        pill.style.transform = `translateX(${el.offsetLeft}px)`
        pill.style.width = `${el.offsetWidth}px`
        void pill.offsetWidth
        pill.style.transition = prev
      } else {
        pill.style.transform = `translateX(${el.offsetLeft}px)`
        pill.style.width = `${el.offsetWidth}px`
      }
    }

    const pending = recentSwitch
    recentSwitch = null
    const fromEl =
      pending && pending.from !== active && Date.now() - pending.at < 1500
        ? (pending.from === "stats" ? statsRef.current : activityRef.current)
        : null

    if (fromEl) {
      place(fromEl, false)
      const raf = requestAnimationFrame(() => place(activeEl, true))
      return () => cancelAnimationFrame(raf)
    }
    place(activeEl, false)
  }, [active, domain])

  useEffect(() => {
    const onResize = () => {
      const pill = pillRef.current
      const activeEl = active === "stats" ? statsRef.current : activityRef.current
      if (!pill || !activeEl) return
      const prev = pill.style.transition
      pill.style.transition = "none"
      pill.style.transform = `translateX(${activeEl.offsetLeft}px)`
      pill.style.width = `${activeEl.offsetWidth}px`
      void pill.offsetWidth
      pill.style.transition = prev
    }
    window.addEventListener("resize", onResize)
    return () => window.removeEventListener("resize", onResize)
  }, [active])

  return (
    <nav className="t-tabs site-view-tabs" aria-label={t("站点视图")}>
      <span ref={pillRef} className="t-tabs-pill" aria-hidden="true" />
      <Link
        ref={statsRef}
        to="/sites/$domain"
        params={{ domain }}
        aria-selected={active === "stats"}
        aria-current={active === "stats" ? "page" : undefined}
        className="t-tab text-xs font-medium sm:text-sm"
        onClick={() => {
          if (active !== "stats") recentSwitch = { from: active, at: Date.now() }
        }}
      >
        {t("统计")}
      </Link>
      <Link
        ref={activityRef}
        to="/sites/$domain/activity"
        params={{ domain }}
        search={{ window: activityWindow }}
        aria-selected={active === "activity"}
        aria-current={active === "activity" ? "page" : undefined}
        className="t-tab text-xs font-medium sm:text-sm"
        onClick={() => {
          if (active !== "activity") recentSwitch = { from: active, at: Date.now() }
        }}
      >
        {t("日志")}
      </Link>
    </nav>
  )
}
