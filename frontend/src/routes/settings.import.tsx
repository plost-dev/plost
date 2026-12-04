import { createFileRoute } from "@tanstack/react-router"
import { UmamiImportPanel } from "~/components/UmamiImportPanel"

export const Route = createFileRoute("/settings/import")({ component: UmamiImportPanel })
