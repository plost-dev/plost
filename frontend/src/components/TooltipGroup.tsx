import { useEffect, useId, useRef, type HTMLAttributes } from "react"
import { createPortal } from "react-dom"

/** One travelling tooltip per toolbar. The portal keeps it outside clipped cards. */
export function TooltipGroup({ children, className = "", anchorSelector, ...props }: HTMLAttributes<HTMLDivElement> & { anchorSelector?: string }) {
  const group = useRef<HTMLDivElement>(null)
  const bubble = useRef<HTMLSpanElement>(null)
  const text = useRef<HTMLSpanElement>(null)
  const id = useId()
  useEffect(() => {
    const root = group.current, tip = bubble.current, copy = text.current
    if (!root || !tip || !copy) return
    let active: HTMLElement | null = null
    let dismissed: HTMLElement | null = null
    const triggerFor = (target: EventTarget | null) => {
      const trigger = target instanceof Element ? target.closest<HTMLElement>("[data-tooltip]") : null
      return trigger && root.contains(trigger) ? trigger : null
    }
    const removeDescription = (trigger: HTMLElement | null) => {
      if (!trigger) return
      const remaining = (trigger.getAttribute("aria-describedby") || "").split(/\s+/).filter(value => value && value !== id)
      if (remaining.length) trigger.setAttribute("aria-describedby", remaining.join(" "))
      else trigger.removeAttribute("aria-describedby")
    }
    const hide = () => {
      tip.dataset.show = "false"
      tip.setAttribute("aria-hidden", "true")
      removeDescription(active)
      active = null
    }
    const blocked = () => !!root.querySelector('[data-tooltip][aria-expanded="true"]')
    const place = (trigger: HTMLElement) => {
      if (trigger === dismissed || blocked() || trigger.matches(":disabled, [aria-disabled='true']")) { hide(); return }
      const label = trigger.dataset.tooltip
      if (!label) { hide(); return }
      const showing = tip.dataset.show === "true"
      if (active !== trigger) removeDescription(active)
      copy.textContent = label
      const style = getComputedStyle(tip)
      const width = Math.min(window.innerWidth - 16, Math.ceil(copy.scrollWidth + parseFloat(style.paddingInlineStart) + parseFloat(style.paddingInlineEnd)))
      const rect = trigger.getBoundingClientRect()
      const anchor = (anchorSelector ? root.closest(anchorSelector) : root)?.getBoundingClientRect() || rect
      if (rect.bottom < 0 || rect.top > window.innerHeight) { hide(); return }
      const x = Math.max(8, Math.min(rect.x + rect.width / 2 - width / 2, window.innerWidth - width - 8))
      if (!showing) tip.style.transition = "none"
      tip.style.width = `${width}px`
      tip.style.setProperty("--tt-x", `${x}px`)
      const above = anchor.top - tip.offsetHeight - 8
      tip.style.insetBlockStart = `${above >= 8 ? above : anchor.bottom + 8}px`
      tip.style.transformOrigin = above >= 8 ? "50% 100%" : "50% 0%"
      if (!showing) { void tip.offsetWidth; tip.style.transition = "" }
      const descriptions = new Set((trigger.getAttribute("aria-describedby") || "").split(/\s+/).filter(Boolean))
      descriptions.add(id)
      trigger.setAttribute("aria-describedby", [...descriptions].join(" "))
      tip.dataset.show = "true"
      tip.setAttribute("aria-hidden", "false")
      active = trigger
    }
    const over = (event: PointerEvent) => {
      if (event.pointerType !== "mouse" && event.pointerType !== "pen") return
      const next = triggerFor(event.target)
      if (!next) return
      if (next !== dismissed) dismissed = null
      if (next !== active) place(next)
    }
    const leave = () => { dismissed = null; hide() }
    const focus = (event: FocusEvent) => {
      const next = triggerFor(event.target)
      if (next) { if (next !== dismissed) dismissed = null; place(next) }
      else hide()
    }
    const blur = (event: FocusEvent) => {
      if (!triggerFor(event.relatedTarget)) { dismissed = null; hide() }
    }
    const dismiss = (event: Event) => { dismissed = triggerFor(event.target); hide() }
    const key = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return
      dismissed = triggerFor(event.target) || root.querySelector<HTMLElement>('[data-tooltip][aria-expanded="true"]')
      hide()
    }
    const reposition = () => { if (active) place(active) }
    const observer = new MutationObserver(() => { if (blocked()) hide(); else reposition() })
    observer.observe(root, { subtree: true, attributes: true, attributeFilter: ["aria-expanded", "data-tooltip", "disabled"] })
    root.addEventListener("pointerover", over)
    root.addEventListener("pointerleave", leave)
    root.addEventListener("focusin", focus)
    root.addEventListener("focusout", blur)
    root.addEventListener("pointerdown", dismiss, true)
    root.addEventListener("click", dismiss, true)
    window.addEventListener("keydown", key)
    window.addEventListener("resize", reposition)
    window.addEventListener("scroll", reposition, true)
    return () => {
      hide(); observer.disconnect()
      root.removeEventListener("pointerover", over)
      root.removeEventListener("pointerleave", leave)
      root.removeEventListener("focusin", focus)
      root.removeEventListener("focusout", blur)
      root.removeEventListener("pointerdown", dismiss, true)
      root.removeEventListener("click", dismiss, true)
      window.removeEventListener("keydown", key)
      window.removeEventListener("resize", reposition)
      window.removeEventListener("scroll", reposition, true)
    }
  }, [id, anchorSelector])
  return <div {...props} ref={group} className={`t-tt-group ${className}`}>
    {children}
    {typeof document === "undefined" ? null : createPortal(<span ref={bubble} className="t-tt" id={id} role="tooltip" aria-hidden="true" data-show="false"><span ref={text} className="t-tt-text" /></span>, document.body)}
  </div>
}
