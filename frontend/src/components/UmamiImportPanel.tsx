import { useCallback, useEffect, useMemo, useState } from "react"
import { ActionButton } from "./ActionButton"
import { PasswordInput } from "./PasswordInput"
import { Select } from "./Select"
import { ConfirmModal, Field, FormActions, SettingsForm } from "./SettingsForm"
import { Toggle } from "./Toggle"
import { Tile } from "./Tile"
import { UIIcon } from "./UIIcon"
import { type Site } from "~/lib/actions"
import { cleanDomainInput } from "~/lib/domain-input"
import { intlLocale, useT } from "~/lib/i18n"
import { readSettings, useCachedState } from "~/lib/settings-cache"
import {
  umamiCancelFn, umamiConnectFn, umamiImportedFn, umamiRemoveFn, umamiStartFn, umamiStatusFn,
  type UmamiImported, type UmamiJob, type UmamiJobSite, type UmamiWebsite,
} from "~/lib/umami-import-actions"

const NEW_SITE = "\u0000new"

type Choice = { on: boolean; target: string; domain: string }

export function UmamiImportPanel() {
  const { t, locale } = useT()
  const [sites, setSites] = useCachedState<Site[]>("siteDomains", [])
  const [url, setUrl] = useState("")
  const [websites, setWebsites] = useState<UmamiWebsite[] | null>(null)
  const [choices, setChoices] = useState<Record<string, Choice>>({})
  const [job, setJob] = useState<UmamiJob | null>(null)
  const [imported, setImported] = useState<UmamiImported[] | null>(null)
  const [removing, setRemoving] = useState<UmamiImported | null>(null)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState("")
  const running = job?.state === "running"

  const number = useMemo(() => new Intl.NumberFormat(intlLocale(locale)), [locale])
  const day = useMemo(() => new Intl.DateTimeFormat(intlLocale(locale), { year: "numeric", month: "2-digit", day: "2-digit" }), [locale])
  const date = (seconds: number) => seconds ? day.format(new Date(seconds * 1000)) : "—"

  const loadImported = useCallback(() => umamiImportedFn().then(r => setImported(r.sites), () => {}), [])
  const loadSites = useCallback(() => readSettings<Site[]>("siteDomains").then(setSites, () => {}), [setSites])
  useEffect(() => {
    void umamiStatusFn().then(r => setJob(r.job), () => {})
    void loadImported()
    void loadSites()
  }, [loadImported, loadSites])
  useEffect(() => {
    if (!running) return
    let stop = false
    const timer = window.setInterval(() => {
      void umamiStatusFn().then(r => {
        if (stop) return
        setJob(r.job)
        if (r.job?.state !== "running") { setWebsites(null); void loadImported(); void loadSites() }
      }, () => {})
    }, 1000)
    return () => { stop = true; window.clearInterval(timer) }
  }, [running, loadImported, loadSites])

  const choose = (list: UmamiWebsite[]) => {
    const next: Record<string, Choice> = {}
    for (const w of list) {
      const domain = cleanDomainInput(w.domain)
      const match = sites.find(s => s.domain === domain)
      next[w.id] = { on: w.events > 0, target: match ? match.domain : NEW_SITE, domain }
    }
    setChoices(next)
    setWebsites(list)
  }
  const update = (id: string, change: Partial<Choice>) => setChoices(c => ({ ...c, [id]: { ...c[id], ...change } }))
  const selected = (websites || []).filter(w => choices[w.id]?.on)
  const ready = selected.length > 0 && selected.every(w => choices[w.id].target !== NEW_SITE || cleanDomainInput(choices[w.id].domain))

  const start = async () => {
    setError("")
    const targets = selected.map(w => ({ websiteId: w.id, domain: choices[w.id].target === NEW_SITE ? cleanDomainInput(choices[w.id].domain) : choices[w.id].target }))
    const result = await umamiStartFn(url.trim(), Intl.DateTimeFormat().resolvedOptions().timeZone || "Etc/UTC", targets)
    setJob(result.job)
  }

  return <>
    <Tile icon="download" title="从 Umami 导入">
      {running && job ? <JobProgress job={job} number={number} onCancel={async () => { await umamiCancelFn() }} /> : <>
        {job ? <JobResult job={job} number={number} date={date} /> : null}
        {websites ? <div className="space-y-4">
          {websites.length ? <ul className="divide-y divide-gray-100 text-sm">
            {websites.map(w => {
              const c = choices[w.id]
              return <li key={w.id} className="settings-list-row grid gap-3 py-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,16rem)] sm:items-center">
                <div className="min-w-0">
                  <Toggle checked={c.on} disabled={w.events === 0} onChange={on => update(w.id, { on })}>
                    <span className="[overflow-wrap:anywhere]">{w.name || w.domain}{w.domain && w.name !== w.domain ? <span className="text-gray-500"> · {w.domain}</span> : null}</span>
                  </Toggle>
                  <span className="mt-1 block text-xs text-gray-500">{t("{0} 条事件", { 0: number.format(w.events) })}{w.events ? ` · ${date(w.first)} – ${date(w.last)}` : ""}</span>
                </div>
                {c.on ? <div className="grid min-w-0 gap-2">
                  <Select aria-label={t("导入到")} className="squircle input" value={c.target} onValueChange={target => update(w.id, { target })}>
                    {sites.map(s => <option key={s.domain} value={s.domain}>{s.name && s.name !== s.domain ? `${s.name}（${s.domain}）` : s.domain}</option>)}
                    <option value={NEW_SITE}>{t("新建网站")}</option>
                  </Select>
                  {c.target === NEW_SITE ? <input className="squircle input font-mono" aria-label={t("新网站域名")} placeholder="example.com" value={c.domain} autoComplete="off" spellCheck={false} onChange={e => update(w.id, { domain: e.target.value })} /> : null}
                </div> : null}
              </li>
            })}
          </ul> : <div className="settings-empty"><UIIcon name="globe" /><span>{t("Umami 里没有网站。")}</span></div>}
          <SettingsForm onSubmit={start}>
            <FormActions>
              <ActionButton type="submit" className="btn btn-primary" disabled={!ready}>{t("开始导入")}</ActionButton>
              <ActionButton className="btn btn-secondary" onClick={() => { setWebsites(null); setError("") }}>{t("断开")}</ActionButton>
            </FormActions>
          </SettingsForm>
        </div> : <SettingsForm onSubmit={async () => { await loadSites(); choose((await umamiConnectFn(url.trim())).websites) }}>
          <Field label="Umami 数据库地址">
            <PasswordInput className="squircle input font-mono" value={url} required autoComplete="off" spellCheck={false} placeholder="postgres://umami:password@127.0.0.1:5432/umami" onChange={e => setUrl(e.target.value)} />
          </Field>
          <FormActions><ActionButton type="submit" className="btn btn-primary" disabled={!url.trim()}>{t("连接")}</ActionButton></FormActions>
        </SettingsForm>}
      </>}
      {error ? <p role="alert" className="mt-3 text-sm text-red-600">{t(error)}</p> : null}
    </Tile>
    <Tile icon="list" title="已导入的数据">
      {imported && imported.length === 0 ? <div className="settings-empty"><UIIcon name="download" /><span>{t("还没有从 Umami 导入的数据。")}</span></div> : null}
      {imported && imported.length ? <ul className="divide-y divide-gray-100 text-sm">
        {imported.map(s => <li key={s.domain} className="settings-list-row flex min-w-0 flex-wrap items-center justify-between gap-3 py-2">
          <span className="min-w-0 flex-1">
            <span className="block [overflow-wrap:anywhere]">{s.name && s.name !== s.domain ? <>{s.name} <span className="text-gray-500">· {s.domain}</span></> : s.domain}</span>
            <span className="block text-xs text-gray-500">{t("{0} 条事件", { 0: number.format(s.events) })}</span>
          </span>
          <ActionButton className="shrink-0 text-red-600 hover:text-red-700" disabled={running} onClick={() => { setError(""); setRemoving(s) }}>{t("删除")}</ActionButton>
        </li>)}
      </ul> : null}
    </Tile>
    <ConfirmModal open={!!removing} title={t("删除导入的数据")} confirmLabel={t("删除")} danger pending={pending} onClose={() => setRemoving(null)} onSubmit={async () => {
      if (!removing) return
      setPending(true)
      try { setJob((await umamiRemoveFn(removing.domain)).job); setRemoving(null) }
      catch (err) { setError(err instanceof Error ? err.message : "删除失败"); setRemoving(null) }
      finally { setPending(false) }
    }}>
      <p>{t("将删除 {0} 中从 Umami 导入的 {1} 条事件，Plost 自己采集的数据保留。", { 0: removing?.domain || "", 1: removing ? number.format(removing.events) : "" })}</p>
    </ConfirmModal>
  </>
}

