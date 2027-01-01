import { useEffect, useLayoutEffect, useRef, useState, type ReactNode, type DragEvent, type KeyboardEvent } from "react"
import { createPortal } from "react-dom"
import { Link, useRouter } from "@tanstack/react-router"
import { DropdownPanel } from "./DropdownPanel"
import { UIIcon } from "./UIIcon"
import { rpc } from "~/lib/rpc"
import { useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"

type Identity = { id: number; domain: string; name?: string | null }
export function SortableSites<T extends Identity>({ sites, visibleIds, disableSort = false, children }: { sites: T[]; visibleIds: number[]; disableSort?: boolean; children: (site: T) => ReactNode }) {
  const { t } = useT()
  const router = useRouter()
  const [ids, setIds] = useState(() => sites.map(site => site.id))
  const [dragged, setDragged] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  const [announcement, setAnnouncement] = useState("")
  const [menu, setMenu] = useState<{ site: T; x: number; y: number } | null>(null)
  const list = useRef<HTMLUListElement>(null)
  const contextMenu = useRef<HTMLDivElement>(null)
  const current = useRef(ids); current.current = ids
  const dragging = useRef<number | null>(null)
  const keyboard = useRef(false)
  const original = useRef<number[]>([])
  const before = useRef(new Map<number, DOMRect>())
  const blockClickUntil = useRef(0)

  useEffect(() => { if (!dragging.current && !busy) setIds(sites.map(site => site.id)) }, [sites, busy])
  const known = new Map(sites.map(site => [site.id, site]))
  const order = disableSort
    ? sites.map(site => site.id)
    : [...ids.filter(id => known.has(id)), ...sites.map(site => site.id).filter(id => !ids.includes(id))]
  current.current = order
  const visible = new Set(visibleIds)

  function snapshot() {
    before.current.clear()
    list.current?.querySelectorAll<HTMLElement>("[data-site-id]").forEach(element => {
      before.current.set(Number(element.dataset.siteId), element.getBoundingClientRect())
    })
  }
  useLayoutEffect(() => {
    if (!before.current.size) return
    if (!matchMedia("(prefers-reduced-motion: reduce)").matches) {
      list.current?.querySelectorAll<HTMLElement>("[data-site-id]").forEach(element => {
        const old = before.current.get(Number(element.dataset.siteId))
        element.getAnimations().forEach(animation => animation.cancel())
        const next = element.getBoundingClientRect()
        if (old && (old.x !== next.x || old.y !== next.y)) element.animate([
          { transform: `translate(${old.x - next.x}px,${old.y - next.y}px)` }, { transform: "translate(0,0)" },
        ], { duration: 300, easing: "cubic-bezier(0.22,1,0.36,1)" })
      })
    }
    before.current.clear()
  }, [ids])

  function reordered(source: number, target: number) {
    const next = [...current.current]
    const from = next.indexOf(source), to = next.indexOf(target)
    if (from < 0 || to < 0 || from === to) return next
    next.splice(from, 1); next.splice(to, 0, source)
    return next
  }
  function move(source: number, target: number) {
    const next = reordered(source, target)
    snapshot(); current.current = next; setIds(next)
    setAnnouncement(t("{0} 已移动到第 {1} 位", { 0: known.get(source)?.name || known.get(source)?.domain || "", 1: next.indexOf(source) + 1 }))
    return next
  }
  function begin(id: number, fromKeyboard = false) {
    if (busy) return false
    original.current = [...current.current]
    dragging.current = id; keyboard.current = fromKeyboard; setDragged(id); setMenu(null)
    return true
  }
  function cancel() {
    if (dragging.current === null) return
    snapshot(); setIds(original.current); current.current = original.current
    dragging.current = null; keyboard.current = false; setDragged(null)
  }
  async function save(next = current.current) {
    const previous = original.current.length ? original.current : sites.map(site => site.id)
    dragging.current = null; keyboard.current = false; setDragged(null)
    if (next.join(",") === previous.join(",")) return
    setBusy(true)
    try {
      await rpc("/api/site-order", "PUT", { ids: next })
      await router.invalidate()
      showToast("站点顺序已保存")
    } catch {
      snapshot(); setIds(previous); current.current = previous
      showToast("顺序保存失败，请重试", "error")
    } finally { setBusy(false) }
  }
  function over(event: DragEvent<HTMLLIElement>, id: number) {
    if (dragging.current === null || keyboard.current) return
    event.preventDefault(); event.dataTransfer.dropEffect = "move"
    const source = dragging.current
    if (source === id) return
    const targetRect = event.currentTarget.getBoundingClientRect()
    const sourceRect = list.current?.querySelector<HTMLElement>(`[data-site-id="${source}"]`)?.getBoundingClientRect()
    const sameRow = sourceRect && Math.abs(sourceRect.top - targetRect.top) < targetRect.height / 2
    const at = sameRow ? event.clientX - targetRect.left : event.clientY - targetRect.top
    const middle = (sameRow ? targetRect.width : targetRect.height) / 2
    const forward = current.current.indexOf(source) < current.current.indexOf(id)
    if ((forward && at < middle) || (!forward && at > middle)) return
    move(source, id)
  }
  function onKey(event: KeyboardEvent<HTMLLIElement>, site: T) {
    if (disableSort || event.target !== event.currentTarget) return
    if (event.key === "Escape") { event.preventDefault(); cancel(); setMenu(null); return }
    if (event.key === "Tab" && keyboard.current) { cancel(); return }
    if (event.key === " " || event.key === "Enter" && keyboard.current) {
      event.preventDefault()
      if (keyboard.current) void save()
      else begin(site.id, true)
    } else if (keyboard.current && ["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) {
      event.preventDefault()
      const shown = current.current.filter(id => visible.has(id))
      const index = shown.indexOf(site.id)
      const next = event.key === "Home" ? 0 : event.key === "End" ? shown.length - 1 : index + (["ArrowUp", "ArrowLeft"].includes(event.key) ? -1 : 1)
      if (shown[next] !== undefined) move(site.id, shown[next])
    }
  }
  useEffect(() => {
    if (!menu) return
    const trigger = document.activeElement instanceof HTMLElement ? document.activeElement : null
    contextMenu.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus()
    function dismiss(event: PointerEvent) { if (!contextMenu.current?.contains(event.target as Node)) setMenu(null) }
    const shifted = () => setMenu(null)
    function key(event: globalThis.KeyboardEvent) {
      if (event.key === "Escape") { event.preventDefault(); setMenu(null); trigger?.focus() }
      if (["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) {
        event.preventDefault()
        const items = [...contextMenu.current!.querySelectorAll<HTMLElement>('[role="menuitem"]:not(:disabled)')]
        const at = items.indexOf(document.activeElement as HTMLElement)
        const next = event.key === "Home" ? 0 : event.key === "End" ? items.length - 1 : (at + (event.key === "ArrowDown" ? 1 : -1) + items.length) % items.length
        items[next]?.focus()
      }
    }
    document.addEventListener("pointerdown", dismiss); document.addEventListener("keydown", key)
    window.addEventListener("resize", shifted); window.addEventListener("scroll", shifted, true)
    return () => { document.removeEventListener("pointerdown", dismiss); document.removeEventListener("keydown", key); window.removeEventListener("resize", shifted); window.removeEventListener("scroll", shifted, true) }
  }, [menu])

  async function step(direction: number) {
    if (!menu || busy) return
    const index = current.current.indexOf(menu.site.id)
    const target = current.current[index + direction]
    if (target === undefined) return
    original.current = [...current.current]
    const next = move(menu.site.id, target)
    setMenu(null); await save(next)
  }
  return <>
    <p id="site-sort-help" className="sr-only">{t("拖动站点调整顺序；右键打开设置。键盘按空格开始，方向键移动，回车保存，Esc 取消。")}</p>
    <p className="sr-only" role="status" aria-live="polite">{announcement}</p>
    <ul ref={list} className={`squircle management-site-list${dragged !== null ? " is-sorting" : ""}`} aria-busy={busy}
      onDragOver={event => { if (dragging.current !== null) event.preventDefault() }} onDrop={event => {
        if (dragging.current === null || keyboard.current) return
        event.preventDefault(); void save(); blockClickUntil.current = Date.now() + 400
      }}>
      {order.filter(id => visible.has(id)).map(id => { const site = known.get(id)!; return <li key={id} data-site-id={id}
        className={`squircle management-site-item group relative${dragged === id ? " is-dragging" : ""}`} draggable={!busy && !disableSort}
        tabIndex={0} aria-label={site.name || site.domain} aria-describedby={disableSort ? undefined : "site-sort-help"} aria-roledescription={disableSort ? undefined : t("可排序站点")}
        onKeyDown={event => onKey(event, site)} onDragStart={event => {
          if (disableSort || !begin(id)) { event.preventDefault(); return }
          event.dataTransfer.setData("text/plain", String(id)); event.dataTransfer.effectAllowed = "move"
        }} onDragOver={event => { if (!disableSort) over(event, id) }} onDragEnd={() => { cancel(); blockClickUntil.current = Date.now() + 400 }}
        onClickCapture={event => { if (Date.now() < blockClickUntil.current) { event.preventDefault(); event.stopPropagation() } }}
        onContextMenu={event => {
          event.preventDefault(); if (busy || dragging.current !== null) return
          const rect = event.currentTarget.getBoundingClientRect()
          setMenu({ site, x: Math.max(8, Math.min(event.clientX || rect.left + 16, innerWidth - 208)), y: Math.max(8, Math.min(event.clientY || rect.top + 16, innerHeight - 150)) })
        }}>{children(site)}</li> })}
    </ul>
    {createPortal(<div ref={contextMenu}><DropdownPanel open={!!menu} className="site-context-menu" style={{ position:"fixed", top:menu?.y || 0, left:menu?.x || 0 }} surfaceClassName="squircle site-context-surface">
      <div role="menu" aria-label={t("站点操作")}>
        <Link className="squircle" role="menuitem" to="/sites/$domain/settings" params={{ domain: menu?.site.domain || "" }} onClick={() => setMenu(null)}><UIIcon name="settings" />{t("站点设置")}</Link>
        <button className="squircle" role="menuitem" type="button" disabled={disableSort || busy || !menu || order.indexOf(menu.site.id) <= 0} onClick={() => void step(-1)}><UIIcon name="arrow-up" />{t("向前移动")}</button>
        <button className="squircle" role="menuitem" type="button" disabled={disableSort || busy || !menu || order.indexOf(menu.site.id) >= order.length - 1} onClick={() => void step(1)}><UIIcon name="arrow-down" />{t("向后移动")}</button>
      </div>
    </DropdownPanel></div>, document.body)}
  </>
}
