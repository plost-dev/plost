import { useSyncExternalStore } from "react"

// Refresh feedback is shared by the overview and the site cards.
let revision = 0
const listeners = new Set<() => void>()

export function replayNumberAnimations() {
  revision++
  listeners.forEach(listener => listener())
}

export function useNumberAnimationReplay() {
  return useSyncExternalStore(listener => {
    listeners.add(listener)
    return () => { listeners.delete(listener) }
  }, () => revision, () => revision)
}
