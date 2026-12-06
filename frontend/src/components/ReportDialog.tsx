import { useEffect, useRef, type ReactNode } from "react"
import { createPortal } from "react-dom"

export function ReportDialog({ className, labelledBy, onClose, children }: {
  className: string
  labelledBy: string
  onClose: () => void
  children: ReactNode
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const element = dialog.current!
    const trigger = document.activeElement
    const overflow = document.documentElement.style.overflow
    element.showModal()
    document.documentElement.style.overflow = "hidden"
    return () => {
      element.close()
      document.documentElement.style.overflow = overflow
      if (trigger instanceof HTMLElement && trigger.isConnected) trigger.focus()
    }
  }, [])

  return createPortal(
    <dialog ref={dialog} className={`squircle ${className}`} aria-labelledby={labelledBy}
      onCancel={event => { event.preventDefault(); onClose() }}
      onKeyDown={event => {
        if (event.key !== "Escape") return
        event.preventDefault()
        event.stopPropagation()
        if (!event.nativeEvent.isComposing && event.nativeEvent.keyCode !== 229) onClose()
      }}
      onClick={event => { if (event.target === event.currentTarget) onClose() }}>
      {children}
    </dialog>,
    document.body,
  )
}
