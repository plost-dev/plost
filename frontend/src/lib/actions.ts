import type { OverviewPlace } from "~/components/OverviewGlobe"
import type {Locale} from "./i18n"
import {rpc} from "./rpc"
import type {LivePoint} from "./live-arrivals"
import type {Overview,Point,SeriesBy,Row,RecentVisitor,RecentEvent} from "./ch"
import type {DashSearch} from "./range"
import type {SiteCheckReport} from "./site-checks"

export type User={id:number;email:string;name:string;theme:"system"|"dark"|"light";locale:Locale;avatar:string;loginEffect?:string;totp:boolean;totp_enabled:boolean;isAdmin:boolean;gravatarUrl?:string}
export type Site={id:number;domain:string;name:string;timezone:string;public:boolean;createdAt:number}
type Input<T>={data:T}
type GoOverview={visitors:number;visits:number;pageviews:number;online:number;bounceRate:number;duration:number}
type GoPoint={at:number;visitors:number;pageviews:number;visits:number;bounceRate:number;duration:number}
export type GoReport={site:Site;range:{from:string;to:string;period:string};overview:GoOverview;previous:GoOverview;series:GoPoint[];sources:Row[];pages:Row[];countries:Row[];regions?:Array<{country:string;name:string;value:number}>;cities?:Array<{country:string;name:string;label?:string;value:number}>;browsers:Row[];os:Row[];devices:Row[];live?:Row[];liveRegions?:Array<{country:string;name:string;value:number}>;livePoints?:LivePoint[];languages:Row[];screens:Row[];events:Row[];readonly:boolean;details?:Record<string,any>}
const sitePath=(domain:string)=>"/api/sites/"+encodeURIComponent(domain)
const asUser=(u:User|null)=>u?{...u,isAdmin:true,totp_enabled:u.totp}:null
// The root and the page loaders both ask who is signed in as a page opens; while one answer is on its way, they share it.
let meAsking:Promise<User|null>|null=null
export function meFn(){
  meAsking??=rpc<{user:User|null}>("/api/auth").then(result=>asUser(result.user)).finally(()=>{meAsking=null})
  return meAsking
}
export async function instanceSetupFn(){const result=await rpc<{needsSetup:boolean;passkey?:boolean;loginEffect?:string}>("/api/auth");return {needsSetup:result.needsSetup,passkey:!!result.passkey,loginEffect:result.loginEffect||""}}
export async function loginFn({data}:Input<{email:string;password:string}>){const r=await rpc<{requiresTOTP:boolean}>("/api/login","POST",data);return r.requiresTOTP?{needs2fa:true,email:data.email}:{needs2fa:false}}
export const setupAdminFn=({data}:Input<{email:string;password:string;name:string;locale?:string}>)=>rpc("/api/setup","POST",data)
export const logoutFn=()=>rpc("/api/logout","POST")
export async function updateProfileFn({data}:Input<Omit<Partial<User>,"avatar"|"theme">&{avatar?:string|null;theme?:string;currentPassword?:string;oldPassword?:string;password?:string}>){
  const u=await meFn();if(!u)throw Error("请先登录")
  const result=await rpc("/api/account","PUT",{name:data.name??u.name,email:data.email??u.email,locale:data.locale??u.locale,theme:data.theme??u.theme,...("avatar"in data?{avatar:data.avatar}:{}),...(data.loginEffect?{loginEffect:data.loginEffect}:{}),currentPassword:data.currentPassword||data.oldPassword||"",password:data.password||""})
  try{if(data.theme)localStorage.setItem("plost:theme",data.theme);if(data.locale)localStorage.setItem("plost:locale",data.locale)}catch{}
  return result
}
export async function accountSettingsFn(){const user=await meFn();if(!user)throw Error("请先登录");return {user,passkeys:[]}}
export async function siteDomainsFn(){return (await rpc<Array<{site:Site;iconVersion?:number}>>("/api/sites?fields=identity")).map(r=>({...r.site,iconVersion:r.iconVersion||0}))}
export async function sitesFn(){
  const items=await rpc<Array<{site:Site;overview:GoOverview;series:GoPoint[];previous:GoOverview;iconVersion?:number}>>("/api/sites?period=24h&ui=1")
  return items.map(({site:s,overview:o,series,previous,iconVersion})=>({...s,iconVersion:iconVersion||0,visitors:o.visitors,visits:o.visits,pageviews:o.pageviews,live:o.online,change:previous.visitors?Math.round((o.visitors-previous.visitors)/previous.visitors*100):0,sparkline:series.map(p=>p.visitors)}))
}
export async function trafficPulseFn(){const items=await rpc<Array<{site:Site;overview:GoOverview}>>("/api/sites");return {sites:{count:items.length,visitors:items.reduce((n,s)=>n+s.overview.visitors,0),visits:items.reduce((n,s)=>n+s.overview.visits,0),pageviews:items.reduce((n,s)=>n+s.overview.pageviews,0)}}}
export const overviewLiveFn=()=>rpc<OverviewPlace[]>("/api/overview/live")
export type OverviewCharts={totals:GoOverview;previous:GoOverview}
export const overviewChartsFn=()=>rpc<OverviewCharts>("/api/overview/charts")
export const prepareSiteDraftFn=({data}:Input<{domain:string;timezone:string;name?:string;replace?:string;check?:boolean}>)=>rpc<{draft:string;domain:string;name:string;timezone:string}>("/api/site-drafts","POST",data)
export const siteDraftReadyFn=(draft:string)=>rpc<{ready:boolean}>("/api/site-drafts/"+encodeURIComponent(draft))
export const commitSiteDraftFn=(draft:string)=>rpc<{domain:string}>("/api/site-drafts/"+encodeURIComponent(draft)+"/commit","POST")
export const cancelSiteDraftFn=(draft:string)=>fetch("/api/site-drafts/"+encodeURIComponent(draft),{method:"DELETE",credentials:"same-origin",keepalive:true,headers:{"X-Plost-Request":"1"}})
export type Share={id:number;name:string;slug:string;createdAt:number;enabled:boolean}
const siteSettingsOnly=({data}:Input<{domain:string}>)=>rpc<{site:Site;shares:Share[];iconVersion?:number}>(sitePath(data.domain)+"/settings")
export const siteCheckFn=({data}:Input<{domain:string}>)=>rpc<{report:SiteCheckReport;canManage:boolean}>(sitePath(data.domain)+"/checks")
export const saveSiteCheckFn=({data}:Input<{domain:string;enabled:boolean;path:string;content?:string}>)=>rpc<{ok:boolean}>(sitePath(data.domain)+"/checks","PUT",{enabled:data.enabled,path:data.path,content:data.content})
export async function siteSettingsFn({data}:Input<{domain:string}>){
  const [settings,health]=await Promise.all([siteSettingsOnly({data}),siteCheckFn({data}).then(r=>r.report,()=>null)])
  return {...settings,health}
}
export async function saveSettingsFn({data}:Input<{domain:string;name?:string;timezone?:string;public?:boolean;newDomain?:string}>){const {site}=await siteSettingsOnly({data});return rpc<{domain:string}>(sitePath(data.domain)+"/settings","PUT",{name:data.name??site.name,domain:data.newDomain??site.domain,timezone:data.timezone??site.timezone,public:data.public??site.public})}
export const removeSiteFn=({data}:Input<{domain:string}>)=>rpc(sitePath(data.domain),"DELETE",{confirmation:data.domain})
export const setShareFn=({data}:Input<{domain:string;enabled:boolean}>)=>rpc<{ok:boolean}>(sitePath(data.domain)+"/share","PUT",{enabled:data.enabled})

