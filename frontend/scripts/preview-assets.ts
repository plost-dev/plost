// Read-only production preview. API writes are blocked; existing instance data stays unchanged.
import { resolve } from "node:path"
import { gzipSync } from "node:zlib"
const directory=resolve(process.argv.find(arg=>arg.startsWith("--dir="))?.slice(6)||"../dist/assets-final-check")
const port=Number(process.argv.find(arg=>arg.startsWith("--port="))?.slice(7)||3316)
const compressed=new Map<string,Buffer>()
const observer=`addEventListener('load',()=>setTimeout(()=>{const theme=__QA_THEME__;if(theme)document.documentElement.dataset.theme=theme;const resources=performance.getEntriesByType('resource').filter(r=>/\\.(js|css)(\\?|$)/.test(r.name)&&!r.name.includes('__asset-observer'));const report=document.createElement('script');report.type='application/json';report.id='asset-request-report';report.textContent=JSON.stringify(resources.map(r=>({file:new URL(r.name).pathname,bytes:r.encodedBodySize,transfer:r.transferSize,duration:r.duration})));document.body.append(report)},1800))`
Bun.serve({hostname:"127.0.0.1",port,idleTimeout:120,async fetch(request){
  const url=new URL(request.url)
  if(url.pathname.startsWith("/api/")||url.pathname.startsWith("/favicon/sources/")){
    if(!["GET","HEAD"].includes(request.method))return new Response("Read-only preview",{status:405})
    const headers=new Headers(request.headers);headers.set("Host","127.0.0.1:3313");headers.set("Accept-Encoding","identity")
    return fetch(`http://127.0.0.1:3311${url.pathname}${url.search}`,{method:request.method,headers,redirect:"manual"})
  }
  if(url.pathname==="/__asset-observer.js")return new Response(observer.replace("__QA_THEME__",JSON.stringify(url.searchParams.get("theme")==="dark"?"dark":"")),{headers:{"Content-Type":"application/javascript"}})
  const path=resolve(directory,"."+decodeURIComponent(url.pathname))
  if(!path.startsWith(directory+"/")&&path!==directory)return new Response("Not found",{status:404})
  let file=Bun.file(path)
  if(!await file.exists())file=Bun.file(resolve(directory,"index.html"))
  if(file.type.startsWith("text/html"))return new Response((await file.text()).replace("</body>",`<script src="/__asset-observer.js?theme=${url.searchParams.get("__testTheme")==="dark"?"dark":""}"></script></body>`),{headers:{"Content-Type":"text/html;charset=utf-8","Cache-Control":"no-store"}})
  const headers=new Headers({"Content-Type":file.type,"Cache-Control":"no-store","Vary":"Accept-Encoding"})
  if(request.headers.get("Accept-Encoding")?.includes("gzip")&&file.size>512){
    if(!compressed.has(path))compressed.set(path,gzipSync(Buffer.from(await file.arrayBuffer()),{level:9}))
    headers.set("Content-Encoding","gzip")
    return new Response(compressed.get(path),{headers})
  }
  return new Response(file,{headers})
}})
console.log(`Read-only asset preview: http://127.0.0.1:${port}`)
