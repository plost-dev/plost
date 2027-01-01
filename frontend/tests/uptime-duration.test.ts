import { describe, expect, mock, test } from "bun:test"

describe("formatUptimeDuration", () => {
  test("formats days, hours, and minutes across locales", async () => {
    await mock.module("../src/lib/i18n", () => ({
      translate: (_locale: string, key: string) => key,
      intlLocale: (locale: string) => locale,
      isChinese: (locale: string) => locale.startsWith("zh"),
    }))
    const { formatUptimeDuration } = await import("../src/lib/format")
    expect(formatUptimeDuration(354 * 3600 + 25 * 60, "zh-CN")).toBe("14 天 18 小时")
    expect(formatUptimeDuration(354 * 3600 + 25 * 60, "zh-TW")).toBe("14 天 18 小時")
    expect(formatUptimeDuration(354 * 3600 + 25 * 60, "en")).toBe("14d 18h")
    expect(formatUptimeDuration(48 * 3600, "zh-CN")).toBe("2 天")
    expect(formatUptimeDuration(3 * 3600 + 15 * 60, "zh-CN")).toBe("3 小时 15 分钟")
    expect(formatUptimeDuration(3 * 3600 + 15 * 60, "en")).toBe("3h 15m")
    expect(formatUptimeDuration(45, "zh-CN")).toBe("1 分钟")
    expect(formatUptimeDuration(45, "en")).toBe("1m")
  })
})
