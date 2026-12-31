import { createFileRoute, redirect, useRouter, type SearchSchemaInput } from "@tanstack/react-router"
import { Suspense, lazy, useRef } from "react"
import { AnalyticsDashboardSkeleton } from "~/components/DashboardSkeleton"

const LazyAnalyticsDashboard = lazy(() => import("~/components/analytics-chunk").then(m => ({ default: m.AnalyticsDashboard })))
import { PageState } from "~/components/PageState"
import { Shell } from "~/components/Shell"
import { dashboardSummary, reportBase } from "~/lib/actions"
import { compactDashSearch, parseDashSearch, type DashSearch } from "~/lib/range"
import { useDashboardRefresh } from "~/lib/dashboard-refresh"
import { settle } from "~/lib/settled"

export const Route = createFileRoute("/share/$slug")({
  validateSearch: (search: Partial<DashSearch> & SearchSchemaInput) => parseDashSearch(search),
  search: { middlewares: [({ search, next }) => compactDashSearch(next(search))] },
  beforeLoad: ({ params, location }) => {
    const raw = location.search as Record<string, unknown>
    const clean = compactDashSearch(raw)
    if (Object.keys(raw).some(key => raw[key] !== clean[key])) {
      throw redirect({ to: "/share/$slug", params: { slug: params.slug }, search: clean, replace: true })
    }
  },
  loaderDeps: ({ search }) => search,
  loader: ({ params, deps }) => ({
    // The page renders a skeleton at once; the report fills in when this settles.
    data: settle(dashboardSummary(reportBase(params.slug,true),deps)),
  }),
  component: SharePage,
  errorComponent: ({ error }) => (
    <PageState title="分享链接无效" description={error instanceof Error ? error.message : undefined} />
  ),
})

function SharePage() {
  const { slug } = Route.useParams()
  return <ShareContent key={slug} slug={slug} />
}

function ShareContent({ slug }: { slug: string }) {
  const { data } = Route.useLoaderData()
  const search = Route.useSearch()
  const router = useRouter()
  const {view} = useDashboardRefresh(data, reportBase(slug,true), search)
  const { result } = view
  const shownSearch = useRef(search)
  if (!view.switching) shownSearch.current = search
  const onSearch = (next: DashSearch) => { void router.navigate({to: "/share/$slug", params: {slug}, search: next}) }
  if (result && !result.ok) return <PageState title="分享链接无效" description={result.message} />
  const skeleton = <AnalyticsDashboardSkeleton domain="" search={search} onSearch={onSearch} />
  return <Shell layout="analytics">
    {result?.ok
      ? <Suspense fallback={skeleton}>
          <LazyAnalyticsDashboard summary={result.value} base={reportBase(slug,true)} domain={result.value.site.domain} search={search} dataSearch={view.switching ? shownSearch.current : search} loading={view.switching} onSearch={onSearch} />
        </Suspense>
      : skeleton}
  </Shell>
}
