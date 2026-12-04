import { readdirSync, readFileSync, writeFileSync } from "node:fs"
import { resolve } from "node:path"
import postcss from "postcss"

const root = resolve(import.meta.dir,"..")
const directory = resolve(root,"src/styles")
const fix = process.argv.includes("--fix")
const files = readdirSync(directory).filter(file=>file.endsWith(".css")).sort()
const sourceFiles = new Bun.Glob("src/**/*.{ts,tsx,css}").scanSync({cwd:root})
const imports = [...sourceFiles].map(file=>({file,text:readFileSync(resolve(root,file),"utf8")}))
const report = files.map(file=>{
  const path=resolve(directory,file), source=readFileSync(path,"utf8"), tree=postcss.parse(source,{from:path})
  const rules=new Map<string,postcss.Rule>(), duplicates:Array<{selector:string;line:number;previousLine:number}>=[]
  let declarations=0
  tree.walkDecls(()=>{declarations++})
  tree.walkRules(rule=>{
    if(!rule.nodes.every(node=>node.type==="decl"||node.type==="comment"))return
    const contexts:string[]=[]
    for(let node=rule.parent;node&&node.type!=="root";node=node.parent)if(node.type==="atrule")contexts.push(`@${node.name} ${node.params}`)
    const key=JSON.stringify([contexts,rule.selector,rule.nodes.filter(node=>node.type==="decl").map(node=>node.type==="decl"?[node.prop,node.value,node.important]:[])])
    const previous=rules.get(key)
    if(previous){
      duplicates.push({selector:rule.selector,line:rule.source?.start?.line||0,previousLine:previous.source?.start?.line||0})
      // The supplied animation recipes stay verbatim; fallback declarations stay untouched everywhere.
      if(fix&&!file.startsWith("motion")&&!file.startsWith("transitions-"))previous.remove()
    }
    rules.set(key,rule)
  })
  if(fix&&duplicates.length&&!file.startsWith("motion")&&!file.startsWith("transitions-"))writeFileSync(path,tree.toString())
  return {file,bytes:Buffer.byteLength(source),lines:source.split("\n").length,declarations,
    importedBy:imports.filter(item=>!item.file.endsWith('/'+file)&&item.text.includes(file)).map(item=>item.file),duplicates}
})
const result={files:report.length,bytes:report.reduce((n,file)=>n+file.bytes,0),duplicateRules:report.reduce((n,file)=>n+file.duplicates.length,0),
  unreferenced:report.filter(file=>file.importedBy.length===0).map(file=>file.file),styles:report}
const destination=process.argv.find(arg=>arg.startsWith("--output="))?.slice(9)
if(destination)writeFileSync(destination,JSON.stringify(result,null,2)+"\n")
console.log(JSON.stringify({files:result.files,bytes:result.bytes,duplicateRules:result.duplicateRules,unreferenced:result.unreferenced}))
