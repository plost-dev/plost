import { useEffect, useEffectEvent, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from "react"

export function useOutsidePress(open: boolean, onClose: () => void) {
  const boundary = useRef<HTMLDivElement>(null)
  const close = useEffectEvent(onClose)
  useEffect(() => {
    if (!open) return
    function handlePress(event: PointerEvent) {
      if (event.target instanceof Node && !boundary.current?.contains(event.target)) close()
    }
    window.addEventListener("pointerdown", handlePress)
    return () => window.removeEventListener("pointerdown", handlePress)
  }, [open])
  return boundary
}

/** True for `ms` after `open` turns false, so a recipe can style its closing phase apart from its resting one. */
function useClosing(open: boolean, ms: number) {
  const [closing, setClosing] = useState(false)
  const was = useRef(open)
  useEffect(() => {
    const before = was.current
    was.current = open
    if (!before || open) { setClosing(false); return }
    setClosing(true)
    const id = setTimeout(() => setClosing(false), ms)
    return () => clearTimeout(id)
  }, [open, ms])
  return closing
}

/** Keep the panel mounted so the supplied accordion recipe can animate both directions. */
/** motion "panel" (Transitions.dev Panel reveal: the card rises out of its bottom edge) suits a card that opens
 *  upwards from a bar, such as the footer language menu; every other menu keeps the accordion. */
/** motion "menu" (Transitions.dev Menu dropdown: the menu scales up from the corner nearest its trigger and fades;
 *  closing is shorter and barely shrinks). */
export type DropdownOrigin = "top-left" | "top-right" | "top-center" | "bottom-left" | "bottom-center" | "bottom-right"
export function DropdownPanel({ open, children, className = "", surfaceClassName = "", style, initialFocusRef, onClose, motion = "accordion", origin = "top-left" }: {
  open: boolean; children: ReactNode; className?: string; surfaceClassName?: string; style?: CSSProperties; initialFocusRef?: RefObject<HTMLElement | null>; onClose?: () => void; motion?: "accordion" | "panel" | "menu"; origin?: DropdownOrigin
}) {
  const close = useRef(onClose); close.current = onClose
  const closing = useClosing(open, 150)
  useEffect(() => {
    if (!open || !close.current) return
    const trigger = document.activeElement instanceof HTMLElement ? document.activeElement : null
    initialFocusRef?.current?.focus()
    function escape(event: KeyboardEvent) {
      if (event.key !== "Escape" || event.isComposing || event.keyCode === 229) return
      event.preventDefault(); event.stopPropagation(); close.current?.(); trigger?.focus()
    }
    document.addEventListener("keydown", escape)
    return () => document.removeEventListener("keydown", escape)
  }, [open, initialFocusRef])
  if (motion === "menu") return <div className={`motion-dropdown ${className}`} data-open={String(open)} style={style} aria-hidden={!open} inert={!open}>
    <div className={`t-dropdown${open ? " is-open" : closing ? " is-closing" : ""}`} data-origin={origin}>
      <div className={`app-dropdown-surface ${surfaceClassName}`}>{children}</div>
    </div>
  </div>
  if (motion === "panel") return <div className={`motion-dropdown ${className}`} data-open={String(open)} style={style} aria-hidden={!open} inert={!open}>
    <div className="t-panel-clip"><div className="t-panel-slide" data-open={String(open)}>
      <div className={`app-dropdown-surface ${surfaceClassName}`}>{children}</div>
    </div></div>
  </div>
  return <div className={`t-acc motion-dropdown ${className}`} data-open={String(open)} style={style} aria-hidden={!open} inert={!open}>
    <div className="t-acc-panel"><div className="t-acc-panel-inner">
      <div className={`app-dropdown-surface ${surfaceClassName}`}>{children}</div>
    </div></div>
  </div>
}

export function DropdownChevron({ open, className = "" }: { open: boolean; className?: string }) {
  return <span className={`t-acc dropdown-chevron ${className}`} data-open={String(open)} aria-hidden="true">
    <span className="t-acc-chevron"><svg width="12" height="12" viewBox="0 0 16 16" fill="none"><path d="M4 6.5L8 10.5L12 6.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" /></svg></span>
  </span>
}
