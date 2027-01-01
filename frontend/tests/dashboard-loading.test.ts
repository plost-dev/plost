import {afterEach, expect, mock, test} from "bun:test"
import {dashboardQuery, dashboardSummary, fullDashboard, reportBase} from "../src/lib/actions"
import {compactDashSearch} from "../src/lib/range"
import {applyReportPartError, mergeAdaptedParts, pagePart, partsVersion, sameSet, type PanelState} from "../src/lib/report-parts"
import {applySettled, settle} from "../src/lib/settled"

const site = {id:1, domain:"test.invalid", name:"Test", timezone:"Asia/Shanghai", public:false, createdAt:1}
const overview = {visitors:3, visits:4, pageviews:8, online:1, bounceRate:25, duration:42}
const asOf = Date.UTC(2026,0,1,16,0)/1000
const summary = {site, range:{period:"24h"}, overview, previous:overview, readonly:true, asOf,
  computedAt:new Date(asOf*1000).toISOString(),series:[{at:asOf,...overview}]}
const full = {...summary, details:{downloads:[{name:"/download.zip",value:2}]}}
const originalFetch = globalThis.fetch
afterEach(()=>{globalThis.fetch=originalFetch})

test("the initial request only asks for the summary and uses the site timezone on the trend", async ()=>{
  const requests:string[]=[]
  globalThis.fetch = (async path=>{requests.push(String(path));return Response.json(summary)}) as typeof fetch
  const result=await dashboardSummary(reportBase(site.domain),{period:"24h",interval:"hour",from:"last24h",to:"last24h"})
  expect(requests).toEqual(["/api/sites/test.invalid/summary?period=24h&interval=hour"])
  expect(result.asOf).toBe(asOf)
  expect(result.seriesBy.visits).toEqual([{date:"2026-01-02 00:00:00",value:4}])
  expect(result.overview.views_per_visit).toBe(2)
})

test("the ZIP action fetches complete data including untouched tabs on site and share links",async ()=>{
  const requests:string[]=[]
  globalThis.fetch = (async path=>{requests.push(String(path));return Response.json(full)}) as typeof fetch
  for(const base of [reportBase(site.domain),reportBase("token",true)]) {
    const report=await fullDashboard(base,{period:"custom",from:"2026-01-01",to:"2026-01-12",country:"CN",page:"/home?a=b"})
    expect(report.eventSummary.downloads).toEqual(full.details.downloads)
  }
  const query="?period=custom&from=2026-01-01&to=2026-01-12&page=%2Fhome%3Fa%3Db&country=CN&ui=1"
  expect(requests).toEqual(["/api/sites/test.invalid/report"+query,"/api/share/token"+query])
  expect(dashboardQuery({period:"today",from:"2026-01-01",to:"2026-01-01",os:"Android"})).toBe("period=today&os=Android")
  expect(dashboardQuery({period:"24h",channel:"paid_search",utm_source:"google",utm_medium:"cpc",utm_campaign:"Launch",source:""})).toBe("period=24h&channel=paid_search&utm_source=google&utm_medium=cpc&utm_campaign=Launch")
  expect(dashboardQuery({period:"24h",region:"US-CA",city:"San Jose",language:"zh-CN",screen:"1440x900",hostname:"blog.test.invalid",title:"Hello"})).toBe("period=24h&region=US-CA&city=San+Jose&language=zh-CN&screen=1440x900&hostname=blog.test.invalid&title=Hello")
  expect(compactDashSearch({period:"24h",region:"US-CA",city:"",language:"zh-CN",screen:"",hostname:"blog.test.invalid",title:""})).toEqual({region:"US-CA",language:"zh-CN",hostname:"blog.test.invalid"})
})

test("event, 404 and host drilldowns request exactly the data displayed",()=>{
  expect(pagePart("events","hostname","downloads")).toBe("downloads")
  expect(pagePart("404","hostname","count")).toBe("notFoundPages")
  expect(pagePart("entry","path","count")).toBe("entryPages")
  expect(pagePart("exit","path","count")).toBe("exitPages")
  expect(pagePart("title","path","count")).toBe("titles")
  expect(pagePart("pages","path","count")).toBe("pageVisitors")
  expect(pagePart("entry","hostname","count")).toBe("hostnames")
})

test("an expired share, private site or expired session clears the earlier totals on refresh", async ()=>{
  const promise=settle(Promise.resolve(42))
  const previous={promise,key:"same",result:await promise}
  for(const status of [401,403,404,503]) {
    const failure=settle<number>(Promise.reject(Object.assign(new Error("failed"),{status})))
    const next=applySettled(previous,failure,"same",await failure)
    expect(next.result?.ok).toBe(status===503)
    expect(applySettled(previous,failure,"different filter",await failure).result?.ok).toBe(false)
  }
})

test("default reports follow the next server minute while custom views and stale retries stay bounded", async ()=>{
  const {reportRefreshDelay} = await import("../src/lib/router-refresh")
  expect(reportRefreshDelay(asOf, asOf*1000+50_000, 0)).toBe(11_500)
  expect(reportRefreshDelay(asOf, asOf*1000+62_000, 0)).toBe(3_000)
  expect(reportRefreshDelay(asOf, asOf*1000+65_000, 1)).toBe(6_000)
  expect(reportRefreshDelay(asOf, asOf*1000+200_000, 20)).toBe(60_000)
  expect(reportRefreshDelay(asOf, asOf*1000-200_000, 0)).toBe(60_000)
  expect(reportRefreshDelay(undefined, asOf*1000+12_000, 0)).toBe(60_000)
})

