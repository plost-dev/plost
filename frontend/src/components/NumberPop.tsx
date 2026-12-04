import { useLayoutEffect, useRef, useState, type CSSProperties } from "react"
import { useNumberAnimationReplay } from "~/lib/number-animation-signal"

/** The chosen Number pop-in recipe; mounts stay still and refresh replays numeric digits. */
export function NumberPop({ text }: { text: string }) {
  const replay = useNumberAnimationReplay()
  const group = useRef<HTMLSpanElement>(null)
  const seen = useRef({ text, replay })
  const [change, setChange] = useState({ from: text, to: text, revision: 0, active: false, force: false })

  useLayoutEffect(() => {
    const previous = seen.current
    if (previous.text === text && previous.replay === replay) return
    seen.current = { text, replay }
    setChange(current => ({ from: previous.text, to: text, revision: current.revision + 1, active: true, force: previous.replay !== replay }))
  }, [text, replay])

  const before = [...change.from], after = [...change.to]
  let shared = 0
  if (!change.force) {
    while (shared < Math.min(before.length, after.length) && before[shared] === after[shared]) shared++
  }
  const count = change.active ? Math.max(before.length, after.length) : after.length

  useLayoutEffect(() => {
    const element = group.current
    if (!element || !change.active) return
    element.classList.remove("is-animating")
    void element.offsetWidth
    element.classList.add("is-animating")
    // Read the recipe's timings so outgoing-only slots disappear when the motion ends.
    const style = getComputedStyle(element)
    const milliseconds = (token: string) => {
      const value = style.getPropertyValue(token).trim()
      return parseFloat(value) * (value.endsWith("ms") ? 1 : 1000) || 0
    }
    const duration = Math.max(milliseconds("--digit-dur") + milliseconds("--digit-enter-delay"), milliseconds("--digit-exit-dur"))
      + Math.max(0, count - shared - 1) * milliseconds("--digit-stagger")
    const timer = window.setTimeout(() => {
      element.classList.remove("is-animating")
      setChange(current => current.revision === change.revision ? { ...current, active: false } : current)
    }, window.matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : duration)
    return () => { window.clearTimeout(timer); element.classList.remove("is-animating") }
  }, [change.revision, change.active, count, shared])

  return <span ref={group} className="t-digit-group number-pop" role="text" aria-label={text}>
    {Array.from({ length: count }, (_, i) => {
      const char = after[i] || ""
      if (!change.active || i < shared || (change.force && /\D/.test(char))) {
        return <span key={i} className="t-digit" data-same aria-hidden="true">{char}</span>
      }
      return <span key={i} className="t-digit-slot" style={{ "--digit-i": i - shared } as CSSProperties} aria-hidden="true">
        <span className="t-digit-old">{before[i]}</span>
        <span className="t-digit">{char || "\u00a0"}</span>
      </span>
    })}
  </span>
}
