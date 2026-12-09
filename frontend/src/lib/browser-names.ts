const BROWSER_NAMES: Record<string, string> = {
  "edge-chromium": "Edge",
  "chromium-webview": "Chromium WebView",
  "edge-ios": "Edge iOS",
  yandexbrowser: "Yandex Browser",
  fxios: "Firefox iOS",
  android: "Android Browser",
  ie: "Internet Explorer",
  silk: "Amazon Silk",
  instagram: "Instagram",
  facebook: "Facebook",
  pie: "Android Browser",
}

export function browserDisplayName(name: string): string {
  const value = name.trim()
  return BROWSER_NAMES[value.toLowerCase()] || value
}
