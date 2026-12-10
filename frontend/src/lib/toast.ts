import { useSyncExternalStore } from "react"

export type ToastLink = { to: string, match?: string }
export type Toast = { id: number, text: string, tone: "success" | "error", duration: number, link?: ToastLink }

// Short confirmations leave quickly; a sentence that adds a condition stays long enough to read.
const durationFor = (text: string) => text.length > 14 ? 3600 : 2400

let current: Toast | null = null
let nextId = 0
let timer: ReturnType<typeof setTimeout> | undefined
const listeners = new Set<() => void>()
const emit = () => listeners.forEach(listener => listener())
const subscribe = (listener: () => void) => { listeners.add(listener); return () => { listeners.delete(listener) } }

export function hideToast() {
  clearTimeout(timer)
  if (!current) return
  current = null
  emit()
}

/**
 * Shows a short message in the lower end corner; a newer one replaces the one on screen.
 * The text is a translation key, translated when it is drawn, so a language switched at the
 * same moment as the save is reflected in the message.
 */
export function showToast(text: string, tone: Toast["tone"] = "success", link?: ToastLink) {
  const resolvedLink = link ?? (text.includes("AI 模型") ? { to: "/settings/ai", match: "系统设置 → AI 模型" } : undefined)
  const duration = resolvedLink ? Math.max(durationFor(text), 6000) : durationFor(text)
  current = { id: ++nextId, text, tone, duration, link: resolvedLink }
  clearTimeout(timer)
  timer = setTimeout(() => { current = null; emit() }, duration)
  emit()
}

export function useToast() {
  return useSyncExternalStore(subscribe, () => current, () => null)
}
