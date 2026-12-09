import { createCountryMarker, ExternalVisitorMapFrame, positionCountryTooltip, readMapPalette, type CountryTooltip } from "./VisitorMapControls"
import { liveDot, pointKey, useLiveArrivals, usePointArrivals, type LivePoint } from "~/lib/live-arrivals"
import { useEffect, useRef, useState } from "react"
import type { GeoJSONSource, Map as MapboxMap, Marker } from "mapbox-gl"
import { useT } from "~/lib/i18n"
import { loadWorldMap, type WorldJsonCountryData } from "~/lib/world-countries"
import { mapboxVisitorData, type MapRows, type VisitorCountry } from "~/lib/mapbox-data"
import { DEFAULT_MAPBOX_STYLE, getMapboxStyle, mapboxStyleConfig, type MapboxStyleId } from "~/lib/mapbox-styles"
import { createMapboxStyleLifecycle } from "~/lib/mapbox-style-lifecycle"

export function MapboxVisitorMap({token, rows, live, points = [], showFlags = true, onToggleFlags, styleId = DEFAULT_MAPBOX_STYLE, onCountryClick, onFailure}: {
  token: string; rows: MapRows; live: Array<{country: string}>; points?: LivePoint[];
  showFlags?: boolean; onToggleFlags?: () => void; styleId?: MapboxStyleId;
  onCountryClick?: (code: string) => void; onFailure: () => void
}) {
  const {t} = useT()
  const container = useRef<HTMLDivElement>(null)
  const mapRef = useRef<MapboxMap | null>(null)
  const styleLifecycle = useRef<ReturnType<typeof createMapboxStyleLifecycle> | null>(null)
  const update = useRef<(() => void) | null>(null)
  const arrivals = useLiveArrivals(live)
  const pointArrivals = usePointArrivals(points)
  const props = useRef({rows, live, arrivals, points, pointArrivals, styleId, onCountryClick, onFailure, t})
  props.current = {rows, live, arrivals, points, pointArrivals, styleId, onCountryClick, onFailure, t}
  const [loaded, setLoaded] = useState(false)
  const [hovered, setHovered] = useState<CountryTooltip | null>(null)

  useEffect(() => {
    const element = container.current
    if (!element) return
    let disposed = false, started = false
    let map: MapboxMap | undefined, features: WorldJsonCountryData[]
    let activeStyle = getMapboxStyle(props.current.styleId)
    let markers: Marker[] = []
    let timer: ReturnType<typeof setTimeout> | undefined
    let resize: ResizeObserver | undefined, theme: MutationObserver | undefined
    const dark = () => document.documentElement.dataset.theme === "dark"
    const fail = () => { if (!disposed) props.current.onFailure() }
    const show = (country: VisitorCountry, x: number, y: number) =>
      setHovered(positionCountryTooltip(element, country, x, y))
    const start = async () => {
      if (started) return
      started = true
      observer?.disconnect()
      timer = setTimeout(fail, 20_000)
      try {
        const [{default: gl}, geography] = await Promise.all([import("mapbox-gl"), loadWorldMap(), import("mapbox-gl/dist/mapbox-gl.css")])
        if (disposed) return
        if (!gl.supported()) { fail(); return }
        features = geography
        activeStyle = getMapboxStyle(props.current.styleId)
        map = new gl.Map({
          container: element, accessToken: token,
          style: activeStyle.url, projection: "mercator",
          center: [110, 25], zoom: 1.2, minZoom: 0, maxZoom: 6,
          attributionControl: false, cooperativeGestures: true, scrollZoom: false,
          performanceMetricsCollection: false,
          config: mapboxStyleConfig(activeStyle.id, dark()),
        })
        clearTimeout(timer)
        mapRef.current = map
        map.addControl(new gl.AttributionControl({compact: true}), "bottom-right")
        element.querySelectorAll(".mapboxgl-ctrl-attrib,.mapboxgl-ctrl-attrib-button").forEach(control => control.classList.add("squircle"))
        let byCode = new Map<string, VisitorCountry>()
        update.current = () => {
          if (!map?.getSource("litestats-visitors")) return
          const data = mapboxVisitorData(features, props.current.rows, props.current.live)
          byCode = new Map(data.countries.map(country => [country.code, country]))
          ;(map.getSource("litestats-visitors") as GeoJSONSource).setData(data.polygons)
          markers.forEach(marker => marker.remove()); markers = []
          for (const country of data.countries) {
            const button = createCountryMarker(country, props.current.arrivals.has(country.code.toUpperCase()), props.current.t("访客"))
            button.title = `${country.name} · ${country.visitors}`
            const reveal = () => {if (map) {const point = map.project(country.center); show(country, point.x, point.y)}}
            button.addEventListener("mouseenter", reveal); button.addEventListener("focus", reveal)
            button.addEventListener("mouseleave", () => setHovered(null)); button.addEventListener("blur", () => setHovered(null))
            button.addEventListener("click", () => props.current.onCountryClick?.(country.code))
            const marker = new gl.Marker({element: button}).setLngLat(country.center).addTo(map)
            // Mapbox gives custom markers role="img"; these markers remain interactive buttons.
            button.setAttribute("role", "button")
            markers.push(marker)
          }
          for (const point of props.current.points) {
            const dot = liveDot(point, props.current.pointArrivals.has(pointKey(point)), props.current.t)
            markers.push(new gl.Marker({element: dot}).setLngLat([point.lon, point.lat]).addTo(map))
          }
          setHovered(null)
        }
        // Interactions belong to the map, rather than to an individual basemap load.
        map.on("mousemove", "litestats-countries", event => {
          const country = byCode.get(String(event.features?.[0]?.properties?.code))
          if (country) {show(country, event.point.x, event.point.y); map!.getCanvas().style.cursor = "pointer"}
        })
        map.on("mouseleave", "litestats-countries", () => {setHovered(null); if (map) map.getCanvas().style.cursor = ""})
        map.on("click", "litestats-countries", event => {
          const country = byCode.get(String(event.features?.[0]?.properties?.code))
          if (country) props.current.onCountryClick?.(country.code)
        })
        map.on("movestart", () => setHovered(null))
        const applyTheme = (mutations?: MutationRecord[]) => {
          if (!map?.getLayer("litestats-countries")) return
          if (activeStyle.standard && (!mutations || mutations.some(mutation => mutation.attributeName === "data-theme"))) {
            map.setConfigProperty("basemap", "lightPreset", dark() ? "night" : "day")
          }
          const palette = readMapPalette(element)
          map.setPaintProperty("litestats-countries", "fill-color", ["interpolate", ["linear"], ["get", "weight"], 0, palette.low, 1, palette.high])
          map.setPaintProperty("litestats-countries", "fill-outline-color", palette.border)
        }
        styleLifecycle.current = createMapboxStyleLifecycle(map, {
          initialStyleId: activeStyle.id,
          isDark: dark,
          onFailure: fail,
          onLoading: () => {
            setLoaded(false); setHovered(null)
            if (map) map.getCanvas().style.cursor = ""
          },
          onReady: style => {
            if (disposed || !map) return
            activeStyle = style
            if (!map.getSource("litestats-visitors")) map.addSource("litestats-visitors", {type: "geojson", data: {type: "FeatureCollection", features: []}})
            if (!map.getLayer("litestats-countries")) {
              const palette = readMapPalette(element)
              const beforeId = style.standard ? undefined : map.getStyle().layers?.find(layer => layer.type === "symbol")?.id
              map.addLayer({id: "litestats-countries", type: "fill", ...(style.standard ? {slot: "middle"} : {}), source: "litestats-visitors", paint: {
                "fill-color": ["interpolate", ["linear"], ["get", "weight"], 0, palette.low, 1, palette.high],
                "fill-opacity": .55, "fill-outline-color": palette.border,
                "fill-emissive-strength": style.standard ? 1 : 0,
              }}, beforeId)
            }
            update.current?.(); applyTheme(); setLoaded(true)
          },
        })
        theme = new MutationObserver(applyTheme)
        theme.observe(document.documentElement, {attributes: true, attributeFilter: ["data-theme", "data-accent"]})
        resize = new ResizeObserver(() => map?.resize()); resize.observe(element)
      } catch { fail() }
    }
    const observer = typeof IntersectionObserver === "undefined" ? undefined : new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) void start()
    }, {rootMargin: "200px"})
    if (observer) observer.observe(element)
    else void start()
    return () => {
      disposed = true; clearTimeout(timer); observer?.disconnect(); resize?.disconnect(); theme?.disconnect()
      styleLifecycle.current?.dispose(); styleLifecycle.current = null
      markers.forEach(marker => marker.remove()); map?.remove(); mapRef.current = null; update.current = null
    }
  }, [token])
  useEffect(() => {update.current?.()}, [rows, live, arrivals, points, pointArrivals, t])
  useEffect(() => {styleLifecycle.current?.setStyle(styleId)}, [styleId])

  return <ExternalVisitorMapFrame
    viewportRef={container} loaded={loaded} showFlags={showFlags} onToggleFlags={onToggleFlags} hovered={hovered}
    onZoomIn={() => mapRef.current?.zoomIn()}
    onZoomOut={() => mapRef.current?.zoomOut()}
    onReset={() => mapRef.current?.easeTo({ center: [110, 25], zoom: 1.2, bearing: 0, pitch: 0 })}
  />
}
