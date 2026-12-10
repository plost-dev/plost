import { useEffect, useMemo, useState } from "react"
import { ActionButton } from "~/components/ActionButton"
import { isDateRange } from "~/lib/date-time"
import { intlLocale, useT } from "~/lib/i18n"
import {
  buildMonthGrid,
  calendarRangeForPeriod,
  parseDate,
  PERIOD_LABEL,
  siteTodayIso,
  type Period,
} from "~/lib/range"

export const PRESET_PERIODS: ReadonlyArray<Period> = [
  "today",
  "yesterday",
  "realtime",
  "24h",
  "7d",
  "28d",
  "91d",
  "month",
  "last_month",
  "year",
  "12mo",
  "all",
]

const SHOWN_HINT_PERIODS: ReadonlySet<Period> = new Set([
  "today",
  "yesterday",
  "24h",
  "7d",
  "month",
  "year",
])

function formatDisplayDate(iso: string, locale: string) {
  try {
    return new Intl.DateTimeFormat(intlLocale(locale), {
      weekday: "short",
      day: "numeric",
      month: "short",
      year: "numeric",
    }).format(parseDate(iso))
  } catch {
    return iso
  }
}

export function PeriodPicker({
  open,
  period,
  from,
  to,
  timezone,
  hints,
  onSelectPreset,
  onApplyCustom,
  onClose,
}: {
  open: boolean
  period: Period
  from?: string
  to?: string
  timezone?: string
  hints: Partial<Record<Period, string>>
  onSelectPreset: (period: Period) => void
  onApplyCustom: (from: string, to: string) => void
  onClose: () => void
}) {
  const { t, locale } = useT()
  const todayIso = siteTodayIso(timezone)
  const initial = useMemo(
    () => calendarRangeForPeriod(period, from, to, todayIso),
    [period, from, to, todayIso],
  )
  const initialEnd = useMemo(() => parseDate(initial.to), [initial.to])

  const [draftFrom, setDraftFrom] = useState(initial.from)
  const [draftTo, setDraftTo] = useState(initial.to)
  const [hoverIso, setHoverIso] = useState<string | null>(null)
  const [pickingEnd, setPickingEnd] = useState(false)
  const [hasCustomDraft, setHasCustomDraft] = useState(false)
  const [viewYear, setViewYear] = useState(initialEnd.getFullYear())
  const [viewMonth, setViewMonth] = useState(initialEnd.getMonth())

  useEffect(() => {
    setDraftFrom(initial.from)
    setDraftTo(initial.to)
    setHoverIso(null)
    setPickingEnd(false)
    setHasCustomDraft(false)
    setViewYear(initialEnd.getFullYear())
    setViewMonth(initialEnd.getMonth())
  }, [open, initial.from, initial.to, initialEnd])

  const previewFrom = pickingEnd && hoverIso ? (hoverIso < draftFrom ? hoverIso : draftFrom) : draftFrom
  const previewTo = pickingEnd && hoverIso ? (hoverIso < draftFrom ? draftFrom : hoverIso) : draftTo

  const todayDate = parseDate(todayIso)
  const canPrev = viewYear > 2018 || viewMonth > 0
  const canNext = viewYear < todayDate.getFullYear() || (viewYear === todayDate.getFullYear() && viewMonth < todayDate.getMonth())

  function goPrev() {
    if (!canPrev) return
    if (viewMonth === 0) {
      setViewYear(y => y - 1)
      setViewMonth(11)
    } else {
      setViewMonth(m => m - 1)
    }
  }

  function goNext() {
    if (!canNext) return
    if (viewMonth === 11) {
      setViewYear(y => y + 1)
      setViewMonth(0)
    } else {
      setViewMonth(m => m + 1)
    }
  }

  function handleDayClick(iso: string) {
    if (iso > todayIso) return
    if (!pickingEnd) {
      setDraftFrom(iso)
      setDraftTo(iso)
      setPickingEnd(true)
      setHasCustomDraft(true)
      setHoverIso(null)
      return
    }
    const [start, end] = iso < draftFrom ? [iso, draftFrom] : [draftFrom, iso]
    setDraftFrom(start)
    setDraftTo(end)
    setPickingEnd(false)
    setHasCustomDraft(true)
    setHoverIso(null)
  }

  const monthHeading = useMemo(
    () => new Intl.DateTimeFormat(intlLocale(locale), { year: "numeric", month: "long" }).format(new Date(viewYear, viewMonth, 1)),
    [locale, viewYear, viewMonth],
  )
  const weekdays = useMemo(() => {
    const fmt = new Intl.DateTimeFormat(intlLocale(locale), { weekday: "short" })
    // 2026-01-04 is Sunday, anchoring Sunday..Saturday headings across locales.
    return Array.from({ length: 7 }, (_, i) => fmt.format(new Date(2026, 0, 4 + i)))
  }, [locale])
  const cells = useMemo(() => buildMonthGrid(viewYear, viewMonth), [viewYear, viewMonth])

  return (
    <div className="period-picker" role="group" aria-label={t("时间范围")}>
      <div className="period-picker-presets">
        {PRESET_PERIODS.map((id) => {
          const active = !hasCustomDraft && period === id
          const hint = SHOWN_HINT_PERIODS.has(id) ? hints[id] : undefined
          return (
            <button
              key={id}
              type="button"
              aria-pressed={active}
              className="squircle period-preset-btn"
              onClick={() => onSelectPreset(id)}
            >
              <span className="truncate">{t(PERIOD_LABEL[id])}</span>
              {hint ? <kbd className="squircle period-preset-kbd">{hint}</kbd> : null}
            </button>
          )
        })}
      </div>

      <div className="period-picker-calendar">
        <div className="period-cal-head">
          <button
            type="button"
            className="squircle period-cal-nav"
            aria-label={t("上一页")}
            disabled={!canPrev}
            onClick={goPrev}
          >
            <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path d="M10 3.5L5.5 8L10 12.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
          </button>
          <span className="period-cal-month">{monthHeading}</span>
          <button
            type="button"
            className="squircle period-cal-nav"
            aria-label={t("下一页")}
            disabled={!canNext}
            onClick={goNext}
          >
            <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path d="M6 3.5L10.5 8L6 12.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
          </button>
        </div>

        <div className="period-cal-weekdays" aria-hidden="true">
          {weekdays.map((day, idx) => <span key={idx}>{day}</span>)}
        </div>

        <div className="period-cal-grid" onPointerLeave={() => setHoverIso(null)}>
          {cells.map((cell, idx) => {
            if (!cell) return <span key={`empty-${idx}`} aria-hidden="true" />
            const disabled = cell.iso > todayIso
            const inRange = cell.iso >= previewFrom && cell.iso <= previewTo
            const edge = cell.iso === previewFrom || cell.iso === previewTo
            return (
              <button
                key={cell.iso}
                type="button"
                disabled={disabled}
                aria-label={cell.iso}
                aria-pressed={edge}
                data-in-range={inRange || undefined}
                data-edge={edge || undefined}
                data-today={cell.iso === todayIso || undefined}
                className="squircle period-cal-day"
                onPointerEnter={() => { if (pickingEnd && !disabled) setHoverIso(cell.iso) }}
                onClick={() => handleDayClick(cell.iso)}
              >
                {cell.day}
              </button>
            )
          })}
        </div>

        <div className="squircle period-cal-summary">
          <div className="period-cal-summary-row">
            <span className="period-cal-summary-label">{t("开始日期")}:</span>
            <span>{formatDisplayDate(previewFrom, locale)}</span>
          </div>
          <div className="period-cal-summary-row">
            <span className="period-cal-summary-label">{t("结束日期")}:</span>
            <span>{formatDisplayDate(previewTo, locale)}</span>
          </div>
        </div>

        <ActionButton
          type="button"
          className="btn btn-primary period-cal-apply w-full"
          disabled={!isDateRange(previewFrom, previewTo)}
          onClick={() => {
            if (hasCustomDraft || period === "custom") onApplyCustom(draftFrom, draftTo)
            else onClose()
          }}
        >
          {t("应用")}
        </ActionButton>
      </div>
    </div>
  )
}
