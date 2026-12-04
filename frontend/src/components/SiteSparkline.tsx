import { createContext, useContext, useId, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react"
import { curveMonotoneX, line } from "d3"
import { DEFAULT_SPARKLINE, type SparklinePreference, type SparklineStyle } from "~/lib/sparkline-styles"
import { createSparklineReplay } from "~/lib/sparkline-replay"

const SparklineContext = createContext<SparklinePreference>(DEFAULT_SPARKLINE)

export function SparklineProvider({ value, children }: { value: SparklinePreference; children: ReactNode }) {
  return <SparklineContext.Provider value={value}>{children}</SparklineContext.Provider>
}

export function useSparkline(): SparklinePreference {
  return useContext(SparklineContext)
}

const INSET = 8

/** The trend on a site card, drawn in currentColor in one of the account's chosen styles. */
export function SiteSparkline({ values, style, className = "h-12 w-full" }: { values: number[]; style?: SparklineStyle; className?: string }) {
  const preference = useSparkline()
  const fade = useId()
  const svg = useRef<SVGSVGElement>(null)
  const chosen = style ?? preference.style
  const [size, setSize] = useState({ width:240, height:48 })
  useLayoutEffect(() => {
    const element = svg.current
    if (!element) return
    const update = (width: number, height: number) => {
      // Layout dimensions exclude the card's uniform hover scale. Matching the viewBox
      // to CSS pixels keeps circles circular and leaves a real 8px gutter at every width.
      if (width > 0 && height > 0) setSize(old => old.width === width && old.height === height ? old : { width, height })
    }
    update(element.clientWidth, element.clientHeight)
    const resize = new ResizeObserver(entries => {
      const rect = entries[0]?.contentRect
      if (rect) update(rect.width, rect.height)
    })
    resize.observe(element)
    return () => resize.disconnect()
  }, [])
  useLayoutEffect(() => {
    const element = svg.current
    const host = element?.closest<HTMLElement>(".management-site-item, .sparkline-style-picker .map-style-option")
    if (!element || !host) return
    let alive = true
    let animations: Animation[] = []
    const motion = matchMedia("(hover:hover) and (pointer:fine) and (prefers-reduced-motion:no-preference)")
    const replay = createSparklineReplay({
      enabled: () => alive && motion.matches && !host.closest(".is-sorting"),
      play: () => {
        element.dataset.replaying = "true"
        // Keep the complete drawing lifetime independent of pointerleave.
        animations = element.getAnimations({ subtree:true })
        return Promise.all(animations.map(animation => animation.finished.catch(() => {}))).then(() => {
          if (!alive) return
          delete element.dataset.replaying
          animations = []
        })
      },
    })
    host.addEventListener("pointerenter", replay.enter)
    host.addEventListener("pointerleave", replay.leave)
    return () => {
      alive = false
      replay.dispose()
      host.removeEventListener("pointerenter", replay.enter)
      host.removeEventListener("pointerleave", replay.leave)
      animations.forEach(animation => animation.cancel())
      delete element.dataset.replaying
    }
  }, [chosen])
  const W = size.width, H = size.height, BASELINE = H - INSET
  const clean = values.map(value => Number.isFinite(value) ? Math.max(0, value) : 0)
  const pts = clean.length > 1 ? clean : clean.length ? [clean[0], clean[0]] : [0, 0]
  const n = pts.length
  const max = Math.max(1, ...pts)
  const min = Math.min(...pts)
  const slot = (W - INSET * 2) / n
  const cx = (i: number) => INSET + (i + 0.5) * slot
  const top = (v: number) => BASELINE - (v / max) * (BASELINE - INSET)
  // Lines use the whole height, so a flat stretch still reads as a line rather than hugging the floor.
  const ly = (v: number) => max === min ? (min > 0 ? H / 2 : BASELINE) : BASELINE - ((v - min) / (max - min)) * (BASELINE - INSET)
  const lineX = (i: number) => INSET + (i / (n - 1)) * (W - INSET * 2)
  const areaUnder = (d: string) => `${d} L${lineX(n - 1).toFixed(1)},${BASELINE} L${lineX(0).toFixed(1)},${BASELINE} Z`
  const areaMask = `url(#${CSS.escape(fade)}-edges)`
  const stroke = { className: "site-sparkline-stroke", pathLength: 1, fill: "none", stroke: "currentColor", strokeWidth: 2, strokeLinejoin: "round" as const, strokeLinecap: "round" as const, vectorEffect: "non-scaling-stroke" as const }
  const bars = (opacity: (i: number) => number, width = 0.62) => pts.map((v, i) => {
    const w = Math.max(1, slot * width)
    const strength = opacity(i)
    return v > 0 ? <rect key={i} className={`site-sparkline-bar${strength < .5 ? " is-muted" : ""}`} style={{ "--sparkline-index": i / Math.max(1,n-1) } as CSSProperties} x={cx(i) - w / 2} y={top(v)} width={w} height={BASELINE - top(v)} rx={1.5} fill="currentColor" opacity={strength} /> : null
  })

  let body: ReactNode
  switch (chosen) {
    case "bars": body = bars(() => 0.85); break
    case "smooth": {
      const d = line<number>().x((_, i) => lineX(i)).y(ly).curve(curveMonotoneX)(pts) || ""
      body = <><defs><linearGradient id={fade} x1="0" y1="0" x2="0" y2="1"><stop offset="0" stopColor="currentColor" stopOpacity={0.32} /><stop offset="1" stopColor="currentColor" stopOpacity={0} /></linearGradient></defs>
        <path className="site-sparkline-area" mask={areaMask} d={areaUnder(d)} fill={`url(#${CSS.escape(fade)})`} /><path d={d} {...stroke} strokeWidth={1.8} /></>
      break
    }
    // A smooth line that marks its highest point and the latest one, so the peak and "now" read at a glance.
    case "peak": {
      const d = line<number>().x((_, i) => lineX(i)).y(ly).curve(curveMonotoneX)(pts) || ""
      const high = pts.indexOf(Math.max(...pts))
      const hasPeak = Math.max(...pts) > min
      body = <><path className="site-sparkline-area" mask={areaMask} d={areaUnder(d)} fill="currentColor" opacity={0.08} /><path d={d} {...stroke} strokeWidth={1.6} opacity={0.85} />
        {hasPeak ? <><circle className="site-sparkline-point" cx={lineX(high)} cy={ly(pts[high])} r={7} fill="currentColor" opacity={0.18} />
        <circle className="site-sparkline-point" cx={lineX(high)} cy={ly(pts[high])} r={3.6} fill="currentColor" />
        {high !== n - 1 ? <circle className="site-sparkline-point" cx={lineX(n - 1)} cy={ly(pts[n - 1])} r={3.2} fill="var(--surface, #fff)" stroke="currentColor" strokeWidth={1.8} vectorEffect="non-scaling-stroke" /> : null}</> : null}</>
      break
    }
    // Bars that rose since the slot before are full strength, those that fell are faint: the direction shows.
    case "change": body = bars(i => i > 0 && pts[i] < pts[i - 1] ? 0.3 : 0.9); break
    case "heat": body = pts.map((v, i) => {
      const level = max === min ? 0 : (v - min) / (max - min)
      return <rect key={i} className="site-sparkline-heat" style={{ "--sparkline-index": i / Math.max(1,n-1), "--sparkline-level": level } as CSSProperties} x={INSET + i * slot + 1} y={14} width={Math.max(1, slot - 2)} height={20} rx={2.5} fill="currentColor" opacity={0.12 + 0.88 * level} />
    }); break
    default: {
      // The original look: scaled from zero, like the bars.
      const d = pts.map((v, i) => `${i ? "L" : "M"}${lineX(i).toFixed(1)},${top(v).toFixed(1)}`).join("")
      body = <><path className="site-sparkline-area" mask={areaMask} d={areaUnder(d)} fill="currentColor" opacity={0.12} /><path d={d} {...stroke} /></>
    }
  }
  return <svg ref={svg} viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className={`${className} site-sparkline`} data-style={chosen} aria-hidden="true">
    <defs>
      <linearGradient id={`${fade}-edge-fade`} x1={INSET} x2={W-INSET} gradientUnits="userSpaceOnUse"><stop offset="0" stopColor="white" stopOpacity="0"/><stop offset=".08" stopColor="white"/><stop offset=".92" stopColor="white"/><stop offset="1" stopColor="white" stopOpacity="0"/></linearGradient>
      <mask id={`${fade}-edges`} x="0" y="0" width={W} height={H} maskUnits="userSpaceOnUse"><rect width={W} height={H} fill={`url(#${CSS.escape(fade)}-edge-fade)`}/></mask>
    </defs>{body}
  </svg>
}
