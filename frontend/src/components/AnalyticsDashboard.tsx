import { SiteUptimeStrip } from "./SiteHealthPanel"
import {lazy,Suspense,useEffect,useMemo,useRef,useState,type ReactNode} from "react"
import {ActionButton} from "./ActionButton"
import {MapSkeleton} from "./DashboardSkeleton"
import {Surface} from "./Surface"
import {UIIcon} from "./UIIcon"
import {DotsLoader} from "./DotsLoader"
import {DashTopBar} from "./DashTopBar"
import {VisitorGraph} from "./VisitorGraph"
import {MapCard} from "./WorldMap"
import {TrafficHeatmap} from "./TrafficHeatmap"
import {List,ReportCard,type DetailsSpec} from "./ui"
import {ChannelPieChart} from "./ChannelPieChart"
import {PageReport} from "./PageReport"
import {RowIcon} from "./icons"
import {useT} from "~/lib/i18n"
import {readChannelView,saveChannelView,type ChannelView} from "~/lib/channel-view-preference"
import {countryName} from "~/lib/countries"
import {languageName} from "~/lib/languages"
import {reportValueLabel} from "~/lib/report-values"
import {isoDate,parseDate,parseDashSearch,type DashSearch} from "~/lib/range"
import type {SeriesBy} from "~/lib/ch"
import {readTrendCompare,saveTrendCompare} from "~/lib/chart-compare-preference"
import {readChartType,saveChartType,type ChartType} from "~/lib/chart-type-preference"
import {readHiddenSeries,saveHiddenSeries} from "~/lib/chart-series-preference"
import type {TrafficMetric} from "~/lib/traffic-metrics"
import {adaptRevenueSeries,compareSeriesFn,dashboardSummary,dashboardQuery,fullDashboard,siteCheckFn,siteAnnotationsFn,addSiteAnnotationFn,deleteSiteAnnotationFn,siteRevenueFn,type RevenueReport,type SiteAnnotation} from "~/lib/actions"
import {upsertSiteDomainCache} from "~/lib/site-domains-cache"
import {useMapLive,useReportParts,useVisibleReportGroups,sourceParts,deviceParts,locationParts,filterParts,pagePart,type ReportPart} from "~/lib/report-parts"
import {showToast} from "~/lib/toast"
import type {SiteCheckReport} from "~/lib/site-checks"

const GoalsCard=lazy(()=>import("./report-plugins").then(m=>({default:m.GoalsCard})))
const SitePulseCard=lazy(()=>import("./report-plugins").then(m=>({default:m.SitePulseCard})))
const IntelligenceHub=lazy(()=>import("./report-plugins").then(m=>({default:m.IntelligenceHub})))
const AskPlostDialog=lazy(()=>import("./report-plugins").then(m=>({default:m.AskPlostDialog})))
const RecentVisitors=lazy(()=>import("./report-plugins").then(m=>({default:m.RecentVisitors})))

type Summary=Awaited<ReturnType<typeof dashboardSummary>>

