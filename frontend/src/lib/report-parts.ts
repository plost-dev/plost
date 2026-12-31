import {useRouter} from "@tanstack/react-router"
import {useCallback, useEffect, useMemo, useReducer, useRef, useState} from "react"
import {adaptParts, type GoParts, type GoReport} from "./actions"
import {rpc} from "./rpc"

type Group = "map" | "source" | "page" | "location" | "device"
const groups:Group[]=["map","source","page","location","device"]

/** Observe the permanent panel containers, including their loading states. */
export function useVisibleReportGroups(){
  const dashboard=useRef<HTMLDivElement>(null)
  const [visible,setVisible]=useState<ReadonlySet<Group>>(()=>new Set())
  useEffect(()=>{
    const el=dashboard.current
    if(!el)return
    if(!("IntersectionObserver" in window)){setVisible(new Set(groups));return}
    const observer=new IntersectionObserver(entries=>{
      setVisible(previous=>{
        const next=new Set(previous)
        for(const item of entries){
          const group=(item.target as HTMLElement).dataset.reportGroup as Group
          if(item.isIntersecting)next.add(group)
          else next.delete(group)
        }
        return next
      })
    })
    for(const panel of el.querySelectorAll("[data-report-group]"))observer.observe(panel)
    return ()=>observer.disconnect()
  },[])
  return {dashboard,visible}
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

type Entry={at:number,ready:boolean,error?:string}
type PanelState={raw:GoParts;entries:Map<ReportPart,Entry>;flight:AbortController|null}

/** One visible batch at a time. A new summary can arrive while a long-range batch is still working. */
export function useReportParts(base:string,query:string,readonly:boolean,asOf:number,parts:ReadonlyArray<ReportPart|undefined>,paused:boolean,snapshot?:string){
  const router=useRouter()
  // A new generation must discard both pending requests and hidden panels.
  const state=useMemo<PanelState>(()=>({raw:{},entries:new Map(),flight:null}),[base,query,readonly,snapshot])
  const [revision,update]=useReducer((x:number)=>x+1,0)
  const selection=[...new Set(parts.filter((p):p is ReportPart=>!!p))].sort().join(",")
  useEffect(()=>()=>{state.flight?.abort();state.flight=null},[state])
  useEffect(()=>{
    if(paused||!selection){
      state.flight?.abort()
      state.flight=null
      return
    }
    if(state.flight)return
    const wanted=selection.split(",") as ReportPart[]
    const missing=wanted.filter(name=>state.entries.get(name)?.at!==asOf)
    if(!missing.length)return
    const controller=new AbortController()
    state.flight=controller
    const url=base+"/parts?"+query+"&asOf="+asOf+"&parts="+missing.join(",")+(snapshot?"&snapshot="+encodeURIComponent(snapshot):"")
    void rpc<GoParts>(url,"GET",undefined,controller.signal).then(raw=>{
      if(controller.signal.aborted)return
      state.raw={...state.raw,...raw,details:{...state.raw.details,...raw.details}}
      const completed=missing.includes("map") ? [...missing,"countries","regions"] as ReportPart[] : missing
      for(const part of completed)state.entries.set(part,{at:asOf,ready:true})
    },(err:Error)=>{
      if(controller.signal.aborted)return
      const status=(err as Error & {status?:number}).status
      if(status===401||status===403||status===404||status===409){state.raw={};state.entries.clear()}
      if(status===409 && snapshot)void router.invalidate().catch(()=>{})
      for(const part of missing)state.entries.set(part,{at:asOf,ready:state.entries.get(part)?.ready??false,error:err.message})
    }).finally(()=>{
      if(state.flight!==controller)return
      state.flight=null
      update()
    })
  },[state,base,query,selection,asOf,paused,revision,snapshot,router])
  const raw=state.raw
  const data=useMemo(()=>adaptParts(raw),[raw])
  const retry=useCallback((part:ReportPart)=>{state.entries.delete(part);update()},[state])
  return {data,entries:state.entries,retry}
}

type MapLiveData = Pick<GoReport,"liveRegions"|"livePoints"> & {online:number,liveGeo:Array<{country:string}>}
type MapLiveResponse = Pick<GoReport,"live"|"liveRegions"|"livePoints"> & {online:number}

/** Live arrivals follow wall clock time, even on a historical report with a fixed asOf. */
export function useMapLive(base:string, query:string, readonly:boolean, enabled:boolean){
  const scope=useMemo(()=>({}),[base,query,readonly])
  const [last,setLast]=useState<{scope:object; data:MapLiveData}|null>(null)
  useEffect(()=>{
    if(!enabled)return
    const controller=new AbortController()
    let pending=false
    async function refresh(){
      if(document.visibilityState!=="visible"||pending)return
      pending=true
      try{
        const result=await rpc<MapLiveResponse>(base+"/parts?"+query+"&parts=live","GET",undefined,controller.signal)
        if(!controller.signal.aborted)setLast({scope,data:{
          online:result.online, liveRegions:result.liveRegions, livePoints:result.livePoints,
          liveGeo:(result.live||[]).flatMap(row=>Array.from({length:row.value},()=>({country:row.name}))),
        }})
      }catch(error){
        const status=(error as {status?:number}).status
        if(!controller.signal.aborted && (status===401||status===403||status===404))setLast(null)
      }finally{
        pending=false
      }
    }
    void refresh()
    const timer=window.setInterval(refresh,10_000)
    document.addEventListener("visibilitychange",refresh)
    return ()=>{
      controller.abort()
      window.clearInterval(timer)
      document.removeEventListener("visibilitychange",refresh)
    }
  },[scope,base,query,enabled])
  return last?.scope===scope ? last.data : null
}
