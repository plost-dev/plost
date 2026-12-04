import { expect, test } from "bun:test"
import { siteSwitchTarget, type ActivityWindow } from "../src/lib/site-switch-target"

test("activity site changes retain the log route and each selected time range", () => {
  for (const window of ["30m", "24h", "7d"] as ActivityWindow[]) {
    expect(siteSwitchTarget("second.example.com", window)).toEqual({
      to: "/sites/$domain/activity", params: { domain: "second.example.com" }, search: { window },
    })
  }
})

test("statistics site changes keep the existing statistics destination", () => {
  expect(siteSwitchTarget("second.example.com")).toEqual({ to: "/sites/$domain", params: { domain: "second.example.com" } })
})

test("domains stay route parameters rather than being interpolated into a raw URL", () => {
  expect(siteSwitchTarget("例子.example", "7d").params).toEqual({ domain: "例子.example" })
})