function JobProgress({ job, number, onCancel }: { job: UmamiJob; number: Intl.NumberFormat; onCancel: () => Promise<void> }) {
  const { t } = useT()
  const phase = job.phase === "cleanup" ? (job.kind === "remove" ? "正在删除" : "正在撤回") : job.phase === "verify" ? "正在核对" : "正在导入"
  return <div className="space-y-4">
    <p role="status" className="text-sm font-medium text-gray-900">{t(phase)}{job.kind === "remove" && job.removed ? ` · ${number.format(job.removed)}` : ""}</p>
    {job.kind === "import" ? <ul className="space-y-3 text-sm">
      {job.sites.map(s => {
        const share = s.total ? Math.min(1, s.read / s.total) : 0
        return <li key={s.websiteId} className="space-y-1">
          <div className="flex min-w-0 justify-between gap-3">
            <span className="min-w-0 [overflow-wrap:anywhere]">{s.name} <span className="text-gray-500">→ {s.domain}</span></span>
            <span className="shrink-0 tabular-nums text-gray-500">{number.format(s.read)} / {number.format(s.total)}</span>
          </div>
          <div className="squircle h-2 overflow-hidden bg-gray-100" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(share * 100)} aria-label={s.domain}>
            <div className="h-full bg-[var(--accent-color)] transition-[width] duration-500" style={{ width: `${share * 100}%` }} />
          </div>
        </li>
      })}
    </ul> : null}
    {job.kind === "import" && job.phase !== "cleanup" ? <FormActions><ActionButton className="btn btn-secondary" onClick={onCancel}>{t("取消导入")}</ActionButton></FormActions> : null}
  </div>
}

