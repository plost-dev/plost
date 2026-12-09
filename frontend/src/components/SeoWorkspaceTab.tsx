import { useMemo, useState } from "react"
import { Link } from "@tanstack/react-router"
import { ActionButton } from "./ActionButton"
import { BrandIcon, UIIcon } from "./UIIcon"
import {
  deleteSiteSEOImportFn,
  getSiteSEOImportFn,
  importSiteSEOCsvFn,
  pushSiteSEOFn,
  syncSiteSEOFn,
  type SEOImportBatch,
  type SEOKeywordRow,
  type SEOOverviewResponse,
} from "~/lib/actions"
import { intlLocale, useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"

type KeywordSource = "google" | "bing" | "yandex" | "import"

function defaultDateRange(): { from: string; to: string } {
  const end = new Date()
  const start = new Date(end.getTime() - 28 * 86400_000)
  return {
    from: start.toISOString().slice(0, 10),
    to: end.toISOString().slice(0, 10),
  }
}

function OpportunityList({
  title,
  hint,
  rows,
  locale,
  emptyText,
}: {
  title: string
  hint: string
  rows: SEOKeywordRow[]
  locale: string
  emptyText: string
}) {
  const { t } = useT()
  const num = useMemo(() => new Intl.NumberFormat(intlLocale(locale)), [locale])
  return (
    <div className="squircle rounded-xl border border-gray-200 p-3.5">
      <div className="text-xs font-medium text-gray-900">{t(title)}</div>
      <div className="mt-0.5 text-[11px] text-gray-500">{t(hint)}</div>
      {rows.length ? (
        <ul className="mt-2.5 divide-y divide-gray-100 text-xs tabular-nums">
          {rows.slice(0, 5).map(r => (
            <li key={r.query} className="flex items-center justify-between gap-2 py-1.5">
              <span className="min-w-0 truncate font-medium text-gray-800">{r.query}</span>
              <span className="shrink-0 text-gray-500">
                #{r.position !== null ? r.position.toFixed(1) : "—"} · {r.impressions !== null ? num.format(r.impressions) : "—"} {t("展现")}
              </span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="mt-2 text-xs text-gray-400">{t(emptyText)}</p>
      )}
    </div>
  )
}

export function SeoWorkspaceTab({
  base,
  domain,
  seo,
  readonly,
  onReload,
  onPickPage,
}: {
  base: string
  domain: string
  seo: SEOOverviewResponse
  readonly: boolean
  onReload: () => void
  onPickPage?: (pathname: string) => void
}) {
  const { t, locale } = useT()
  const num = useMemo(() => new Intl.NumberFormat(intlLocale(locale)), [locale])
  const defDates = useMemo(() => defaultDateRange(), [])

  const initialSource: KeywordSource = seo.providers.google?.keywords?.length
    ? "google"
    : seo.providers.bing?.keywords?.length
      ? "bing"
      : seo.providers.yandex?.keywords?.length
        ? "yandex"
        : seo.latestImport?.rows?.length
          ? "import"
          : "google"

  const [source, setSource] = useState<KeywordSource>(initialSource)
  const [from, setFrom] = useState(defDates.from)
  const [to, setTo] = useState(defDates.to)
  const [syncBusy, setSyncBusy] = useState(false)
  const [queryFilter, setQueryFilter] = useState("")
  const [page, setPage] = useState(0)

  const [activeBatch, setActiveBatch] = useState<SEOImportBatch | null>(null)
  const [batchBusy, setBatchBusy] = useState(false)
  const shownBatch = activeBatch ?? seo.latestImport ?? null

  const [pushProvider, setPushProvider] = useState<"indexnow" | "baidu">(seo.connected.indexNow ? "indexnow" : seo.connected.baidu ? "baidu" : "indexnow")
  const [pushText, setPushText] = useState(`https://${domain}/`)
  const [pushBusy, setPushBusy] = useState(false)

  const [csvProvider, setCsvProvider] = useState<"google" | "bing" | "yandex" | "baidu">("baidu")
  const [csvFrom, setCsvFrom] = useState(defDates.from)
  const [csvTo, setCsvTo] = useState(defDates.to)
  const [csvText, setCsvText] = useState("")
  const [csvBusy, setCsvBusy] = useState(false)

  const activeSnap = source !== "import" ? seo.providers[source] : undefined
  const activeRows: SEOKeywordRow[] = source === "import" ? (shownBatch?.rows ?? []) : (activeSnap?.keywords ?? [])
  const filteredRows = useMemo(
    () => activeRows.filter(r => r.query.toLocaleLowerCase().includes(queryFilter.toLocaleLowerCase())),
    [activeRows, queryFilter],
  )
  const pageSize = 15
  const totalPages = Math.max(1, Math.ceil(filteredRows.length / pageSize))
  const curPage = Math.min(page, totalPages - 1)
  const shownRows = filteredRows.slice(curPage * pageSize, (curPage + 1) * pageSize)

  const engineVisits = useMemo(() => {
    const m: Record<string, number> = {}
    for (const e of seo.organicEngines) m[e.engine] = e.visitors
    return m
  }, [seo.organicEngines])

  const isSourceConnected = source === "import" || seo.connected[source]

  async function handleSync() {
    if (readonly || syncBusy || source === "import") return
    setSyncBusy(true)
    try {
      await syncSiteSEOFn(domain, { provider: source, from, to })
      showToast("搜索平台数据已同步")
      onReload()
    } catch (err) {
      showToast(err instanceof Error ? err.message : "同步失败", "error")
    } finally {
      setSyncBusy(false)
    }
  }

  async function handleSelectBatch(id: number) {
    setBatchBusy(true)
    try {
      const res = await getSiteSEOImportFn(base, id)
      setActiveBatch(res.batch)
      setPage(0)
    } catch (err) {
      showToast(err instanceof Error ? err.message : "读取导入报告失败", "error")
    } finally {
      setBatchBusy(false)
    }
  }

  async function handleDeleteBatch() {
    if (readonly || !shownBatch || batchBusy) return
    setBatchBusy(true)
    try {
      await deleteSiteSEOImportFn(domain, shownBatch.id)
      showToast("已删除导入报告")
      setActiveBatch(null)
      onReload()
    } catch (err) {
      showToast(err instanceof Error ? err.message : "删除失败", "error")
    } finally {
      setBatchBusy(false)
    }
  }

  async function handlePush() {
    if (readonly || pushBusy) return
    const urls = pushText.split(/\r?\n/).map(s => s.trim()).filter(Boolean)
    if (!urls.length) {
      showToast("请输入需要推送的网址", "error")
      return
    }
    setPushBusy(true)
    try {
      const res = await pushSiteSEOFn(domain, { provider: pushProvider, urls })
      showToast(res.entry.message, res.entry.ok ? "success" : "error")
      onReload()
    } catch (err) {
      showToast(err instanceof Error ? err.message : "推送失败", "error")
    } finally {
      setPushBusy(false)
    }
  }

  function fillTopUrls() {
    const paths = new Set<string>(["/"])
    for (const eng of seo.organicEngines) {
      for (const lp of eng.topPages) {
        if (lp.path.startsWith("/")) paths.add(lp.path)
        if (paths.size >= 6) break
      }
      if (paths.size >= 6) break
    }
    setPushText(Array.from(paths).map(p => `https://${domain}${p}`).join("\n"))
  }

  async function handleImportCSV(event: React.FormEvent) {
    event.preventDefault()
    if (readonly || csvBusy || !csvText.trim()) return
    setCsvBusy(true)
    try {
      const res = await importSiteSEOCsvFn(domain, { provider: csvProvider, from: csvFrom, to: csvTo, csvText })
      setActiveBatch(res.batch)
      setSource("import")
      setCsvText("")
      setPage(0)
      showToast("关键词 CSV 已导入")
      onReload()
    } catch (err) {
      showToast(err instanceof Error ? err.message : "导入失败", "error")
    } finally {
      setCsvBusy(false)
    }
  }

  return (
    <div className="space-y-4">
      <div className="grid gap-3 sm:grid-cols-3 lg:grid-cols-6">
        {[
          { key: "google", label: "Google", brand: "google" as const, ok: seo.connected.google, vis: engineVisits.Google || 0, pick: "google" as KeywordSource },
          { key: "bing", label: "Bing", brand: "bing" as const, ok: seo.connected.bing, vis: engineVisits.Bing || 0, pick: "bing" as KeywordSource },
          { key: "yandex", label: "Yandex", brand: "yandex" as const, ok: seo.connected.yandex, vis: engineVisits.Yandex || 0, pick: "yandex" as KeywordSource },
          { key: "baidu", label: t("百度"), brand: "baidu" as const, ok: seo.connected.baidu, vis: engineVisits.Baidu || 0, pick: "import" as KeywordSource },
          { key: "ddg", label: "DuckDuckGo", brand: "duckduckgo" as const, ok: seo.duckDuckGo.bingConnected || seo.duckDuckGo.indexNowConnected, vis: seo.duckDuckGo.visitors, pick: null },
          { key: "indexnow", label: "IndexNow", brand: null, ok: seo.connected.indexNow, vis: null, pick: null },
        ].map(item => (
          <button
            key={item.key}
            type="button"
            disabled={!item.pick}
            onClick={() => { if (item.pick) { setSource(item.pick); setPage(0) } }}
            className={`squircle rounded-xl border p-3 text-left transition ${item.pick && source === item.pick ? "border-indigo-400 bg-indigo-50/40" : "border-gray-200 hover:border-gray-300"} ${!item.pick ? "cursor-default" : ""}`}
          >
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-xs font-medium text-gray-800">
                {item.brand ? <BrandIcon name={item.brand} className="size-3.5" /> : <UIIcon name="rocket" className="text-xs text-gray-600" />}
                {item.label}
              </span>
              <span className={`size-2 rounded-full ${item.ok ? "bg-green-500" : "bg-gray-300"}`} title={t(item.ok ? "已配置" : "未配置")} />
            </div>
            <div className="mt-1.5 text-sm font-semibold text-gray-900 tabular-nums">
              {item.vis !== null ? `${num.format(item.vis)} ${t("访客")}` : t(item.ok ? "推送就绪" : "未配置")}
            </div>
          </button>
        ))}
      </div>

      <div className="squircle rounded-xl border border-gray-200 p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div className="report-tabs flex flex-wrap items-center gap-1">
            {(["google", "bing", "yandex", "import"] as const).map(item => (
              <button
                key={item}
                type="button"
                aria-pressed={source === item}
                onClick={() => { setSource(item); setPage(0) }}
                className={`squircle report-tab-trigger rounded-md ${source === item ? "bg-gray-100 text-gray-900" : ""}`}
              >
                <span>{item === "google" ? "Google" : item === "bing" ? "Bing" : item === "yandex" ? "Yandex" : t("已导入 CSV")}</span>
              </button>
            ))}
          </div>

          {source !== "import" && !readonly ? (
            <div className="flex flex-wrap items-center gap-2 text-xs">
              {source === "google" || source === "yandex" ? (
                <>
                  <input className="squircle input py-1 text-xs" type="date" value={from} onChange={e => setFrom(e.target.value)} aria-label={t("开始日期")} />
                  <span className="text-gray-400">–</span>
                  <input className="squircle input py-1 text-xs" type="date" min={from} value={to} onChange={e => setTo(e.target.value)} aria-label={t("结束日期")} />
                </>
              ) : null}
              {isSourceConnected ? (
                <ActionButton type="button" className="btn btn-secondary" icon="refresh" loading={syncBusy} onClick={() => void handleSync()}>
                  {t("立即同步")}
                </ActionButton>
              ) : (
                <Link to="/sites/$domain/settings/seo" params={{ domain }} className="squircle btn btn-primary">
                  {t("前往绑定接口")}
                </Link>
              )}
            </div>
          ) : source === "import" && seo.imports.length ? (
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <select
                className="squircle input py-1 text-xs"
                disabled={batchBusy}
                value={shownBatch?.id ?? ""}
                onChange={e => void handleSelectBatch(Number(e.target.value))}
                aria-label={t("选择导入报告")}
              >
                {seo.imports.map(b => (
                  <option key={b.id} value={b.id}>
                    {`${b.provider.toUpperCase()} · ${b.from} – ${b.to} · #${b.id} (${b.rowCount})`}
                  </option>
                ))}
              </select>
              {!readonly && shownBatch ? (
                <button type="button" className="squircle btn btn-danger py-1 text-xs" disabled={batchBusy} onClick={() => void handleDeleteBatch()}>
                  {t("删除")}
                </button>
              ) : null}
            </div>
          ) : null}
        </div>

        {activeSnap?.indexStats ? (
          <div className="mb-3 flex flex-wrap gap-2 text-xs text-gray-600">
            {activeSnap.resource ? <span className="squircle rounded-md bg-gray-50 px-2.5 py-1 font-mono">{activeSnap.resource}</span> : null}
            {activeSnap.indexStats.sitemapsCount ? <span className="squircle rounded-md bg-gray-50 px-2.5 py-1">Sitemaps: {activeSnap.indexStats.sitemapsCount}</span> : null}
            {activeSnap.indexStats.inIndex ? <span className="squircle rounded-md bg-gray-50 px-2.5 py-1">{t("已收录页面")}: {num.format(activeSnap.indexStats.inIndex)}</span> : null}
            {activeSnap.indexStats.crawledPages ? <span className="squircle rounded-md bg-gray-50 px-2.5 py-1">{t("已抓取页")}: {num.format(activeSnap.indexStats.crawledPages)}</span> : null}
            {activeSnap.indexStats.crawlErrors ? <span className="squircle rounded-md bg-red-50 px-2.5 py-1 text-red-700">{t("抓取错误")}: {num.format(activeSnap.indexStats.crawlErrors)}</span> : null}
            {activeSnap.indexStats.sqi ? <span className="squircle rounded-md bg-gray-50 px-2.5 py-1">Yandex SQI: {num.format(activeSnap.indexStats.sqi)}</span> : null}
            {activeSnap.indexStats.searchablePages ? <span className="squircle rounded-md bg-gray-50 px-2.5 py-1">{t("可索引页面")}: {num.format(activeSnap.indexStats.searchablePages)}</span> : null}
          </div>
        ) : null}

        {activeRows.length ? (
          <>
            <div className="mb-2.5 flex items-center justify-between gap-2">
              <input
                type="search"
                className="squircle input max-w-xs py-1 text-xs"
                placeholder={t("筛选关键词…")}
                value={queryFilter}
                onChange={e => { setQueryFilter(e.target.value); setPage(0) }}
              />
              <span className="text-xs text-gray-500 tabular-nums">
                {activeSnap?.from && activeSnap?.to ? `${activeSnap.from} – ${activeSnap.to} · ` : ""}
                {filteredRows.length} {t("条")}
              </span>
            </div>
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs tabular-nums">
                <thead>
                  <tr className="border-b border-gray-100 text-gray-500">
                    <th className="py-1.5 font-medium">{t("关键词")}</th>
                    <th className="py-1.5 text-end font-medium">{t("点击")}</th>
                    <th className="py-1.5 text-end font-medium">{t("展现量")}</th>
                    <th className="py-1.5 text-end font-medium">{t("点击率")}</th>
                    <th className="py-1.5 text-end font-medium">{t("平均排名")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-gray-100">
                  {shownRows.map(r => (
                    <tr key={r.query}>
                      <td className="py-1.5 font-medium text-gray-800">{r.query}</td>
                      <td className="py-1.5 text-end text-gray-800">{num.format(r.clicks)}</td>
                      <td className="py-1.5 text-end text-gray-600">{r.impressions !== null ? num.format(r.impressions) : "—"}</td>
                      <td className="py-1.5 text-end text-gray-600">{r.ctr !== null ? `${(r.ctr * 100).toFixed(2)}%` : "—"}</td>
                      <td className="py-1.5 text-end font-medium text-gray-900">{r.position !== null ? r.position.toFixed(1) : "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {totalPages > 1 ? (
              <div className="mt-2.5 flex items-center justify-end gap-2 text-xs">
                <button type="button" className="squircle btn py-1" disabled={curPage === 0} onClick={() => setPage(p => Math.max(0, p - 1))}>{t("上一页")}</button>
                <span className="text-gray-500 tabular-nums">{curPage + 1} / {totalPages}</span>
                <button type="button" className="squircle btn py-1" disabled={curPage + 1 >= totalPages} onClick={() => setPage(p => p + 1)}>{t("下一页")}</button>
              </div>
            ) : null}
          </>
        ) : (
          <p className="py-3 text-xs text-gray-500">
            {source === "import"
              ? t("暂无已导入的关键词 CSV，可在下方导入来自 Google、Bing、Yandex 或百度搜索资源平台的导出文件。")
              : isSourceConnected
                ? t("已配置当前搜索引擎凭证，点击上方「立即同步」拉取最新关键词与索引数据。")
                : t("尚未绑定当前搜索引擎，可前往设置填写密钥，或直接在下方导入官方导出的 CSV 报告。")}
          </p>
        )}
      </div>

      <div className="grid gap-3 lg:grid-cols-3">
        <OpportunityList
          title="冲刺首页潜力词（4–15 名）"
          hint="展现较高、稍加内链或优化内容即可进入前 3 名"
          rows={seo.opportunities.quickWins}
          locale={locale}
          emptyText="暂无符合条件的潜力词"
        />
        <OpportunityList
          title="高展现低点击（优化标题与摘要）"
          hint="已有一定展示但点击率偏低，建议优化 Title 与 Meta Description"
          rows={seo.opportunities.lowCtr}
          locale={locale}
          emptyText="暂无低点击率高展现词"
        />
        <OpportunityList
          title="核心前三优势词"
          hint="稳定带来核心流量的前三排名关键词"
          rows={seo.opportunities.topRank}
          locale={locale}
          emptyText="暂无排名第 1–3 名关键词"
        />
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <div className="squircle rounded-xl border border-gray-200 p-4">
          <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("各搜索引擎站内实测表现（含百度 / DuckDuckGo）")}</h4>
          {seo.organicEngines.length ? (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs tabular-nums">
                <thead>
                  <tr className="border-b border-gray-100 text-gray-500">
                    <th className="py-1.5 font-medium">{t("搜索引擎")}</th>
                    <th className="py-1.5 text-end font-medium">{t("访客")}</th>
                    <th className="py-1.5 text-end font-medium">{t("转化率")}</th>
                    <th className="py-1.5 font-medium pl-3">{t("主力落地页")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-gray-100">
                  {seo.organicEngines.map(eng => (
                    <tr key={eng.engine}>
                      <td className="py-1.5 font-medium text-gray-800">{eng.engine}</td>
                      <td className="py-1.5 text-end text-gray-800">{num.format(eng.visitors)}</td>
                      <td className="py-1.5 text-end text-gray-700">{eng.conversionRate.toFixed(1)}%</td>
                      <td className="py-1.5 pl-3">
                        {eng.topPages[0] ? (
                          onPickPage ? (
                            <button type="button" className="max-w-[180px] truncate font-mono text-gray-700 hover:text-gray-900" onClick={() => onPickPage(eng.topPages[0].path)}>
                              {eng.topPages[0].path}
                            </button>
                          ) : <span className="font-mono text-gray-700">{eng.topPages[0].path}</span>
                        ) : "—"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <p className="text-xs text-gray-500">{t("当前时间段暂无来自搜索引擎的访客记录。")}</p>
          )}
          <div className="mt-3 flex flex-wrap items-center gap-2 border-t border-gray-100 pt-2.5 text-[11px] text-gray-500">
            <span>DuckDuckGo：</span>
            <span>Bing {t(seo.duckDuckGo.bingConnected ? "已配置" : "未配置")}</span>
            <span>· IndexNow {t(seo.duckDuckGo.indexNowConnected ? "已配置" : "未配置")}</span>
            <span>· DuckDuckBot ({t(seo.duckDuckGo.duckDuckBotStatus === "allowed" ? "允许" : seo.duckDuckGo.duckDuckBotStatus === "blocked" ? "已拦截" : "未限制")})</span>
          </div>
        </div>

        <div className="squircle rounded-xl border border-gray-200 p-4">
          <h4 className="mb-2.5 text-sm font-medium text-gray-900">
            {activeSnap?.pages?.length ? t("热门搜索着陆页") : t("主动收录推送与最新状态")}
          </h4>
          {activeSnap?.pages?.length ? (
            <ul className="divide-y divide-gray-100 text-xs tabular-nums">
              {activeSnap.pages.slice(0, 7).map(p => (
                <li key={p.page} className="flex items-center justify-between gap-2 py-1.5">
                  <span className="min-w-0 truncate font-mono text-gray-800">{p.page}</span>
                  <span className="shrink-0 text-gray-600">{num.format(p.clicks)} {t("点击")} · {p.position !== null ? `#${p.position.toFixed(1)}` : "—"}</span>
                </li>
              ))}
            </ul>
          ) : seo.pushLogs.length ? (
            <ul className="divide-y divide-gray-100 text-xs tabular-nums">
              {seo.pushLogs.slice(0, 5).map((log, i) => (
                <li key={`${log.at}-${i}`} className="flex items-center justify-between gap-2 py-1.5">
                  <span className="min-w-0 truncate text-gray-800">
                    <span className="font-medium uppercase">{log.provider}</span> · {log.message}
                  </span>
                  <span className={`shrink-0 ${log.ok ? "text-green-600" : "text-red-600"}`}>
                    {log.remain !== undefined ? `${t("余")} ${log.remain}` : `HTTP ${log.status}`}
                  </span>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-xs text-gray-500">{t("同步 Google / Bing 后将在此显示热门页面；推送 URL 后可实时追踪收录反馈。")}</p>
          )}
        </div>
      </div>

      {!readonly ? (
        <div className="grid gap-4 lg:grid-cols-2">
          <div className="squircle rounded-xl border border-gray-200 p-4">
            <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
              <h4 className="text-sm font-medium text-gray-900">{t("主动推送收录（IndexNow / 百度）")}</h4>
              <div className="flex items-center gap-1.5 text-xs">
                <button type="button" onClick={() => setPushProvider("indexnow")} className={`squircle rounded px-2 py-0.5 ${pushProvider === "indexnow" ? "bg-gray-900 text-white" : "bg-gray-100 text-gray-700"}`}>IndexNow</button>
                <button type="button" onClick={() => setPushProvider("baidu")} className={`squircle rounded px-2 py-0.5 ${pushProvider === "baidu" ? "bg-gray-900 text-white" : "bg-gray-100 text-gray-700"}`}>{t("百度收录")}</button>
              </div>
            </div>
            <textarea
              rows={3}
              className="squircle input font-mono text-xs"
              value={pushText}
              onChange={e => setPushText(e.target.value)}
              placeholder={`https://${domain}/\nhttps://${domain}/pricing`}
            />
            <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2">
              <button type="button" className="squircle btn btn-secondary py-1 text-xs" onClick={fillTopUrls}>{t("填入首页与热门页")}</button>
              <ActionButton
                type="button"
                className="btn btn-primary py-1 text-xs"
                icon="rocket"
                loading={pushBusy}
                disabled={pushProvider === "indexnow" ? !seo.connected.indexNow : !seo.connected.baidu}
                onClick={() => void handlePush()}
              >
                {t(pushProvider === "indexnow" ? "推送至 IndexNow" : "推送至百度")}
              </ActionButton>
            </div>
            {(pushProvider === "indexnow" && !seo.connected.indexNow) || (pushProvider === "baidu" && !seo.connected.baidu) ? (
              <p className="mt-2 text-[11px] text-gray-500">
                {t("尚未配置该推送凭证，")}<Link to="/sites/$domain/settings/seo" params={{ domain }} className="text-indigo-600 hover:underline">{t("前往站点设置填写")}</Link>
              </p>
            ) : null}
          </div>

          <div className="squircle rounded-xl border border-gray-200 p-4">
            <h4 className="mb-2.5 text-sm font-medium text-gray-900">{t("导入搜索关键词 CSV（支持百度 / Google / Bing / Yandex）")}</h4>
            <form className="space-y-2.5 text-xs" onSubmit={e => void handleImportCSV(e)}>
              <div className="grid grid-cols-3 gap-2">
                <select className="squircle input py-1 text-xs" value={csvProvider} onChange={e => setCsvProvider(e.target.value as typeof csvProvider)}>
                  <option value="baidu">{t("百度搜索资源")}</option>
                  <option value="google">Google</option>
                  <option value="bing">Bing</option>
                  <option value="yandex">Yandex</option>
                </select>
                <input className="squircle input py-1 text-xs" type="date" required value={csvFrom} onChange={e => setCsvFrom(e.target.value)} />
                <input className="squircle input py-1 text-xs" type="date" required min={csvFrom} value={csvTo} onChange={e => setCsvTo(e.target.value)} />
              </div>
              <input
                type="file"
                accept=".csv,text/csv"
                className="block w-full text-xs text-gray-600"
                onChange={async e => {
                  const file = e.target.files?.[0]
                  if (!file) return
                  if (file.size > 512 * 1024) {
                    showToast("CSV 文件不能超过 512 KB", "error")
                    return
                  }
                  setCsvText(await file.text())
                }}
              />
              <ActionButton type="submit" className="btn btn-secondary py-1 text-xs" icon="upload" loading={csvBusy} disabled={!csvText.trim()}>
                {t("导入并分析关键词")}
              </ActionButton>
            </form>
          </div>
        </div>
      ) : null}
    </div>
  )
}
