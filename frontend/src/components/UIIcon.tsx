const icons: Record<string, string> = {
  settings: "gear",
  sliders: "sliders",
  user: "user",
  lock: "lock",
  key: "key",
  warn: "triangle-exclamation",
  info: "circle-info",
  "filter-clear": "filter-slash",
  mail: "envelope",
  cloud: "cloud-arrow-down",
  grid: "grid-2",
  globe: "globe",
  rocket: "rocket",
  map: "map",
  activity: "wave-pulse",
  eye: "eye",
  "eye-off": "eye-slash",
  copy: "copy",
  check: "check",
  funnel: "filter",
  flag: "flag",
  tag: "tag",
  code: "code",
  plug: "plug",
  download: "download",
  upload: "upload",
  "sort-desc": "arrow-down-wide-short",
  "sort-asc": "arrow-up-short-wide",
  shield: "shield",
  save: "floppy-disk",
  plus: "plus",
  minus: "minus",
  "arrow-left": "arrow-left",
  "arrow-up": "arrow-up",
  "arrow-down": "arrow-down",
  external: "arrow-up-right-from-square",
  refresh: "arrows-rotate",
  clock: "clock",
  search: "magnifying-glass",
  calendar: "calendar-days",
  close: "xmark",
  list: "list",
  "arrow-up-right": "arrow-up-right",
  "arrow-down-right": "arrow-down-right",
  circle: "circle",
  "device-mobile": "mobile-screen-button",
  "shield-check": "shield-check",
  shirt: "shirt",
  "device-tablet": "tablet-screen-button",
  "device-laptop": "laptop",
  "device-desktop": "desktop",
  "device-ultrawide": "display",
  browser: "browser",
  link: "link",
  direct: "arrow-pointer",
  share: "share-nodes",
  sparkles: "sparkles",
  bullhorn: "bullhorn",
  ad: "rectangle-ad",
  handshake: "handshake",
  unknown: "circle-question",
  logout: "arrow-right-from-bracket",
  expand: "expand",
  "ellipsis-vertical": "ellipsis-vertical",
  file: "file-lines",
  heading: "heading",
  compass: "compass",
  location: "location-dot",
  language: "language",
  os: "microchip",
}

const brands: Record<string, string> = {
  "brand-cloudflare": "cloudflare",
}

export function UIIcon({ name, className = "" }: { name: string, className?: string }) {
  const brand = brands[name]
  const style = name === "circle" ? "fa-solid" : "fa-regular"
  return <i className={`ui-icon ${brand ? `fa-brands fa-${brand}` : `${style} fa-${icons[name] || icons.unknown}`} ${className}`.trim()} aria-hidden="true" />
}

export type BrandName = "google" | "bing" | "baidu" | "yandex" | "duckduckgo" | "cloudflare" | "google-maps"

export function BrandIcon({ name, className = "" }: { name: BrandName, className?: string }) {
  const classes = `brand-icon brand-${name} ${className}`.trim()
  if (name === "bing") return <img src="/brands/bing.svg" alt="" aria-hidden="true" className={classes} />
  if (name === "google" || name === "baidu" || name === "yandex" || name === "duckduckgo") {
    return <img src={`/brands/sources/${name}.svg`} alt="" aria-hidden="true" className={classes} />
  }
  if (name === "google-maps") return <img src="/brands/google-maps.svg" alt="" aria-hidden="true" className={classes} />
  return <UIIcon name={`brand-${name}`} className={classes} />
}
