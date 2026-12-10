import { useId } from "react"
import { ActionButton } from "./ActionButton"

/** Dual-sparkle AI emblem badge shown ahead of AI diagnostic titles. */
export function AISparkleBadge({ size = "md" }: { size?: "sm" | "md" }) {
  const iconPx = size === "sm" ? 13 : 15
  return (
    <span className={size === "sm" ? "ai-badge-icon is-sm" : "ai-badge-icon"} aria-hidden="true">
      <svg
        width={iconPx}
        height={iconPx}
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.9"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        <path d="M10.5 3.5l1.6 4.8 4.8 1.6-4.8 1.6-1.6 4.8-1.6-4.8-4.8-1.6 4.8-1.6z" />
        <path d="M18.2 14.2l.8 2.3 2.3.8-2.3.8-.8 2.3-.8-2.3-2.3-.8 2.3-.8z" />
      </svg>
    </span>
  )
}

/** Iridescent dual-ribbon animated SVG wave shown while AI analysis runs. */
export function AIWaveIndicator() {
  const rawId = useId()
  const gradId = `ai-wave-${rawId.replace(/[^a-zA-Z0-9_-]/g, "")}`
  return (
    <span className="ai-wave-mask" aria-hidden="true">
      <svg width="24" height="14" viewBox="0 0 24 14" fill="none">
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="24" y2="0" gradientUnits="userSpaceOnUse">
            <stop offset="0%" stopColor="#06b6d4" />
            <stop offset="50%" stopColor="#6366f1" />
            <stop offset="100%" stopColor="#ec4899" />
          </linearGradient>
        </defs>
        <path
          className="ai-wave-track-b"
          d="M0 7 Q4.5 12 9 7 T18 7 T27 7 T36 7 T45 7"
          stroke={`url(#${gradId})`}
          strokeOpacity="0.4"
          strokeWidth="1.5"
          strokeLinecap="round"
        />
        <path
          className="ai-wave-track-a"
          d="M0 7 Q4.5 2 9 7 T18 7 T27 7 T36 7 T45 7"
          stroke={`url(#${gradId})`}
          strokeWidth="1.9"
          strokeLinecap="round"
        />
      </svg>
    </span>
  )
}

/** Primary AI action button that switches to an iridescent wave shimmer state when busy. */
export function AIAnalyzeButton({
  label,
  busyLabel,
  busy,
  disabled,
  onClick,
  className,
}: {
  label: string
  busyLabel: string
  busy: boolean
  disabled?: boolean
  onClick: () => void
  className?: string
}) {
  if (!busy) {
    return (
      <ActionButton type="button" className={className || "btn btn-primary btn-sm"} disabled={disabled} onClick={onClick}>
        {label}
      </ActionButton>
    )
  }
  return (
    <button
      type="button"
      disabled
      aria-busy="true"
      data-variant="ai-analyzing"
      className="squircle ui-action btn btn-sm is-ai-analyzing"
    >
      <AIWaveIndicator />
      <span className="ai-shimmer-text">{busyLabel}</span>
    </button>
  )
}
