import type { Ref } from "react"
import { numberShort } from "~/lib/format"
import { useT } from "~/lib/i18n"
import type { VisitorCountry } from "~/lib/mapbox-data"
import { CountryFlag } from "./icons"
import { UIIcon } from "./UIIcon"

type ZoomActions = {
  onZoomIn: () => void
  onZoomOut: () => void
  onReset: () => void
}

export function MapControls({ disabled, onZoomIn, onZoomOut, onReset }: ZoomActions & { disabled: boolean }) {
  const { t } = useT()
  return <div className="squircle map-controls absolute top-2.5 end-2.5 z-10 flex overflow-hidden border border-gray-200 bg-white/90 shadow-sm backdrop-blur-sm">
    <button type="button" className="squircle px-2.5 py-1 text-sm text-gray-700 hover:bg-gray-50 disabled:opacity-40" disabled={disabled} aria-label={t("放大")} onClick={onZoomIn}><UIIcon name="plus" className="size-3" /></button>
    <button type="button" className="squircle border-l border-gray-200 px-2.5 py-1 text-sm text-gray-700 hover:bg-gray-50 disabled:opacity-40" disabled={disabled} aria-label={t("缩小")} onClick={onZoomOut}><UIIcon name="minus" className="size-3" /></button>
    <button type="button" className="squircle border-l border-gray-200 px-2 py-1 text-xs text-gray-500 hover:bg-gray-50 disabled:opacity-40" disabled={disabled} onClick={onReset}>{t("重置")}</button>
  </div>
}

export type CountryTooltip = { country: VisitorCountry; x: number; y: number }

export function readMapPalette(element: Element) {
  const styles = getComputedStyle(element)
  return {
    low: styles.getPropertyValue("--mapbox-accent-low").trim(),
    high: styles.getPropertyValue("--mapbox-accent-high").trim(),
    border: styles.getPropertyValue("--mapbox-accent-border").trim(),
  }
}

export function createCountryMarker(country: VisitorCountry, arriving: boolean, visitorLabel: string) {
  const button = document.createElement("button")
  button.type = "button"
  button.className = "mapbox-country-marker"
  button.classList.toggle("has-live", Boolean(country.live))
  button.classList.toggle("is-arrival", arriving)
  button.setAttribute("aria-label", `${country.name} · ${country.visitors} ${visitorLabel}`)
  const flag = document.createElement("img")
  flag.src = `/images/flags/1x1/${country.code.toLowerCase()}.svg`
  flag.alt = ""
  flag.draggable = false
  button.append(flag)
  if (country.live) {
    const dot = document.createElement("span")
    dot.className = "mapbox-live-dot"
    button.append(dot)
  }
  button.addEventListener("mousedown", event => event.preventDefault())
  return button
}

export function positionCountryTooltip(viewport: HTMLElement, country: VisitorCountry, x: number, y: number): CountryTooltip {
  return {
    country,
    x: Math.max(8, Math.min(x + 12, viewport.clientWidth - 184)),
    y: Math.max(8, Math.min(y + 12, viewport.clientHeight - 100)),
  }
}

export function ExternalVisitorMapFrame({ viewportRef, stageClass = "", loaded, showFlags, hovered, ...actions }: ZoomActions & {
  viewportRef: Ref<HTMLDivElement>
  stageClass?: string
  loaded: boolean
  showFlags: boolean
  hovered: CountryTooltip | null
}) {
  const { t } = useT()
  return <div className="relative">
    <div className={`squircle map-stage mapbox-stage ${stageClass}`.trimEnd()} data-show-flags={showFlags}>
      <div ref={viewportRef} className="mapbox-viewport" aria-label={t("访客分布")} />
      <MapControls disabled={!loaded} {...actions} />
      {!loaded && <div className="mapbox-loading" role="status">{t("正在加载地图…")}</div>}
      {hovered && <div className="squircle mapbox-visitor-tooltip" style={{ left: hovered.x, top: hovered.y }}>
        <div className="flex items-center gap-1.5 font-semibold"><CountryFlag code={hovered.country.code} />{hovered.country.name}</div>
        <div>{numberShort(hovered.country.visitors)} {t("访客")}</div>
        {hovered.country.live ? <div className="text-green-600">{hovered.country.live} {t("当前在线")}</div> : null}
      </div>}
    </div>
    <p className="mt-2 text-[11px] text-gray-500">{t("按住 Ctrl / ⌘ 滚轮缩放 · 双指移动地图")}</p>
  </div>
}
