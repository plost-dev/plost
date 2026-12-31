import { createFileRoute } from "@tanstack/react-router"
import { Suspense, lazy } from "react"

const LazyAiModelSettingsPanel = lazy(() => import("~/components/settings-plugins").then(m => ({ default: m.AiModelSettingsPanel })))

export const Route = createFileRoute("/settings/ai")({
  component: () => <Suspense fallback={null}><LazyAiModelSettingsPanel /></Suspense>,
})
