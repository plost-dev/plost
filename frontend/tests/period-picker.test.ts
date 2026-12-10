import { describe, expect, test } from "bun:test"
import { buildMonthGrid, calendarRangeForPeriod } from "../src/lib/range"

describe("calendarRangeForPeriod", () => {
  const today = "2026-12-11"

  test("maps all preset periods and custom bounds to valid calendar ranges", () => {
    expect(calendarRangeForPeriod("today", undefined, undefined, today)).toEqual({
      from: "2026-12-11",
      to: "2026-12-11",
    })
    expect(calendarRangeForPeriod("yesterday", undefined, undefined, today)).toEqual({
      from: "2026-12-10",
      to: "2026-12-10",
    })
    expect(calendarRangeForPeriod("realtime", undefined, undefined, today)).toEqual({
      from: "2026-12-11",
      to: "2026-12-11",
    })
    expect(calendarRangeForPeriod("24h", undefined, undefined, today)).toEqual({
      from: "2026-12-10",
      to: "2026-12-11",
    })
    expect(calendarRangeForPeriod("7d", undefined, undefined, today)).toEqual({
      from: "2026-12-05",
      to: "2026-12-11",
    })
    expect(calendarRangeForPeriod("28d", undefined, undefined, today)).toEqual({
      from: "2026-11-14",
      to: "2026-12-11",
    })
    expect(calendarRangeForPeriod("month", undefined, undefined, today)).toEqual({
      from: "2026-12-01",
      to: "2026-12-11",
    })
    expect(calendarRangeForPeriod("last_month", undefined, undefined, today)).toEqual({
      from: "2026-11-01",
      to: "2026-11-30",
    })
    expect(calendarRangeForPeriod("custom", "2026-11-12", "2026-12-11", today)).toEqual({
      from: "2026-11-12",
      to: "2026-12-11",
    })
  })
})

describe("buildMonthGrid", () => {
  test("builds December 2026 Sunday-first grid with 2 leading blanks and 31 days", () => {
    const grid = buildMonthGrid(2026, 11)
    expect(grid).toHaveLength(33)
    expect(grid[0]).toBeNull()
    expect(grid[1]).toBeNull()
    expect(grid[2]).toEqual({ iso: "2026-12-01", day: 1 })
    expect(grid[32]).toEqual({ iso: "2026-12-31", day: 31 })
  })
})
