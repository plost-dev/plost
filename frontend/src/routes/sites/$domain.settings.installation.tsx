import { TrackingDocs } from "~/components/TrackingDocs"
import { createFileRoute, getRouteApi } from "@tanstack/react-router"
import { Tile } from "~/components/ui"

const settings = getRouteApi("/sites/$domain/settings")

export const Route = createFileRoute("/sites/$domain/settings/installation")({ component: InstallationPage })

function InstallationPage() {
  const { domain } = settings.useParams()
  return (
    <div>
      <Tile icon="code" title="埋点脚本">
        <TrackingDocs domain={domain} />
      </Tile>
    </div>
  )
}
