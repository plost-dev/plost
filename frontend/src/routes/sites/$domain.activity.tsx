import { Select } from "~/components/Select"
import { Surface } from "~/components/Surface"
import { ManagementHeader } from "~/components/SettingsChrome"
import { createFileRoute, redirect, useRouter } from "@tanstack/react-router"
import { Suspense, lazy, useState } from "react"
const LazyActivityLog = lazy(() => import("~/components/analytics-chunk").then(m => ({ default: m.ActivityLog })))
import { ActionButton, ActionLink } from "~/components/ActionButton"
import { PageState } from "~/components/PageState"
import { Shell } from "~/components/Shell"
import { SiteSwitcher } from "~/components/SiteSwitcher"
import { Toggle } from "~/components/Toggle"
import { activityFn, meFn } from "~/lib/actions"
import { useT, intlLocale } from "~/lib/i18n"
import { useRouterAutoRefresh } from "~/lib/router-refresh"
import type { ActivityWindow } from "~/lib/site-switch-target"

type Window = ActivityWindow
export const Route = createFileRoute("/sites/$domain/activity")({
  validateSearch: (search: Record<string,unknown>): {window:Window} => ({window: ["30m","24h","7d"].includes(String(search.window)) ? search.window as Window : "24h"}),
  loaderDeps: ({search})=>({window:search.window}),
  loader: async ({params,deps})=>{
    const me=await meFn()
    if(!me) throw redirect({to:"/login"})
    return {me, data:await activityFn({data:{domain:params.domain,window:deps.window}})}
  },
  component: ActivityPage,
  errorComponent:({error})=><PageState title="页面出错" description={error instanceof Error ? error.message : undefined}/>,
})
function ActivityPage() {
  const {t,locale}=useT()
  const {me,data}=Route.useLoaderData()
  const {domain}=Route.useParams()
  const {window:range}=Route.useSearch()
  const router=useRouter()
  const [auto,setAuto]=useState(true)
  const [busy,setBusy]=useState(false)
  const [error,setError]=useState("")
  useRouterAutoRefresh({enabled: auto, onError: () => setError(t("刷新失败，请重试"))})
  return <Shell user={me}>
    <Surface radius="large" className="site-settings-workspace is-stacked">
      <ManagementHeader title={t("活动日志")} icon="activity"><ActionLink to="/sites/$domain" params={{domain}}>{t("返回统计")}</ActionLink></ManagementHeader>
      <div className="squircle activity-page-toolbar"><SiteSwitcher domain={domain} activityWindow={range}/><div>
        <label className="activity-window">{t("时间范围")}<Select aria-label={t("时间范围")}  className="squircle input" value={range} onValueChange={value =>void router.navigate({to:"/sites/$domain/activity",params:{domain},search:{window:value as Window}})}><option value="30m">{t("近 30 分钟")}</option><option value="24h">{t("近 24 小时")}</option><option value="7d">{t("近 7 天")}</option></Select></label>
      </div></div>
    </Surface>
    {error ? <p role="alert" className="squircle settings-feedback is-error">{error}</p> : null}
    <Suspense fallback={null}>
      <LazyActivityLog key={`${domain}-${range}`} rows={data.rows} timezone={data.timezone} footerStatus={<div className="activity-update">
        <Toggle compact checked={auto} onChange={setAuto}>{t("每 30 秒刷新")}</Toggle>
        <span>{t("更新于")} {new Intl.DateTimeFormat(intlLocale(locale),{timeZone:data.timezone,hour:"2-digit",minute:"2-digit",second:"2-digit",hourCycle:"h23"}).format(new Date(data.fetchedAt))}</span>
        <ActionButton disabled={busy} onClick={async()=>{setBusy(true);setError("");try{await router.invalidate()}catch{setError(t("刷新失败，请重试"))}finally{setBusy(false)}}}>{t(busy ? "刷新中…" : "刷新")}</ActionButton>
      </div>}/>
    </Suspense>
  </Shell>
}
