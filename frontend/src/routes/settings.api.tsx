import { createFileRoute } from "@tanstack/react-router"
import { Suspense, lazy } from "react"

const LazyApiKeyPanel = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.ApiKeyPanel })))

export const Route = createFileRoute("/settings/api")({
  component: () => <Suspense fallback={null}><LazyApiKeyPanel /></Suspense>,
})
