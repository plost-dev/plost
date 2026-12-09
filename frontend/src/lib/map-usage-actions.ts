import { googleMapsSettingsFn, type GoogleMapsSettings } from "./google-maps-actions"
import { mapboxSettingsFn, type MapboxSettings } from "./mapbox-actions"
import {rpc} from "./rpc"

/** Where the chosen map service is used: each site's statistics page, the site overview's globe, or both. */
export type MapUsage={detail:boolean;overview:boolean;outline:"regions"|"countries"}
export const mapUsageFn=()=>rpc<MapUsage>("/api/map-usage")
export const saveMapUsageFn=(data:Partial<MapUsage>)=>rpc<MapUsage>("/api/map-usage","PUT",data)

export type MapServices = { mapbox: MapboxSettings; google: GoogleMapsSettings; usage: MapUsage }
let mapServicesLoading: Promise<MapServices> | null = null

export function resetMapServicesCache() {
  mapServicesLoading = null
}

/**
 * Both services' settings, fetched once and shared, so the settings page can start this before the map page is
 * opened and switching to it does not wait for the server. A save clears it for the next visit.
 */
export function loadMapServices() {
  mapServicesLoading ??= Promise.all([mapboxSettingsFn(), googleMapsSettingsFn(), mapUsageFn()])
    .then(([mapbox, google, usage]) => ({ mapbox, google, usage }))
  mapServicesLoading.catch(() => { mapServicesLoading = null })
  return mapServicesLoading
}

/** The map the site overview draws: a service with its browser key, or "" for the built-in globe. */
export type OverviewMapConfig={service:""|"mapbox"|"google";key?:string;mode?:""|"globe"|"map"}
export const overviewMapFn=()=>rpc<OverviewMapConfig>("/api/overview/map")
export const saveOverviewMapModeFn=(mode:"globe"|"map")=>rpc<{mode:"globe"|"map"}>("/api/overview/map","PUT",{mode})

export const OVERVIEW_MAP_MODE_KEY="litestats:overview-map-mode"
export function readOverviewMapMode():"globe"|"map"{
  try{return typeof localStorage!=="undefined"&&localStorage.getItem(OVERVIEW_MAP_MODE_KEY)==="map"?"map":"globe"}
  catch{return "globe"}
}
export function saveOverviewMapMode(value:"globe"|"map"){
  try{localStorage.setItem(OVERVIEW_MAP_MODE_KEY,value)}catch{}
}
