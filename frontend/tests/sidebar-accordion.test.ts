import { expect, test } from "bun:test"
import { resolveSidebarGroup, stepSidebarGroup } from "../src/lib/sidebar-accordion"

test("resolveSidebarGroup maps site, system, and account routes", () => {
  expect(resolveSidebarGroup("/sites/demo.example/settings", true)).toBe("site")
  expect(resolveSidebarGroup("/sites/demo.example/settings/installation", true)).toBe("site")
  expect(resolveSidebarGroup("/settings/plugins", false)).toBe("system")
  expect(resolveSidebarGroup("/settings/appearance", false)).toBe("system")
  expect(resolveSidebarGroup("/settings/system", false)).toBe("system")
  expect(resolveSidebarGroup("/settings", false)).toBe("account")
  expect(resolveSidebarGroup("/settings/security", false)).toBe("account")
  expect(resolveSidebarGroup("/settings/api", false)).toBe("account")
})

test("stepSidebarGroup moves within bounds and stops at edges", () => {
  const withSite = ["site", "system", "account"] as const
  expect(stepSidebarGroup(withSite, "site", -1)).toBeNull()
  expect(stepSidebarGroup(withSite, "site", 1)).toBe("system")
  expect(stepSidebarGroup(withSite, "system", 1)).toBe("account")
  expect(stepSidebarGroup(withSite, "system", -1)).toBe("site")
  expect(stepSidebarGroup(withSite, "account", 1)).toBeNull()

  const noSite = ["system", "account"] as const
  expect(stepSidebarGroup(noSite, "system", -1)).toBeNull()
  expect(stepSidebarGroup(noSite, "system", 1)).toBe("account")
  expect(stepSidebarGroup(noSite, "account", -1)).toBe("system")
  expect(stepSidebarGroup(noSite, "account", 1)).toBeNull()
})
