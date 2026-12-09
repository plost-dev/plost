const KEY="plost.trend.compare"

export function readTrendCompare(){
  if(typeof window==="undefined")return false
  try{return window.localStorage.getItem(KEY)==="1"}catch{return false}
}

export function saveTrendCompare(enabled:boolean){
  if(typeof window==="undefined")return
  try{window.localStorage.setItem(KEY,enabled?"1":"0")}catch{}
}
