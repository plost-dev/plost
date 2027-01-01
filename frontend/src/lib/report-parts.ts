import {useRouter} from "@tanstack/react-router"
import {useCallback, useEffect, useMemo, useReducer, useRef, useState} from "react"
import {adaptParts, type GoParts, type GoReport} from "./actions"
import {rpc} from "./rpc"

type Group = "map" | "source" | "page" | "location" | "device"
const groups:Group[]=["map","source","page","location","device"]

export function sameSet<T>(a:ReadonlySet<T>,b:ReadonlySet<T>):boolean{
  return a.size===b.size && [...a].every(item=>b.has(item))
}

export function partsVersion(asOf:number,snapshot?:string):string{
  return `${asOf}:${snapshot||""}`
}

/** Observe the permanent panel containers, including their loading states. */
export function useVisibleReportGroups(){
  const dashboard=useRef<HTMLDivElement>(null)
  const [visible,setVisible]=useState<ReadonlySet<Group>>(()=>new Set())
  const [activated,setActivated]=useState<ReadonlySet<Group>>(()=>new Set())
  useEffect(()=>{
    const el=dashboard.current
    if(!el)return
    if(!("IntersectionObserver" in window)){
      const all=new Set(groups)
      setVisible(all)
      setActivated(all)
      return
    }
    const observer=new IntersectionObserver(entries=>{
      setVisible(previous=>{
        const next=new Set(previous)
        for(const item of entries){
          const group=(item.target as HTMLElement).dataset.reportGroup as Group
          if(item.isIntersecting)next.add(group)
          else next.delete(group)
        }
        return sameSet(previous,next) ? previous : next
      })
      setActivated(previous=>{
        const next=new Set(previous)
        for(const item of entries){
          if(item.isIntersecting)next.add((item.target as HTMLElement).dataset.reportGroup as Group)
        }
        return sameSet(previous,next) ? previous : next
      })
    },{rootMargin:"400px 0px"})
    for(const panel of el.querySelectorAll("[data-report-group]"))observer.observe(panel)
    return ()=>observer.disconnect()
  },[])
  return {dashboard,visible,activated}
}

export type ReportPart =
  "map"|"sources"|"countries"|"regions"|"cities"|"browsers"|"os"|"devices"|"languages"|"screens"|
  "channels"|"aiSources"|"utm"|"utmMediums"|"campaigns"|"pageVisitors"|"entryPages"|"exitPages"|
  "notFoundPages"|"eventCounts"|"properties"|"downloads"|"outbound"|"buttons"|"forms"|"titles"|"hostnames"|"heatmap"

export const sourceParts:Record<string,ReportPart>={source:"sources",channel:"channels",ai:"aiSources",utm_source:"utm",utm_medium:"utmMediums",utm_campaign:"campaigns"}
export const deviceParts:Record<string,ReportPart>={browser:"browsers",os:"os",device:"devices",language:"languages",screen:"screens",hours:"heatmap"}
export const locationParts:Record<string,ReportPart>={countries:"countries",regions:"regions",cities:"cities"}
export const filterParts:Record<string,ReportPart>={source:"sources",channel:"channels",utm_source:"utm",utm_medium:"utmMediums",utm_campaign:"campaigns",page:"pageVisitors",country:"countries",region:"regions",city:"cities",language:"languages",screen:"screens",hostname:"hostnames",title:"titles",device:"devices",browser:"browsers",os:"os"}
export function pagePart(tab:string,mode:string,eventMode:string):ReportPart|undefined{
  if(tab==="404")return "notFoundPages"
  if(tab==="events")return eventMode==="properties"?"properties":eventMode==="downloads"?"downloads":eventMode==="outbound"?"outbound":eventMode==="buttons"?"buttons":eventMode==="forms"?"forms":"eventCounts"
  if(mode==="hostname")return "hostnames"
  return tab==="entry"?"entryPages":tab==="exit"?"exitPages":tab==="title"?"titles":"pageVisitors"
}

export type Entry={version:string,ready:boolean,error?:string}
export type Flight={controller:AbortController;version:string}
export type PanelState={raw:GoParts;entries:Map<ReportPart,Entry>;flight:Flight|null}

export function applyReportPartError(state:PanelState,missing:ReadonlyArray<ReportPart>,version:string,err:Error & {status?:number}):void{
  const status=err.status
  if(status===401||status===403||status===404){state.raw={};state.entries.clear()}
  for(const part of missing){
    const prev=state.entries.get(part)
    state.entries.set(part,{version,ready:prev?.ready??false,error:err.message})
  }
}

export function mergeAdaptedParts(prev:{raw:GoParts;adapted:ReturnType<typeof adaptParts>}|null,raw:GoParts):ReturnType<typeof adaptParts>{
  const next=adaptParts(raw)
  if(!prev)return next
  if(prev.raw.countries===raw.countries)next.countries=prev.adapted.countries
  if(prev.raw.regions===raw.regions)next.regions=prev.adapted.regions
  if(prev.raw.cities===raw.cities)next.cities=prev.adapted.cities
  if(prev.raw.sources===raw.sources)next.sources=prev.adapted.sources
  if(prev.raw.browsers===raw.browsers)next.browsers=prev.adapted.browsers
  if(prev.raw.os===raw.os)next.os=prev.adapted.os
  if(prev.raw.devices===raw.devices)next.devices=prev.adapted.devices
  if(prev.raw.languages===raw.languages)next.languages=prev.adapted.languages
  if(prev.raw.screens===raw.screens)next.screens=prev.adapted.screens
  return next
}

