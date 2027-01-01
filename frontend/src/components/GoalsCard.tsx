import { useEffect, useId, useMemo, useRef, useState } from "react"
import { ActionButton } from "./ActionButton"
import { ReportDialog } from "./ReportDialog"
import { Surface } from "./Surface"
import { UIIcon } from "./UIIcon"
import {
  createSiteGoalFn,
  deleteSiteGoalFn,
  siteGoalsFn,
  siteJourneysFn,
  type GoalResult,
  type GoalStep,
  type JourneysRetentionReport,
  type UserJourneyRow,
} from "~/lib/actions"
import { intlLocale, useT } from "~/lib/i18n"
import type { DashSearch } from "~/lib/range"
import { showToast } from "~/lib/toast"

type GoalType = "page" | "event" | "funnel"
type GoalsTab = "goals" | "journeys" | "retention"

const CARD_MAX_GOALS = 5
const CARD_MAX_JOURNEYS = 5
const EMPTY_STEP = (): GoalStep => ({ kind: "page", value: "" })

function retentionCellBg(rate: number) {
  const alpha = rate <= 0 ? 0 : Math.min(48, Math.max(8, Math.round(rate * 0.45)))
  return alpha > 0 ? { backgroundColor: `color-mix(in srgb, var(--analytics-accent) ${alpha}%, transparent)` } : undefined
}

function goalTypeLabel(type: GoalResult["type"]): string {
  return type === "funnel" ? "漏斗" : type === "event" ? "事件" : "页面"
}

