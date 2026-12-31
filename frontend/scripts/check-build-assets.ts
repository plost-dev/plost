import { readFileSync, readdirSync, writeFileSync } from "node:fs"
import { resolve } from "node:path"
import { gzipSync } from "node:zlib"

type Item={file:string;imports?:string[];css?:string[]}
const directory=resolve(process.argv.find(arg=>arg.startsWith("--dir="))?.slice(6)||"../internal/plost/web")
const baseline=process.argv.find(arg=>arg.startsWith("--baseline="))?.slice(11)
const output=process.argv.find(arg=>arg.startsWith("--output="))?.slice(9)
const pages:Record<string,string[]>={
  dashboard:["src/routes/dashboard.tsx?tsr-split=component"],
  login:["src/routes/login.tsx?tsr-split=component"],
  settings:["src/routes/settings.tsx?tsr-split=component","src/routes/settings.index.tsx?tsr-split=component"],
  statistics:["src/routes/sites/$domain.tsx?tsr-split=component","src/routes/sites/$domain.index.tsx?tsr-split=component"],
  activity:["src/routes/sites/$domain.tsx?tsr-split=component","src/routes/sites/$domain.activity.tsx?tsr-split=component","src/routes/sites/$domain.activity.24h.tsx?tsr-split=component"],
  addSite:["src/routes/sites/new.tsx?tsr-split=component"],
}
function inspect(base:string){
  const manifest=JSON.parse(readFileSync(resolve(base,".vite/manifest.json"),"utf8")) as Record<string,Item>
  const html=readFileSync(resolve(base,"index.html"),"utf8")
  const size=(files:Set<string>)=>({files:[...files].sort(),bytes:[...files].reduce((sum,file)=>sum+readFileSync(resolve(base,file)).length,0),gzipBytes:[...files].reduce((sum,file)=>sum+gzipSync(readFileSync(resolve(base,file)),{level:9}).length,0)})
  const pageResults=Object.fromEntries(Object.entries(pages).map(([page,entries])=>{
    const js=new Set<string>(),css=new Set<string>(),seen=new Set<string>()
    function walk(key:string){
      if(seen.has(key)||!manifest[key])return
      seen.add(key)
      const entry=manifest[key]
      if(entry.file.endsWith(".js"))js.add(entry.file)
      for(const file of entry.css||[])css.add(file)
      for(const dependency of entry.imports||[])walk(dependency)
    }
    walk("index.html");entries.forEach(walk)
    for(const match of html.matchAll(/<script[^>]+src="([^"]+)"/g))js.add(match[1].replace(/^\//,""))
    for(const match of html.matchAll(/<link[^>]+href="([^"]+\.css)"/g))css.add(match[1].replace(/^\//,""))
    return [page,{js:size(js),css:size(css)}]
  }))
  const assets=readdirSync(resolve(base,"assets"))
  // Each language catalog is its own lazily loaded chunk; it is counted apart so adding a language does not eat the budget.
  const catalogs=new Set(readdirSync(resolve("src/locales")).filter(file=>file.endsWith(".json")).map(file=>file.slice(0,-5)))
  const isCatalog=(file:string)=>catalogs.has(file.replace(/-[\w-]{8}\.min\.js$/,""))
  const optional=new Set(["report-plugins","settings-plugins"].map(name=>manifest["src/components/"+name+".ts"]?.file))
  if([...optional].some(file=>file && Object.values(pageResults).some(page=>page.js.files.includes(file))))throw new Error("Plugin code is part of startup")
  return {hashedJS:assets.filter(file=>file.endsWith(".js")&&!isCatalog(file)&&!optional.has("assets/"+file)).length,catalogJS:assets.filter(isCatalog).length,hashedCSS:assets.filter(file=>file.endsWith(".css")).length,pages:pageResults}
}
const after=inspect(directory)
for(const [page,value] of Object.entries(after.pages)){
  if(value.js.files.length>4)throw new Error(`${page}: ${value.js.files.length} startup scripts exceeds the 4-file budget`)
  if(value.css.files.length>1)throw new Error(`${page}: ${value.css.files.length} startup stylesheets exceeds the 1-file budget`)
  if(value.js.files.some(file=>!file.endsWith(".min.js"))||value.css.files.some(file=>!file.endsWith(".min.css")))throw new Error(`${page}: an unminified asset is referenced`)
  if(value.js.files.some(file=>/mapbox|cn2t|chinese-conversion/.test(file)))throw new Error(`${page}: an optional map or conversion module became eager`)
  if(value.js.gzipBytes>512_000||value.css.gzipBytes>65_536)throw new Error(`${page}: compressed startup size budget exceeded`)
}
if(after.hashedJS>12||after.hashedCSS>2)throw new Error("Unexpected extra production chunks")
const result={before:baseline?inspect(resolve(baseline)):undefined,after,
  notes:["Counts include the blocking theme bootstrap. Locale and optional map modules load on demand.","Traditional Chinese additionally needs its conversion module; external map providers have their own requests.","Production route grouping trades a modest JavaScript payload increase for fewer requests; see exact compressed sizes."]}
if(output)writeFileSync(output,JSON.stringify(result,null,2)+"\n")
console.log(JSON.stringify({hashedJS:after.hashedJS,hashedCSS:after.hashedCSS,pages:Object.fromEntries(Object.entries(after.pages).map(([page,value])=>[page,{js:value.js.files.length,css:value.css.files.length,jsGzip:value.js.gzipBytes,cssGzip:value.css.gzipBytes}]))}))