function JobResult({ job, number, date }: { job: UmamiJob; number: Intl.NumberFormat; date: (seconds: number) => string }) {
  const { t } = useT()
  if (job.kind === "remove") {
    return <p role="status" className={`mb-4 text-sm ${job.state === "done" ? "text-gray-900" : "text-red-600"}`}>{job.state === "done" ? t("已删除 {0} 条导入的事件", { 0: number.format(job.removed || 0) }) : t(job.error || "删除失败")}</p>
  }
  const title = job.state === "done" ? "导入完成" : job.state === "cancelled" ? "已取消导入，写入的数据已撤回" : "导入失败，写入的数据已撤回"
  return <div className="mb-6 space-y-3 text-sm">
    <p role="status" className={`font-medium ${job.state === "done" ? "text-gray-900" : "text-red-600"}`}>{t(title)}</p>
    {job.state === "failed" && job.error ? <p className="text-red-600 [overflow-wrap:anywhere]">{t(job.error)}</p> : null}
    <ul className="divide-y divide-gray-100">
      {job.sites.map((s: UmamiJobSite) => <li key={s.websiteId} className="settings-list-row space-y-1 py-2">
        <span className="block [overflow-wrap:anywhere]">{s.name} <span className="text-gray-500">→ {s.domain}{s.created ? ` · ${t("新建")}` : ""}</span></span>
        <span className="block text-xs text-gray-500">
          {t("新增 {0} 条", { 0: number.format(s.inserted) })}
          {s.alreadyImported ? ` · ${t("已存在 {0} 条", { 0: number.format(s.alreadyImported) })}` : ""}
          {s.skipped + s.otherTypes ? ` · ${t("跳过 {0} 条", { 0: number.format(s.skipped + s.otherTypes) })}` : ""}
          {s.days ? ` · ${t("核对 {0} 天", { 0: number.format(s.days) })}` : ""}
          {s.until ? ` · ${t("截至 {0}", { 0: date(s.until) })}` : ""}
        </span>
        {s.problems?.length ? <ul className="list-disc space-y-0.5 pl-5 text-xs text-red-600">{s.problems.map(p => <li key={p}>{p}</li>)}</ul> : null}
      </li>)}
    </ul>
  </div>
}
