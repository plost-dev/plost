import { translate, type Locale } from "./i18n"
const NAMES: Record<string, string> = {
  zh: "中文", "zh-CN": "中文", "zh-Hans": "中文", "zh-TW": "中文（台湾）", "zh-Hant": "中文（繁体）", "zh-HK": "中文（香港）",
  en: "英语", "en-US": "英语", "en-GB": "英语（英国）", "en-AU": "英语（澳大利亚）",
  ja: "日语", "ja-JP": "日语",
  ko: "韩语", "ko-KR": "韩语",
  de: "德语", "de-DE": "德语",
  fr: "法语", "fr-FR": "法语",
  es: "西班牙语", "es-ES": "西班牙语", "es-MX": "西班牙语（墨西哥）",
  pt: "葡萄牙语", "pt-BR": "葡萄牙语（巴西）", "pt-PT": "葡萄牙语",
  ru: "俄语", "ru-RU": "俄语",
  it: "意大利语", "it-IT": "意大利语",
  nl: "荷兰语", "nl-NL": "荷兰语",
  pl: "波兰语", "pl-PL": "波兰语",
  tr: "土耳其语", "tr-TR": "土耳其语",
  ar: "阿拉伯语", "ar-SA": "阿拉伯语",
  hi: "印地语", "hi-IN": "印地语",
  th: "泰语", "th-TH": "泰语",
  vi: "越南语", "vi-VN": "越南语",
  id: "印尼语", "id-ID": "印尼语",
  sv: "瑞典语", "da": "丹麦语", "fi": "芬兰语", "no": "挪威语", "nb": "挪威语",
  et: "爱沙尼亚语", "et-EE": "爱沙尼亚语",
  cs: "捷克语", "hu": "匈牙利语", "ro": "罗马尼亚语", "el": "希腊语",
  uk: "乌克兰语", "he": "希伯来语", "fa": "波斯语",
}

export function languageCode(code: string) {
  // Historical values are display-only here. Strip invisible controls so they
  // cannot reorder the visible label/code or impersonate a different locale.
  const raw = (code || "").replace(/[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, "").trim()
  if (!raw || raw.toLowerCase() === "(none)") return ""
  const key = raw.replace(/_/g, "-")
  try { return Intl.getCanonicalLocales(key)[0] || key } catch { return key }
}

/** Locale decoration only; this must never be used as a visitor country. */
export function languageFlag(code: string) {
  const key = languageCode(code)
  if (!key) return "xx"
  try {
    const locale = new Intl.Locale(key)
    if (["und", "mul", "zxx"].includes(locale.language) && !locale.region) return "xx"
    const region = locale.region || locale.maximize().region
    return region && /^[A-Z]{2}$/.test(region) ? region.toLowerCase() : "xx"
  } catch { return "xx" }
}

export function languageName(code: string, locale = "zh-CN") {
  const key = languageCode(code)
  if (!key) return translate(locale as Locale, "未知")
  // DisplayNames does not accept Unicode/private-use extensions. Keep those in
  // the adjacent code, but use the base locale to describe the language.
  let base = key
  try { base = new Intl.Locale(key).baseName } catch { /* Preserve unknown historical text. */ }
  const short = base.split("-")[0]
  const exactName = Object.hasOwn(NAMES, base) ? NAMES[base] : undefined
  const shortName = Object.hasOwn(NAMES, short) ? NAMES[short] : undefined
  if (locale !== "zh-CN") {
    try { return new Intl.DisplayNames([locale], { type: "language" }).of(base) || base } catch { return base }
  }
  if (exactName) return exactName
  // A short-name fallback would hide valid region/script qualifiers such as
  // zh-Hant-TW, en-CA or fr-CA in Chinese while English retained them.
  try { return new Intl.DisplayNames(["zh-CN"], { type: "language" }).of(base) || shortName || base } catch { return shortName || base }
}
