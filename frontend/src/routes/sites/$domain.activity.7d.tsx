import { createFileRoute } from "@tanstack/react-router"
import { ActivityPageError, ActivityPageView, loadActivityPage } from "~/components/ActivityPageView"

export const Route = createFileRoute("/sites/$domain/activity/7d")({
  loader: ({ params }) => loadActivityPage(params.domain, "7d"),
  component: Activity7dPage,
  errorComponent: ActivityPageError,
})

function Activity7dPage() {
  const { me, data } = Route.useLoaderData()
  const { domain } = Route.useParams()
  return <ActivityPageView domain={domain} range="7d" me={me} data={data} />
}
