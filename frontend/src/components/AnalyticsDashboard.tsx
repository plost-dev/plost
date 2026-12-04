import { SiteUptimeStrip } from "./SiteHealthPanel"
import {downloadDashboardZip} from "~/lib/export"
import {useEffect,useRef,useState} from "react"
import {MapSkeleton} from "./DashboardSkeleton"
import {UIIcon} from "./UIIcon"
import {DotsLoader} from "./DotsLoader"
import {DashTopBar} from "./DashTopBar"
import {VisitorGraph} from "./VisitorGraph"
import {MapCard} from "./WorldMap"
import {TrafficHeatmap} from "./TrafficHeatmap"
import {RecentVisitors} from "./RecentVisitors"
import {List,ReportCard,type DetailsSpec} from "./ui"
import {PageReport} from "./PageReport"
import {RowIcon} from "./icons"
import {useT} from "~/lib/i18n"
import {countryName} from "~/lib/countries"
import {languageName} from "~/lib/languages"
import {reportValueLabel} from "~/lib/report-values"
import {isoDate,parseDate,parseDashSearch,type DashSearch} from "~/lib/range"
import {readChartType,saveChartType,type ChartType} from "~/lib/chart-type-preference"
import {readHiddenSeries,saveHiddenSeries} from "~/lib/chart-series-preference"
import type {TrafficMetric} from "./TrendChart"
import {dashboardSummary,dashboardQuery,fullDashboard,siteCheckFn} from "~/lib/actions"
import {useMapLive,useReportParts,useVisibleReportGroups,sourceParts,deviceParts,locationParts,filterParts,pagePart,type ReportPart} from "~/lib/report-parts"
import {showToast} from "~/lib/toast"
import type {SiteCheckReport} from "~/lib/site-checks"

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
  const [visitorsOpen,setVisitorsOpen]=useState(false)
  const [chartType,setChartType]=useState<ChartType>(readChartType)
  const changeChartType=(next:ChartType)=>{setChartType(next);saveChartType(next)}
  const [hiddenSeries,setHiddenSeries]=useState<ReadonlyArray<TrafficMetric>>(readHiddenSeries)
  const toggleSeries=(key:TrafficMetric)=>{
    const next=hiddenSeries.includes(key)?hiddenSeries.filter(k=>k!==key):[...hiddenSeries,key]
    if(next.length>=3)return
    setHiddenSeries(next);saveHiddenSeries(next)
  }
  const {dashboard,visible}=useVisibleReportGroups()
  const [filterKey,setFilterKey]=useState<keyof DashSearch|null>(null)
  const pageSelection=pagePart(pageTab,pageMode,eventMode)
  const query=dashboardQuery(dataSearch)
  const panels=useReportParts(base,query,readonly,summary.asOf,[
    visible.has("map") ? "map" : undefined,
    visible.has("source") ? sourceParts[sourceTab] : undefined,
    visible.has("page") ? pageSelection : undefined,
    visible.has("location") ? locationParts[locationTab] : undefined,
    visible.has("device") ? deviceParts[deviceTab] : undefined,
    filterKey ? filterParts[filterKey] : undefined,
  ],loading)
  const live=useMapLive(base,query,readonly,visible.has("map")&&!loading)
  const [health,setHealth]=useState<SiteCheckReport|null>(null)
  const healthMinute=Math.floor(summary.asOf/60)
  useEffect(()=>{
    if(readonly){setHealth(null);return}
    let active=true
    void siteCheckFn({data:{domain}}).then(({report})=>{if(active)setHealth(report)},()=>{if(active)setHealth(null)})
    return ()=>{active=false}
  },[domain,readonly,healthMinute])
  const data={...summary,...panels.data}
  function panelStatus(part:ReportPart|undefined){
    if(!part)return null
    const entry=panels.entries.get(part)
    if(entry?.at===summary.asOf && entry.error)return <div role="status" className="flex flex-wrap items-center gap-2 p-3 text-sm">
      <span>{t(entry.error)}</span><button type="button" className="squircle btn btn-secondary" onClick={()=>panels.retry(part)}>{t("重试")}</button>
    </div>
    return entry?.at===summary.asOf && entry.ready ? null : <DotsLoader label={t("加载中…")}/>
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
      const report=await fullDashboard(base,dataSearch,controller.signal)
      if(!controller.signal.aborted)downloadDashboardZip({...report,domain,from:dataSearch.from,to:dataSearch.to})
    }catch(error){
      if(!controller.signal.aborted)showToast(error instanceof Error ? error.message : "加载失败，请重试","error")
    }finally{
      if(exportRequest.current===controller){exportRequest.current=null;setExporting(false)}
    }
  }
  const go=(next:Partial<DashSearch>)=>onSearch(parseDashSearch({...search,...next}))
  const countries=data.countries.map(r=>({...r,label:countryName(r.name,locale)}))
  const sources=sourceTab==="channel"?data.channels:sourceTab==="ai"?data.aiSources:sourceTab==="utm_source"?data.utm:sourceTab==="utm_medium"?data.utmMediums:sourceTab==="utm_campaign"?data.campaigns:data.sources
  const sourceKind=sourceTab==="source"?"source":sourceTab==="channel"?"channel":sourceTab==="ai"?"ai":"campaign"
  const utmLabel=sourceTab==="utm_medium"?"媒介":sourceTab==="utm_source"?"来源":sourceTab==="utm_campaign"?"活动":undefined
  const deviceRows=deviceTab==="os"?data.os:deviceTab==="device"?data.devices:deviceTab==="language"?data.languages.map(r=>({...r,label:languageName(r.name,locale)})):deviceTab==="screen"?data.screens:data.browsers
  const deviceKind=deviceTab==="os"?"os":deviceTab==="device"?"device":deviceTab==="language"?"language":deviceTab==="screen"?"screen":"browser"
  const locationRows=locationTab==="regions"?data.regions:locationTab==="cities"?data.cities:countries
  const sourceReport: DetailsSpec = {
    title: t(sourceTab === "channel" ? "渠道" : sourceTab === "ai" ? "AI 来源" : utmLabel ? `UTM ${utmLabel}` : "来源"),
    rows: sources, kind: sourceKind, label: utmLabel,
    onPick: sourceTab === "source" ? name => go({source: name}) : undefined,
  }
  const locationReport: DetailsSpec = {
    title: t(locationTab === "regions" ? "地区" : locationTab === "cities" ? "城市" : "国家/地区"),
    rows: locationRows, kind: locationTab === "regions" ? "region" : locationTab === "cities" ? "city" : "country",
    onPick: locationTab === "countries" ? name => go({country: name}) : undefined,
  }
  const deviceReport: DetailsSpec | undefined = deviceTab === "hours" ? undefined : {
    title: t(deviceTab === "os" ? "操作系统" : deviceTab === "device" ? "设备" : deviceTab === "language" ? "语言" : deviceTab === "screen" ? "屏幕" : "浏览器"),
    rows: deviceRows, kind: deviceKind,
    onPick: deviceTab === "os" || deviceTab === "device" || deviceTab === "browser" ? name => go({[deviceTab]: name}) : undefined,
  }
  const chips=([
    search.source&&{key:"source",label:t("来源 {0}",{0:reportValueLabel("source",search.source,locale)})},
    search.page&&{key:"page",label:t("页面 {0}",{0:search.page})},
    search.country&&{key:"country",label:t("地区 {0}",{0:countryName(search.country,locale)})},
    search.browser&&{key:"browser",label:t("浏览器 {0}",{0:reportValueLabel("browser",search.browser,locale)})},
    search.os&&{key:"os",label:t("系统 {0}",{0:reportValueLabel("os",search.os,locale)})},
    search.device&&{key:"device",label:t("设备 {0}",{0:search.device})},
  ].filter(Boolean))as Array<{key:"source"|"page"|"country"|"browser"|"os"|"device";label:string}>
  return <div ref={dashboard} data-summary-ready={loading ? undefined : "true"} data-summary-asof={summary.asOf} className="analytics-dashboard grid min-w-0 grid-cols-1 md:grid-cols-2" aria-busy={loading||undefined} data-loading={loading||undefined}>
    {loading?<DotsLoader className="dots-loader-floating" label={t("加载中…")}/>:null}
    <DashTopBar domain={domain} search={search} readonly={readonly} canManage={canManage} health={readonly ? null : health} onPeriod={go} chartType={chartType} onChartType={changeChartType} hiddenSeries={hiddenSeries} onToggleSeries={toggleSeries}
      onFilterOption={setFilterKey} filterStatus={filterKey ? panelStatus(filterParts[filterKey]) : null}
      filterOptions={{page:data.pages,source:data.sources.map(r=>({...r,label:reportValueLabel("source",r.name,locale)})),country:countries,device:data.devices,browser:data.browsers,os:data.os}}
      filters={chips.length?<div className="dash-active-filters" role="group" aria-label={t("筛选")}>{chips.map(c=><button key={c.key} type="button" title={c.label} className="squircle active-filter-chip flex min-h-8 items-center gap-1.5 rounded-md px-2.5 py-1 text-sm" onClick={()=>go({[c.key]:""})}>{c.key!=="page"?<span className="report-value-icon"><RowIcon kind={c.key} name={String(search[c.key]||"")}/></span>:null}<span className="filter-chip-label">{c.label}</span><UIIcon name="close" className="ms-1.5 size-3"/></button>)}{/* With one filter its own × clears it; a square button clears them all once there are two or more. */}{chips.length>1?<button type="button" className="squircle dash-clear-filters" aria-label={t("清除筛选")} title={t("清除筛选")} onClick={()=>go({source:"",page:"",country:"",browser:"",os:"",device:""})}><UIIcon name="filter-clear"/></button>:null}</div>:null}
      onExport={loading ? undefined : exportReport} exporting={exporting}/>
    <VisitorGraph computedAt={summary.computedAt} timezone={summary.site.timezone} overview={data.overview} compare={data.compare} seriesBy={data.seriesBy} chartType={chartType} hiddenSeries={hiddenSeries} onToggleSeries={toggleSeries} interval={dataSearch.interval} realtime={dataSearch.period==="realtime"} onZoom={date=>{const day=date.slice(0,10);if(dataSearch.interval==="month"){const start=parseDate(day);go({period:"custom",from:isoDate(new Date(start.getFullYear(),start.getMonth(),1)),to:isoDate(new Date(start.getFullYear(),start.getMonth()+1,0))})}else go({period:"custom",from:day,to:day})}}/>
    <div data-report-group="map" className="col-span-full min-w-0">
      {panels.entries.get("map")?.error ? panelStatus("map") : panels.entries.get("map")?.ready ? <MapCard outline={data.mapOutline} mapboxToken={data.mapboxToken} googleMapsKey={data.googleMapsKey} rows={countries} regions={data.regions} focus={search.country||""} onBack={()=>go({country:""})} live={live?.liveGeo} livePoints={live?.livePoints} liveRegions={live?.liveRegions} liveCount={live?.online ?? data.overview.live} onViewVisitors={readonly?undefined:()=>setVisitorsOpen(true)} onCountryClick={code=>{setLocationTab("regions");go({country:code})}}/> : <MapSkeleton/>}
    </div>
    {visitorsOpen&&!readonly?<RecentVisitors domain={domain} onClose={()=>setVisitorsOpen(false)}/>:null}
    <div data-report-group="source" className="grid min-w-0">
      <ReportCard placeholder={panelStatus(sourceParts[sourceTab])} className="source-report" tabs={[{id:"channel",label:"渠道"},{id:"source",label:"来源"},{id:"ai",label:"AI"},{id:"campaigns",label:"活动",dropdown:[{id:"utm_medium",label:"UTM 媒介"},{id:"utm_source",label:"UTM 来源"},{id:"utm_campaign",label:"UTM 活动"}]}]} active={sourceTab} onChange={setSourceTab} details={sourceReport}>
        <List {...sourceReport}/>
      </ReportCard>
    </div>
    <div data-report-group="page" className="grid min-w-0"><PageReport placeholder={panelStatus(pageSelection)} data={data} domain={domain} active={pageTab} onChange={setPageTab} mode={pageMode} onMode={setPageMode} eventMode={eventMode} onEventMode={setEventMode} onPick={name=>go({page:name})}/></div>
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
    {!readonly && health?.enabled ? <SiteUptimeStrip report={health}/> : null}
  </div>
}
