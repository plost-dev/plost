import { readFileSync, writeFileSync } from "node:fs"
import { resolve } from "node:path"
import postcss from "postcss"
import { transform } from "lightningcss"

const base=resolve(import.meta.dir,"..")
const original=readFileSync(resolve(base,"vendor/fontawesome/fontawesome.full.css"),"utf8")
const component=readFileSync(resolve(base,"src/components/UIIcon.tsx"),"utf8")
const block=(name:string)=>component.match(new RegExp(`const ${name}:[\\s\\S]*?= \\{([\\s\\S]*?)\\n\\}`))?.[1] || ""
const names=[...new Set([...block("icons").matchAll(/:\s*"([^"]+)"/g),...block("brands").matchAll(/:\s*"([^"]+)"/g)].map(match=>match[1]))].sort()
if(names.length<50)throw new Error("Unable to read UIIcon's icon inventory")
const needed=new Set(["fa-regular","fa-solid","fa-brands",...names.map(name=>`fa-${name}`)])
const allClasses=new Set([...original.matchAll(/\.((?:fa|fab|far|fas)[a-z0-9-]*)/g)].map(match=>match[1]))
const unused=[...allClasses].filter(name=>!needed.has(name))
const faces=["fa-regular-400.woff2","fa-solid-900.woff2","fa-brands-400.woff2"]
const tree=postcss.parse(original)
tree.walkAtRules(rule=>{
  if(rule.name.endsWith("keyframes"))rule.remove()
  if(rule.name==="font-face"&&!faces.some(face=>rule.toString().includes(face)))rule.remove()
})
const glyphs:Record<string,string>={}
tree.walkRules(rule=>{rule.walkDecls("--fa",decl=>{
  for(const name of names)if(rule.selector.split(",").includes(`.fa-${name}`))glyphs[name]=decl.value
})})
const missing=names.filter(name=>!glyphs[name])
if(missing.length)throw new Error(`Font Awesome is missing: ${missing.join(", ")}`)
// Keep the upstream geometry, metrics, font data and license; remove only unused CSS symbols.
const {code}=transform({filename:"icons.css",code:Buffer.from(tree.toString()),minify:true,unusedSymbols:unused})
const css=code.toString().replaceAll(/url\(\.?\/?(fa-[^)]+\.woff2)\)/g,'url("/icons/$1")')+"\n"
const files=["src/styles/icons.css","public/icons/fontawesome.css"]
if(process.argv.includes("--check")){
  for(const file of files)if(readFileSync(resolve(base,file),"utf8")!==css)throw new Error(`${file} needs bun run icons:build`)
}else for(const file of files)writeFileSync(resolve(base,file),css)
console.log(`Icons: ${names.length} glyph names; CSS ${Buffer.byteLength(original)} → ${Buffer.byteLength(css)} bytes`)
