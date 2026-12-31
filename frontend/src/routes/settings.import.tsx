import { createFileRoute } from "@tanstack/react-router"
import { Suspense, lazy } from "react"

const LazyCsvImportPanel = lazy(() => import("~/components/settings-plugins").then(m => ({ default: m.CsvImportPanel })))
const LazyUmamiImportPanel = lazy(() => import("~/components/settings-plugins").then(m => ({ default: m.UmamiImportPanel })))

export const Route = createFileRoute("/settings/import")({ component: ImportSettingsPage })

function ImportSettingsPage() {
  return (
    <Suspense fallback={null}>
      <LazyUmamiImportPanel />
      <LazyCsvImportPanel />
    </Suspense>
  )
}
