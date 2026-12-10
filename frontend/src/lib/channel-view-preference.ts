/** How the Channels tab is drawn: interactive donut chart or bar list. Kept per browser. */
export type ChannelView = "donut" | "list"

const STORAGE_KEY = "plost:channel-view"

export function readChannelView(): ChannelView {
  try {
    return typeof localStorage !== "undefined" && localStorage.getItem(STORAGE_KEY) === "list" ? "list" : "donut"
  } catch {
    return "donut"
  }
}

export function saveChannelView(value: ChannelView) {
  try {
    localStorage.setItem(STORAGE_KEY, value)
  } catch {
    /* Preference remains active for this session. */
  }
}
