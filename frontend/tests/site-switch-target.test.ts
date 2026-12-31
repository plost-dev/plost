import { expect, test } from "bun:test"
import { pageTitle } from "../src/lib/page-title"
import { compactDashSearch } from "../src/lib/range"
import {
  activityRouteTo,
  normalizeActivityWindow,
  siteSwitchTarget,
  type ActivityWindow,
  type SiteSettingsRouteTo,
} from "../src/lib/site-switch-target"

test("activity site changes retain the log route and each static time range path", () => {
  for (const window of ["30m", "24h", "7d"] as ActivityWindow[]) {
    expect(siteSwitchTarget("second.example.com", window)).toEqual({
      to: `/sites/$domain/activity/${window}`,
      params: { domain: "second.example.com" },
    })
  }
})

test("settings site changes retain each static settings route", () => {
  const routes: SiteSettingsRouteTo[] = [
    "/sites/$domain/settings",
    "/sites/$domain/settings/visibility",
    "/sites/$domain/settings/installation",
    "/sites/$domain/settings/seo",
    "/sites/$domain/settings/danger-zone",
  ]
  for (const route of routes) {
    expect(siteSwitchTarget("second.example.com", undefined, route)).toEqual({
      to: route,
      params: { domain: "second.example.com" },
    })
  }
})

test("statistics site changes keep the existing statistics destination", () => {
  expect(siteSwitchTarget("second.example.com")).toEqual({ to: "/sites/$domain", params: { domain: "second.example.com" } })
})

test("domains stay route parameters rather than being interpolated into a raw URL", () => {
  expect(siteSwitchTarget("例子.example", "7d").params).toEqual({ domain: "例子.example" })
})

test("activity window normalizer and route helper map static windows cleanly", () => {
  expect(normalizeActivityWindow("30m")).toBe("30m")
  expect(normalizeActivityWindow("7d")).toBe("7d")
  expect(normalizeActivityWindow("24h")).toBe("24h")
  expect(normalizeActivityWindow("unknown")).toBe("24h")
  expect(normalizeActivityWindow(undefined)).toBe("24h")

  expect(activityRouteTo("30m")).toBe("/sites/$domain/activity/30m")
  expect(activityRouteTo("24h")).toBe("/sites/$domain/activity/24h")
  expect(activityRouteTo("7d")).toBe("/sites/$domain/activity/7d")
})

test("pageTitle recognizes static activity window paths and rejects invalid suffixes", () => {
  expect(pageTitle("/sites/pureip.io/activity/30m", "zh-CN")).toBe("活动日志 | Plost")
  expect(pageTitle("/sites/pureip.io/activity/24h", "zh-CN")).toBe("活动日志 | Plost")
  expect(pageTitle("/sites/pureip.io/activity/7d", "zh-CN")).toBe("活动日志 | Plost")
  expect(pageTitle("/sites/pureip.io/activity/foo", "zh-CN")).toBe("页面不存在 | Plost")
})

test("pageTitle recognizes static settings paths and rejects invalid suffixes", () => {
  expect(pageTitle("/sites/pureip.io/settings", "zh-CN")).toBe("站点设置 | Plost")
  for (const sub of ["visibility", "installation", "seo", "danger-zone"]) {
    expect(pageTitle(`/sites/pureip.io/settings/${sub}`, "zh-CN")).toBe("站点设置 | Plost")
  }
  expect(pageTitle("/sites/pureip.io/settings/invalid", "zh-CN")).toBe("页面不存在 | Plost")
})

test("compactDashSearch strips default period and empty filter values for clean URLs", () => {
  expect(compactDashSearch({ period: "24h", source: "", page: "" })).toEqual({})
  expect(compactDashSearch({ period: "7d", source: "", browser: "Chrome" })).toEqual({
    period: "7d",
    browser: "Chrome",
  })
})
