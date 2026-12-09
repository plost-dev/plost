import { createFileRoute } from "@tanstack/react-router"
import { Suspense, lazy } from "react"

const LazyBackupPanel = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.BackupPanel })))

export const Route = createFileRoute("/settings/backup")({
  component: () => <Suspense fallback={null}><LazyBackupPanel /></Suspense>,
})
