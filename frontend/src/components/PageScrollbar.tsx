import { useEffect, useRef } from "react"

/** Distance from the edge, in px, at which the bar thickens and shows its flag. */
const NEAR = 40
const MIN_THUMB = 32

/** The page's scrollbar, drawn between the header and the footer instead of over them: a hairline that thickens
 *  when the pointer comes near, with a flag showing how far down the page is (0–100) that can be dragged.
 *  Mouse only; touch screens keep the system's own scrollbar. The page itself still scrolls natively. */
export function PageScrollbar() {
  const bar = useRef<HTMLDivElement>(null)
  const thumb = useRef<HTMLDivElement>(null)
  const flag = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const root = document.documentElement
    const el = bar.current, th = thumb.current, fl = flag.current
    if (!el || !th || !fl || !window.matchMedia("(hover: hover) and (pointer: fine)").matches) return
    root.classList.add("has-page-scrollbar")
    let frame = 0
    let travel = 0, maxScroll = 0
    let drag: { y: number; scroll: number } | null = null

    const layout = () => {
      frame = 0
      const header = document.querySelector(".site-header")?.getBoundingClientRect()
      const footer = document.querySelector(".site-footer")?.getBoundingClientRect()
      const top = Math.max(0, header?.bottom ?? 0)
      const bottom = footer ? Math.min(Math.max(0, window.innerHeight - footer.top), window.innerHeight - top) : 0
      const height = window.innerHeight - top - bottom
      maxScroll = root.scrollHeight - window.innerHeight
      el.style.top = `${top}px`
      el.style.height = `${height}px`
      el.hidden = maxScroll < 1 || height < MIN_THUMB * 2
      if (el.hidden) return
      const size = Math.max(MIN_THUMB, height * window.innerHeight / root.scrollHeight)
      travel = height - size
      const ratio = Math.min(1, Math.max(0, window.scrollY / maxScroll))
      th.style.height = `${size}px`
      th.style.transform = `translateY(${ratio * travel}px)`
      fl.style.transform = `translateY(${ratio * travel + size / 2}px) translateY(-50%)`
      fl.textContent = String(Math.round(ratio * 100))
    }
    const schedule = () => { frame ||= requestAnimationFrame(layout) }

    const onMove = (event: PointerEvent) => {
      if (drag) {
        if (travel > 0) window.scrollTo(0, drag.scroll + (event.clientY - drag.y) * maxScroll / travel)
        return
      }
      const box = el.getBoundingClientRect()
      const edge = root.dir === "rtl" ? event.clientX : window.innerWidth - event.clientX
      el.toggleAttribute("data-near", edge <= NEAR && event.clientY >= box.top && event.clientY <= box.bottom)
    }
    const onDown = (event: PointerEvent) => {
      if (event.button !== 0 || el.hidden) return
      event.preventDefault()
      // A press on the bare track jumps there first, then drags from that point.
      const grip = th.getBoundingClientRect()
      if (event.target === el && travel > 0 && (event.clientY < grip.top || event.clientY > grip.bottom)) {
        const box = el.getBoundingClientRect()
        window.scrollTo(0, (event.clientY - box.top - th.offsetHeight / 2) / travel * maxScroll)
      }
      drag = { y: event.clientY, scroll: window.scrollY }
      el.setPointerCapture(event.pointerId)
      el.setAttribute("data-dragging", "")
    }
    const onUp = (event: PointerEvent) => {
      if (!drag) return
      drag = null
      el.removeAttribute("data-dragging")
      onMove(event)
    }
    const onLeave = () => { if (!drag) el.removeAttribute("data-near") }

    const sizes = new ResizeObserver(schedule)
    sizes.observe(document.body)
    window.addEventListener("scroll", schedule, { passive: true })
    window.addEventListener("resize", schedule)
    window.addEventListener("pointermove", onMove, { passive: true })
    document.addEventListener("pointerleave", onLeave)
    el.addEventListener("pointerdown", onDown)
    el.addEventListener("pointerup", onUp)
    el.addEventListener("pointercancel", onUp)
    layout()
    return () => {
      cancelAnimationFrame(frame)
      sizes.disconnect()
      window.removeEventListener("scroll", schedule)
      window.removeEventListener("resize", schedule)
      window.removeEventListener("pointermove", onMove)
      document.removeEventListener("pointerleave", onLeave)
      el.removeEventListener("pointerdown", onDown)
      el.removeEventListener("pointerup", onUp)
      el.removeEventListener("pointercancel", onUp)
      root.classList.remove("has-page-scrollbar")
    }
  }, [])

  return (
    <div ref={bar} className="page-scrollbar" aria-hidden="true" hidden>
      <div ref={thumb} className="page-scrollbar-thumb" />
      <div ref={flag} className="page-scrollbar-flag" />
    </div>
  )
}
