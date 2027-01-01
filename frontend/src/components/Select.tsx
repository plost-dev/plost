import { Children, Fragment, isValidElement, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode, type KeyboardEvent } from "react"
import { createPortal } from "react-dom"
import { BrandDot } from "./BrandMark"
import { DropdownChevron, DropdownPanel } from "./DropdownPanel"

type Choice = { value: string; label: string; disabled: boolean }
function choicesFrom(children: ReactNode): Choice[] {
  const result: Choice[] = []
  Children.forEach(children, child => {
    if (!isValidElement<{ value?: string | number; children?: ReactNode; disabled?: boolean }>(child)) return
    if (child.type === Fragment) result.push(...choicesFrom(child.props.children))
    else if (child.type === "option") result.push({ value: String(child.props.value ?? ""), label: Children.toArray(child.props.children).join(""), disabled: Boolean(child.props.disabled) })
  })
  return result
}

/** One accessible combobox for the workspace's former native selects. Arrowing previews; Enter commits. */
export function Select({ value, onValueChange, children, className = "squircle input", disabled, fixedWidth = false, title, name, id, "aria-label": label }: {
  value: string | number; onValueChange: (value: string) => void; children: ReactNode; className?: string;
  disabled?: boolean; fixedWidth?: boolean; title?: string; name?: string; id?: string; "aria-label": string
}) {
  const options = useMemo(() => choicesFrom(children), [children])
  const selected = options.findIndex(option => option.value === String(value))
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const [geometry, setGeometry] = useState<CSSProperties>({})
  const trigger = useRef<HTMLButtonElement>(null)
  const popup = useRef<HTMLDivElement>(null)
  const prefix = useRef({ text: "", at: 0 })
  const listId = useId()

  function close() { setOpen(false); setActive(-1) }
  function show(viaKeyboard = false) {
    if (disabled || !options.some(option => !option.disabled) || trigger.current?.matches(":disabled")) return
    setActive(viaKeyboard ? (selected >= 0 ? selected : options.findIndex(option => !option.disabled)) : -1)
    setOpen(true)
  }
  function choose(index: number) {
    const option = options[index]
    if (!option || option.disabled) return
    onValueChange(option.value)
    close()
    trigger.current?.focus()
  }
  useLayoutEffect(() => {
    function position() {
      const rect = trigger.current?.getBoundingClientRect()
      if (!rect) return
      const below = innerHeight - rect.bottom - 16
      const above = rect.top - 16
      const up = below < 200 && above > below
      const maxAllowed = Math.max(120, innerWidth - 24)
      const minWidth = Math.min(rect.width, maxAllowed)
      const maxWidth = Math.min(Math.max(rect.width, 320), maxAllowed)
      const alignEnd = rect.width < 220 && rect.right > innerWidth / 2
      setGeometry({
        position: "fixed",
        minWidth,
        width: "max-content",
        maxWidth,
        ...(alignEnd
          ? { right: Math.max(12, innerWidth - rect.right) }
          : { left: Math.max(12, Math.min(rect.left, innerWidth - minWidth - 12)) }),
        ...(up ? { bottom: innerHeight - rect.top + 8 } : { top: rect.bottom + 8 }),
        "--select-room": `${Math.max(80, Math.min(320, up ? above : below))}px`,
      } as CSSProperties & { "--select-room": string })
    }
    position()
    // Establish the closed panel's geometry before its first appear transition.
    if (!open) return
    // Follow layout changes such as a mobile navigation panel finishing its close.
    const resize = new ResizeObserver(position)
    for (let element: HTMLElement | null = trigger.current; element; element = element.parentElement) resize.observe(element)
    const dismiss = (event: Event) => { if (!popup.current?.contains(event.target as Node)) close() }
    window.addEventListener("resize", position)
    window.addEventListener("scroll", dismiss, true)
    return () => { resize.disconnect(); window.removeEventListener("resize", position); window.removeEventListener("scroll", dismiss, true) }
  }, [open])
  useEffect(() => {
    if (!open || active < 0) return
    const outside = (event: PointerEvent) => {
      if (!trigger.current?.contains(event.target as Node) && !popup.current?.contains(event.target as Node)) close()
    }
    document.addEventListener("pointerdown", outside)
    return () => document.removeEventListener("pointerdown", outside)
  }, [open])
  useEffect(() => {
    if (!open || active < 0) return
    const viewport = popup.current?.querySelector<HTMLElement>(".select-options")
    const option = viewport?.querySelector<HTMLElement>(`[data-index="${active}"]`)
    if (!viewport || !option) return
    // Scroll only this list, never the page while the height transition is starting.
    const top = option.offsetTop, bottom = top + option.offsetHeight
    if (top < viewport.scrollTop) viewport.scrollTop = top
    else if (bottom > viewport.scrollTop + viewport.clientHeight) viewport.scrollTop = bottom - viewport.clientHeight
  }, [active, open])
  useEffect(() => { if (disabled) close() }, [disabled])

  function onKeyDown(event: KeyboardEvent<HTMLButtonElement>) {
    if (event.isDefaultPrevented() || event.nativeEvent.isComposing || event.altKey || event.ctrlKey || event.metaKey) return
    if (event.key === "Tab") { close(); return }
    if (event.key === "Escape" && open) { event.preventDefault(); event.stopPropagation(); close(); return }
    if (["Enter", " ", "ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) {
      event.preventDefault(); event.stopPropagation()
      if (!open) { show(true); return }
      if (event.key === "Enter" || event.key === " ") { if (active >= 0) choose(active); else close(); return }
      const enabled = options.map((option, index) => option.disabled ? -1 : index).filter(index => index >= 0)
      if (!enabled.length) return
      const at = enabled.indexOf(active)
      const base = at >= 0 ? at : enabled.indexOf(selected)
      setActive(
        event.key === "Home" ? enabled[0]
        : event.key === "End" ? enabled.at(-1)!
        : base >= 0
          ? enabled[(base + (event.key === "ArrowDown" ? 1 : -1) + enabled.length) % enabled.length]
          : (event.key === "ArrowDown" ? enabled[0] : enabled.at(-1)!)
      )
    } else if (event.key.length === 1 && !event.altKey && !event.ctrlKey && !event.metaKey) {
      event.preventDefault(); event.stopPropagation()
      const now = Date.now()
      prefix.current = { text: (now - prefix.current.at < 600 ? prefix.current.text : "") + event.key.toLocaleLowerCase(), at: now }
      const needle = prefix.current.text
      const match = options.findIndex(option => !option.disabled && option.label.toLocaleLowerCase().startsWith(needle))
      if (!open) show(true)
      if (match >= 0) setActive(match)
    }
  }
  return <>
    {name ? <input type="hidden" name={name} value={value} disabled={disabled} /> : null}
    <button ref={trigger} type="button" id={id} className={`${className} select-trigger`} disabled={disabled || !options.some(option => !option.disabled)} title={title}
      role="combobox" aria-label={label} aria-haspopup="listbox" aria-expanded={open} aria-controls={listId}
      aria-activedescendant={open && active >= 0 ? `${listId}-${active}` : undefined} onKeyDown={onKeyDown} onBlur={close}
      onClick={() => open ? close() : show(false)}>
      {fixedWidth ? (
        <span className="select-value select-value-fixed">
          <span className="select-value-label">{options[selected]?.label || String(value)}</span>
          {options.map(option => (
            <span key={option.value} className="select-value-sizer" aria-hidden="true">{option.label}</span>
          ))}
        </span>
      ) : (
        <span className="select-value">{options[selected]?.label || String(value)}</span>
      )}<DropdownChevron open={open} />
    </button>
    {createPortal(<div ref={popup} className="select-popup-root">
      <DropdownPanel open={open} className="select-popup" style={geometry} surfaceClassName="squircle select-menu">
        <div id={listId} role="listbox" aria-label={label} className="select-options" onWheel={event => event.stopPropagation()} onPointerLeave={() => setActive(-1)}>
          {options.map((option, index) => <button key={option.value} type="button" role="option" aria-selected={index === selected}
            id={`${listId}-${index}`} tabIndex={-1} disabled={option.disabled} data-index={index} data-active={active === index}
            className="squircle select-option" onPointerMove={() => setActive(option.disabled ? -1 : index)} onPointerLeave={() => setActive(current => current === index ? -1 : current)} onMouseDown={event => event.preventDefault()}
            onClick={event => { event.preventDefault(); event.stopPropagation(); choose(index) }}>
            <span>{option.label}</span>
            {index === selected ? <BrandDot className="select-indicator" /> : fixedWidth ? <span className="select-indicator" aria-hidden="true" /> : null}
          </button>)}
        </div>
      </DropdownPanel>
    </div>, document.body)}
  </>
}
