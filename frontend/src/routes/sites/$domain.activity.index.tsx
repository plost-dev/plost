import { createFileRoute, redirect } from "@tanstack/react-router"
import { activityRouteTo, normalizeActivityWindow } from "~/lib/site-switch-target"

export const Route = createFileRoute("/sites/$domain/activity/")({
  validateSearch: (search: Record<string, unknown>) => ({
    window: search.window === undefined ? undefined : normalizeActivityWindow(search.window),
  }),
  beforeLoad: ({ params, search }) => {
    throw redirect({
      to: activityRouteTo(search.window ?? "24h"),
      params: { domain: params.domain },
      replace: true,
    })
  },
})