test("dashboardSummary appends compare=1 and adapts previousSeriesBy unless period is all", async ()=>{
  const requests:string[]=[]
  const prevAt = asOf - 86400
  const withCompare = {...summary, previousSeries:[{at:prevAt, visitors:9, pageviews:18, visits:10, bounceRate:10, duration:30}]}
  globalThis.fetch = (async path=>{requests.push(String(path));return Response.json(withCompare)}) as typeof fetch

  const result = await dashboardSummary(reportBase(site.domain), {period:"7d", interval:"day", from:"", to:""}, true)
  const allResult = await dashboardSummary(reportBase(site.domain), {period:"all", interval:"month", from:"", to:""}, true)

  expect(requests).toEqual([
    "/api/sites/test.invalid/summary?period=7d&interval=day&compare=1",
    "/api/sites/test.invalid/summary?period=all&interval=month",
  ])
  expect(result.previousSeriesBy?.visitors).toEqual([{date:"2026-01-01 00:00:00", value:9}])
  expect(allResult.previousSeriesBy?.pageviews[0].value).toBe(18)
})

test("computeTrendLayout renders compareLines in line mode, scales to compare peaks, and omits them in bar mode", async ()=>{
  await mock.module("../src/lib/i18n", () => ({
    translate: (_locale: string, key: string) => key,
    intlLocale: (locale: string) => locale,
    isChinese: (locale: string) => locale.startsWith("zh"),
  }))
  const {computeTrendLayout} = await import("../src/lib/trend-chart-math")
  const points = [
    {date:"2026-01-01", values:{visitors:10, visits:12, pageviews:20}},
    {date:"2026-01-02", values:{visitors:15, visits:18, pageviews:25}},
  ]
  const comparePoints = [
    {date:"2025-12-25", values:{visitors:40, visits:45, pageviews:80}},
    {date:"2025-12-26", values:{visitors:20, visits:22, pageviews:30}},
  ]
  const lineLayout = computeTrendLayout({
    points, comparePoints, width:600, reach:20, interval:"day", withYear:false, locale:"en", type:"line", visible:["visitors"],
  })
  expect(lineLayout.compareLines.length).toBe(1)
  expect(lineLayout.compareLines[0].path.startsWith("M")).toBe(true)
  expect(Math.max(...lineLayout.yTickVals)).toBeGreaterThanOrEqual(40)

  const barLayout = computeTrendLayout({
    points, comparePoints, width:600, reach:20, interval:"day", withYear:false, locale:"en", type:"bar", visible:["visitors"],
  })
  expect(barLayout.compareLines).toEqual([])
  expect(Math.max(...barLayout.yTickVals)).toBeLessThan(40)
})

test("partsVersion tracks asOf and snapshot, and sameSet compares set contents",()=>{
  expect(partsVersion(100)).toBe("100:")
  expect(partsVersion(100,"abc")).toBe("100:abc")
  expect(partsVersion(100,"abc")).not.toBe(partsVersion(100,"def"))
  expect(partsVersion(100,"abc")).not.toBe(partsVersion(160,"abc"))
  expect(sameSet(new Set(["map","source"]),new Set(["source","map"]))).toBe(true)
  expect(sameSet(new Set(["map"]),new Set(["map","source"]))).toBe(false)
  expect(sameSet(new Set(["map"]),new Set(["source"]))).toBe(false)
})

test("applyReportPartError keeps ready panels on 503/409 and clears them on 401/403/404",()=>{
  const makeState=():PanelState=>({
    raw:{countries:[{name:"US",value:5}]},
    entries:new Map([["map",{version:"1:",ready:true}]]),
    flight:null,
  })
  for(const status of [503,409]){
    const state=makeState()
    applyReportPartError(state,["map"],"2:",Object.assign(new Error("boom"),{status}))
    expect(state.raw.countries).toEqual([{name:"US",value:5}])
    expect(state.entries.get("map")).toEqual({version:"2:",ready:true,error:"boom"})
  }
  for(const status of [401,403,404]){
    const state=makeState()
    applyReportPartError(state,["map"],"2:",Object.assign(new Error("denied"),{status}))
    expect(state.raw).toEqual({})
    expect(state.entries.get("map")).toEqual({version:"2:",ready:false,error:"denied"})
  }
})

test("mergeAdaptedParts preserves unchanged country and region array references",()=>{
  const initialRaw={
    countries:[{name:"US",value:3}],
    regions:[{country:"US",name:"CA",value:2}],
    sources:[{name:"Direct",value:3}],
  }
  const first=mergeAdaptedParts(null,initialRaw)
  const withBrowsersRaw={...initialRaw,browsers:[{name:"Chrome",value:3}]}
  const second=mergeAdaptedParts({raw:initialRaw,adapted:first},withBrowsersRaw)
  expect(second.countries).toBe(first.countries)
  expect(second.regions).toBe(first.regions)
  expect(second.sources).toBe(first.sources)
  expect(second.browsers).toEqual([{name:"Chrome",value:3}])

  const changedGeoRaw={...withBrowsersRaw,countries:[{name:"US",value:4}],regions:[{country:"US",name:"NY",value:1}]}
  const third=mergeAdaptedParts({raw:withBrowsersRaw,adapted:second},changedGeoRaw)
  expect(third.countries).not.toBe(second.countries)
  expect(third.regions).not.toBe(second.regions)
  expect(third.countries).toEqual([{name:"US",value:4}])
})
