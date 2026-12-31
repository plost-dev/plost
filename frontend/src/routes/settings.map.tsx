import { createFileRoute, useRouter } from "@tanstack/react-router"
import { Suspense, lazy } from "react"

const LazyMapServicesPage = lazy(() => import("~/components/settings-plugins").then(m => ({ default: m.MapServicesPage })))

export const Route = createFileRoute("/settings/map")({ component: MapPage })

function MapPage() {
  const router = useRouter()
  return <Suspense fallback={null}><LazyMapServicesPage onSaved={() => router.invalidate()} /></Suspense>
}
