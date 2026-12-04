import { createHash } from "node:crypto"
import { readFileSync } from "node:fs"
import { fileURLToPath } from "node:url"
import { minifySync } from "rolldown/utils"
import type { Plugin } from "vite"

/** Keep the theme script blocking (no theme flash) and compatible with the strict self-only CSP. */
export function themeBootstrap(): Plugin {
  let filename=""
  return {
    name:"plost-theme-bootstrap",
    apply:"build",
    buildStart(){
      const path=fileURLToPath(new URL("../public/theme.js",import.meta.url))
      this.addWatchFile(path)
      const result=minifySync("theme.js",readFileSync(path,"utf8"),{compress:true,mangle:true})
      if(result.errors.length)throw new Error("Unable to minify the theme bootstrap")
      filename=`assets/theme-${createHash("sha256").update(result.code).digest("hex").slice(0,8)}.min.js`
      this.emitFile({type:"asset",fileName:filename,name:"theme.js",source:result.code})
    },
    transformIndexHtml:{order:"post",handler:html=>html.replace('src="/theme.js"',`src="/${filename}"`)},
  }
}
