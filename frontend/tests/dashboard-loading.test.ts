import {afterEach, expect, test} from "bun:test"
import {dashboardQuery, dashboardSummary, fullDashboard, reportBase} from "../src/lib/actions"
import {pagePart} from "../src/lib/report-parts"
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
})

test("event, 404 and host drilldowns request exactly the data displayed",()=>{
  expect(pagePart("events","hostname","downloads")).toBe("downloads")
  expect(pagePart("404","hostname","count")).toBe("notFoundPages")
  expect(pagePart("entry","path","count")).toBe("entryPages")
  expect(pagePart("entry","hostname","count")).toBe("hostnames")
  expect(pagePart("query","path","count")).toBeUndefined()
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
