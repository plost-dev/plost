import { createFileRoute } from "@tanstack/react-router"
import { ActivityPageError, ActivityPageView, loadActivityPage } from "~/components/ActivityPageView"

export const Route = createFileRoute("/sites/$domain/activity/30m")({
  loader: ({ params }) => loadActivityPage(params.domain, "30m"),
  component: Activity30mPage,
  errorComponent: ActivityPageError,
})

function Activity30mPage() {
  const { me, data } = Route.useLoaderData()
  const { domain } = Route.useParams()
  return <ActivityPageView domain={domain} range="30m" me={me} data={data} />
}
