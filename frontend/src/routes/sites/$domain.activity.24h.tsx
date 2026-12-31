import { createFileRoute } from "@tanstack/react-router"
import { ActivityPageError, ActivityPageView, loadActivityPage } from "~/components/ActivityPageView"

export const Route = createFileRoute("/sites/$domain/activity/24h")({
  loader: ({ params }) => loadActivityPage(params.domain, "24h"),
  component: Activity24hPage,
  errorComponent: ActivityPageError,
})

function Activity24hPage() {
  const { me, data } = Route.useLoaderData()
  const { domain } = Route.useParams()
  return <ActivityPageView domain={domain} range="24h" me={me} data={data} />
}