/** One activated batch at a time. A new summary can arrive while a long-range batch is still working. */
export function useReportParts(base:string,query:string,readonly:boolean,asOf:number,parts:ReadonlyArray<ReportPart|undefined>,paused:boolean,snapshot?:string){
  const router=useRouter()
  // Only a change in report scope discards loaded panels; rotating snapshots refresh in place.
  const state=useMemo<PanelState>(()=>({raw:{},entries:new Map(),flight:null}),[base,query,readonly])
  const [revision,update]=useReducer((x:number)=>x+1,0)
  const version=partsVersion(asOf,snapshot)
  const selection=[...new Set(parts.filter((p):p is ReportPart=>!!p))].sort().join(",")
  useEffect(()=>()=>{state.flight?.controller.abort();state.flight=null},[state])
  useEffect(()=>{
    if(paused){
      state.flight?.controller.abort()
      state.flight=null
      return
    }
    if(!selection)return
    if(state.flight){
      if(state.flight.version!==version){
        state.flight.controller.abort()
        state.flight=null
      }else{
        return
      }
    }
    const wanted=selection.split(",") as ReportPart[]
    const missing=wanted.filter(name=>state.entries.get(name)?.version!==version)
    if(!missing.length)return
    const controller=new AbortController()
    state.flight={controller,version}
    const url=base+"/parts?"+query+"&asOf="+asOf+"&parts="+missing.join(",")+(snapshot?"&snapshot="+encodeURIComponent(snapshot):"")
    void rpc<GoParts>(url,"GET",undefined,controller.signal).then(raw=>{
      if(controller.signal.aborted)return
      state.raw={...state.raw,...raw,details:{...state.raw.details,...raw.details}}
      const completed=missing.includes("map") ? [...missing,"countries","regions"] as ReportPart[] : missing
      for(const part of completed)state.entries.set(part,{version,ready:true})
    },(err:Error & {status?:number})=>{
      if(controller.signal.aborted)return
      applyReportPartError(state,missing,version,err)
      if(err.status===409 && snapshot)void router.invalidate().catch(()=>{})
    }).finally(()=>{
      if(state.flight?.controller!==controller)return
      state.flight=null
      update()
    })
  },[state,base,query,selection,asOf,version,paused,revision,snapshot,router])
  const raw=state.raw
  const adaptedRef=useRef<{raw:GoParts;adapted:ReturnType<typeof adaptParts>}|null>(null)
  const data=useMemo(()=>{
    const adapted=mergeAdaptedParts(adaptedRef.current,raw)
    adaptedRef.current={raw,adapted}
    return adapted
  },[raw])
  const retry=useCallback((part:ReportPart)=>{state.entries.delete(part);update()},[state])
  return {data,entries:state.entries,retry}
}

type MapLiveData = Pick<GoReport,"liveRegions"|"livePoints"> & {online:number,liveGeo:Array<{country:string}>}
type MapLiveResponse = Pick<GoReport,"live"|"liveRegions"|"livePoints"> & {online:number}

/** Live arrivals follow wall clock time, even on a historical report with a fixed asOf. */
export function useMapLive(base:string, query:string, readonly:boolean, enabled:boolean){
  const scope=useMemo(()=>({}),[base,query,readonly])
  const [last,setLast]=useState<{scope:object; data:MapLiveData}|null>(null)
  const lastFetchRef=useRef<{scope:object; at:number; sig:string}>({scope,at:0,sig:""})
  useEffect(()=>{
    if(!enabled)return
    const controller=new AbortController()
    let pending=false
    let timeoutId:number|undefined
    let intervalId:number|undefined
    let disposed=false
    async function refresh(){
      if(disposed||document.visibilityState!=="visible"||pending)return
      pending=true
      try{
        const result=await rpc<MapLiveResponse>(base+"/parts?"+query+"&parts=live","GET",undefined,controller.signal)
        if(!controller.signal.aborted){
          const nextData:MapLiveData={
            online:result.online, liveRegions:result.liveRegions, livePoints:result.livePoints,
            liveGeo:(result.live||[]).flatMap(row=>Array.from({length:row.value},()=>({country:row.name}))),
          }
          const sig=JSON.stringify(nextData)
          const scopeChanged=lastFetchRef.current.scope!==scope
          lastFetchRef.current.at=Date.now()
          if(scopeChanged||lastFetchRef.current.sig!==sig){
            lastFetchRef.current.scope=scope
            lastFetchRef.current.sig=sig
            setLast({scope,data:nextData})
          }
        }
      }catch(error){
        const status=(error as {status?:number}).status
        if(!controller.signal.aborted && (status===401||status===403||status===404)){
          lastFetchRef.current.scope=scope
          lastFetchRef.current.sig=""
          setLast(null)
        }
      }finally{
        pending=false
      }
    }
    const remaining=lastFetchRef.current.scope===scope ? Math.max(0, 10_000-(Date.now()-lastFetchRef.current.at)) : 0
    const startInterval=()=>{
      if(disposed)return
      intervalId=window.setInterval(()=>{void refresh()},10_000)
    }
    if(remaining===0){
      void refresh()
      startInterval()
    }else{
      timeoutId=window.setTimeout(()=>{
        void refresh()
        startInterval()
      },remaining)
    }
    document.addEventListener("visibilitychange",refresh)
    return ()=>{
      disposed=true
      controller.abort()
      if(timeoutId!==undefined)window.clearTimeout(timeoutId)
      if(intervalId!==undefined)window.clearInterval(intervalId)
      document.removeEventListener("visibilitychange",refresh)
    }
  },[scope,base,query,enabled])
  return last?.scope===scope ? last.data : null
}
