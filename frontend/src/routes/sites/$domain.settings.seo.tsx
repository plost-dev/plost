import { createFileRoute, getRouteApi } from "@tanstack/react-router"
import { Suspense, lazy } from "react"

const LazySeoSettingsPanel = lazy(() => import("~/components/settings-plugins").then(m => ({ default: m.SeoSettingsPanel })))

const settings = getRouteApi("/sites/$domain/settings")

export const Route = createFileRoute("/sites/$domain/settings/seo")({ component: SeoSettingsRoute })

function SeoSettingsRoute() {
  const { domain } = settings.useParams()
  return (
    <Suspense fallback={null}>
      <LazySeoSettingsPanel domain={domain} />
    </Suspense>
  )
}
