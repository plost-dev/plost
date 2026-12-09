import { createFileRoute, getRouteApi } from "@tanstack/react-router"
import { Suspense, lazy } from "react"
import { Tile } from "~/components/Tile"

const LazyTrackingDocs = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.TrackingDocs })))

const settings = getRouteApi("/sites/$domain/settings")

export const Route = createFileRoute("/sites/$domain/settings/installation")({ component: InstallationPage })

function InstallationPage() {
  const { domain } = settings.useParams()
  return (
    <div>
      <Tile icon="code" title="埋点脚本">
        <Suspense fallback={null}>
          <LazyTrackingDocs domain={domain} />
        </Suspense>
      </Tile>
    </div>
  )
}
