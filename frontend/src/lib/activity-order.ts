export type ActivityOrder = "desc" | "asc"

export function activityTimestamp(value: string) {
  return new Date(value.includes("T") ? value : value.replace(" ", "T") + "Z")
}

/** Sort the entire loaded result before pagination, without mutating the loader's rows. */
export function orderActivityRows<T extends { time: string }>(rows: readonly T[], order: ActivityOrder): T[] {
  return [...rows].sort((a, b) => {
    const first = activityTimestamp(a.time).getTime(), second = activityTimestamp(b.time).getTime()
    if (Number.isNaN(first)) return Number.isNaN(second) ? 0 : 1
    if (Number.isNaN(second)) return -1
    return order === "asc" ? first - second : second - first
  })
}
