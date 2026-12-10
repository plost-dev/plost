import { Link } from "@tanstack/react-router"
import { useEffect, useId, useRef, useState } from "react"
import { ActionButton } from "./ActionButton"
import { AISparkleBadge, AIWaveIndicator } from "./AIIndicators"
import { ReportDialog } from "./ReportDialog"
import { UIIcon } from "./UIIcon"
import { askSiteAIFn, type AIChatMessage } from "~/lib/actions"
import { useT } from "~/lib/i18n"
import type { DashSearch } from "~/lib/range"

type ChatTurn = AIChatMessage & {
  id: string
  model?: string
  mode?: "tool_calling" | "context_fallback"
  toolsUsed?: string[]
}

const PRESET_QUESTIONS = [
  "为什么最近流量或转化发生了变化？",
  "ChatGPT 与 Perplexity 带来的访客最常看哪些页面，转化表现如何？",
  "帮我评估当前 GEO 就绪度与 AI 爬虫拦截建议",
  "目前核心性能指标（LCP / INP）和 404 异常有什么需要优化的地方？",
]

const TOOL_LABELS: Record<string, string> = {
  get_overview: "流量概览",
  get_top: "维度排行",
  get_ai_insights: "AI 流量",
  get_ai_bots: "AI 爬虫",
  get_goals_and_journeys: "目标与路径",
  get_geo_and_seo: "GEO / SEO",
  get_vitals_revenue_anomalies: "性能与异常",
}

