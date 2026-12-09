import { useEffect, useRef, useState } from "react"
import { UIIcon } from "~/components/UIIcon"
import { OverviewGlobe, type OverviewMapMode, type OverviewPlace } from "~/components/OverviewGlobe"
import { OverviewGoogleMap, OverviewMapboxMap } from "~/components/OverviewServiceMap"
import { OVERVIEW_MAP_MODE_KEY, readOverviewMapMode, saveOverviewMapMode, saveOverviewMapModeFn, type OverviewMapConfig } from "~/lib/map-usage-actions"
import { useT } from "~/lib/i18n"
import { DropdownPanel } from "./DropdownPanel"

/**
 * The map beside the overview's figures: the built-in dotted globe, or Mapbox or Google Maps when the visitor map
 * settings send the chosen service here. A service that fails to load falls back to the built-in globe. Right-clicking
 * (or the context-menu key while it has focus) switches globe and flat map; Google Maps is only ever flat.
 */
export function OverviewMap({ places, config, replay }: { places: OverviewPlace[], config: OverviewMapConfig | null, replay: number }) {
  const { t } = useT()
  const [mode, setMode] = useState<OverviewMapMode>(readOverviewMapMode)
  const [menu, setMenu] = useState<{ x: number, y: number } | null>(null)
  const [failed, setFailed] = useState(false)
  const dirtyRef = useRef(false)
  const frameRef = useRef<HTMLDivElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const service = !failed && config?.key ? config.service : ""
  const switchable = service !== "google"

  useEffect(() => {
    if (dirtyRef.current || (config?.mode !== "globe" && config?.mode !== "map")) return
    setMode(config.mode)
    saveOverviewMapMode(config.mode)
  }, [config?.mode])

  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (event.key !== OVERVIEW_MAP_MODE_KEY) return
      if (event.newValue === "globe" || event.newValue === "map") setMode(event.newValue)
    }
    window.addEventListener("storage", onStorage)
    return () => window.removeEventListener("storage", onStorage)
  }, [])

  useEffect(() => {
    if (!menu) return
    menuRef.current?.querySelector<HTMLButtonElement>("[aria-checked='true']")?.focus()
    const close = (event: Event) => { if (!(event.target instanceof Node && menuRef.current?.contains(event.target))) setMenu(null) }
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return
      setMenu(null)
      frameRef.current?.focus()
    }
    document.addEventListener("pointerdown", close, true)
    document.addEventListener("scroll", close, true)
    document.addEventListener("keydown", onKey)
    window.addEventListener("blur", close)
    return () => {
      document.removeEventListener("pointerdown", close, true)
      document.removeEventListener("scroll", close, true)
      document.removeEventListener("keydown", onKey)
      window.removeEventListener("blur", close)
    }
  }, [menu])

  return (
    <div ref={frameRef} className={`overview-globe is-${service === "google" ? "map" : mode}${service ? ` is-${service}` : ""}`} tabIndex={0}
      title={switchable ? t("右键切换地球或平面地图") : undefined}
      onContextMenu={(event) => {
        if (!switchable) return
        event.preventDefault()
        // Kept inside the map, since the card clips anything past its edge.
        const rect = event.currentTarget.getBoundingClientRect()
        setMenu({ x: Math.max(8, Math.min(event.clientX - rect.left, rect.width - 136)), y: Math.max(8, Math.min(event.clientY - rect.top, rect.height - 104)) })
      }}
      onKeyDown={(event) => {
        if (!switchable) return
        const isContext = event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")
        const isTrigger = event.target === event.currentTarget && (event.key === "Enter" || event.key === " ")
        if (!isContext && !isTrigger) return
        event.preventDefault()
        setMenu({ x: event.currentTarget.clientWidth / 2, y: event.currentTarget.clientHeight / 2 })
      }}>
      {service === "mapbox" ? <OverviewMapboxMap token={config!.key!} places={places} mode={mode} replay={replay} onFailure={() => setFailed(true)} />
        : service === "google" ? <OverviewGoogleMap apiKey={config!.key!} places={places} replay={replay} onFailure={() => setFailed(true)} />
        : <OverviewGlobe places={places} mode={mode} replay={replay} />}
        <div ref={menuRef} className="overview-globe-menu" style={{ insetInlineStart: menu?.x || 0, top: menu?.y || 0 }}>
          <DropdownPanel open={!!menu} surfaceClassName="squircle"><div role="menu" aria-label={t("地图样式")}>
          {(["globe", "map"] as const).map((value) => (
            <button key={value} type="button" role="menuitemradio" aria-checked={mode === value} className="squircle"
              onClick={() => {
                dirtyRef.current = true
                setMode(value)
                saveOverviewMapMode(value)
                setMenu(null)
                frameRef.current?.focus()
                void saveOverviewMapModeFn(value).catch(() => {})
              }}>
              {t(value === "globe" ? "地球" : "平面")}
              {mode === value ? <UIIcon name="check" /> : null}
            </button>
          ))}
          </div></DropdownPanel>
        </div>
    </div>
  )
}
