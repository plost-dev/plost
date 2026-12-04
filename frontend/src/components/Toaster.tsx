import { UIIcon } from "./UIIcon"
import { useT } from "~/lib/i18n"
import { useToast } from "~/lib/toast"
import { SuccessCheck } from "./SuccessCheck"
import { useLayoutEffect, useRef } from "react"

/** Keep confirmations above the visible footer, including while scrolling or resizing. */
export function Toaster() {
  const { t } = useT()
  const toast = useToast()
  const region = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (!toast || !region.current) return
    const element = region.current
    let frame = 0
    let footer: Element | null = null
    const position = () => {
      frame = 0
      const top = footer?.getBoundingClientRect().top ?? window.innerHeight
      if (top < window.innerHeight) element.style.setProperty("--toast-footer-offset", `${window.innerHeight - top + 8}px`)
      else element.style.removeProperty("--toast-footer-offset")
    }
    const schedule = () => { if (!frame) frame = requestAnimationFrame(position) }
    const resize = new ResizeObserver(schedule)
    resize.observe(document.body)
    const findFooter = () => {
      const next = document.querySelector(".site-footer")
      if (next !== footer) {
        if (footer) resize.unobserve(footer)
        footer = next
        if (footer) resize.observe(footer)
      }
      schedule()
    }
    const mutation = new MutationObserver(findFooter)
    mutation.observe(document.body, { childList: true, subtree: true })
    findFooter()
    cancelAnimationFrame(frame)
    position()
    window.addEventListener("scroll", schedule, true)
    window.addEventListener("resize", schedule)
    window.visualViewport?.addEventListener("resize", schedule)
    return () => {
      cancelAnimationFrame(frame)
      resize.disconnect()
      mutation.disconnect()
      window.removeEventListener("scroll", schedule, true)
      window.removeEventListener("resize", schedule)
      window.visualViewport?.removeEventListener("resize", schedule)
    }
  }, [toast?.id])
  return <div ref={region} className="toast-region" role="status" aria-live="polite">
    {toast ? <div key={toast.id} className={`squircle toast is-${toast.tone}`} style={{ animationDuration: `${toast.duration}ms` }}>
      <span className="toast-icon" aria-hidden="true">
        {toast.tone === "error" ? <UIIcon name="warn" /> : <SuccessCheck />}
      </span>
      <span className="toast-text">{t(toast.text)}</span>
    </div> : null}
  </div>
}
