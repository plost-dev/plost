import {defineConfig} from "vite"
import react from "@vitejs/plugin-react"
import tailwind from "@tailwindcss/vite"
import {existsSync} from "node:fs"
import {join, resolve} from "node:path"
import {fileURLToPath} from "node:url"
const path=(value:string)=>fileURLToPath(new URL(value,import.meta.url))
const referenceSource=process.env.PLOST_REFERENCE_APP?.trim()
if(!referenceSource){
 throw new Error("原版对照需要指定旧版 app 目录：PLOST_REFERENCE_APP=/绝对路径/legacy-workspace/self-hosted/app bun run reference。正式开发和构建不需要此变量。")
}
const referenceApp=resolve(referenceSource)
const original=(value:string)=>join(referenceApp,value)
for(const file of ["src/components/Shell.tsx","src/styles/app.css","src/lib/site-check-view.ts","src/lib/visitor-mode-preference.ts"]){
 if(!existsSync(original(file))){
  throw new Error(`PLOST_REFERENCE_APP 必须指向保留原版源码的 app 目录；缺少 ${file}。`)
 }
}
export default defineConfig({
 root:"reference",publicDir:"../public",
 resolve:{dedupe:["react","react-dom","@tanstack/react-router","d3","topojson-client","mapbox-gl"],alias:{
  "~/lib/mapbox-actions":path("./reference/mapbox-actions.ts"),
  "~/lib/site-check-view":original("src/lib/site-check-view.ts"),
  "~/lib/visitor-mode-preference":original("src/lib/visitor-mode-preference.ts"),
  "~":path("./src"),"@original":original("src"),
 }},
 plugins:[tailwind(),react(),{name:"read-only-reference",configureServer(server){
  server.middlewares.use((req,res,next)=>{
   if(req.url?.startsWith("/api/")&&req.method!=="GET"&&req.method!=="HEAD"){
    res.statusCode=405;res.setHeader("Content-Type","application/json");res.end(JSON.stringify({error:"原版对照页只读，请在 Go 版设置中操作。"}));return
   }
   next()
  })
 }}],
 server:{host:"127.0.0.1",port:3314,fs:{allow:[referenceApp,path(".")]},proxy:{"/api":{target:"http://127.0.0.1:3311",changeOrigin:true}}},
})
