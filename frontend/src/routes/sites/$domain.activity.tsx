import { Select } from "~/components/Select"
import { createFileRoute, redirect, useRouter } from "@tanstack/react-router"
import { Suspense, lazy, useEffect, useState } from "react"
import { createPortal } from "react-dom"
const LazyActivityLog = lazy(() => import("~/components/analytics-chunk").then(m => ({ default: m.ActivityLog })))
import { ActionButton } from "~/components/ActionButton"
import { PageState } from "~/components/PageState"
import { Shell, useHeaderPortal } from "~/components/Shell"
import { SiteHealthPill } from "~/components/SiteHealthPill"
import { SiteSwitcher } from "~/components/SiteSwitcher"
import { SiteViewTabs } from "~/components/SiteViewTabs"
import { Toggle } from "~/components/Toggle"
import { activityFn, meFn } from "~/lib/actions"
import { upsertSiteDomainCache } from "~/lib/site-domains-cache"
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

function ActivityHeaderControls({
  domain,
  siteName,
  iconVersion,
  range,
  onRangeChange,
}: {
  domain: string
  siteName?: string | null
  iconVersion?: number
  range: Window
  onRangeChange: (next: Window) => void
}) {
  const { t } = useT()
  const portal = useHeaderPortal()
  const rangeSelect = (
    <Select
      aria-label={t("时间范围")}
      className="squircle control-trigger activity-header-range"
      value={range}
      onValueChange={value => onRangeChange(value as Window)}
    >
      <option value="30m">{t("近 30 分钟")}</option>
      <option value="24h">{t("近 24 小时")}</option>
      <option value="7d">{t("近 7 天")}</option>
    </Select>
  )
  if (portal.left && portal.right) {
    return (
      <>
        {createPortal(
          <>
            <span className="site-header-sep" aria-hidden="true">/</span>
            <SiteSwitcher domain={domain} siteName={siteName} iconVersion={iconVersion} activityWindow={range} />
            <SiteViewTabs domain={domain} active="activity" activityWindow={range} />
            <SiteHealthPill domain={domain} />
          </>,
          portal.left,
        )}
        {createPortal(
          <div className="dash-actions flex shrink-0 items-center gap-x-1.5">
            {rangeSelect}
          </div>,
          portal.right,
        )}
      </>
    )
  }
  return (
    <div className="squircle activity-page-toolbar">
      <SiteSwitcher domain={domain} siteName={siteName} iconVersion={iconVersion} activityWindow={range} />
      <div className="flex items-center gap-2">
        <SiteViewTabs domain={domain} active="activity" activityWindow={range} />
        {rangeSelect}
      </div>
    </div>
  )
}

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
  useEffect(() => {
    upsertSiteDomainCache({ domain, name: data.siteName, iconVersion: data.iconVersion })
  }, [domain, data.siteName, data.iconVersion])
  return <Shell user={me}>
    <ActivityHeaderControls
      domain={domain}
      siteName={data.siteName}
      iconVersion={data.iconVersion}
      range={range}
      onRangeChange={value => void router.navigate({to:"/sites/$domain/activity",params:{domain},search:{window:value}})}
    />
    <div className="activity-page-body">
      {error ? <p role="alert" className="squircle settings-feedback is-error">{error}</p> : null}
      <Suspense fallback={null}>
        <LazyActivityLog key={`${domain}-${range}`} rows={data.rows} timezone={data.timezone} footerStatus={<div className="activity-update">
          <Toggle compact checked={auto} onChange={setAuto}>{t("每 30 秒刷新")}</Toggle>
          <span>{t("更新于")} {new Intl.DateTimeFormat(intlLocale(locale),{timeZone:data.timezone,hour:"2-digit",minute:"2-digit",second:"2-digit",hourCycle:"h23"}).format(new Date(data.fetchedAt))}</span>
          <ActionButton disabled={busy} onClick={async()=>{setBusy(true);setError("");try{await router.invalidate()}catch{setError(t("刷新失败，请重试"))}finally{setBusy(false)}}}>{t(busy ? "刷新中…" : "刷新")}</ActionButton>
        </div>}/>
      </Suspense>
    </div>
  </Shell>
}
