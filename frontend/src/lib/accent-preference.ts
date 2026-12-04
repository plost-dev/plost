import { createBrowserPreference } from "./browser-preference"

export const ACCENT_CHOICES = [
  { value: "purple", label: "紫色" },
  { value: "blue", label: "蓝色" },
  { value: "green", label: "绿色" },
  { value: "black", label: "黑色" },
] as const

export type AccentColor = typeof ACCENT_CHOICES[number]["value"]

const values = ACCENT_CHOICES.map(choice => choice.value)
const favicons: Record<AccentColor, string> = {
  purple: "/favicon.svg?v=6",
  blue: "/favicon-blue.svg?v=6",
  green: "/favicon-green.svg?v=6",
  black: "/favicon-black.svg?v=6",
}

function accentValue(value: unknown): AccentColor {
  return typeof value === "string" && values.includes(value as AccentColor) ? value as AccentColor : "purple"
}

export function readAccentColor(): AccentColor {
  return typeof document === "undefined" ? "purple" : accentValue(document.documentElement.dataset.accent)
}

export function syncAccentFavicon(value: AccentColor = readAccentColor()): void {
  if (typeof document === "undefined") return
  const icon = document.getElementById("app-favicon")
  const href = favicons[accentValue(value)]
  if (icon && icon.getAttribute("href") !== href) icon.setAttribute("href", href)
}

export const { set: setAccentColor, subscribe: subscribeAccentColor } = createBrowserPreference("litestats:accent", accent => {
  document.documentElement.dataset.accent = accent
  syncAccentFavicon(accent)
}, accentValue)
