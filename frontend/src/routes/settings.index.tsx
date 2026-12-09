import { createFileRoute, getRouteApi, useRouter } from "@tanstack/react-router"
import { Suspense, lazy } from "react"

const LazyAccountPreferences = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.AccountPreferences })))

const settings = getRouteApi("/settings")

export const Route = createFileRoute("/settings/")({ component: ProfilePage })

function ProfilePage() {
  const { data } = settings.useLoaderData()
  const router = useRouter()
  return <Suspense fallback={null}><LazyAccountPreferences user={data.user} onSaved={() => router.invalidate()} /></Suspense>
}
