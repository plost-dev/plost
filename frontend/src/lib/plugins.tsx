import { createContext, useContext, useEffect, useState, type ReactNode } from "react"
import { Navigate } from "@tanstack/react-router"
import { rpc } from "./rpc"
import { useT } from "./i18n"

export type PluginChange = boolean | "install" | "uninstall"
type PluginSettings = {enabled: Record<string, boolean>; sites: Record<string, string[]>}
const Context = createContext<{config: PluginSettings; save: (plugin:string,change:PluginChange,domain:string)=>Promise<void>} | null>(null)

export function usePlugins() {
  const state = useContext(Context)
  if (!state) throw new Error("Missing plugin settings")
  return state
}

const routes: Record<string,string> = {
  "/settings/notifications":"notifications", "/settings/import":"import",
  "/settings/map":"maps", "/settings/ai":"ai",
}
export function available(config: PluginSettings, path: string, domain?: string) {
  if (domain && path.endsWith("/settings/seo")) return !!config.sites[domain]?.includes("seo")
  return !routes[path] || !!config.enabled[routes[path]]
}

export function PluginProvider({children}: {children:ReactNode}) {
  const { t } = useT()
  const [config, setConfig] = useState<PluginSettings>()
  const [error, setError] = useState(false)
  useEffect(() => {
    const controller = new AbortController()
    rpc<PluginSettings>("/api/plugins","GET",undefined,controller.signal)
      .then(setConfig,()=>{if(!controller.signal.aborted)setError(true)})
    return () => controller.abort()
  },[])
  if (error) return <p role="alert">{t("插件设置加载失败，请刷新重试。")}</p>
  if (!config) return null
  async function save(plugin:string,change:PluginChange,domain:string) {
    const body=typeof change==="boolean" ? {plugin,enabled:change,domain} : {plugin,action:change}
    setConfig(await rpc<PluginSettings>("/api/plugins","PUT",body))
  }
  return <Context.Provider value={{config,save}}>{children}</Context.Provider>
}

export function PluginOutlet({path,domain,children}:{path:string;domain?:string;children:ReactNode}) {
  const {config}=usePlugins()
  return available(config,path,domain) ? children : <Navigate to="/settings/plugins" replace />
}
