import { describe, expect, test } from "bun:test"
import { createOverviewFlatProjection } from "../src/lib/overview-projection"

describe("createOverviewFlatProjection", () => {
  test("projects Europe on the left, Asia in the center, and Americas on the right within bounds", () => {
    const width = 520
    const height = 216
    const projection = createOverviewFlatProjection(width, height)

    const points = {
      london: projection([-0.1, 51.5]),
      berlin: projection([13.4, 52.5]),
      shanghai: projection([121.5, 31.2]),
      tokyo: projection([139.7, 35.7]),
      sanFrancisco: projection([-122.4, 37.8]),
      newYork: projection([-74.0, 40.7]),
      saoPaulo: projection([-46.6, -23.5]),
    }

    for (const [name, xy] of Object.entries(points)) {
      expect(xy, name).not.toBeNull()
      const [x, y] = xy!
      expect(x).toBeGreaterThanOrEqual(11.9)
      expect(x).toBeLessThanOrEqual(width - 11.9)
      expect(y).toBeGreaterThanOrEqual(67.9)
      expect(y).toBeLessThanOrEqual(height - 15.9)
    }

    expect(points.london![0]).toBeLessThan(points.berlin![0])
    expect(points.berlin![0]).toBeLessThan(points.shanghai![0])
    expect(points.shanghai![0]).toBeLessThan(points.tokyo![0])
    expect(points.tokyo![0]).toBeLessThan(points.sanFrancisco![0])
    expect(points.sanFrancisco![0]).toBeLessThan(points.newYork![0])
    expect(points.newYork![0]).toBeLessThan(points.saoPaulo![0])
  })
})
