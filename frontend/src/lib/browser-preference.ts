/** Keep a document preference in sync with this tab and other tabs on the same origin. */
export function createBrowserPreference<T extends string>(
  storageKey: string,
  apply: (value: T) => void,
  normalize: (value: unknown) => T,
) {
  const changeEvent = `${storageKey}-change`
  return {
    set(value: T): boolean {
      const next = normalize(value)
      apply(next)
      let saved = true
      try { localStorage.setItem(storageKey, next) } catch { saved = false }
      window.dispatchEvent(new Event(changeEvent))
      return saved
    },
    subscribe(onChange: () => void) {
      const onStorage = (event: StorageEvent) => {
        if (event.key !== storageKey && event.key !== null) return
        try { if (event.storageArea && event.storageArea !== localStorage) return } catch { return }
        apply(normalize(event.newValue))
        onChange()
      }
      window.addEventListener(changeEvent, onChange)
      window.addEventListener("storage", onStorage)
      return () => {
        window.removeEventListener(changeEvent, onChange)
        window.removeEventListener("storage", onStorage)
      }
    },
  }
}
