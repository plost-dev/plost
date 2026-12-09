import { createFileRoute } from "@tanstack/react-router"
import { Suspense, lazy } from "react"

const LazyGeoIPSettingsPage = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.GeoIPSettingsPage })))

export const Route = createFileRoute("/settings/geoip")({
  component: () => <Suspense fallback={null}><LazyGeoIPSettingsPage /></Suspense>,
})
