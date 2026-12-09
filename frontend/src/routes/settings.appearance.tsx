import { createFileRoute } from "@tanstack/react-router"
import { Suspense, lazy } from "react"
import { Tile } from "~/components/Tile"

const LazyAccentPicker = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.AccentPicker })))
const LazyLoginEffectPicker = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.LoginEffectPicker })))
const LazySparklineStylePicker = lazy(() => import("~/components/settings-chunk").then(m => ({ default: m.SparklineStylePicker })))

export const Route = createFileRoute("/settings/appearance")({
  component: () => <Suspense fallback={null}>
    <Tile icon="sliders" title="界面外观"><LazyAccentPicker /></Tile>
    <Tile icon="activity" title="站点卡片走势图"><LazySparklineStylePicker /></Tile>
    <Tile icon="shirt" title="登录页"><LazyLoginEffectPicker /></Tile>
  </Suspense>,
})
