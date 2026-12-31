import { createFileRoute, Outlet } from "@tanstack/react-router"

export const Route = createFileRoute("/sites/$domain/activity")({ component: Outlet })
