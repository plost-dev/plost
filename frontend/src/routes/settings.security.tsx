import { createFileRoute, getRouteApi, useRouter } from "@tanstack/react-router"
import { Suspense, lazy } from "react"

const LazyAccountSecurity = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.AccountSecurity })))
const LazyPasskeyPanel = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.PasskeyPanel })))

const settings = getRouteApi("/settings")

export const Route = createFileRoute("/settings/security")({ component: SecurityPage })

function SecurityPage() {
  const { data } = settings.useLoaderData()
  const router = useRouter()
  return <Suspense fallback={null}><LazyAccountSecurity user={data.user} onSaved={() => router.invalidate()} /><LazyPasskeyPanel /></Suspense>
}