export function AskPlostDialog({
  domain,
  search,
  initialPrompt = "",
  onClose,
}: {
  domain: string
  search: DashSearch
  initialPrompt?: string
  onClose: () => void
}) {
  const { t, locale } = useT()
  const titleId = useId()
  const listRef = useRef<HTMLDivElement>(null)
  const sentInitialRef = useRef(false)

  const [turns, setTurns] = useState<ChatTurn[]>([])
  const [input, setInput] = useState("")
  const [sending, setSending] = useState(false)
  const [dialogError, setDialogError] = useState("")

  async function sendQuestion(rawText: string) {
    const content = rawText.trim()
    if (!content || sending) return
    const userTurn: ChatTurn = { id: `u-${Date.now()}`, role: "user", content }
    const nextHistory = [...turns, userTurn]
    setTurns(nextHistory)
    setInput("")
    setDialogError("")
    setSending(true)
    try {
      const apiMessages: AIChatMessage[] = nextHistory.slice(-12).map(m => ({ role: m.role, content: m.content }))
      const res = await askSiteAIFn(domain, {
        messages: apiMessages,
        period: search.period,
        from: search.from,
        to: search.to,
        locale,
      })
      setTurns(prev => [
        ...prev,
        {
          id: `a-${Date.now()}`,
          role: "assistant",
          content: res.answer,
          model: res.model,
          mode: res.mode,
          toolsUsed: res.toolsUsed,
        },
      ])
    } catch (err) {
      setDialogError(err instanceof Error ? err.message : "请求失败")
    } finally {
      setSending(false)
    }
  }

  useEffect(() => {
    if (!initialPrompt || sentInitialRef.current) return
    sentInitialRef.current = true
    void sendQuestion(initialPrompt)
  }, [initialPrompt])

  useEffect(() => {
    const el = listRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [turns, sending])

  const needsConfig = dialogError.includes("AI 模型")

  return (
    <ReportDialog className="report-details-dialog is-wide" labelledBy={titleId} onClose={onClose}>
      <div className="report-details flex min-h-0 flex-col overflow-hidden">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-2">
            <AISparkleBadge />
            <h2 id={titleId} className="dialog-heading min-w-0 text-gray-900">{t("问 Plost AI 数据分析助手")}</h2>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {turns.length > 0 ? (
              <ActionButton
                type="button"
                className="btn btn-secondary btn-sm"
                disabled={sending}
                onClick={() => {
                  setTurns([])
                  setDialogError("")
                }}
              >
                {t("清空对话")}
              </ActionButton>
            ) : null}
            <button
              type="button"
              className="squircle ui-icon-button text-gray-400 hover:text-gray-600"
              aria-label={t("关闭")}
              onClick={onClose}
            >
              <UIIcon name="close" className="size-[1.125rem]" />
            </button>
          </div>
        </div>

        <div ref={listRef} className="report-details-scroll min-h-[16rem] max-h-[55vh] min-w-0 flex-1 space-y-3 overflow-auto pe-1">
          {turns.length === 0 ? (
            <div className="space-y-3 py-2">
              <p className="text-xs leading-relaxed text-gray-500">
                {t("直接向当前站点的真实统计数据提问，AI 会实时调用概览、渠道、爬虫、GEO 与异常检测工具并基于实测数据回答。")}
              </p>
              <div className="flex flex-wrap gap-2">
                {PRESET_QUESTIONS.map(q => (
                  <button
                    key={q}
                    type="button"
                    disabled={sending}
                    className="squircle rounded-lg border border-gray-200 px-3 py-1.5 text-start text-xs text-gray-700 transition-colors hover:bg-gray-50 hover:text-gray-900"
                    onClick={() => void sendQuestion(t(q))}
                  >
                    {t(q)}
                  </button>
                ))}
              </div>
            </div>
          ) : (
            turns.map(turn => (
              <div key={turn.id} className={`flex ${turn.role === "user" ? "justify-end" : "justify-start"}`}>
                <div
                  className={`squircle max-w-[88%] rounded-xl px-3.5 py-2.5 text-xs leading-relaxed ${
                    turn.role === "user"
                      ? "bg-indigo-600 text-white"
                      : "border border-gray-200 bg-gray-50 text-gray-800"
                  }`}
                >
                  <div className="whitespace-pre-wrap">{turn.content}</div>
                  {turn.role === "assistant" && !!turn.toolsUsed?.length ? (
                    <div className="mt-2 flex flex-wrap items-center gap-1.5 border-t border-gray-200/70 pt-1.5 text-[11px] text-gray-500">
                      {turn.toolsUsed.map(tool => (
                        <span key={tool} className="squircle rounded bg-white px-1.5 py-0.5 text-gray-600">
                          {t(TOOL_LABELS[tool] || tool)}
                        </span>
                      ))}
                    </div>
                  ) : null}
                </div>
              </div>
            ))
          )}
          {sending ? (
            <div className="flex justify-start">
              <div className="squircle inline-flex items-center gap-2 rounded-xl border border-gray-200 bg-gray-50 px-3.5 py-2 text-xs font-medium text-gray-700">
                <AIWaveIndicator />
                <span className="ai-shimmer-text">{t("正在查询统计并生成回答…")}</span>
              </div>
            </div>
          ) : null}
        </div>

        {dialogError ? (
          <p role="alert" className="mt-2.5 text-xs text-red-600">
            {t(dialogError)}
            {needsConfig ? (
              <Link to="/settings/ai" className="ms-1.5 font-medium text-indigo-600 hover:underline" onClick={onClose}>
                {t("前往系统设置")}
              </Link>
            ) : null}
          </p>
        ) : null}

        <form
          className="mt-3 flex items-end gap-2 border-t border-gray-100 pt-3"
          onSubmit={e => {
            e.preventDefault()
            void sendQuestion(input)
          }}
        >
          <textarea
            rows={2}
            maxLength={2000}
            className="squircle input min-w-0 flex-1 resize-none py-2 text-xs"
            placeholder={t("输入你想分析的问题，按 Enter 发送（Shift+Enter 换行）…")}
            value={input}
            disabled={sending}
            onChange={e => setInput(e.target.value)}
            onKeyDown={e => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault()
                void sendQuestion(input)
              }
            }}
          />
          <ActionButton type="submit" className="btn btn-primary btn-sm shrink-0" disabled={sending || !input.trim()}>
            {t("发送")}
          </ActionButton>
        </form>
      </div>
    </ReportDialog>
  )
}
