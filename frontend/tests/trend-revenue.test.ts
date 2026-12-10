import { describe, expect, mock, test } from "bun:test"

describe("computeRevenueBars", () => {
  test("aligns revenue bars with traffic buckets and computes currency axis ticks", async () => {
    await mock.module("../src/lib/i18n", () => ({
      translate: (_locale: string, key: string) => key,
      intlLocale: (locale: string) => locale,
      isChinese: (locale: string) => locale.startsWith("zh"),
    }))
    const { computeRevenueBars, formatCurrencyTick } = await import("../src/lib/trend-chart-math")

    const points = [
      { date: "2026-12-09 00:00:00", values: { visitors: 10, visits: 12, pageviews: 25 } },
      { date: "2026-12-10 00:00:00", values: { visitors: 15, visits: 18, pageviews: 30 } },
      { date: "2026-12-11 00:00:00", values: { visitors: 20, visits: 24, pageviews: 42 } },
    ]
    const revenueSeries = [
      { date: "2026-12-09 00:00:00", value: 49 },
      { date: "2026-12-11 00:00:00", value: 1200 },
    ]
    const layout = computeRevenueBars({
      points,
      revenueSeries,
      x: i => 40 + i * 100,
      baseline: 220,
      innerH: 180,
      slot: 80,
      currency: "USD",
    })

    expect(layout.byIndex).toEqual([49, 0, 1200])
    expect(layout.bars).toHaveLength(2)
    expect(layout.bars[0].index).toBe(0)
    expect(layout.bars[1].index).toBe(2)
    expect(layout.ticks).toHaveLength(3)
    expect(layout.ticks[0].value).toBe(0)
    expect(formatCurrencyTick(1200, "USD")).toBe("$1.2k")
    expect(formatCurrencyTick(500, "EUR")).toBe("€500")
  })

  test("returns empty bars and ticks when no positive revenue exists", async () => {
    const { computeRevenueBars } = await import("../src/lib/trend-chart-math")
    const layout = computeRevenueBars({
      points: [{ date: "2026-12-11 00:00:00", values: { visitors: 5, visits: 6, pageviews: 10 } }],
      revenueSeries: [{ date: "2026-12-11 00:00:00", value: 0 }],
      x: i => 50 + i * 20,
      baseline: 220,
      innerH: 180,
      slot: 40,
    })
    expect(layout.bars).toEqual([])
    expect(layout.ticks).toEqual([])
    expect(layout.byIndex).toEqual([0])
  })
})
