import { useMemo, useState, type CSSProperties } from "react"
import { RowIcon } from "./icons"
import type { ListRow } from "./ui"
import { computeChannelSlices } from "~/lib/channel-donut"
import { numberShort, percentShort } from "~/lib/format"
import { useT } from "~/lib/i18n"
import { reportValueLabel } from "~/lib/report-values"

export function ChannelPieChart({
  rows,
  onPick,
}: {
  rows: ListRow[]
  onPick?: (name: string) => void
}) {
  const { t, locale } = useT()
  const [activeName, setActiveName] = useState<string | null>(null)

  const slices = useMemo(() => computeChannelSlices(rows), [rows])
  const total = useMemo(() => slices.reduce((sum, s) => sum + s.value, 0), [slices])
  const activeSlice = activeName ? slices.find(s => s.name === activeName) ?? null : null

  if (slices.length === 0) {
    return (
      <div className="report-list-empty flex h-full w-full flex-col justify-center" style={{ "--report-empty-height": "356px" } as CSSProperties}>
        <div className="mx-auto max-w-full px-4 text-center text-sm font-medium text-gray-500">{t("暂无数据")}</div>
      </div>
    )
  }

  return (
    <div className="channel-donut-layout">
      <div className="channel-donut-stage">
        <svg viewBox="0 0 220 220" className="channel-donut-svg" role="img" aria-label={t("渠道分布")}>
          {slices.map(slice => {
            const label = reportValueLabel("channel", slice.name, locale)
            const isActive = activeSlice?.name === slice.name
            const isDimmed = !!activeSlice && !isActive
            const cls = `channel-donut-slice${isActive ? " is-active" : ""}${isDimmed ? " is-dimmed" : ""}${onPick ? " cursor-pointer" : ""}`
            if (slice.isFullCircle) {
              return (
                <circle
                  key={slice.name}
                  cx={110}
                  cy={110}
                  r={72}
                  fill="none"
                  stroke={slice.color}
                  strokeWidth={32}
                  className={cls}
                  tabIndex={onPick ? 0 : undefined}
                  role={onPick ? "button" : undefined}
                  aria-label={`${label} ${numberShort(slice.value)} (${percentShort(slice.pct)})`}
                  onMouseEnter={() => setActiveName(slice.name)}
                  onMouseLeave={() => setActiveName(null)}
                  onFocus={() => setActiveName(slice.name)}
                  onBlur={() => setActiveName(null)}
                  onClick={onPick ? () => onPick(slice.name) : undefined}
                  onKeyDown={onPick ? e => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault()
                      onPick(slice.name)
                    }
                  } : undefined}
                />
              )
            }
            return (
              <path
                key={slice.name}
                d={slice.pathD}
                fill={slice.color}
                className={cls}
                tabIndex={onPick ? 0 : undefined}
                role={onPick ? "button" : undefined}
                aria-label={`${label} ${numberShort(slice.value)} (${percentShort(slice.pct)})`}
                onMouseEnter={() => setActiveName(slice.name)}
                onMouseLeave={() => setActiveName(null)}
                onFocus={() => setActiveName(slice.name)}
                onBlur={() => setActiveName(null)}
                onClick={onPick ? () => onPick(slice.name) : undefined}
                onKeyDown={onPick ? e => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault()
                    onPick(slice.name)
                  }
                } : undefined}
              />
            )
          })}
        </svg>
        <div className="channel-donut-center" aria-hidden="true">
          {activeSlice ? (
            <>
              <strong className="tabular-nums">{percentShort(activeSlice.pct)}</strong>
              <span className="channel-donut-center-label">{reportValueLabel("channel", activeSlice.name, locale)}</span>
              <span className="channel-donut-center-sub tabular-nums">
                {numberShort(activeSlice.value)} {t("访客")}
              </span>
            </>
          ) : (
            <>
              <strong className="tabular-nums">{numberShort(total)}</strong>
              <span className="channel-donut-center-label">{t("总访客")}</span>
            </>
          )}
        </div>
      </div>

      <div className="channel-donut-legend" role="list">
        {slices.map(slice => {
          const label = reportValueLabel("channel", slice.name, locale)
          const isActive = activeSlice?.name === slice.name
          const isDimmed = !!activeSlice && !isActive
          return (
            <button
              key={slice.name}
              type="button"
              className={`squircle channel-donut-item${isActive ? " is-active" : ""}${isDimmed ? " is-dimmed" : ""}`}
              onMouseEnter={() => setActiveName(slice.name)}
              onMouseLeave={() => setActiveName(null)}
              onFocus={() => setActiveName(slice.name)}
              onBlur={() => setActiveName(null)}
              onClick={onPick ? () => onPick(slice.name) : undefined}
            >
              <span className="channel-donut-dot" style={{ backgroundColor: slice.color }} aria-hidden="true" />
              <span className="report-value-icon"><RowIcon kind="channel" name={slice.name} /></span>
              <span className="min-w-0 flex-1 truncate text-start font-medium text-gray-800">{label}</span>
              <span className="shrink-0 text-xs font-medium text-gray-700 tabular-nums">{numberShort(slice.value)}</span>
              <span className="w-11 shrink-0 text-end text-xs text-gray-500 tabular-nums">{percentShort(slice.pct)}</span>
            </button>
          )
        })}
      </div>
    </div>
  )
}
