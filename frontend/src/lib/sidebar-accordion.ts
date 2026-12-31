export type SidebarGroupId = "site" | "system" | "account"

export const SYSTEM_SETTINGS_PAGES = [
  { to: "/settings/plugins", label: "插件管理" },
  { to: "/settings/appearance", label: "界面外观" },
  { to: "/settings/map", label: "访客地图" },
  { to: "/settings/geoip", label: "IP 数据库" },
  { to: "/settings/notifications", label: "通知推送" },
  { to: "/settings/ai", label: "AI 模型" },
  { to: "/settings/backup", label: "备份与恢复" },
  { to: "/settings/import", label: "数据导入" },
  { to: "/settings/system", label: "系统状态" },
] as const

const SYSTEM_PATHS: ReadonlySet<string> = new Set(SYSTEM_SETTINGS_PAGES.map(item => item.to))

export function resolveSidebarGroup(pathname: string, hasCurrentDomain: boolean): SidebarGroupId {
  if (hasCurrentDomain) return "site"
  return SYSTEM_PATHS.has(pathname) ? "system" : "account"
}

export function stepSidebarGroup(groups: readonly SidebarGroupId[], current: SidebarGroupId, dir: 1 | -1): SidebarGroupId | null {
  const index = groups.indexOf(current)
  if (index < 0) return null
  const next = index + dir
  if (next < 0 || next >= groups.length) return null
  return groups[next]
}
