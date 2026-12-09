import { Navigate, createFileRoute, redirect, useRouter, type SearchSchemaInput } from "@tanstack/react-router"
import { Suspense, lazy, useRef } from "react"
import { AnalyticsDashboardSkeleton } from "~/components/DashboardSkeleton"

const LazyAnalyticsDashboard = lazy(() => import("~/components/analytics-chunk").then(m => ({ default: m.AnalyticsDashboard })))
import { PageState } from "~/components/PageState"
import { Shell } from "~/components/Shell"
import { dashboardSummary, meFn, reportBase } from "~/lib/actions"
import { compactDashSearch, parseDashSearch, type DashSearch } from "~/lib/range"
import { useDashboardRefresh } from "~/lib/dashboard-refresh"
import { settle } from "~/lib/settled"

export const Route = createFileRoute("/sites/$domain/")({
  validateSearch: (search: Partial<DashSearch> & SearchSchemaInput) => parseDashSearch(search),
  search: { middlewares: [({search,next}) => compactDashSearch(next(search))] },
  beforeLoad: ({params,location}) => {
    const raw = location.search as Record<string, unknown>
    const clean = compactDashSearch(raw)
    if (Object.keys(raw).some(key => raw[key] !== clean[key])) {
      throw redirect({to:"/sites/$domain",params:{domain:params.domain},search:clean,replace:true})
    }
  },
  loaderDeps: ({ search }) => search,
  loader: async ({ params, deps }) => {
    const data = settle(dashboardSummary(reportBase(params.domain),deps))
    return { me: await meFn(), data }
  },
  component: Dashboard,
  errorComponent: ({ error }) => (
    <PageState title="页面出错" description={error instanceof Error ? error.message : undefined} />
  ),
})

function Dashboard() {
  const { domain } = Route.useParams()
  // Another site must start from a skeleton instead of dimming the previous site's numbers.
  return <DashboardContent key={domain} domain={domain} />
}

function DashboardContent({ domain }: { domain: string }) {
  const { me: viewer, data } = Route.useLoaderData()
  const search = Route.useSearch()
  const router = useRouter()
  const {view, me} = useDashboardRefresh(data, reportBase(domain), search, viewer)
  const shownSearch = useRef(search)
  if (!view.switching) shownSearch.current = search
  const { result } = view
  const onSearch = (next: DashSearch) => { void router.navigate({to: "/sites/$domain", params: {domain}, search: next}) }
  // Signed out, a private site's report fails (401): that means signing in, not an error page.
  if (result && !me && (!result.ok || !result.value.site.public)) return <Navigate to="/login" />
  if (result && !result.ok) return <PageState title="页面出错" description={result.message} />
  const skeleton = <AnalyticsDashboardSkeleton domain={domain} search={search} readonly={!me} onSearch={onSearch} />
  return <Shell user={me} layout="analytics">
    {result?.ok
      ? <Suspense fallback={skeleton}>
          <LazyAnalyticsDashboard summary={result.value} base={reportBase(domain)} domain={domain} search={search} dataSearch={view.switching ? shownSearch.current : search} loading={view.switching}
            readonly={!me || !result.value.access.member} canManage={!!me && result.value.access.canManage} onSearch={onSearch} />
        </Suspense>
      : skeleton}
  </Shell>
}