// Original card, chart, map, toolbar and report primitives are reused verbatim.
// Only the removed business templates and search integrations are absent.
export function AnalyticsDashboard({summary,base,domain,search,dataSearch=search,onSearch,readonly=true,canManage=false,loading=false}: {summary:Summary;base:string;domain:string;search:DashSearch;/** The request the shown data answers; while a new range loads, the chart keeps the old one's time axis. */dataSearch?:DashSearch;onSearch:(s:DashSearch)=>void;readonly?:boolean;canManage?:boolean;loading?:boolean}){
  const {t,locale}=useT()
  const [sourceTab,setSourceTab]=useState("source")
  const [pageTab,setPageTab]=useState("pages")
  const [pageMode,setPageMode]=useState("path")
  const [eventMode,setEventMode]=useState("count")
  const [locationTab,setLocationTab]=useState("countries")
  const [deviceTab,setDeviceTab]=useState("browser")
  const plugins=summary.plugins
  const ai=plugins.includes("ai")
  const product=plugins.includes("product")
  const pulse=plugins.includes("pulse")
  const income=plugins.includes("revenue")
  const hasHub=plugins.some(id=>["ai","bots","vitals","revenue","seo"].includes(id)) || (product&&!readonly)
  const [visitorsOpen,setVisitorsOpen]=useState(false)
  const [channelView,setChannelView]=useState<ChannelView>(readChannelView)
  const toggleChannelView=()=>{const next:ChannelView=channelView==="donut"?"list":"donut";setChannelView(next);saveChannelView(next)}
  const [askOpen,setAskOpen]=useState(false)
  const [askPrompt,setAskPrompt]=useState("")
  const openAskAI=(prompt="")=>{setAskPrompt(prompt);setAskOpen(true)}
  const [chartType,setChartType]=useState<ChartType>(readChartType)
  const changeChartType=(next:ChartType)=>{setChartType(next);saveChartType(next)}
  const [compareOn,setCompareOn]=useState(readTrendCompare)
  const [compareSeriesBy,setCompareSeriesBy]=useState<SeriesBy|undefined>(()=>summary.previousSeriesBy)
  const toggleCompare=()=>{const next=!compareOn;setCompareOn(next);saveTrendCompare(next)}
  const [hiddenSeries,setHiddenSeries]=useState<ReadonlyArray<TrafficMetric>>(readHiddenSeries)
  const [revenue,setRevenue]=useState<RevenueReport|null>(null)
  const [showRevenue,setShowRevenue]=useState(true)
  const revenueActive = !!(showRevenue && revenue && revenue.totalRevenue > 0)
  const toggleSeries=(key:TrafficMetric)=>{
    const next=hiddenSeries.includes(key)?hiddenSeries.filter(k=>k!==key):[...hiddenSeries,key]
    if((3 - next.length) + (revenueActive ? 1 : 0) < 1)return
    setHiddenSeries(next);saveHiddenSeries(next)
  }
  const {dashboard,visible,activated}=useVisibleReportGroups()
  const [filterKey,setFilterKey]=useState<keyof DashSearch|null>(null)
  const pageSelection=pagePart(pageTab,pageMode,eventMode)
  const query=dashboardQuery(dataSearch)
  const [currency,selectCurrency]=useState("")
  const panels=useReportParts(base,query,readonly,summary.asOf,[
    activated.has("map") ? "map" : undefined,
    activated.has("source") ? sourceParts[sourceTab] : undefined,
    activated.has("page") ? pageSelection : undefined,
    activated.has("location") ? locationParts[locationTab] : undefined,
    activated.has("device") ? deviceParts[deviceTab] : undefined,
    filterKey ? filterParts[filterKey] : undefined,
  ],loading,summary.snapshot)
  const live=useMapLive(base,query,readonly,visible.has("map")&&!loading)
  const [health,setHealth]=useState<SiteCheckReport|null>(null)
  const [annotations,setAnnotations]=useState<SiteAnnotation[]>([])
  const healthMinute=Math.floor(summary.asOf/60)
  useEffect(()=>{
    if(!readonly)upsertSiteDomainCache({domain:summary.site.domain,name:summary.site.name})
  },[readonly,summary.site.domain,summary.site.name])
  useEffect(()=>{
    if(readonly){setHealth(null);return}
    let active=true
    void siteCheckFn({data:{domain}}).then(({report})=>{if(active)setHealth(report)},()=>{if(active)setHealth(null)})
    return ()=>{active=false}
  },[domain,readonly,healthMinute])
  useEffect(()=>{
    let active=true
    if(!pulse){setAnnotations([]);return}
    void siteAnnotationsFn(base).then(res=>{if(active)setAnnotations(res.annotations||[])},()=>{if(active)setAnnotations([])})
    return ()=>{active=false}
  },[base,pulse])
  useEffect(()=>{
    if(!compareOn||dataSearch.period==="all"||chartType!=="line"){setCompareSeriesBy(undefined);return}
    if(summary.previousSeriesBy){setCompareSeriesBy(summary.previousSeriesBy);return}
    const controller=new AbortController()
    void compareSeriesFn(base,dataSearch,controller.signal).then(res=>{if(!controller.signal.aborted)setCompareSeriesBy(res)},()=>{if(!controller.signal.aborted)setCompareSeriesBy(undefined)})
    return ()=>{controller.abort()}
  },[compareOn,chartType,base,query,summary.asOf,dataSearch.period])
  useEffect(()=>{
    if(!income){setRevenue(null);return}
    const controller=new AbortController()
    void siteRevenueFn(base,dataSearch,controller.signal,currency).then(res=>{
      if(controller.signal.aborted)return
      if(currency && !res.orders && res.byCurrency?.length){selectCurrency("");return}
      setRevenue(res)
    },()=>{if(!controller.signal.aborted)setRevenue(null)})
    return ()=>{controller.abort()}
  },[base,query,summary.asOf,currency,income])
  const revenueSeries=useMemo(()=>adaptRevenueSeries(revenue?.series,summary.site.timezone),[revenue?.series,summary.site.timezone])
  const data={...summary,...panels.data}
  function panelStatus(part:ReportPart|undefined){
    if(!part)return null
    const entry=panels.entries.get(part)
    if(entry?.ready)return null
    if(entry?.error)return <div role="status" className="flex flex-wrap items-center gap-2 p-3 text-sm">
      <span>{t(entry.error)}</span><ActionButton type="button" className="btn btn-secondary" onClick={()=>panels.retry(part)}>{t("重试")}</ActionButton>
    </div>
    return <DotsLoader label={t("加载中…")}/>
  }
  const exportRequest=useRef<AbortController|null>(null)
  const [exporting,setExporting]=useState(false)
  useEffect(()=>{
    setExporting(false)
    return ()=>{exportRequest.current?.abort();exportRequest.current=null}
  },[base,query,readonly])
  async function exportReport(){
    if(loading||exportRequest.current)return
    const controller=new AbortController()
    exportRequest.current=controller
    setExporting(true)
    try{
      const [report,{downloadDashboardZip}]=await Promise.all([fullDashboard(base,dataSearch,controller.signal),import("~/lib/export")])
      if(!controller.signal.aborted)downloadDashboardZip({...report,domain,from:dataSearch.from,to:dataSearch.to})
    }catch(error){
      if(!controller.signal.aborted)showToast(error instanceof Error ? error.message : "加载失败，请重试","error")
    }finally{
      if(exportRequest.current===controller){exportRequest.current=null;setExporting(false)}
    }
  }
  const go=(next:Partial<DashSearch>)=>onSearch(parseDashSearch({...search,...next}))
  const countries=useMemo(
    ()=>data.countries.map(r=>({...r,label:countryName(r.name,locale)})),
    [data.countries,locale],
  )
  const sources=sourceTab==="channel"?data.channels:sourceTab==="ai"?data.aiSources:sourceTab==="utm_source"?data.utm:sourceTab==="utm_medium"?data.utmMediums:sourceTab==="utm_campaign"?data.campaigns:data.sources
  const sourceKind=sourceTab==="source"?"source":sourceTab==="channel"?"channel":sourceTab==="ai"?"ai":"campaign"
  const utmLabel=sourceTab==="utm_medium"?"媒介":sourceTab==="utm_source"?"来源":sourceTab==="utm_campaign"?"活动":undefined
  const deviceRows=deviceTab==="os"?data.os:deviceTab==="device"?data.devices:deviceTab==="language"?data.languages.map(r=>({...r,label:languageName(r.name,locale)})):deviceTab==="screen"?data.screens:data.browsers
  const deviceKind=deviceTab==="os"?"os":deviceTab==="device"?"device":deviceTab==="language"?"language":deviceTab==="screen"?"screen":"browser"
  const locationRows=locationTab==="regions"?data.regions:locationTab==="cities"?data.cities:countries
  const onPickSource=
    sourceTab === "source" || sourceTab === "ai" ? (name: string) => go({source: name})
    : sourceTab === "channel" ? (name: string) => go({channel: name})
    : sourceTab === "utm_source" || sourceTab === "utm_medium" || sourceTab === "utm_campaign" ? (name: string) => go({[sourceTab]: name})
    : undefined
  const sourceReport: DetailsSpec = {
    title: t(sourceTab === "channel" ? "渠道" : sourceTab === "ai" ? "AI 来源" : utmLabel ? `UTM ${utmLabel}` : "来源"),
    rows: sources, kind: sourceKind, label: utmLabel,
    onPick: onPickSource,
  }
  const locationReport: DetailsSpec = {
    title: t(locationTab === "regions" ? "地区" : locationTab === "cities" ? "城市" : "国家/地区"),
    rows: locationRows, kind: locationTab === "regions" ? "region" : locationTab === "cities" ? "city" : "country",
    onPick: locationTab === "countries"
      ? name => go({country: name})
      : locationTab === "regions"
        ? (name, row) => go(row?.code ? {country: row.code, region: name} : {region: name})
        : (name, row) => go(row?.code ? {country: row.code, city: name} : {city: name}),
  }
  const deviceReport: DetailsSpec | undefined = deviceTab === "hours" ? undefined : {
    title: t(deviceTab === "os" ? "操作系统" : deviceTab === "device" ? "设备" : deviceTab === "language" ? "语言" : deviceTab === "screen" ? "屏幕" : "浏览器"),
    rows: deviceRows, kind: deviceKind,
    onPick: name => go({[deviceTab]: name}),
  }
  const chips=([
    search.source&&{key:"source",icon:<RowIcon kind="source" name={search.source}/>,label:t("来源 {0}",{0:reportValueLabel("source",search.source,locale)})},
    search.channel&&{key:"channel",icon:<RowIcon kind="channel" name={search.channel}/>,label:`${t("渠道")}: ${reportValueLabel("channel",search.channel,locale)}`},
    search.utm_source&&{key:"utm_source",icon:<UIIcon name="link" className="h-4 w-4 shrink-0"/>,label:`${t("UTM 来源")}: ${search.utm_source}`},
    search.utm_medium&&{key:"utm_medium",icon:<UIIcon name="link" className="h-4 w-4 shrink-0"/>,label:`${t("UTM 媒介")}: ${search.utm_medium}`},
    search.utm_campaign&&{key:"utm_campaign",icon:<UIIcon name="link" className="h-4 w-4 shrink-0"/>,label:`${t("UTM 活动")}: ${search.utm_campaign}`},
    search.page&&{key:"page",icon:null,label:t("页面 {0}",{0:search.page})},
    search.hostname&&{key:"hostname",icon:<UIIcon name="globe" className="h-4 w-4 shrink-0"/>,label:`${t("主机名")}: ${search.hostname}`},
    search.title&&{key:"title",icon:null,label:`${t("标题")}: ${search.title}`},
    search.country&&{key:"country",icon:<RowIcon kind="country" name={search.country}/>,label:`${t("国家/地区")}: ${countryName(search.country,locale)}`},
    search.region&&{key:"region",icon:search.country?<RowIcon kind="country" name={search.country}/>:null,label:`${t("地区")}: ${reportValueLabel("region",search.region,locale,undefined,search.country)}`},
    search.city&&{key:"city",icon:search.country?<RowIcon kind="country" name={search.country}/>:null,label:`${t("城市")}: ${reportValueLabel("city",search.city,locale,data.cities.find(c=>c.name===search.city&&(!search.country||c.code===search.country))?.label,search.country)}`},
    search.language&&{key:"language",icon:null,label:`${t("语言")}: ${languageName(search.language,locale)}`},
    search.browser&&{key:"browser",icon:<RowIcon kind="browser" name={search.browser}/>,label:t("浏览器 {0}",{0:reportValueLabel("browser",search.browser,locale)})},
    search.os&&{key:"os",icon:<RowIcon kind="os" name={search.os}/>,label:t("系统 {0}",{0:reportValueLabel("os",search.os,locale)})},
    search.device&&{key:"device",icon:<RowIcon kind="device" name={search.device}/>,label:t("设备 {0}",{0:reportValueLabel("device",search.device,locale)})},
    search.screen&&{key:"screen",icon:null,label:`${t("屏幕")}: ${search.screen}`},
  ].filter(Boolean))as Array<{key:keyof DashSearch;icon:ReactNode;label:string}>
  return <div ref={dashboard} data-summary-ready={loading ? undefined : "true"} data-summary-asof={summary.asOf} className="analytics-dashboard grid min-w-0 grid-cols-1 md:grid-cols-2" aria-busy={loading||undefined} data-loading={loading||undefined}>
    {loading?<DotsLoader className="dots-loader-floating" label={t("加载中…")}/>:null}
    <DashTopBar domain={domain} siteName={summary.site.name} timezone={summary.site.timezone} search={search} readonly={readonly} canManage={canManage} health={readonly ? null : health} onPeriod={go} chartType={chartType} onChartType={changeChartType} hiddenSeries={hiddenSeries} onToggleSeries={toggleSeries}
      onFilterOption={setFilterKey} filterStatus={filterKey ? panelStatus(filterParts[filterKey]) : null}
      filterOptions={{page:data.pages,hostname:data.hostnames,title:data.titles,source:data.sources.map(r=>({...r,label:reportValueLabel("source",r.name,locale)})),channel:data.channels,utm_source:data.utm,utm_medium:data.utmMediums,utm_campaign:data.campaigns,country:countries,region:data.regions,city:data.cities,language:data.languages.map(r=>({...r,label:languageName(r.name,locale)})),device:data.devices,screen:data.screens,browser:data.browsers,os:data.os}}
      filters={chips.length?<div className="dash-active-filters" role="group" aria-label={t("筛选")}>{chips.map(c=><button key={c.key} type="button" title={c.label} className="squircle active-filter-chip flex min-h-8 items-center gap-1.5 rounded-md px-2.5 py-1 text-sm" onClick={()=>go({[c.key]:""})}>{c.icon?<span className="report-value-icon">{c.icon}</span>:null}<span className="filter-chip-label">{c.label}</span><UIIcon name="close" className="ms-1.5 size-3"/></button>)}{/* With one filter its own × clears it; a square button clears them all once there are two or more. */}{chips.length>1?<button type="button" className="squircle dash-clear-filters" aria-label={t("清除筛选")} title={t("清除筛选")} onClick={()=>go({source:"",channel:"",utm_source:"",utm_medium:"",utm_campaign:"",page:"",hostname:"",title:"",country:"",region:"",city:"",language:"",browser:"",os:"",device:"",screen:""})}><UIIcon name="filter-clear"/></button>:null}</div>:null}
      onExport={loading ? undefined : exportReport} exporting={exporting}/>
    <VisitorGraph computedAt={summary.computedAt} timezone={summary.site.timezone} overview={data.overview} compare={data.compare} seriesBy={data.seriesBy} compareSeriesBy={compareSeriesBy} compareEnabled={compareOn} onToggleCompare={dataSearch.period==="all"?undefined:toggleCompare} chartType={chartType} hiddenSeries={hiddenSeries} onToggleSeries={toggleSeries} revenue={revenue} onCurrency={selectCurrency} revenueSeries={revenueSeries} showRevenue={showRevenue} onToggleRevenue={()=>{const next=!showRevenue;if(!next&&hiddenSeries.length>=3)return;setShowRevenue(next)}} interval={dataSearch.interval} realtime={dataSearch.period==="realtime"} annotations={annotations} onAddAnnotation={!pulse||readonly?undefined:async(date,note)=>{const res=await addSiteAnnotationFn(domain,date,note);setAnnotations(res.annotations||[])}} onDeleteAnnotation={!pulse||readonly?undefined:async id=>{const res=await deleteSiteAnnotationFn(domain,id);setAnnotations(res.annotations||[])}} onZoom={date=>{const day=date.slice(0,10);if(dataSearch.interval==="month"){const start=parseDate(day);go({period:"custom",from:isoDate(new Date(start.getFullYear(),start.getMonth(),1)),to:isoDate(new Date(start.getFullYear(),start.getMonth()+1,0))})}else go({period:"custom",from:day,to:day})}}/>
    <div data-report-group="map" className="col-span-full min-w-0">
      {panels.entries.get("map")?.ready ? <MapCard outline={data.mapOutline} mapboxToken={data.mapboxToken} googleMapsKey={data.googleMapsKey} rows={countries} regions={data.regions} focus={search.country||""} onBack={()=>go({country:""})} live={live?.liveGeo} livePoints={live?.livePoints} liveRegions={live?.liveRegions} liveCount={live?.online ?? data.overview.live} onViewVisitors={!product||readonly?undefined:()=>setVisitorsOpen(true)} onCountryClick={code=>{setLocationTab("regions");go({country:code})}}/> : panels.entries.get("map")?.error ? <Surface className="analytics-panel col-span-full">{panelStatus("map")}</Surface> : <MapSkeleton/>}
    </div>
    {product&&visitorsOpen&&!readonly?<Suspense fallback={null}><RecentVisitors domain={domain} onClose={()=>setVisitorsOpen(false)}/></Suspense>:null}
    <div data-report-group="source" className="grid min-w-0">
      <ReportCard
        placeholder={panelStatus(sourceParts[sourceTab])}
        className="source-report"
        tabs={[{id:"channel",label:"渠道"},{id:"source",label:"来源"},{id:"ai",label:"AI"},{id:"campaigns",label:"活动",dropdown:[{id:"utm_medium",label:"UTM 媒介"},{id:"utm_source",label:"UTM 来源"},{id:"utm_campaign",label:"UTM 活动"}]}]}
        active={sourceTab}
        onChange={setSourceTab}
        details={sourceReport}
        extra={sourceTab === "channel" ? (
          <button
            type="button"
            className="squircle ui-icon-button relative rounded text-gray-500 transition-colors duration-150 hover:text-gray-700"
            title={t(channelView === "donut" ? "切换为列表视图" : "切换为环形图")}
            aria-label={t(channelView === "donut" ? "切换为列表视图" : "切换为环形图")}
            onClick={toggleChannelView}
          >
            {channelView === "donut" ? (
              <UIIcon name="list" className="size-4" />
            ) : (
              <svg className="size-4" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <circle cx="8" cy="8" r="5.25" stroke="currentColor" strokeWidth="2.5" opacity=".35" />
                <path d="M8 2.75A5.25 5.25 0 0 1 13.25 8" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" />
              </svg>
            )}
          </button>
        ) : undefined}
      >
        {sourceTab === "channel" && channelView === "donut" ? (
          <ChannelPieChart rows={data.channels} onPick={name => go({ channel: name })} />
        ) : (
          <List {...sourceReport}/>
        )}
      </ReportCard>
    </div>
    <div data-report-group="page" className="grid min-w-0"><PageReport autoEvents={plugins.includes("events")} placeholder={panelStatus(pageSelection)} data={data} domain={domain} overviewVisitors={data.overview.visitors} active={pageTab} onChange={setPageTab} mode={pageMode} onMode={setPageMode} eventMode={eventMode} onEventMode={setEventMode} onPick={name=>go({page:name})} onPickHostname={name=>go({hostname:name})} onPickTitle={name=>go({title:name})}/></div>
    <div data-report-group="location" className="grid min-w-0">
      <ReportCard placeholder={panelStatus(locationParts[locationTab])} className="location-report" tabs={[{id:"countries",label:"国家/地区"},{id:"regions",label:"地区"},{id:"cities",label:"城市"}]} active={locationTab} onChange={setLocationTab} details={locationReport}>
        <List {...locationReport}/>
      </ReportCard>
    </div>
    <div data-report-group="device" className="grid min-w-0">
      <ReportCard placeholder={panelStatus(deviceParts[deviceTab])} className="device-report traffic-paired-report" tabs={[{id:"browser",label:"浏览器"},{id:"os",label:"操作系统"},{id:"device",label:"设备"},{id:"language",label:"语言"},{id:"screen",label:"屏幕"},{id:"hours",label:"时段"}]} active={deviceTab} onChange={setDeviceTab} details={deviceReport}>
        {!deviceReport ? <TrafficHeatmap cells={data.heatmap} days={data.heatmapDays}/> : (
          <div key={deviceTab} className="device-report-scroll" role="region" aria-label={deviceReport.title} tabIndex={0}>
            <List maxItems={0} {...deviceReport}/>
          </div>
        )}
      </ReportCard>
    </div>
    <Suspense fallback={null}>
    {product && <GoalsCard base={base} domain={domain} search={dataSearch} asOf={summary.asOf} readonly={readonly} onPickPage={page=>go({page})}/>}
    {pulse && <SitePulseCard
      base={base}
      asOf={summary.asOf}
      readonly={readonly}
      annotations={annotations}
      onAddAnnotation={!pulse||readonly?undefined:async(date,note)=>{const res=await addSiteAnnotationFn(domain,date,note);setAnnotations(res.annotations||[])}}
      onDeleteAnnotation={!pulse||readonly?undefined:async id=>{const res=await deleteSiteAnnotationFn(domain,id);setAnnotations(res.annotations||[])}}
      onAskAI={!ai||readonly?undefined:openAskAI}
    />}
    {hasHub && <IntelligenceHub plugins={plugins} key={plugins.join(",")+readonly} base={base} domain={domain} search={dataSearch} asOf={summary.asOf} readonly={readonly} initialRevenue={revenue} onCurrency={selectCurrency} onPickPage={page=>go({page})}/>}
    </Suspense>
    {!readonly && health?.enabled ? <SiteUptimeStrip report={health}/> : null}
    {ai && !readonly ? (
      <button
        type="button"
        className="squircle ask-ai-fab"
        aria-label={t("问 AI")}
        onClick={()=>openAskAI()}
      >
        <UIIcon name="sparkles" className="size-4"/>
        <span>{t("问 AI")}</span>
      </button>
    ) : null}
    {ai && !readonly && askOpen ? (
      <Suspense fallback={null}><AskPlostDialog
        domain={domain}
        search={dataSearch}
        initialPrompt={askPrompt}
        onClose={()=>{setAskOpen(false);setAskPrompt("")}}
      /></Suspense>
    ) : null}
  </div>
}
