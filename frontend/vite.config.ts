import { defineConfig } from "vite"
import { tanstackRouter } from "@tanstack/router-plugin/vite"
import react from "@vitejs/plugin-react"
import tailwind from "@tailwindcss/vite"
import { fileURLToPath, URL } from "node:url"
import { themeBootstrap } from "./scripts/theme-bootstrap.ts"

export default defineConfig(({command})=>({
  resolve: {alias: {"~": fileURLToPath(new URL("./src",import.meta.url))}},
  // Group screens into the application in production; avoid dozens of tiny route chunks.
  plugins: [tanstackRouter({target:"react",autoCodeSplitting:command!=="build"}),tailwind(),react(),themeBootstrap()],
  server:{proxy:{"/api":{target:"http://127.0.0.1:3311",changeOrigin:false},"/favicon/sources":{target:"http://127.0.0.1:3311",changeOrigin:false}}},
  build:{
    outDir:"../internal/plost/web",emptyOutDir:true,assetsInlineLimit:0,manifest:true,
    minify:true,cssMinify:"lightningcss",
    rolldownOptions:{output:{
      entryFileNames:"assets/[name]-[hash].min.js",
      chunkFileNames:"assets/[name]-[hash].min.js",
      assetFileNames:asset=>asset.names.some(name=>name.endsWith(".css"))?"assets/[name]-[hash].min[extname]":"assets/[name]-[hash][extname]",
      // Keep vendor runtime separate; lazy analytics-chunk, settings-chunk, map engine, and locale/conversion modules split naturally via dynamic import().
      codeSplitting:{groups:[{name:"vendor",priority:10,test:/node_modules[\\/](?:react|react-dom|scheduler|@tanstack)[\\/]/},{name:"index",test:/index\.html$|[\\/]src[\\/]components[\\/]HelpHint\.tsx$/,includeDependenciesRecursively:true}]},
    }},
  },
}))
