import { describe, expect, test } from "bun:test"
import { computeChannelSlices } from "../src/lib/channel-donut"

describe("computeChannelSlices", () => {
  test("returns empty array when no channels have positive values", () => {
    expect(computeChannelSlices([])).toEqual([])
    expect(computeChannelSlices([{ name: "direct", value: 0 }])).toEqual([])
  })

  test("renders a full circle for a single active channel", () => {
    const slices = computeChannelSlices([{ name: "direct", value: 42 }])
    expect(slices).toHaveLength(1)
    expect(slices[0].isFullCircle).toBe(true)
    expect(slices[0].pct).toBe(100)
    expect(slices[0].endDeg - slices[0].startDeg).toBe(360)
  })

  test("sorts descending, preserves exact pct, and clamps tiny slices to >= 4 deg within 360 deg", () => {
    const slices = computeChannelSlices([
      { name: "paid_search", value: 1 },
      { name: "direct", value: 500 },
      { name: "ai", value: 249 },
      { name: "organic_search", value: 250 },
    ])

    expect(slices.map(s => s.name)).toEqual(["direct", "organic_search", "ai", "paid_search"])

    const pctSum = slices.reduce((sum, s) => sum + s.pct, 0)
    expect(Math.abs(pctSum - 100)).toBeLessThan(1e-9)

    const tiny = slices.find(s => s.name === "paid_search")!
    expect(tiny.pct).toBeCloseTo(0.1, 4)
    expect(tiny.endDeg - tiny.startDeg).toBeGreaterThanOrEqual(4)

    const totalDeg = slices.reduce((sum, s) => sum + (s.endDeg - s.startDeg), 0)
    expect(totalDeg).toBeCloseTo(360, 6)

    for (const slice of slices) {
      expect(slice.isFullCircle).toBe(false)
      expect(slice.pathD.startsWith("M ")).toBe(true)
      expect(slice.pathD.endsWith(" Z")).toBe(true)
    }
  })
})
