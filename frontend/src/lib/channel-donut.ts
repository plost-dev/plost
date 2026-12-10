export const CHANNEL_COLORS: Record<string, string> = {
  direct: "#3b82f6",
  organic_search: "#10b981",
  ai: "#6366f1",
  organic_social: "#ec4899",
  referral: "#f59e0b",
  paid_search: "#f97316",
  paid_social: "#f43f5e",
  email: "#14b8a6",
  display: "#a855f7",
  affiliate: "#84cc16",
  other: "#94a3b8",
}

const FALLBACK_COLORS = [
  "#3b82f6",
  "#10b981",
  "#6366f1",
  "#ec4899",
  "#f59e0b",
  "#f97316",
  "#14b8a6",
  "#a855f7",
]

export function channelColor(name: string, index: number): string {
  return CHANNEL_COLORS[name] ?? FALLBACK_COLORS[index % FALLBACK_COLORS.length]
}

export type ChannelSlice = {
  name: string
  value: number
  pct: number
  color: string
  startDeg: number
  endDeg: number
  isFullCircle: boolean
  pathD: string
}

const MIN_DEG = 4
const GAP_DEG = 1.4

function polar(cx: number, cy: number, r: number, deg: number): [number, number] {
  const rad = (deg * Math.PI) / 180
  return [cx + r * Math.cos(rad), cy + r * Math.sin(rad)]
}

function annularSectorPath(
  cx: number,
  cy: number,
  outerR: number,
  innerR: number,
  startDeg: number,
  endDeg: number,
): string {
  const sweep = endDeg - startDeg
  if (sweep <= 0) return ""
  const gap = Math.min(GAP_DEG, sweep * 0.25)
  const a0 = startDeg + gap / 2
  const a1 = endDeg - gap / 2
  const drawn = a1 - a0
  const largeArc = drawn > 180 ? 1 : 0
  const [ox0, oy0] = polar(cx, cy, outerR, a0)
  const [ox1, oy1] = polar(cx, cy, outerR, a1)
  const [ix1, iy1] = polar(cx, cy, innerR, a1)
  const [ix0, iy0] = polar(cx, cy, innerR, a0)
  return [
    `M ${ox0.toFixed(2)} ${oy0.toFixed(2)}`,
    `A ${outerR} ${outerR} 0 ${largeArc} 1 ${ox1.toFixed(2)} ${oy1.toFixed(2)}`,
    `L ${ix1.toFixed(2)} ${iy1.toFixed(2)}`,
    `A ${innerR} ${innerR} 0 ${largeArc} 0 ${ix0.toFixed(2)} ${iy0.toFixed(2)}`,
    "Z",
  ].join(" ")
}

export function computeChannelSlices(
  rows: ReadonlyArray<{ name: string; value: number }>,
  cx = 110,
  cy = 110,
  outerR = 88,
  innerR = 56,
): ChannelSlice[] {
  const filtered = rows
    .filter(r => Number(r.value) > 0)
    .map((r, i) => ({ name: r.name, value: Number(r.value), origIndex: i }))
    .sort((a, b) => (b.value !== a.value ? b.value - a.value : a.origIndex - b.origIndex))

  if (filtered.length === 0) return []
  const total = filtered.reduce((sum, r) => sum + r.value, 0)
  if (total <= 0) return []

  if (filtered.length === 1) {
    const only = filtered[0]
    return [
      {
        name: only.name,
        value: only.value,
        pct: 100,
        color: channelColor(only.name, 0),
        startDeg: -90,
        endDeg: 270,
        isFullCircle: true,
        pathD: "",
      },
    ]
  }

  const minSweep = filtered.length * MIN_DEG < 360 ? MIN_DEG : 360 / filtered.length
  const sweeps = new Array<number>(filtered.length).fill(0)
  const locked = new Array<boolean>(filtered.length).fill(false)

  // Fixpoint pass ensures tiny non-zero channels stay legible (>= minSweep) while larger slices share the remainder proportionally.
  for (;;) {
    let lockedDeg = 0
    let unlockedValue = 0
    for (let i = 0; i < filtered.length; i++) {
      if (locked[i]) lockedDeg += sweeps[i]
      else unlockedValue += filtered[i].value
    }
    const avail = Math.max(0, 360 - lockedDeg)
    let newlyLocked = false
    for (let i = 0; i < filtered.length; i++) {
      if (locked[i]) continue
      const candidate = unlockedValue > 0 ? (filtered[i].value / unlockedValue) * avail : 0
      if (candidate < minSweep) {
        sweeps[i] = minSweep
        locked[i] = true
        newlyLocked = true
      } else {
        sweeps[i] = candidate
      }
    }
    if (!newlyLocked) break
  }

  let cursor = -90
  return filtered.map((row, idx) => {
    const sweep = sweeps[idx]
    const startDeg = cursor
    const endDeg = cursor + sweep
    cursor = endDeg
    return {
      name: row.name,
      value: row.value,
      pct: (row.value / total) * 100,
      color: channelColor(row.name, idx),
      startDeg,
      endDeg,
      isFullCircle: false,
      pathD: annularSectorPath(cx, cy, outerR, innerR, startDeg, endDeg),
    }
  })
}