function overview(o:GoOverview):Overview{return {visitors:o.visitors,session_visitors:o.visitors,visits:o.visits,pageviews:o.pageviews,views_per_visit:o.visits?o.pageviews/o.visits:0,bounce_rate:o.bounceRate,visit_duration:o.duration,live:o.online}}
function adaptPoints(series:GoPoint[],timezone:string):SeriesBy{
  const formatter=new Intl.DateTimeFormat("sv-SE",{timeZone:timezone,year:"numeric",month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",second:"2-digit",hourCycle:"h23"})
  const dates=series.map(p=>formatter.format(p.at*1000))
  const point=(key:keyof GoPoint)=>series.map((p,i)=>({date:dates[i],value:Number(p[key])}))
  const visitors=point("visitors")
  return {visitors,session_visitors:visitors,pageviews:point("pageviews"),visits:point("visits"),views_per_visit:series.map((p,i)=>({date:dates[i],value:p.visits?p.pageviews/p.visits:0})),bounce_rate:point("bounceRate"),visit_duration:point("duration")}
}
export type GoSummary = Pick<GoReport,"site"|"range"|"overview"|"previous"|"series"|"readonly"> & {plugins?:string[];computedAt:string;asOf:number;snapshot?:string;previousSeries?:GoPoint[]}
export type GoParts = Partial<Omit<GoReport,keyof GoSummary>>
function adaptCore(r:Pick<GoSummary,"site"|"range"|"overview"|"previous"|"series"|"readonly"> & {previousSeries?:GoPoint[]}){
  const seriesBy=adaptPoints(r.series,r.site.timezone)
  return {site:r.site,overview:overview(r.overview),compare:r.range.period==="all"?{}:overview(r.previous),series:seriesBy.visitors,seriesBy,previousSeriesBy:r.previousSeries?.length?adaptPoints(r.previousSeries,r.site.timezone):undefined,access:{member:!r.readonly,canManage:!r.readonly}}
}
export function adaptParts(r:GoParts){
  const detail=r.details||{}
  const total=(rows:Row[])=>rows.reduce((sum,row)=>sum+row.value,0)
  return {sources:r.sources||[],pages:(detail.pageVisitors||r.pages||[])as Row[],countries:(r.countries||[]).filter(r=>r.name),regions:(r.regions||[]).map(x=>({name:x.name,value:x.value,code:x.country})) as Row[],cities:(r.cities||[]).map(x=>({name:x.name,label:x.label||undefined,value:x.value,code:x.country})) as Row[],browsers:r.browsers||[],os:r.os||[],devices:r.devices||[],languages:r.languages||[],screens:r.screens||[],channels:(detail.channels||[]) as Row[],aiSources:(detail.aiSources||[]) as Row[],entryPages:(detail.entryPages||[]) as Row[],exitPages:(detail.exitPages||[]) as Row[],hostnames:(detail.hostnames||[]) as Row[],titles:(detail.titles||[]) as Row[],notFoundPages:(detail.notFoundPages||[]) as Row[],utm:(detail.utm||[]) as Row[],utmMediums:(detail.utmMediums||[]) as Row[],campaigns:(detail.campaigns||[]) as Row[],heatmap:(detail.heatmap||[]) as Array<{date:string;dow:number;hour:number;value:number}>,heatmapDays:(detail.heatmapDays||[]) as Array<{date:string;dow:number}>,mapboxToken:detail.mapboxToken||"",googleMapsKey:String(detail.googleMapsKey||""),mapOutline:(detail.mapOutline==="countries"?"countries":"regions") as "regions"|"countries",eventSummary:{events:(detail.eventCounts||[]) as Row[],total:total(detail.eventCounts||[]),downloads:(detail.downloads||[]) as Row[],downloadsTotal:total(detail.downloads||[]),outbound:(detail.outbound||[]) as Row[],outboundTotal:total(detail.outbound||[]),buttons:(detail.buttons||[]) as Row[],buttonsTotal:total(detail.buttons||[]),forms:(detail.forms||[]) as Row[],formsTotal:total(detail.forms||[]),properties:(detail.properties||[]) as Row[]}}
}
export function dashboardQuery(data:Partial<DashSearch>){
  const q=new URLSearchParams({period:data.period||"24h"})
  if(data.period==="custom" && data.from && data.to){q.set("from",data.from);q.set("to",data.to)}
  for(const key of ["interval","source","channel","utm_source","utm_medium","utm_campaign","page","country","region","city","language","screen","hostname","title","browser","os","device"] as const){
    if(data[key])q.set(key,String(data[key]))
  }
  return q.toString()
}
export const reportBase=(value:string,shared=false)=>shared?"/api/share/"+encodeURIComponent(value):sitePath(value)
export async function dashboardSummary(base:string,search:Partial<DashSearch>,compare=false){
  const q=dashboardQuery(search)+(compare&&search.period!=="all"?"&compare=1":"")
  const raw=await rpc<GoSummary>(base+"/summary?"+q)
  return {...adaptCore(raw),plugins:raw.plugins||[],asOf:raw.asOf,snapshot:raw.snapshot,computedAt:raw.computedAt}
}
export async function compareSeriesFn(base:string,search:Partial<DashSearch>,signal?:AbortSignal){
  if(search.period==="all")return undefined
  const raw=await rpc<GoSummary>(base+"/summary?"+dashboardQuery(search)+"&compare=1","GET",undefined,signal)
  return raw.previousSeries?.length?adaptPoints(raw.previousSeries,raw.site.timezone):undefined
}
export const rawEventsCsvUrl=(domain:string,search:Partial<DashSearch>)=>sitePath(domain)+"/events.csv?"+dashboardQuery(search)
export async function fullDashboard(base:string,search:Partial<DashSearch>,signal?:AbortSignal){
  const shared=base.startsWith("/api/share/")
  const raw=await rpc<GoReport>(base+(shared?"":"/report")+"?"+dashboardQuery(search)+"&ui=1","GET",undefined,signal)
  return {...adaptCore(raw),...adaptParts(raw)}
}
export const recentVisitorsFn=({data}:Input<{domain:string;window?:"30m"|"24h"|"7d"|"30d"}>)=>rpc<{rows:RecentVisitor[];total:number;online:number;returningCount:number;newCount:number;returnRate:number;avgScroll:number;timezone:string;fetchedAt:string}>(sitePath(data.domain)+"/visitors"+(data.window?"?window="+encodeURIComponent(data.window):""))
type RawActivityRow={id?:number;at:number;name:string;page:string;source:string;country:string;region?:string;city?:string;cityLabel?:string;browser:string;os:string;device:string;screen?:string;utmSource?:string;utmMedium?:string;utmCampaign?:string;channel?:string}
const mapActivityRow=(r:RawActivityRow):RecentEvent=>({id:r.id,name:r.name,pathname:r.page,source:r.source,country:r.country,region:r.region,city:r.city,cityLabel:r.cityLabel,browser:r.browser,os:r.os,device:r.device,screen:r.screen,utmSource:r.utmSource,utmMedium:r.utmMedium,utmCampaign:r.utmCampaign,channel:r.channel,time:new Date(r.at*1000).toISOString()})
export async function activityPageFn({data}:Input<{domain:string;window?:string;before?:string;kind?:string;q?:string}>){
  const period=data.window==="30m"?"realtime":data.window==="7d"?"7d":"24h"
  const params=new URLSearchParams({period,paged:"1",limit:"200"})
  if(data.before)params.set("before",data.before)
  if(data.kind&&data.kind!=="all")params.set("kind",data.kind)
  if(data.q?.trim())params.set("q",data.q.trim())
  const res=await rpc<{rows:RawActivityRow[];hasMore:boolean;nextBefore:string}>(sitePath(data.domain)+"/activity?"+params.toString())
  return {rows:res.rows.map(mapActivityRow),hasMore:res.hasMore,nextBefore:res.nextBefore||"",fetchedAt:new Date().toISOString()}
}
export async function activityFn({data}:Input<{domain:string;window?:string;kind?:string;q?:string}>){
  const [page,{site,iconVersion}]=await Promise.all([activityPageFn({data}),siteSettingsOnly({data})])
  return {rows:page.rows,timezone:site.timezone,siteName:site.name,iconVersion:iconVersion||0,hasMore:page.hasMore,nextBefore:page.nextBefore,fetchedAt:page.fetchedAt}
}
/** Uploads a site's own icon (PNG, JPG, GIF, WebP or ICO, up to 256 KB) and returns its new version. */
export async function uploadSiteIconFn(domain:string,file:File){
  const response=await fetch(sitePath(domain)+"/icon",{method:"PUT",credentials:"same-origin",headers:{"X-Plost-Request":"1","Content-Type":file.type||"application/octet-stream"},body:file})
  const result=await response.json().catch(()=>({}))
  if(!response.ok)throw new Error(typeof result.error==="string"?result.error:"上传失败")
  return result as {iconVersion:number}
}
export const removeSiteIconFn=(domain:string)=>rpc<{iconVersion:number}>(sitePath(domain)+"/icon","DELETE")
export const refreshSiteIconFn=(domain:string)=>rpc<{cached:boolean;verifiedAt:string}>(sitePath(domain)+"/icon/refresh","POST")
export type SiteTrafficRules={excludeIPs:string[];excludePaths:string[];excludeReferrers:string[];allowedHosts:string[]}
export const siteTrafficRulesFn=(domain:string)=>rpc<{rules:SiteTrafficRules;currentIP:string}>(sitePath(domain)+"/traffic-rules")
export const saveSiteTrafficRulesFn=(domain:string,rules:SiteTrafficRules)=>rpc<{ok:boolean;rules:SiteTrafficRules}>(sitePath(domain)+"/traffic-rules","PUT",rules)
export const clearSiteEventsFn=({data}:Input<{domain:string}>)=>rpc<{ok:boolean;deleted:number}>(sitePath(data.domain)+"/clear","POST",{confirmation:data.domain})
export const retentionFn=()=>rpc<{days:number}>("/api/retention")
export const saveRetentionFn=(days:number)=>rpc<{days:number}>("/api/retention","PUT",{days})
export type SiteAnnotation={id:string;date:string;note:string}
export const siteAnnotationsFn=(base:string)=>rpc<{annotations:SiteAnnotation[]}>(base+"/annotations")
export const addSiteAnnotationFn=(domain:string,date:string,note:string)=>rpc<{annotation:SiteAnnotation;annotations:SiteAnnotation[]}>(sitePath(domain)+"/annotations","POST",{date,note})
export const deleteSiteAnnotationFn=(domain:string,id:string)=>rpc<{annotations:SiteAnnotation[]}>(sitePath(domain)+"/annotations/"+encodeURIComponent(id),"DELETE")
export type SystemStatus={
  version:string
  engine:string
  goVersion:string
  uptimeSeconds:number
  memoryAllocBytes:number
  memorySysBytes:number
  goroutines:number
  dbSizeBytes:number
  diskFreeBytes:number
  diskTotalBytes:number
  siteCount:number
  eventCount:number
  queueLength:number
  queueCapacity:number
  ingest:{botBlocked:number;excluded:number;rateLimited:number;dropped:number;pageviewSend?:number;pageviewImage?:number;pageviewBeacon?:number;pageviewOther?:number;pageviewDuplicates?:number;pageviewFailed?:number;pageviewWaitEnded?:number}
  storage?:{totalBytes:number;walBytes:number;freelistBytes:number}
  geoip:{managed?:boolean;source:string;edition:string;loaded:boolean;updating:boolean}
  retentionDays:number
  retention?:{deleted:number;failures:number;lastSuccessfulRun:number}
}
export const systemStatusFn=()=>rpc<SystemStatus>("/api/system/status")
export const importCsvFn=(domain:string,csv:string)=>rpc<{ok:boolean;imported:number;alreadyImported:number;skipped:number;total:number}>("/api/import/csv","POST",{domain,csv})
export async function importCsvFileFn(domain:string,file:File){
  const form=new FormData()
  form.set("domain",domain)
  form.set("file",file)
  const response=await fetch("/api/import/csv",{method:"POST",credentials:"same-origin",headers:{"X-Plost-Request":"1"},body:form})
  const result=await response.json().catch(()=>({}))
  if(!response.ok)throw new Error(typeof result.error==="string"?result.error:"导入失败")
  return result as {ok:boolean;imported:number;alreadyImported:number;skipped:number;total:number}
}
export type GoalStep={kind:"page"|"event";value:string}
export type SiteGoal={id:string;name:string;type:"page"|"event"|"funnel";value?:string;steps?:GoalStep[]}
export type GoalStepResult={kind:"page"|"event";value:string;visitors:number;conversionRate:number;dropoffRate:number}
export type GoalResult=SiteGoal&{visitors:number;conversions:number;conversionRate:number;stepResults?:GoalStepResult[]}
export const siteGoalsFn=(base:string,search:Partial<DashSearch>,signal?:AbortSignal)=>rpc<{totalVisitors:number;goals:GoalResult[]}>(base+"/goals?"+dashboardQuery(search),"GET",undefined,signal)
export const createSiteGoalFn=(domain:string,payload:{name:string;type:"page"|"event"|"funnel";value?:string;steps?:GoalStep[]})=>rpc<{goal:SiteGoal}>(sitePath(domain)+"/goals","POST",payload)
export const deleteSiteGoalFn=(domain:string,id:string)=>rpc<{ok:boolean}>(sitePath(domain)+"/goals/"+encodeURIComponent(id),"DELETE")

export type GEOAuditReport={
  checkedAt:string
  domain:string
  score:number
  robots:{found:boolean;status:number;sitemaps:string[];bots:Array<{name:string;vendor:string;category:string;status:"allowed"|"blocked"|"unspecified"}>}
  llmsTxt:{found:boolean;status:number;bytes:number;lines:number}
  llmsFullTxt:{found:boolean;status:number;bytes:number}
  sitemap:{found:boolean;url:string;status:number}
  homepage:{status:number;latencyMs:number;redirects:number;title:string;description:string;canonical:string;hasH1:boolean;schemaTypes:string[]}
  issues:Array<{code:string;severity:string}>
}
export const siteGEOAuditFn=(base:string,signal?:AbortSignal)=>rpc<{report:GEOAuditReport|null}>(base+"/geo-audit","GET",undefined,signal)
export const runSiteGEOAuditFn=(domain:string)=>rpc<{report:GEOAuditReport}>(sitePath(domain)+"/geo-audit","POST")

export type AIInsightsReport={
  summary:{totalVisitors:number;aiVisitors:number;aiSharePct:number;aiConversionRate:number;overallConversionRate:number;aiAvgDuration:number;overallAvgDuration:number}
  channels:Array<{channel:string;visitors:number;visits:number;pageviews:number;bounceRate:number;avgDuration:number;conversions:number;conversionRate:number}>
  aiSources:Array<{name:string;visitors:number;visits:number;pageviews:number;bounceRate:number;avgDuration:number;conversions:number;conversionRate:number}>
  aiLandingPages:Array<{path:string;visitors:number;pageviews:number;conversions:number;conversionRate:number}>
}
export const siteAIInsightsFn=(base:string,search:Partial<DashSearch>,signal?:AbortSignal)=>rpc<AIInsightsReport>(base+"/ai-insights?"+dashboardQuery(search),"GET",undefined,signal)

export type AIBotsReport={
  totalHits:number
  verifiedHits:number
  spoofHits:number
  byCategory:Array<{category:string;hits:number}>
  byBot:Array<{bot:string;vendor:string;category:string;hits:number;verified:number;spoof:number}>
  byPage:Row[]
  series:Array<{at:number;hits:number;training:number;search:number;user:number}>
  recent:Array<{at:number;bot:string;vendor:string;category:string;path:string;status?:number;verification:string}>
}
export const siteAIBotsFn=(base:string,search:Partial<DashSearch>,signal?:AbortSignal)=>rpc<AIBotsReport>(base+"/ai-bots?"+dashboardQuery(search),"GET",undefined,signal)

export type VitalMetricSummary={p75:number|null;status:string;count:number}
export type VitalsReport={
  samples:number
  lcp:VitalMetricSummary
  inp:VitalMetricSummary
  cls:VitalMetricSummary
  ttfb:VitalMetricSummary
  byDevice:Array<{device:string;count:number;lcp:number|null;inp:number|null;cls:number|null;ttfb:number|null}>
  byPage:Array<{path:string;count:number;lcp:number|null;inp:number|null;cls:number|null;ttfb:number|null}>
}
export const siteVitalsFn=(base:string,search:Partial<DashSearch>,signal?:AbortSignal)=>rpc<VitalsReport>(base+"/vitals?"+dashboardQuery(search),"GET",undefined,signal)

export type RevenueBreakdown={name:string;revenue:number;orders:number;visitors:number}
export type RevenuePoint={at:number;revenue:number;orders:number}
export type RevenueCustomer={
  id:string
  name:string
  email:string
  country:string
  provider:string
  source:string
  attributed:boolean
  visits:number
  timeToBuySec:number
  product:string
  orders:number
  spent:number
  lastPurchase:number
}
export type RevenueReport={
  byCurrency:{currency:string;totalRevenue:number;orders:number}[]
  totalRevenue:number
  currency:string
  orders:number
  payingVisitors:number
  totalVisitors:number
  rpv:number
  aov:number
  customersCount:number
  repeatCustomers:number
  attributedCustomers:number
  avgSpend:number
  byChannel:RevenueBreakdown[]
  bySource:RevenueBreakdown[]
  byCampaign:RevenueBreakdown[]
  byPage:RevenueBreakdown[]
  byProvider:RevenueBreakdown[]
  series:RevenuePoint[]
  customers:RevenueCustomer[]
}
export function adaptRevenueSeries(series:ReadonlyArray<RevenuePoint>|undefined,timezone:string):Point[]{
  if(!series?.length)return []
  const formatter=new Intl.DateTimeFormat("sv-SE",{timeZone:timezone,year:"numeric",month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",second:"2-digit",hourCycle:"h23"})
  return series.map(p=>({date:formatter.format(p.at*1000),value:Number(p.revenue)}))
}
export const siteRevenueFn=(base:string,search:Partial<DashSearch>,signal?:AbortSignal,currency="")=>rpc<RevenueReport>(base+"/revenue?"+dashboardQuery(search)+(currency?"&currency="+encodeURIComponent(currency):""),"GET",undefined,signal)

export type AISummaryResult={mode:"builtin"|"llm";model?:string;summary:string;highlights:Array<{tone:string;text:string}>}
export const siteAISummaryFn=(domain:string,payload:{period?:string;from?:string;to?:string;locale?:string;mode?:"builtin"|"llm"})=>rpc<AISummaryResult>(sitePath(domain)+"/ai-summary","POST",payload)

export type SEOSettingsView={
  editable:boolean
  google:{configured:boolean;siteUrl:string;clientEmail:string;hasPrivateKey:boolean}
  bing:{configured:boolean;siteUrl:string;hasApiKey:boolean;maskedKey:string}
  yandex:{configured:boolean;hostId:string;hasToken:boolean;maskedKey:string}
  indexNow:{configured:boolean;hasKey:boolean;maskedKey:string;keyLocation:string}
  baidu:{configured:boolean;siteUrl:string;hasToken:boolean;maskedKey:string}
}
export type SEOSettingsSaveInput={
  provider:"google"|"bing"|"yandex"|"indexnow"|"baidu"
  clear?:boolean
  siteUrl?:string
  clientEmail?:string
  privateKey?:string
  serviceAccountJson?:string
  apiKey?:string
  oauthToken?:string
  hostId?:string
  key?:string
  keyLocation?:string
  token?:string
}
export const siteSEOSettingsFn=(domain:string)=>rpc<SEOSettingsView>(sitePath(domain)+"/seo/settings")
export const saveSiteSEOSettingsFn=(domain:string,payload:SEOSettingsSaveInput)=>rpc<SEOSettingsView>(sitePath(domain)+"/seo/settings","PUT",payload)

export type SEOKeywordRow={query:string;clicks:number;impressions:number|null;ctr:number|null;position:number|null}
export type SEOPageRow={page:string;clicks:number;impressions:number|null;ctr:number|null;position:number|null}
export type SEOIndexStats={sitemapsCount?:number;inIndex?:number;crawledPages?:number;crawlErrors?:number;sqi?:number;searchablePages?:number;excludedPages?:number}
export type SEOProviderSnapshot={
  provider:string
  fetchedAt:string
  from?:string
  to?:string
  resource?:string
  rangeMode:string
  keywords:SEOKeywordRow[]
  pages?:SEOPageRow[]
  indexStats?:SEOIndexStats
}
export type SEOImportSummary={id:number;provider:string;from:string;to:string;importedAt:string;rowCount:number}
export type SEOImportBatch=SEOImportSummary&{rows:SEOKeywordRow[]}
export type SEOPushLogEntry={at:number;provider:string;count:number;status:number;ok:boolean;remain?:number;message:string;sampleUrls?:string[]}
export type SEOOpportunities={sourceLabel:string;quickWins:SEOKeywordRow[];lowCtr:SEOKeywordRow[];topRank:SEOKeywordRow[]}
export type SEOOrganicEngineRow={
  engine:string
  visitors:number
  visits:number
  pageviews:number
  conversions:number
  conversionRate:number
  topPages:Array<{path:string;visitors:number;conversions:number}>
}
export type SEOOverviewResponse={
  connected:{google:boolean;bing:boolean;yandex:boolean;indexNow:boolean;baidu:boolean}
  providers:Record<string,SEOProviderSnapshot>
  organicEngines:SEOOrganicEngineRow[]
  imports:SEOImportSummary[]
  latestImport?:SEOImportBatch|null
  pushLogs:SEOPushLogEntry[]
  opportunities:SEOOpportunities
  duckDuckGo:{bingConnected:boolean;indexNowConnected:boolean;duckDuckBotStatus:string;visitors:number}
}
export const siteSEOOverviewFn=(base:string,search:Partial<DashSearch>,signal?:AbortSignal)=>rpc<SEOOverviewResponse>(base+"/seo/overview?"+dashboardQuery(search),"GET",undefined,signal)
export const syncSiteSEOFn=(domain:string,payload:{provider:"google"|"bing"|"yandex";from?:string;to?:string})=>rpc<{snapshot:SEOProviderSnapshot;opportunities:SEOOpportunities}>(sitePath(domain)+"/seo/sync","POST",payload)
export const pushSiteSEOFn=(domain:string,payload:{provider:"indexnow"|"baidu";urls:string[]})=>rpc<{entry:SEOPushLogEntry;pushLogs:SEOPushLogEntry[]}>(sitePath(domain)+"/seo/push","POST",payload)
export const importSiteSEOCsvFn=(domain:string,payload:{provider:string;from:string;to:string;csvText:string})=>rpc<{batch:SEOImportBatch}>(sitePath(domain)+"/seo/imports","POST",payload)
export const getSiteSEOImportFn=(base:string,id:number,signal?:AbortSignal)=>rpc<{batch:SEOImportBatch}>(base+"/seo/imports/"+id,"GET",undefined,signal)
export const deleteSiteSEOImportFn=(domain:string,id:number)=>rpc<{ok:boolean}>(sitePath(domain)+"/seo/imports/"+id,"DELETE")

export type AIConfigView={enabled:boolean;baseUrl:string;model:string;hasKey:boolean;maskedKey:string;editable:boolean}
export type AIConfigTestResult={ok:boolean;model:string;endpoint:string;latencyMs:number;reply:string}
export const aiConfigFn=()=>rpc<AIConfigView>("/api/ai-config")
export const saveAIConfigFn=(payload:{enabled:boolean;baseUrl:string;model:string;apiKey?:string;clearKey?:boolean})=>rpc<AIConfigView>("/api/ai-config","PUT",payload)
export const testAIConfigFn=(payload:{baseUrl?:string;model?:string;apiKey?:string})=>rpc<AIConfigTestResult>("/api/ai-config/test","POST",payload)

export type BotVerdict={bot:string;vendor:string;category:string;hits:number;verified:number;spoof:number;risk:"high"|"medium"|"low";action:"block"|"allow"|"rate_limit";reason:string}
export type BotAnomaly={kind:string;title:string;detail:string;count:number;samplePath?:string;suggestedAction:"block"|"rate_limit"}
export type BotBlockSnippets={robotsTxt:string;nginx:string;cloudflareWaf:string;caddy:string;apache:string}
export type BotAnalysisResult={
  mode:"builtin"|"llm"
  model?:string
  llmError?:string
  domain:string
  summary:string
  extraAdvice?:string
  verdicts:BotVerdict[]
  anomalies:BotAnomaly[]
  recommendedBlock:string[]
  recommendedAllow:string[]
  scanPaths:string[]
  agentPrompt:string
  snippets:BotBlockSnippets
}
export const analyzeSiteBotsFn=(domain:string,payload:{period?:string;from?:string;to?:string;target?:string;locale?:string;mode?:"builtin"|"llm"})=>rpc<BotAnalysisResult>(sitePath(domain)+"/ai-bots/analyze","POST",payload)

export type UserJourneyRow={steps:string[];sessions:number;visitors:number;sharePct:number;conversions:number;conversionRate:number}
export type RetentionCohortRow={weekStart:string;size:number;rates:number[];counts:number[]}
export type RetentionComparison={windowDays:number;overallVisitors:number;overallReturned:number;overallReturnRatePct:number;aiVisitors:number;aiReturned:number;aiReturnRatePct:number}
export type JourneysRetentionReport={totalSessions:number;multiStepSessions:number;topJourneys:UserJourneyRow[];cohorts:RetentionCohortRow[];comparison:RetentionComparison}
export const siteJourneysFn=(base:string,search:Partial<DashSearch>,signal?:AbortSignal)=>rpc<JourneysRetentionReport>(base+"/journeys?"+dashboardQuery(search),"GET",undefined,signal)

export type GEOFixAssets={domain:string;generatedAt:string;auditScore?:number;missingCodes:string[];samplePages:string[];llmsTxt:string;jsonLd:string;robotsTxt:string;agentPrompt:string}
export const siteGEOFixFn=(base:string,signal?:AbortSignal)=>rpc<GEOFixAssets>(base+"/geo-audit/fix","GET",undefined,signal)

export type SiteAnomaly={kind:string;severity:"high"|"medium";metric:string;current:number;baseline:number;ratio:number;sample?:string;title:string;detail:string}
export type SiteAnomaliesReport={domain:string;checkedAt:string;windowHours:number;baselineDays:number;anomalies:SiteAnomaly[]}
export const siteAnomaliesFn=(base:string,signal?:AbortSignal)=>rpc<SiteAnomaliesReport>(base+"/anomalies","GET",undefined,signal)

export type AIChatMessage={role:"user"|"assistant";content:string}
export type AIChatResponse={answer:string;model:string;mode:"tool_calling"|"context_fallback";toolsUsed:string[]}
export const askSiteAIFn=(domain:string,payload:{messages:AIChatMessage[];period?:string;from?:string;to?:string;locale?:string})=>rpc<AIChatResponse>(sitePath(domain)+"/ai-chat","POST",payload)
