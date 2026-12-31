import { useMemo, useState } from "react"
import { ActionButton } from "~/components/ActionButton"
import { Select } from "~/components/Select"
import { Field } from "~/components/SettingsForm"
import { Tile } from "~/components/Tile"
import { useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"
import { useClipboardFeedback } from "~/lib/use-clipboard-feedback"

type BadgeMetric = "visitors" | "pageviews" | "online"
type BadgePeriod = "today" | "24h" | "7d" | "30d"

const COLORS = ["6d5dfc", "16a34a", "0284c7", "ea580c", "18181b"]

export function BadgeGenerator({ domain, isPublic }: { domain: string; isPublic: boolean }) {
  const { t } = useT()
  const [metric, setMetric] = useState<BadgeMetric>("visitors")
  const [period, setPeriod] = useState<BadgePeriod>("today")
  const [color, setColor] = useState("6d5dfc")
  const [label, setLabel] = useState("")
  const { copied: copiedMd, copy: copyMd } = useClipboardFeedback(2000)
  const { copied: copiedHtml, copy: copyHtml } = useClipboardFeedback(2000)

  const origin = typeof window === "undefined" ? "" : window.location.origin
  const badgePath = useMemo(() => {
    const q = new URLSearchParams({ site: domain, metric })
    if (metric !== "online") q.set("period", period)
    if (color && color !== "6d5dfc") q.set("color", color)
    if (label.trim()) q.set("label", label.trim())
    return `/api/v1/badge.svg?${q.toString()}`
  }, [domain, metric, period, color, label])

  const badgeUrl = `${origin}${badgePath}`
  const siteUrl = `${origin}/sites/${encodeURIComponent(domain)}`
  const markdown = `[![Plost](${badgeUrl})](${siteUrl})`
  const html = `<a href="${siteUrl}"><img src="${badgeUrl}" alt="Plost" /></a>`

  return (
    <Tile
      icon="tag"
      title={t("实时访客徽章")}
      subtitle={t("生成可嵌入 README、官网页脚或个人主页的动态 SVG 统计徽章（开启公开仪表盘后可直接免密钥访问）。")}
    >
      {!isPublic ? (
        <p role="note" className="mb-4 text-sm text-amber-600 dark:text-amber-400">
          {t("当前站点未公开，外部访客无法直接加载徽章；请先开启上方的「公开仪表盘」或改用 API Key。")}
        </p>
      ) : null}
      <div className="space-y-4">
        <div className="backup-fields">
          <Field label={t("展示指标")}>
            <Select aria-label={t("展示指标")} className="squircle input" value={metric} onValueChange={v => setMetric(v as BadgeMetric)}>
              <option value="visitors">{t("访客")}</option>
              <option value="pageviews">{t("浏览量")}</option>
              <option value="online">{t("在线人数")}</option>
            </Select>
          </Field>
          {metric !== "online" ? (
            <Field label={t("时间范围")}>
              <Select aria-label={t("时间范围")} className="squircle input" value={period} onValueChange={v => setPeriod(v as BadgePeriod)}>
                <option value="today">{t("今天")}</option>
                <option value="24h">{t("最近 24 小时")}</option>
                <option value="7d">{t("最近 7 天")}</option>
                <option value="30d">{t("最近 30 天")}</option>
              </Select>
            </Field>
          ) : (
            <div aria-hidden="true" />
          )}
          <Field label={t("徽章标签")} hint={t("留空使用默认英文标签")}>
            <input
              className="squircle input"
              maxLength={40}
              placeholder={metric}
              value={label}
              onChange={e => setLabel(e.target.value)}
            />
          </Field>
          <Field as="div" label={t("主题配色")}>
            <div className="flex min-h-10 flex-wrap items-center gap-2">
              {COLORS.map(hex => (
                <button
                  key={hex}
                  type="button"
                  aria-label={`#${hex}`}
                  aria-pressed={color === hex}
                  className="size-7 rounded-full border-2 transition-transform"
                  style={{
                    backgroundColor: `#${hex}`,
                    borderColor: color === hex ? "var(--color-gray-900)" : "transparent",
                    transform: color === hex ? "scale(1.1)" : undefined,
                  }}
                  onClick={() => setColor(hex)}
                />
              ))}
            </div>
          </Field>
        </div>

        <div className="squircle flex min-h-14 items-center justify-center rounded-lg border border-gray-200 bg-gray-50 p-4">
          {isPublic ? (
            <img src={badgePath} alt={`${domain} badge`} className="h-5 w-auto" />
          ) : (
            <span className="text-xs text-gray-500">{t("开启「公开仪表盘」后可实时预览徽章效果")}</span>
          )}
        </div>

        <div className="space-y-2">
          <div className="flex min-w-0 items-center gap-2">
            <input className="squircle input min-w-0 flex-1 font-mono text-xs" readOnly value={markdown} aria-label="Markdown" onFocus={e => e.target.select()} />
            <ActionButton
              type="button"
              className="btn btn-secondary shrink-0 min-w-28"
              icon={copiedMd ? "check" : "copy"}
              onClick={() => void copyMd(markdown, () => showToast("无法复制，请手动选中链接", "error"))}
            >
              {copiedMd ? t("已复制") : "Markdown"}
            </ActionButton>
          </div>
          <div className="flex min-w-0 items-center gap-2">
            <input className="squircle input min-w-0 flex-1 font-mono text-xs" readOnly value={html} aria-label="HTML" onFocus={e => e.target.select()} />
            <ActionButton
              type="button"
              className="btn btn-secondary shrink-0 min-w-28"
              icon={copiedHtml ? "check" : "copy"}
              onClick={() => void copyHtml(html, () => showToast("无法复制，请手动选中链接", "error"))}
            >
              {copiedHtml ? t("已复制") : "HTML"}
            </ActionButton>
          </div>
        </div>
      </div>
    </Tile>
  )
}
