export type TrafficMetric = "visitors" | "visits" | "pageviews"

export const TRAFFIC_METRICS: ReadonlyArray<{key: TrafficMetric; label: string}> = [
  {key: "visitors", label: "访客"},
  {key: "visits", label: "访问次数"},
  {key: "pageviews", label: "浏览量"},
]
