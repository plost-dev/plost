import { useEffect, useId, useRef, useState, type ReactNode } from "react"
import { useRouterState } from "@tanstack/react-router"
import { DropdownChevron } from "./DropdownPanel"
import { useT } from "~/lib/i18n"

/** Actual links carry aria-current; each selected row has one solid background. */
export function SettingsNav({label,children}:{label:string;children:ReactNode}) {
  return <nav aria-label={label} className="settings-nav">{children}</nav>
}

/** One workspace with persistent desktop navigation and a compact mobile menu. */
export function SettingsLayout({ sidebar, children, navigationTitle }: { sidebar: ReactNode; children: ReactNode; navigationTitle?:string }) {
  const {t}=useT()
  const [open,setOpen]=useState(false)
  const [compact,setCompact]=useState(()=>window.matchMedia("(max-width:1023px)").matches)
  useEffect(()=>{
    const media=window.matchMedia("(max-width:1023px)")
    const changed=()=>setCompact(media.matches)
    media.addEventListener("change",changed)
    return ()=>media.removeEventListener("change",changed)
  },[])
  const navigationId=useId()
  const toggle=useRef<HTMLButtonElement>(null)
  const href=useRouterState({select:state=>state.location.href})
  useEffect(()=>setOpen(false),[href])
  return <div className="squircle settings-layout">
    <aside className="settings-sidebar t-acc" data-open={String(!compact || open)} onKeyDown={event=>{
      if(event.key !== "Escape" || !open)return
      event.preventDefault();setOpen(false);toggle.current?.focus()
    }}>
      <button ref={toggle} type="button" className="squircle settings-mobile-toggle" aria-expanded={open} aria-controls={navigationId} onClick={()=>setOpen(!open)}><span>{navigationTitle || t("设置导航")}</span><DropdownChevron open={open}/></button>
      <div className="t-acc-panel"><div className="t-acc-panel-inner" inert={compact && !open}>
      <div id={navigationId} className="settings-sidebar-body" onClick={event=>{
        if(!open || !(event.target instanceof Element) || !event.target.closest("a"))return
        setOpen(false);toggle.current?.focus()
      }}>{sidebar}</div></div></div>
    </aside>
    <div className="settings-content">{children}</div>
  </div>
}
