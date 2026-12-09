import { useLayoutEffect, useRef } from "react"

/** A real completed action plays once; reduced motion resolves straight to the mark. */
export function SuccessCheck({ className = "", animate = true, tone = "success" }: { className?: string; animate?: boolean; tone?: "success" | "accent" }) {
  const play = useRef(animate).current
  const wrapper = useRef<HTMLSpanElement>(null)
  const path = useRef<SVGPathElement>(null)
  useLayoutEffect(() => {
    if (!play || !wrapper.current || !path.current) return
    const length = path.current.getTotalLength()
    path.current.style.strokeDasharray = String(length)
    path.current.style.strokeDashoffset = String(length)
    wrapper.current.dataset.state = "out"
    void wrapper.current.offsetWidth
    wrapper.current.dataset.state = "in"
  }, [play])
  return <span ref={wrapper} className={`${play ? "t-success-check " : ""}${className}`} data-state={play ? "out" : undefined} aria-hidden="true">
    <svg viewBox="0 0 24 24" fill="none"><circle cx="12" cy="12" r="12" fill={tone === "accent" ? "var(--accent-color)" : "#35ba00"}/><path ref={path} d="M8 12.5L10.8 15.5L16.4 9.5" stroke={tone === "accent" ? "var(--accent-on-solid)" : "#ffffff"} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" /></svg>
  </span>
}
