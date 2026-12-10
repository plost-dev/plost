import { Link } from "@tanstack/react-router"
import { UIIcon } from "./UIIcon"
import { useT } from "~/lib/i18n"
import { hideToast, useToast } from "~/lib/toast"
import { SuccessCheck } from "./SuccessCheck"
import { useLayoutEffect, useRef } from "react"

/** Keep confirmations above the visible footer and bottom-right floating actions, including while scrolling or resizing. */
export function Toaster() {
  const { t } = useT()
  const toast = useToast()
  const region = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (!toast || !region.current) return
    const element = region.current
    let frame = 0
    let footer: Element | null = null
    let fab: Element | null = null
    const topOf = (el: Element | null) => {
      if (!el) return window.innerHeight
      const rect = el.getBoundingClientRect()
      return rect.width > 0 && rect.height > 0 ? rect.top : window.innerHeight
    }
    const position = () => {
      frame = 0
      const top = Math.min(topOf(footer), topOf(fab))
      if (top < window.innerHeight) element.style.setProperty("--toast-footer-offset", `${window.innerHeight - top + 12}px`)
      else element.style.removeProperty("--toast-footer-offset")
    }
    const schedule = () => { if (!frame) frame = requestAnimationFrame(position) }
    const resize = new ResizeObserver(schedule)
    resize.observe(document.body)
    const syncElement = (currentEl: Element | null, nextEl: Element | null) => {
      if (nextEl === currentEl) return currentEl
      if (currentEl) resize.unobserve(currentEl)
      if (nextEl) resize.observe(nextEl)
      return nextEl
    }
    const findTargets = () => {
      footer = syncElement(footer, document.querySelector(".site-footer"))
      fab = syncElement(fab, document.querySelector(".ask-ai-fab"))
      schedule()
    }
    const mutation = new MutationObserver(findTargets)
    mutation.observe(document.body, { childList: true, subtree: true })
    findTargets()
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

  const renderMessage = () => {
    if (!toast) return null
    const translated = t(toast.text)
    const link = toast.link
    if (!link) return translated
    const candidates = [link.match ? t(link.match) : "", "Settings → AI Model"].filter(Boolean)
    for (const needle of candidates) {
      const idx = translated.indexOf(needle)
      if (idx >= 0) {
        return <>
          {translated.slice(0, idx)}
          <Link to={link.to} className="toast-link" onClick={hideToast}>{needle}</Link>
          {translated.slice(idx + needle.length)}
        </>
      }
    }
    return <Link to={link.to} className="toast-link" onClick={hideToast}>{translated}</Link>
  }

  return <div ref={region} className="toast-region" role="status" aria-live="polite">
    {toast ? <div key={toast.id} className={`squircle toast is-${toast.tone}${toast.link ? " has-link" : ""}`} style={{ animationDuration: `${toast.duration}ms` }}>
      <span className="toast-icon" aria-hidden="true">
        {toast.tone === "error" ? <UIIcon name="warn" /> : <SuccessCheck />}
      </span>
      <span className="toast-text">{renderMessage()}</span>
    </div> : null}
  </div>
}
