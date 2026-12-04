type Schedule = (callback: () => void, delay: number) => () => void
const schedule: Schedule = (callback, delay) => {
  const timer = setTimeout(callback, delay)
  return () => clearTimeout(timer)
}

/** Ignore passing pointers and boundary jitter; a started replay always owns its whole lifetime. */
export function createSparklineReplay({ play, enabled, after = schedule }: {
  play: () => Promise<unknown>; enabled: () => boolean; after?: Schedule
}) {
  let inside = false
  let armed = true
  let playing = false
  let disposed = false
  let cancelIntent: (() => void) | undefined
  let cancelRearm: (() => void) | undefined
  return {
    enter() {
      if (disposed) return
      inside = true
      cancelIntent?.(); cancelIntent = undefined
      cancelRearm?.(); cancelRearm = undefined
      if (playing) { armed = false; return }
      if (!armed || !enabled()) return
      cancelIntent = after(() => {
        cancelIntent = undefined
        if (disposed || !inside || !armed || playing || !enabled()) return
        armed = false; playing = true
        try {
          void play().then(() => { playing = false }, () => { playing = false })
        } catch { playing = false }
      }, 160)
    },
    leave() {
      if (disposed) return
      inside = false
      cancelIntent?.(); cancelIntent = undefined
      cancelRearm?.(); cancelRearm = undefined
      if (!armed) cancelRearm = after(() => {
        cancelRearm = undefined
        if (!disposed && !inside) armed = true
      }, 240)
    },
    dispose() {
      disposed = true
      cancelIntent?.(); cancelRearm?.()
    },
  }
}
