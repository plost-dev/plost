import { useEffect, useId, useMemo, useRef, useState } from "react"
import { ActionButton } from "./ActionButton"
import { ReportDialog } from "./ReportDialog"
import { Surface } from "./Surface"
import { UIIcon } from "./UIIcon"
import { siteAnomaliesFn, type SiteAnnotation, type SiteAnomaly } from "~/lib/actions"
import { useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"

type PulseTab = "anomalies" | "annotations"

const CARD_MAX_ANOMALIES = 4
const CARD_MAX_ANNOTATIONS = 6

const BASELINE_CHECKS = [
  { id: "traffic", kinds: ["traffic_spike", "traffic_drop"], label: "流量突增 / 断崖" },
  { id: "notfound", kinds: ["notfound_surge"], label: "404 页面异常" },
  { id: "bots", kinds: ["bot_surge"], label: "AI 爬虫突袭" },
  { id: "vitals", kinds: ["vitals_regression"], label: "页面 LCP 性能" },
] as const

export function SitePulseCard({
  base,
  asOf,
  readonly,
  annotations,
  onAddAnnotation,
  onDeleteAnnotation,
  onAskAI,
}: {
  base: string
  asOf: number
  readonly: boolean
  annotations: SiteAnnotation[]
  onAddAnnotation?: (date: string, note: string) => Promise<void>
  onDeleteAnnotation?: (id: string) => Promise<void>
  onAskAI?: (prompt: string) => void
}) {
  const { t } = useT()
  const detailTitleId = useId()
  const addTitleId = useId()

  const [tab, setTab] = useState<PulseTab>("anomalies")
  const [anomalies, setAnomalies] = useState<SiteAnomaly[]>([])
  const [checkedAt, setCheckedAt] = useState("")
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState("")
  const [refreshTick, setRefreshTick] = useState(0)

  const [detailTab, setDetailTab] = useState<PulseTab | null>(null)
  const [addOpen, setAddOpen] = useState(false)
  const [annDate, setAnnDate] = useState(() => new Date().toISOString().slice(0, 10))
  const [annNote, setAnnNote] = useState("")
  const [saving, setSaving] = useState(false)
  const [formError, setFormError] = useState("")
  const loadedBase = useRef("")

  useEffect(() => {
    const controller = new AbortController()
    const firstLoad = loadedBase.current !== base
    if (firstLoad) {
      setLoading(true)
      setError("")
    }
    void siteAnomaliesFn(base, controller.signal).then(
      res => {
        if (controller.signal.aborted) return
        loadedBase.current = base
        setAnomalies(res.anomalies || [])
        setCheckedAt(res.checkedAt || "")
        setError("")
        setLoading(false)
        setRefreshing(false)
      },
      err => {
        if (controller.signal.aborted) return
        const msg = err instanceof Error ? err.message : "加载失败"
        if (firstLoad) setError(msg)
        else if (refreshing) showToast(msg, "error")
        setLoading(false)
        setRefreshing(false)
      },
    )
    return () => controller.abort()
  }, [base, asOf, refreshTick])

  const sortedAnnotations = useMemo(
    () => [...annotations].sort((a, b) => b.date.localeCompare(a.date)),
    [annotations],
  )

  const anomalyKindSet = useMemo(() => new Set(anomalies.map(a => a.kind)), [anomalies])

  function refreshAnomalies() {
    if (refreshing || loading) return
    setRefreshing(true)
    setRefreshTick(n => n + 1)
  }

  function openAddModal() {
    setAnnDate(new Date().toISOString().slice(0, 10))
    setAnnNote("")
    setFormError("")
    setAddOpen(true)
  }

  async function handleAddAnnotation(e: React.FormEvent) {
    e.preventDefault()
    if (!onAddAnnotation || saving) return
    const note = annNote.trim()
    if (!annDate || !note) {
      setFormError("请填写标注日期和说明")
      return
    }
    setSaving(true)
    setFormError("")
    try {
      await onAddAnnotation(annDate, note)
      setAddOpen(false)
      setAnnNote("")
      showToast("标注已添加")
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "保存失败")
    } finally {
      setSaving(false)
    }
  }

  async function handleDeleteAnnotation(id: string) {
    if (!onDeleteAnnotation) return
    try {
      await onDeleteAnnotation(id)
      showToast("标注已删除")
    } catch (err) {
      showToast(err instanceof Error ? err.message : "删除失败", "error")
    }
  }

  const canExpand = tab === "anomalies" ? !loading && !error : sortedAnnotations.length > 0
  const hasHighSeverity = anomalies.some(a => a.severity === "high")

  return (
    <Surface inset as="section" className="report-card site-pulse-panel relative flex min-w-0 w-full flex-col bg-white">
      <div className="report-heading flex w-full justify-between border-b border-gray-200">
        <div className="report-tabs flex items-baseline gap-x-3.5 text-xs font-medium text-gray-500" role="tablist" aria-label={t("站点脉搏与异常巡检")}>
          <div className="report-tab">
            <button
              type="button"
              role="tab"
              aria-selected={tab === "anomalies"}
              aria-pressed={tab === "anomalies"}
              className="squircle report-tab-trigger group/tab relative gap-1.5 rounded-sm"
              onClick={() => setTab("anomalies")}
            >
              <span className={`truncate text-start text-xs uppercase ${tab === "anomalies" ? "font-bold tracking-[-.01em] text-gray-900" : "font-semibold text-gray-500 group-hover/tab:text-gray-800"}`}>
                {t("异常巡检")}
              </span>
              {anomalies.length > 0 ? (
                <span className={`squircle rounded px-1.5 py-0.5 text-[10px] font-semibold tabular-nums ${hasHighSeverity ? "bg-red-500/15 text-red-600" : "bg-amber-500/15 text-amber-700"}`}>
                  {anomalies.length}
                </span>
              ) : null}
            </button>
          </div>
          <div className="report-tab">
            <button
              type="button"
              role="tab"
              aria-selected={tab === "annotations"}
              aria-pressed={tab === "annotations"}
              className="squircle report-tab-trigger group/tab relative gap-1.5 rounded-sm"
              onClick={() => setTab("annotations")}
            >
              <span className={`truncate text-start text-xs uppercase ${tab === "annotations" ? "font-bold tracking-[-.01em] text-gray-900" : "font-semibold text-gray-500 group-hover/tab:text-gray-800"}`}>
                {t("变更标注")}
              </span>
              {sortedAnnotations.length > 0 ? (
                <span className="squircle rounded bg-gray-100 px-1.5 py-0.5 text-[10px] font-semibold text-gray-600 tabular-nums">
                  {sortedAnnotations.length}
                </span>
              ) : null}
            </button>
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          {tab === "anomalies" ? (
            <button
              type="button"
              className="squircle ui-icon-button relative rounded text-gray-500 transition-colors duration-150 hover:text-gray-700"
              title={t("刷新巡检")}
              aria-label={t("刷新巡检")}
              disabled={refreshing || loading}
              onClick={refreshAnomalies}
            >
              <UIIcon name="refresh" className={`size-4${refreshing ? " is-spinning" : ""}`} />
            </button>
          ) : null}
          {tab === "annotations" && !readonly && onAddAnnotation ? (
            <ActionButton type="button" className="btn btn-secondary btn-sm" onClick={openAddModal}>
              {t("添加标注")}
            </ActionButton>
          ) : null}
          {canExpand ? (
            <button
              type="button"
              className="squircle ui-icon-button relative rounded text-gray-500 transition-colors duration-150 hover:text-gray-600"
              title={t("查看详情")}
              aria-label={t("查看详情")}
              onClick={() => setDetailTab(tab)}
            >
              <UIIcon name="expand" className="size-4" />
            </button>
          ) : null}
        </div>
      </div>

      <div className="flex min-h-0 flex-1 flex-col pt-3">
        {tab === "anomalies" ? (
          error ? (
            <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
              <p role="alert" className="text-sm text-red-600">{t(error)}</p>
            </div>
          ) : loading ? (
            <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
              <p className="text-sm text-gray-500">{t("加载中…")}</p>
            </div>
          ) : anomalies.length > 0 ? (
            <>
              <div className="divide-y divide-gray-100">
                {anomalies.slice(0, CARD_MAX_ANOMALIES).map(an => (
                  <div key={`${an.kind}-${an.sample || ""}`} className="py-2.5 first:pt-0 last:pb-0">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5">
                          <span className={`size-2 shrink-0 rounded-full ${an.severity === "high" ? "bg-red-500" : "bg-amber-500"}`} />
                          <span className="truncate text-sm font-medium text-gray-900">{an.title}</span>
                          {an.sample ? (
                            <code className="squircle shrink-0 rounded bg-gray-100 px-1.5 py-0.5 text-[10px] text-gray-600">{an.sample}</code>
                          ) : null}
                        </div>
                        <p className="mt-1 line-clamp-2 text-xs leading-relaxed text-gray-600">{an.detail}</p>
                        <div className="mt-1 text-[11px] text-gray-500 tabular-nums">
                          {t("当前 24h")}: {an.current} · {t("7 日日均基线")}: {an.baseline}
                        </div>
                      </div>
                      {!readonly && onAskAI ? (
                        <button
                          type="button"
                          className="squircle inline-flex shrink-0 items-center gap-1 rounded-md border border-gray-200 px-2 py-1 text-[11px] font-medium text-gray-700 hover:bg-gray-50 hover:text-gray-900"
                          onClick={() => onAskAI(t("请结合站点近期数据排查异常「{0}」（{1}）的原因并给出优化建议。", { 0: an.title, 1: an.detail }))}
                        >
                          <UIIcon name="sparkles" className="size-3" />
                          <span>{t("问 AI 诊断")}</span>
                        </button>
                      ) : null}
                    </div>
                  </div>
                ))}
              </div>
              {anomalies.length > CARD_MAX_ANOMALIES ? (
                <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
                  <button
                    type="button"
                    className="text-xs font-medium text-gray-600 hover:text-gray-900"
                    onClick={() => setDetailTab("anomalies")}
                  >
                    {t("查看全部 ({0})", { 0: anomalies.length })}
                  </button>
                </div>
              ) : null}
            </>
          ) : (
            <div className="flex flex-1 flex-col gap-3">
              <div className="squircle flex items-center gap-2 rounded-lg border border-gray-200 px-3 py-2.5 text-xs">
                <span className="size-2 shrink-0 rounded-full bg-green-500" />
                <span className="font-medium text-gray-800">{t("近 24 小时核心指标运行平稳")}</span>
              </div>
              <div className="divide-y divide-gray-100 text-xs">
                {BASELINE_CHECKS.map(item => {
                  const flagged = item.kinds.some(k => anomalyKindSet.has(k))
                  return (
                    <div key={item.id} className="flex items-center justify-between gap-2 py-2.5">
                      <span className="text-gray-700">{t(item.label)}</span>
                      <span className={`inline-flex items-center gap-1.5 font-medium ${flagged ? "text-amber-600" : "text-green-600"}`}>
                        <span className={`size-1.5 rounded-full ${flagged ? "bg-amber-500" : "bg-green-500"}`} />
                        <span>{t(flagged ? "存在波动" : "正常")}</span>
                      </span>
                    </div>
                  )
                })}
              </div>
              {checkedAt ? (
                <div className="mt-auto flex items-center justify-between border-t border-gray-100 pt-2.5 text-[11px] text-gray-400">
                  <span>{t("对比前 7 日日均基线")}</span>
                  <button type="button" className="font-medium text-gray-600 hover:text-gray-900" onClick={() => setDetailTab("anomalies")}>
                    {t("查看详情")}
                  </button>
                </div>
              ) : null}
            </div>
          )
        ) : sortedAnnotations.length === 0 ? (
          <div className="flex flex-1 flex-col items-center justify-center px-4 text-center">
            <p className="max-w-sm text-sm leading-relaxed text-gray-500">
              {t("暂无站点变更标注。你可以在发版、改版或投放活动当天添加标注，方便对照趋势变化。")}
            </p>
            {!readonly && onAddAnnotation ? (
              <ActionButton type="button" className="btn btn-secondary btn-sm mt-3" onClick={openAddModal}>
                {t("添加标注")}
              </ActionButton>
            ) : null}
          </div>
        ) : (
          <>
            <div className="divide-y divide-gray-100">
              {sortedAnnotations.slice(0, CARD_MAX_ANNOTATIONS).map(ann => (
                <div key={ann.id} className="flex items-center justify-between gap-2 py-2.5 first:pt-0 last:pb-0">
                  <div className="flex min-w-0 flex-1 items-center gap-2">
                    <span className="squircle shrink-0 rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-600 tabular-nums">
                      {ann.date}
                    </span>
                    <span className="truncate text-sm text-gray-800">{ann.note}</span>
                  </div>
                  {!readonly && onDeleteAnnotation ? (
                    <button
                      type="button"
                      className="squircle ui-icon-button shrink-0 text-gray-400 hover:text-red-600"
                      aria-label={t("删除")}
                      onClick={() => void handleDeleteAnnotation(ann.id)}
                    >
                      <UIIcon name="close" className="size-3.5" />
                    </button>
                  ) : null}
                </div>
              ))}
            </div>
            {sortedAnnotations.length > CARD_MAX_ANNOTATIONS ? (
              <div className="mt-auto flex items-center justify-end border-t border-gray-100 pt-2.5">
                <button
                  type="button"
                  className="text-xs font-medium text-gray-600 hover:text-gray-900"
                  onClick={() => setDetailTab("annotations")}
                >
                  {t("查看全部 ({0})", { 0: sortedAnnotations.length })}
                </button>
              </div>
            ) : null}
          </>
        )}
      </div>

      {!readonly && addOpen ? (
        <ReportDialog className="report-details-dialog" labelledBy={addTitleId} onClose={() => setAddOpen(false)}>
          <div className="report-details flex min-h-0 flex-col overflow-hidden">
            <div className="mb-4 flex items-center justify-between gap-3">
              <h2 id={addTitleId} className="dialog-heading min-w-0 text-gray-900">{t("添加标注")}</h2>
              <button
                type="button"
                className="squircle ui-icon-button text-gray-400 hover:text-gray-600"
                aria-label={t("关闭")}
                onClick={() => setAddOpen(false)}
              >
                <UIIcon name="close" className="size-[1.125rem]" />
              </button>
            </div>
            <form onSubmit={handleAddAnnotation} className="space-y-4">
              <div>
                <label className="mb-1 block text-xs font-medium text-gray-600">{t("标注日期")}</label>
                <input
                  required
                  type="date"
                  className="squircle input"
                  value={annDate}
                  onChange={e => setAnnDate(e.target.value)}
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-gray-600">{t("标注说明")}</label>
                <input
                  required
                  maxLength={120}
                  className="squircle input"
                  placeholder={t("例如：上线新版定价页或开启推广活动")}
                  value={annNote}
                  onChange={e => setAnnNote(e.target.value)}
                />
              </div>
              {formError ? <p role="alert" className="text-xs text-red-600">{t(formError)}</p> : null}
              <div className="flex justify-end gap-2 border-t border-gray-100 pt-3">
                <ActionButton type="button" className="btn btn-secondary" onClick={() => setAddOpen(false)}>
                  {t("取消")}
                </ActionButton>
                <ActionButton type="submit" className="btn btn-primary" loading={saving}>
                  {t("保存标注")}
                </ActionButton>
              </div>
            </form>
          </div>
        </ReportDialog>
      ) : null}

      {detailTab !== null ? (
        <ReportDialog
          className={`report-details-dialog ${detailTab === "anomalies" ? "is-wide" : ""}`}
          labelledBy={detailTitleId}
          onClose={() => setDetailTab(null)}
        >
          <div className="report-details flex min-h-0 flex-col overflow-hidden">
            <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
              <h2 id={detailTitleId} className="dialog-heading min-w-0 text-gray-900">
                {t(detailTab === "anomalies" ? "近 24 小时异常波动巡检" : "全部变更标注")}
              </h2>
              <div className="flex shrink-0 items-center gap-2">
                {detailTab === "annotations" && !readonly && onAddAnnotation ? (
                  <ActionButton
                    type="button"
                    className="btn btn-secondary btn-sm"
                    onClick={() => {
                      setDetailTab(null)
                      openAddModal()
                    }}
                  >
                    {t("添加标注")}
                  </ActionButton>
                ) : null}
                <button
                  type="button"
                  className="squircle ui-icon-button text-gray-400 hover:text-gray-600"
                  aria-label={t("关闭")}
                  onClick={() => setDetailTab(null)}
                >
                  <UIIcon name="close" className="size-[1.125rem]" />
                </button>
              </div>
            </div>
            <div className="report-details-scroll min-h-0 min-w-0 flex-1 overflow-auto">
              {detailTab === "anomalies" ? (
                anomalies.length ? (
                  <div className="space-y-3">
                    {anomalies.map(an => (
                      <div key={`${an.kind}-${an.sample || ""}`} className="squircle rounded-xl border border-gray-200 p-4">
                        <div className="flex flex-wrap items-start justify-between gap-3">
                          <div className="min-w-0 flex-1 space-y-1">
                            <div className="flex items-center gap-2">
                              <span className={`size-2 shrink-0 rounded-full ${an.severity === "high" ? "bg-red-500" : "bg-amber-500"}`} />
                              <h4 className="text-sm font-medium text-gray-900">{an.title}</h4>
                              {an.sample ? <code className="squircle rounded bg-gray-100 px-1.5 py-0.5 text-[11px] text-gray-700">{an.sample}</code> : null}
                            </div>
                            <p className="text-xs leading-relaxed text-gray-600">{an.detail}</p>
                            <div className="text-[11px] text-gray-500 tabular-nums">
                              {t("当前 24h")}: {an.current} · {t("7 日日均基线")}: {an.baseline}
                            </div>
                          </div>
                          {!readonly && onAskAI ? (
                            <ActionButton
                              type="button"
                              className="btn btn-secondary btn-sm shrink-0"
                              onClick={() => {
                                setDetailTab(null)
                                onAskAI(t("请结合站点近期数据排查异常「{0}」（{1}）的原因并给出优化建议。", { 0: an.title, 1: an.detail }))
                              }}
                            >
                              <UIIcon name="sparkles" className="size-3.5" />
                              <span>{t("问 AI 诊断")}</span>
                            </ActionButton>
                          ) : null}
                        </div>
                      </div>
                    ))}
                  </div>
                ) : (
                  <div className="space-y-3">
                    <p className="text-sm text-green-600">{t("近 24 小时核心指标运行平稳，未检测到显著异常。")}</p>
                    <div className="divide-y divide-gray-100 rounded-xl border border-gray-200 px-4 text-xs">
                      {BASELINE_CHECKS.map(item => (
                        <div key={item.id} className="flex items-center justify-between py-2.5">
                          <span className="text-gray-700">{t(item.label)}</span>
                          <span className="font-medium text-green-600">{t("正常")}</span>
                        </div>
                      ))}
                    </div>
                  </div>
                )
              ) : (
                <ul className="divide-y divide-gray-100">
                  {sortedAnnotations.map(ann => (
                    <li key={ann.id} className="flex items-center justify-between gap-3 py-2.5">
                      <div className="flex min-w-0 flex-1 items-center gap-2.5">
                        <span className="squircle shrink-0 rounded bg-gray-100 px-2 py-0.5 font-mono text-xs text-gray-600 tabular-nums">
                          {ann.date}
                        </span>
                        <span className="text-sm text-gray-800">{ann.note}</span>
                      </div>
                      {!readonly && onDeleteAnnotation ? (
                        <button
                          type="button"
                          className="squircle ui-icon-button shrink-0 text-gray-400 hover:text-red-600"
                          aria-label={t("删除")}
                          onClick={() => void handleDeleteAnnotation(ann.id)}
                        >
                          <UIIcon name="close" className="size-3.5" />
                        </button>
                      ) : null}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </div>
        </ReportDialog>
      ) : null}
    </Surface>
  )
}
