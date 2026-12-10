import { geoEquirectangular, type GeoPermissibleObjects } from "d3"

export const FLAT_MAP_ROTATE: [number, number] = [-150, 0]

/** Projects the flat dotted world map starting from Europe/Africa on the left, Asia/Oceania in the center, and Americas on the right. */
export function createOverviewFlatProjection(width: number, height: number) {
  return geoEquirectangular()
    .rotate(FLAT_MAP_ROTATE)
    .fitExtent(
      [[12, 68], [width - 12, height - 16]],
      { type: "MultiPoint", coordinates: [[-24, 75], [150, 0], [-34, -54]] } as GeoPermissibleObjects,
    )
}
