import { useEffect, useRef, useState } from "react"

export function useClipboardFeedback(resetAfterMs: number) {
  const [status, setStatus] = useState<"idle" | "copied" | "error">("idle")
  const attempt = useRef(0)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => {
    attempt.current++
    clearTimeout(timer.current)
  }, [])

  async function copy(text: string, onError?: () => void) {
    const current = ++attempt.current
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      if (current !== attempt.current) return
      clearTimeout(timer.current)
      setStatus("error")
      onError?.()
      return
    }
    if (current !== attempt.current) return
    clearTimeout(timer.current)
    setStatus("copied")
    timer.current = setTimeout(() => setStatus("idle"), resetAfterMs)
  }

  return { copied: status === "copied", error: status === "error", copy }
}