export function GoalsCard({
  base,
  domain,
  search,
  asOf,
  readonly,
  onPickPage,
}: {
  base: string
  domain: string
  search: DashSearch
  asOf: number
  readonly: boolean
  onPickPage?: (pathname: string) => void
}) {
  const { t, locale } = useT()
  const number = useMemo(() => new Intl.NumberFormat(intlLocale(locale)), [locale])
  const addTitleId = useId()
  const detailTitleId = useId()

  const [goals, setGoals] = useState<GoalResult[]>([])
  const [totalVisitors, setTotalVisitors] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState("")
  const [refreshTick, setRefreshTick] = useState(0)

  const [tab, setTab] = useState<GoalsTab>("goals")
  const [journeys, setJourneys] = useState<JourneysRetentionReport | null>(null)
  const [journeysLoading, setJourneysLoading] = useState(false)
  const [journeysError, setJourneysError] = useState("")

  const [addOpen, setAddOpen] = useState(false)
  const [detailTab, setDetailTab] = useState<GoalsTab | null>(null)
  const [focusedGoalId, setFocusedGoalId] = useState<string | null>(null)

  const [name, setName] = useState("")
  const [type, setType] = useState<GoalType>("page")
  const [targetValue, setTargetValue] = useState("")
  const [steps, setSteps] = useState<GoalStep[]>([{ kind: "page", value: "/" }, { kind: "page", value: "/signup" }])
  const [saving, setSaving] = useState(false)
  const [formError, setFormError] = useState("")

  const queryKey = JSON.stringify(search)
  const scopeKey = `${base}|${queryKey}`
  const journeysVersion = `${scopeKey}|${asOf}|${refreshTick}`
  const loadedGoalsScope = useRef("")
  const loadedJourneysScope = useRef("")
  const loadedJourneysVersion = useRef("")

  useEffect(() => {
    setJourneys(null)
    setJourneysError("")
    loadedJourneysScope.current = ""
    loadedJourneysVersion.current = ""
  }, [base, queryKey])

  useEffect(() => {
    const controller = new AbortController()
    const firstLoad = loadedGoalsScope.current !== scopeKey
    if (firstLoad) {
      setLoading(true)
      setError("")
    }
    void siteGoalsFn(base, search, controller.signal).then(
      res => {
        if (controller.signal.aborted) return
        loadedGoalsScope.current = scopeKey
        setTotalVisitors(res.totalVisitors || 0)
        setGoals(res.goals || [])
        setError("")
        setLoading(false)
      },
      err => {
        if (controller.signal.aborted) return
        if (firstLoad) setError(err instanceof Error ? err.message : "加载失败")
        setLoading(false)
      },
    )
    return () => controller.abort()
  }, [base, queryKey, scopeKey, asOf, refreshTick])

  useEffect(() => {
    if (tab !== "journeys" && tab !== "retention") return
    if (loadedJourneysVersion.current === journeysVersion) return
    const controller = new AbortController()
    const firstLoad = loadedJourneysScope.current !== scopeKey
    if (firstLoad) {
      setJourneysLoading(true)
      setJourneysError("")
    }
    void siteJourneysFn(base, search, controller.signal).then(
      res => {
        if (controller.signal.aborted) return
        loadedJourneysScope.current = scopeKey
        loadedJourneysVersion.current = journeysVersion
        setJourneys(res)
        setJourneysError("")
        setJourneysLoading(false)
      },
      err => {
        if (controller.signal.aborted) return
        if (firstLoad) setJourneysError(err instanceof Error ? err.message : "加载失败")
        setJourneysLoading(false)
      },
    )
    return () => controller.abort()
  }, [tab, base, queryKey, scopeKey, journeysVersion, asOf, refreshTick])

  function openAddModal() {
    setFormError("")
    setAddOpen(true)
  }

  function openDetailModal(which: GoalsTab, goalId: string | null = null) {
    setFocusedGoalId(goalId)
    setDetailTab(which)
  }

  function convertJourneyToFunnel(row: UserJourneyRow) {
    if (readonly || row.steps.length < 2) return
    const sliced = row.steps.slice(0, 5)
    setName(sliced.join(" → ").slice(0, 80))
    setType("funnel")
    setSteps(sliced.map(p => ({ kind: "page", value: p })))
    setDetailTab(null)
    setFocusedGoalId(null)
    setFormError("")
    setAddOpen(true)
  }

  async function handleCreate(event: React.FormEvent) {
    event.preventDefault()
    if (saving) return
    setSaving(true)
    setFormError("")
    try {
      await createSiteGoalFn(domain, {
        name: name.trim(),
        type,
        value: type === "funnel" ? undefined : targetValue.trim(),
        steps: type === "funnel" ? steps.map(s => ({ kind: s.kind, value: s.value.trim() })) : undefined,
      })
      setName("")
      setTargetValue("")
      setSteps([{ kind: "page", value: "/" }, EMPTY_STEP()])
      setAddOpen(false)
      setRefreshTick(n => n + 1)
      showToast("转化目标已创建")
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "保存失败")
    } finally {
      setSaving(false)
    }
  }

  async function handleDelete(id: string) {
    try {
      await deleteSiteGoalFn(domain, id)
      setGoals(list => list.filter(g => g.id !== id))
      if (focusedGoalId === id) setFocusedGoalId(null)
      showToast("转化目标已删除")
    } catch (err) {
      showToast(err instanceof Error ? err.message : "删除失败", "error")
    }
  }

  const cardGoals = goals.slice(0, CARD_MAX_GOALS)
  const focusedGoal = focusedGoalId ? goals.find(g => g.id === focusedGoalId) : undefined
  const detailGoals = focusedGoal ? [focusedGoal] : goals

  const canExpand =
    (tab === "goals" && goals.length > 0) ||
    (tab === "journeys" && !!journeys?.topJourneys.length) ||
    (tab === "retention" && !!journeys?.cohorts.length)

  return (
    <Surface inset as="section" className="report-card goals-panel relative flex min-w-0 w-full flex-col bg-white">
      <div className="report-heading flex w-full justify-between border-b border-gray-200">
        <div className="report-tabs flex items-baseline gap-x-3.5 text-xs font-medium text-gray-500" role="tablist" aria-label={t("转化目标与漏斗")}>
          {(["goals", "journeys", "retention"] as const).map(id => {
            const selected = tab === id
            return (
              <div key={id} className="report-tab">
                <button
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  aria-pressed={selected}
                  className="squircle report-tab-trigger group/tab relative rounded-sm"
                  onClick={() => setTab(id)}
                >
                  <span className={`truncate text-start text-xs uppercase ${selected ? "font-bold tracking-[-.01em] text-gray-900" : "font-semibold text-gray-500 group-hover/tab:text-gray-800"}`}>
                    {t(id === "goals" ? "转化目标" : id === "journeys" ? "路径" : "留存")}
                  </span>
                </button>
              </div>
            )
          })}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {canExpand ? (
            <button
              type="button"
              className="squircle ui-icon-button relative rounded text-gray-500 transition-colors duration-150 hover:text-gray-600"
              title={t("查看详情")}
              aria-label={t("查看详情")}
              onClick={() => openDetailModal(tab, null)}
            >
              <UIIcon name="expand" className="size-4" />
            </button>
          ) : null}
          {!readonly && tab === "goals" ? (
            <ActionButton type="button" className="btn btn-secondary btn-sm" onClick={openAddModal}>
              {t("添加目标")}
            </ActionButton>
          ) : null}
        </div>
      </div>

      <div className="flex min-h-0 flex-1 flex-col pt-3">
        {tab === "goals" ? (
          error ? (
            <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
              <p role="alert" className="text-sm text-red-600">{t(error)}</p>
            </div>
          ) : loading && goals.length === 0 ? (
            <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
              <p className="text-sm text-gray-500">{t("加载中…")}</p>
            </div>
          ) : goals.length === 0 ? (
            <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
              <p className="max-w-sm text-sm leading-relaxed text-gray-500">
                {t("还没有转化目标。你可以添加页面访问目标、自定义事件或 2–5 步漏斗，按当前时间与筛选实时计算转化率。")}
              </p>
              {!readonly ? (
                <ActionButton type="button" className="btn btn-secondary btn-sm mt-3" onClick={openAddModal}>
                  {t("添加目标")}
                </ActionButton>
              ) : null}
            </div>
          ) : (
            <>
              <div className="flex items-center justify-between gap-2 pb-2 text-xs text-gray-500">
                <span className="truncate font-medium">{t("转化目标与漏斗")}</span>
                {totalVisitors > 0 ? (
                  <span className="shrink-0 tabular-nums">{t("基准访客 {0}", { 0: number.format(totalVisitors) })}</span>
                ) : null}
              </div>
              <div className="divide-y divide-gray-100">
                {cardGoals.map(goal => {
                  const isFunnel = goal.type === "funnel"
                  const stepCount = goal.stepResults?.length || goal.steps?.length || 0
                  const canPickPage = goal.type === "page" && !!goal.value && !goal.value.endsWith("*") && !!onPickPage
                  return (
                    <div key={goal.id} className="py-2.5 first:pt-0 last:pb-0">
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5">
                            {isFunnel ? (
                              <button
                                type="button"
                                className="truncate text-start text-sm font-medium text-gray-900 hover:underline"
                                onClick={() => openDetailModal("goals", goal.id)}
                              >
                                {goal.name}
                              </button>
                            ) : (
                              <span className="truncate text-sm font-medium text-gray-900">{goal.name}</span>
                            )}
                            <span className="squircle shrink-0 rounded bg-gray-100 px-1.5 py-0.5 text-[11px] font-medium text-gray-600">
                              {t(goalTypeLabel(goal.type))}
                            </span>
                          </div>
                          {isFunnel ? (
                            <button
                              type="button"
                              className="mt-0.5 truncate text-xs text-gray-500 hover:text-gray-900"
                              onClick={() => openDetailModal("goals", goal.id)}
                            >
                              {t("{0} 步漏斗", { 0: stepCount })} · {t("点击查看漏斗步骤")}
                            </button>
                          ) : goal.value ? (
                            canPickPage ? (
                              <button
                                type="button"
                                className="mt-0.5 truncate font-mono text-xs text-gray-500 hover:text-gray-900"
                                onClick={() => onPickPage!(goal.value!)}
                              >
                                {goal.value}
                              </button>
                            ) : (
                              <p className="mt-0.5 truncate font-mono text-xs text-gray-500">{goal.value}</p>
                            )
                          ) : null}
                        </div>
                        <div className="flex shrink-0 items-center gap-2">
                          <div className="text-end tabular-nums">
                            <span className="text-sm font-semibold text-gray-900">{goal.conversionRate.toFixed(1)}%</span>
                            <span className="ms-1.5 text-xs text-gray-500">
                              {number.format(goal.visitors)} {t("访客")}
                            </span>
                          </div>
                          {!readonly ? (
                            <button
                              type="button"
                              className="squircle ui-icon-button shrink-0 text-gray-400 hover:text-red-600"
                              aria-label={t("删除")}
                              onClick={e => {
                                e.stopPropagation()
                                void handleDelete(goal.id)
                              }}
                            >
                              <UIIcon name="close" className="size-3.5" />
                            </button>
                          ) : null}
                        </div>
                      </div>
                      <div className="squircle mt-2 h-1.5 overflow-hidden rounded-full bg-gray-100">
                        <div
                          className="goal-progress-bar h-full rounded-full"
                          style={{ width: `${Math.max(goal.visitors > 0 ? 3 : 0, Math.min(100, goal.conversionRate))}%` }}
                        />
                      </div>
                    </div>
                  )
                })}
              </div>
              {goals.length > CARD_MAX_GOALS ? (
                <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-3">
                  <button
                    type="button"
                    className="text-xs font-medium text-gray-600 hover:text-gray-900"
                    onClick={() => openDetailModal("goals", null)}
                  >
                    {t("查看全部 ({0})", { 0: goals.length })}
                  </button>
                </div>
              ) : null}
            </>
          )
        ) : tab === "journeys" ? (
          journeysError ? (
            <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
              <p role="alert" className="text-sm text-red-600">{t(journeysError)}</p>
            </div>
          ) : journeysLoading && !journeys ? (
            <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
              <p className="text-sm text-gray-500">{t("加载中…")}</p>
            </div>
          ) : journeys && journeys.topJourneys.length > 0 ? (
            <div className="flex flex-1 flex-col gap-2.5">
              <div className="flex items-center justify-between gap-2 text-xs text-gray-500 tabular-nums">
                <span className="truncate font-medium">{t("常见自然浏览路径")}</span>
                <span className="shrink-0">
                  {t("多步会话 {0} / {1}", {
                    0: number.format(journeys.multiStepSessions),
                    1: number.format(journeys.totalSessions),
                  })}
                </span>
              </div>
              <div className="divide-y divide-gray-100">
                {journeys.topJourneys.slice(0, CARD_MAX_JOURNEYS).map((row, idx) => (
                  <div key={idx} className="flex items-center justify-between gap-2 py-2 first:pt-0 last:pb-0">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1 font-mono text-xs text-gray-800">
                        {row.steps.map((step, sIdx) => (
                          <span key={sIdx} className="inline-flex items-center gap-1">
                            {sIdx > 0 ? <span className="text-gray-400">→</span> : null}
                            <span className="squircle max-w-[10rem] truncate rounded bg-gray-100 px-1.5 py-0.5">{step}</span>
                          </span>
                        ))}
                      </div>
                      <div className="mt-1 text-[11px] text-gray-500 tabular-nums">
                        {number.format(row.sessions)} {t("次访问")} · {row.sharePct.toFixed(1)}%
                        {row.conversions > 0 ? ` · ${t("转化")} ${row.conversionRate.toFixed(1)}%` : ""}
                      </div>
                    </div>
                    {!readonly ? (
                      <button
                        type="button"
                        className="squircle shrink-0 rounded-md border border-gray-200 px-2 py-1 text-[11px] font-medium text-gray-700 hover:bg-gray-50 hover:text-gray-900"
                        onClick={() => convertJourneyToFunnel(row)}
                      >
                        {t("转为漏斗")}
                      </button>
                    ) : null}
                  </div>
                ))}
              </div>
              {journeys.topJourneys.length > CARD_MAX_JOURNEYS ? (
                <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
                  <button
                    type="button"
                    className="text-xs font-medium text-gray-600 hover:text-gray-900"
                    onClick={() => openDetailModal("journeys", null)}
                  >
                    {t("查看全部 ({0})", { 0: journeys.topJourneys.length })}
                  </button>
                </div>
              ) : null}
            </div>
          ) : (
            <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
              <p className="max-w-sm text-sm leading-relaxed text-gray-500">
                {t("当前时间范围内暂无多步浏览路径（单页跳出会话不计入路径序列）。")}
              </p>
            </div>
          )
        ) : journeysError ? (
          <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
            <p role="alert" className="text-sm text-red-600">{t(journeysError)}</p>
          </div>
        ) : journeysLoading && !journeys ? (
          <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
            <p className="text-sm text-gray-500">{t("加载中…")}</p>
          </div>
        ) : journeys ? (
          <div className="flex flex-1 flex-col gap-3">
            <div className="grid grid-cols-2 gap-2">
              <div className="squircle rounded-lg border border-gray-200 px-3 py-2">
                <div className="truncate text-[11px] text-gray-500">{t("AI 访客 7 日回访率")}</div>
                <div className="mt-0.5 text-base font-semibold text-gray-900 tabular-nums">
                  {journeys.comparison.aiReturnRatePct.toFixed(1)}%
                </div>
                <div className="truncate text-[11px] text-gray-500 tabular-nums">
                  {number.format(journeys.comparison.aiReturned)} / {number.format(journeys.comparison.aiVisitors)}
                </div>
              </div>
              <div className="squircle rounded-lg border border-gray-200 px-3 py-2">
                <div className="truncate text-[11px] text-gray-500">{t("全站 7 日回访率")}</div>
                <div className="mt-0.5 text-base font-semibold text-gray-900 tabular-nums">
                  {journeys.comparison.overallReturnRatePct.toFixed(1)}%
                </div>
                <div className="truncate text-[11px] text-gray-500 tabular-nums">
                  {number.format(journeys.comparison.overallReturned)} / {number.format(journeys.comparison.overallVisitors)}
                </div>
              </div>
            </div>

            {journeys.cohorts.some(c => c.size > 0) ? (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs tabular-nums">
                  <thead>
                    <tr className="border-b border-gray-100 text-gray-500">
                      <th className="py-1.5 font-medium">{t("首访周")}</th>
                      <th className="py-1.5 text-end font-medium">{t("访客")}</th>
                      {["W0", "W1", "W2", "W3", "W4"].map(w => (
                        <th key={w} className="py-1.5 text-end font-medium">{w}</th>
                      ))}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-gray-100">
                    {journeys.cohorts.map(c => (
                      <tr key={c.weekStart}>
                        <td className="py-1.5 font-mono text-gray-700">{c.weekStart.slice(5)}</td>
                        <td className="py-1.5 text-end text-gray-600">{number.format(c.size)}</td>
                        {[0, 1, 2, 3, 4].map(k => (
                          <td
                            key={k}
                            className="py-1.5 text-end font-medium text-gray-800"
                            style={k < c.rates.length && c.size > 0 ? retentionCellBg(c.rates[k]) : undefined}
                          >
                            {k < c.rates.length && c.size > 0 ? `${Math.round(c.rates[k])}%` : "—"}
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center text-xs text-gray-500">{t("近 6 周暂无回访留存样本")}</div>
            )}

            <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
              <button
                type="button"
                className="text-xs font-medium text-gray-600 hover:text-gray-900"
                onClick={() => openDetailModal("retention", null)}
              >
                {t("查看详情")}
              </button>
            </div>
          </div>
        ) : null}
      </div>

      {!readonly && addOpen ? (
        <ReportDialog className="report-details-dialog" labelledBy={addTitleId} onClose={() => setAddOpen(false)}>
          <div className="report-details flex min-h-0 flex-col overflow-hidden">
            <div className="mb-4 flex items-center justify-between gap-3">
              <h2 id={addTitleId} className="dialog-heading min-w-0 text-gray-900">{t("添加目标")}</h2>
              <button
                type="button"
                className="squircle ui-icon-button text-gray-400 hover:text-gray-600"
                aria-label={t("关闭")}
                onClick={() => setAddOpen(false)}
              >
                <UIIcon name="close" className="size-[1.125rem]" />
              </button>
            </div>
            <form onSubmit={handleCreate} className="report-details-scroll min-h-0 min-w-0 flex-1 space-y-4 overflow-auto">
              <div className="grid gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs font-medium text-gray-600">{t("目标名称")}</label>
                  <input
                    required
                    maxLength={80}
                    className="squircle input"
                    placeholder={t("例如：完成注册或访问定价页")}
                    value={name}
                    onChange={e => setName(e.target.value)}
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs font-medium text-gray-600">{t("目标类型")}</label>
                  <select
                    aria-label={t("目标类型")}
                    className="squircle input"
                    value={type}
                    onChange={e => setType(e.target.value as GoalType)}
                  >
                    <option value="page">{t("页面访问目标")}</option>
                    <option value="event">{t("自定义事件目标")}</option>
                    <option value="funnel">{t("多步转化漏斗")}</option>
                  </select>
                </div>
              </div>

              {type !== "funnel" ? (
                <div>
                  <label className="mb-1 block text-xs font-medium text-gray-600">
                    {t(type === "page" ? "页面路径（支持末尾 * 通配）" : "事件名称")}
                  </label>
                  <input
                    required
                    className="squircle input"
                    placeholder={type === "page" ? "/pricing*" : "signup"}
                    value={targetValue}
                    onChange={e => setTargetValue(e.target.value)}
                  />
                </div>
              ) : (
                <div className="space-y-2.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-medium text-gray-600">{t("漏斗步骤（2–5 步，按访问顺序匹配）")}</span>
                    {steps.length < 5 ? (
                      <button
                        type="button"
                        className="btn btn-secondary btn-sm"
                        onClick={() => setSteps(list => [...list, EMPTY_STEP()])}
                      >
                        <UIIcon name="plus" className="size-3.5" />
                        <span>{t("增加步骤")}</span>
                      </button>
                    ) : null}
                  </div>
                  {steps.map((step, idx) => (
                    <div key={idx} className="flex flex-wrap items-center gap-2">
                      <span className="w-10 shrink-0 text-xs text-gray-500 tabular-nums">#{idx + 1}</span>
                      <select
                        aria-label={t("目标类型")}
                        className="squircle input w-28 shrink-0"
                        value={step.kind}
                        onChange={e => setSteps(list => list.map((it, i) => (i === idx ? { ...it, kind: e.target.value as "page" | "event" } : it)))}
                      >
                        <option value="page">{t("页面")}</option>
                        <option value="event">{t("事件")}</option>
                      </select>
                      <input
                        required
                        className="squircle input min-w-[10rem] flex-1"
                        placeholder={step.kind === "page" ? "/docs/*" : "signup"}
                        value={step.value}
                        onChange={e => setSteps(list => list.map((it, i) => (i === idx ? { ...it, value: e.target.value } : it)))}
                      />
                      {steps.length > 2 ? (
                        <button
                          type="button"
                          className="squircle ui-icon-button shrink-0 text-gray-400 hover:text-red-600"
                          aria-label={t("删除")}
                          onClick={() => setSteps(list => list.filter((_, i) => i !== idx))}
                        >
                          <UIIcon name="minus" className="size-3.5" />
                        </button>
                      ) : null}
                    </div>
                  ))}
                </div>
              )}

              {formError ? <p role="alert" className="text-xs text-red-600">{t(formError)}</p> : null}

              <div className="flex justify-end gap-2 border-t border-gray-100 pt-3">
                <ActionButton type="button" className="btn btn-secondary" onClick={() => setAddOpen(false)}>
                  {t("取消")}
                </ActionButton>
                <ActionButton type="submit" className="btn btn-primary" loading={saving}>
                  {t("保存目标")}
                </ActionButton>
              </div>
            </form>
          </div>
        </ReportDialog>
      ) : null}

      {detailTab !== null ? (
        <ReportDialog
          className={`report-details-dialog ${detailTab !== "goals" ? "is-wide" : ""}`}
          labelledBy={detailTitleId}
          onClose={() => {
            setDetailTab(null)
            setFocusedGoalId(null)
          }}
        >
          <div className="report-details flex min-h-0 flex-col overflow-hidden">
            <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
              <div className="flex min-w-0 items-center gap-2">
                <h2 id={detailTitleId} className="dialog-heading min-w-0 text-gray-900">
                  {detailTab === "journeys"
                    ? t("常见自然浏览路径")
                    : detailTab === "retention"
                      ? t("周度回访留存分析")
                      : focusedGoal ? focusedGoal.name : t("全部目标与漏斗")}
                </h2>
                {detailTab === "goals" && totalVisitors > 0 ? (
                  <span className="shrink-0 text-xs text-gray-500 tabular-nums">
                    {t("基准访客 {0}", { 0: number.format(totalVisitors) })}
                  </span>
                ) : null}
              </div>
              <div className="flex shrink-0 items-center gap-2">
                {detailTab === "goals" && focusedGoal && goals.length > 1 ? (
                  <ActionButton type="button" className="btn btn-secondary btn-sm" onClick={() => setFocusedGoalId(null)}>
                    {t("查看全部 ({0})", { 0: goals.length })}
                  </ActionButton>
                ) : null}
                {detailTab === "goals" && !readonly ? (
                  <ActionButton
                    type="button"
                    className="btn btn-secondary btn-sm"
                    onClick={() => {
                      setDetailTab(null)
                      setFocusedGoalId(null)
                      openAddModal()
                    }}
                  >
                    {t("添加目标")}
                  </ActionButton>
                ) : null}
                <button
                  type="button"
                  className="squircle ui-icon-button text-gray-400 hover:text-gray-600"
                  aria-label={t("关闭")}
                  onClick={() => {
                    setDetailTab(null)
                    setFocusedGoalId(null)
                  }}
                >
                  <UIIcon name="close" className="size-[1.125rem]" />
                </button>
              </div>
            </div>
            <div className="report-details-scroll min-h-0 min-w-0 flex-1 overflow-auto">
              {detailTab === "goals" ? (detailGoals.length ? (
                <div className="grid gap-3 md:grid-cols-2">
                  {detailGoals.map(goal => (
                    <div key={goal.id} className={`squircle goal-card rounded-xl border border-gray-200 p-4 ${focusedGoal ? "md:col-span-2" : ""}`}>
                      <div className="flex items-start justify-between gap-3">
                        <div className="min-w-0">
                          <div className="flex items-center gap-2">
                            <span className="truncate font-medium text-gray-900">{goal.name}</span>
                            <span className="squircle rounded bg-gray-100 px-1.5 py-0.5 text-[11px] font-medium text-gray-600">
                              {t(goalTypeLabel(goal.type))}
                            </span>
                          </div>
                          {goal.type !== "funnel" && goal.value ? (
                            goal.type === "page" && !goal.value.endsWith("*") && onPickPage ? (
                              <button
                                type="button"
                                className="mt-1 truncate font-mono text-xs text-gray-500 hover:text-gray-900"
                                onClick={() => {
                                  onPickPage(goal.value!)
                                  setDetailTab(null)
                                  setFocusedGoalId(null)
                                }}
                              >
                                {goal.value}
                              </button>
                            ) : (
                              <p className="mt-1 truncate font-mono text-xs text-gray-500">{goal.value}</p>
                            )
                          ) : null}
                        </div>
                        <div className="flex shrink-0 items-center gap-3">
                          <div className="text-end tabular-nums">
                            <div className="text-base font-semibold text-gray-900">{goal.conversionRate.toFixed(1)}%</div>
                            <div className="text-xs text-gray-500">
                              {number.format(goal.visitors)} {t("访客")}
                              {goal.type !== "funnel" && goal.conversions !== goal.visitors ? ` · ${number.format(goal.conversions)} ${t("次")}` : ""}
                            </div>
                          </div>
                          {!readonly ? (
                            <button
                              type="button"
                              className="squircle ui-icon-button shrink-0 text-gray-400 hover:text-red-600"
                              aria-label={t("删除")}
                              onClick={() => void handleDelete(goal.id)}
                            >
                              <UIIcon name="close" className="size-3.5" />
                            </button>
                          ) : null}
                        </div>
                      </div>

                      {goal.type === "funnel" && goal.stepResults?.length ? (
                        <ol className="mt-3 space-y-2 border-t border-gray-100 pt-3">
                          {goal.stepResults.map((sr, i) => (
                            <li key={`${goal.id}-${i}`} className="space-y-1">
                              <div className="flex items-center justify-between gap-2 text-xs">
                                <span className="flex min-w-0 items-center gap-1.5 text-gray-700">
                                  <span className="shrink-0 font-medium text-gray-400 tabular-nums">{i + 1}.</span>
                                  <span className="truncate font-mono">{sr.value}</span>
                                </span>
                                <span className="shrink-0 tabular-nums text-gray-600">
                                  {number.format(sr.visitors)} ({sr.conversionRate.toFixed(1)}%)
                                  {i > 0 && sr.dropoffRate > 0 ? (
                                    <span className="ms-1.5 text-red-500">-{sr.dropoffRate.toFixed(1)}%</span>
                                  ) : null}
                                </span>
                              </div>
                              <div className="squircle h-1.5 overflow-hidden rounded-full bg-gray-100">
                                <div
                                  className="goal-progress-bar h-full rounded-full"
                                  style={{ width: `${Math.max(sr.visitors > 0 ? 3 : 0, Math.min(100, sr.conversionRate))}%` }}
                                />
                              </div>
                            </li>
                          ))}
                        </ol>
                      ) : (
                        <div className="squircle mt-3 h-1.5 overflow-hidden rounded-full bg-gray-100">
                          <div
                            className="goal-progress-bar h-full rounded-full"
                            style={{ width: `${Math.max(goal.visitors > 0 ? 3 : 0, Math.min(100, goal.conversionRate))}%` }}
                          />
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              ) : (
                <p className="py-6 text-center text-sm text-gray-500">{t("暂无数据")}</p>
              )) : detailTab === "journeys" && journeys ? (
                <div className="divide-y divide-gray-100">
                  {journeys.topJourneys.map((row, idx) => (
                    <div key={idx} className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5 font-mono text-xs text-gray-900">
                          {row.steps.map((step, sIdx) => (
                            <span key={sIdx} className="inline-flex items-center gap-1.5">
                              {sIdx > 0 ? <span className="text-gray-400">→</span> : null}
                              <span className="squircle rounded bg-gray-100 px-2 py-0.5">{step}</span>
                            </span>
                          ))}
                        </div>
                        <div className="mt-1.5 text-xs text-gray-500 tabular-nums">
                          {number.format(row.sessions)} {t("次访问")} · {number.format(row.visitors)} {t("访客")} · {row.sharePct.toFixed(1)}%
                          {` · ${t("转化")} ${row.conversionRate.toFixed(1)}%`}
                        </div>
                      </div>
                      {!readonly ? (
                        <ActionButton type="button" className="btn btn-secondary btn-sm shrink-0" onClick={() => convertJourneyToFunnel(row)}>
                          {t("转为漏斗")}
                        </ActionButton>
                      ) : null}
                    </div>
                  ))}
                </div>
              ) : detailTab === "retention" && journeys ? (
                <div className="space-y-4">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <div className="text-xs text-gray-500">{t("AI 访客 7 日回访率")}</div>
                      <div className="mt-1 text-xl font-semibold text-gray-900 tabular-nums">
                        {journeys.comparison.aiReturnRatePct.toFixed(1)}%
                      </div>
                      <div className="mt-0.5 text-xs text-gray-500 tabular-nums">
                        {number.format(journeys.comparison.aiReturned)} / {number.format(journeys.comparison.aiVisitors)} {t("访客")}
                      </div>
                    </div>
                    <div className="squircle rounded-xl border border-gray-200 p-4">
                      <div className="text-xs text-gray-500">{t("全站 7 日回访率")}</div>
                      <div className="mt-1 text-xl font-semibold text-gray-900 tabular-nums">
                        {journeys.comparison.overallReturnRatePct.toFixed(1)}%
                      </div>
                      <div className="mt-0.5 text-xs text-gray-500 tabular-nums">
                        {number.format(journeys.comparison.overallReturned)} / {number.format(journeys.comparison.overallVisitors)} {t("访客")}
                      </div>
                    </div>
                  </div>

                  <div className="squircle overflow-x-auto rounded-xl border border-gray-200 p-4">
                    <table className="w-full text-left text-xs tabular-nums">
                      <thead>
                        <tr className="border-b border-gray-100 text-gray-500">
                          <th className="py-2 font-medium">{t("首访周")}</th>
                          <th className="py-2 text-end font-medium">{t("访客")}</th>
                          {["W0", "W1", "W2", "W3", "W4"].map(w => (
                            <th key={w} className="py-2 text-end font-medium">{w}</th>
                          ))}
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-gray-100">
                        {journeys.cohorts.map(c => (
                          <tr key={c.weekStart}>
                            <td className="py-2 font-mono text-gray-800">{c.weekStart}</td>
                            <td className="py-2 text-end text-gray-600">{number.format(c.size)}</td>
                            {[0, 1, 2, 3, 4].map(k => (
                              <td
                                key={k}
                                className="py-2 text-end font-medium text-gray-900"
                                style={k < c.rates.length && c.size > 0 ? retentionCellBg(c.rates[k]) : undefined}
                              >
                                {k < c.rates.length && c.size > 0
                                  ? `${c.rates[k].toFixed(1)}% (${number.format(c.counts[k])})`
                                  : "—"}
                              </td>
                            ))}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              ) : null}
            </div>
          </div>
        </ReportDialog>
      ) : null}
    </Surface>
  )
}
