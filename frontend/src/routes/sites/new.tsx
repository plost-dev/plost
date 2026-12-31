import { Select } from "~/components/Select"
import { TrackingSnippet } from "~/components/TrackingSnippet"
import { ActionButton, ActionLink } from "~/components/ActionButton"
import { Surface } from "~/components/Surface"
import { WizardSteps } from "~/components/WizardSteps"
import { UIIcon } from "~/components/UIIcon"
import { Toggle } from "~/components/Toggle"
import { Navigate, createFileRoute } from "@tanstack/react-router"
import { useEffect, useMemo, useRef, useState } from "react"
import { Shell } from "~/components/Shell"
import { cancelSiteDraftFn, commitSiteDraftFn, meFn, prepareSiteDraftFn, siteDraftReadyFn } from "~/lib/actions"
import { clearSettingsCache } from "~/lib/settings-cache"
import { useT } from "~/lib/i18n"
import { timezoneOptions } from "~/lib/timezones"
import { cleanDomainInput } from "~/lib/domain-input"
import { SuccessCheck } from "~/components/SuccessCheck"
import { SiteSuccessCelebration } from "~/components/SiteSuccessCelebration"

export const Route = createFileRoute("/sites/new")({
  loader: async () => ({ me: await meFn() }),
  component: NewSitePage,
})


function NewSitePage() {
  const { me } = Route.useLoaderData()
  const { t } = useT()
  const [step, setStep] = useState(1)
  const [name, setName] = useState("")
  const [domain, setDomain] = useState("")
  const [timezone, setTimezone] = useState(Intl.DateTimeFormat().resolvedOptions().timeZone || "Asia/Shanghai")
  const [check, setCheck] = useState(false)
  const ZONES = useMemo(() => timezoneOptions(timezone), [timezone])
  const [created, setCreated] = useState("")
  const [draft, setDraft] = useState("")
  const draftRef = useRef("")
  const [error, setError] = useState("")
  const [pending, setPending] = useState(false)
  const [ready, setReady] = useState(false)
  const origin = typeof window === "undefined" ? "" : window.location.origin
  const site = created || domain
  const snippet = `<script defer data-domain="${site}" src="${origin}/script.js"></script>`
  useEffect(() => () => { if (draftRef.current) void cancelSiteDraftFn(draftRef.current).catch(() => {}) }, [])
  const back = (step: number) => { setError(""); setStep(step) }

  if (!me) {
    return <Navigate to="/login" />
  }

  return (
    <Shell user={me}>
      <div className="new-site-page">
      <div className="new-site-blueprint" aria-hidden="true"><i /><i /><i /><i /><b /><b /><b /><b /></div>
      <div className="new-site-wizard min-w-0 w-full">
        <div className="new-site-head">
          <h1 className="new-site-title"><span className="squircle new-site-title-mark" aria-hidden="true"><UIIcon name="plus" /></span>{t("site.new_title")}</h1>
          <WizardSteps step={created ? 4 : step} />
        </div>
        <div className="new-site-card"><span className="new-site-cross" aria-hidden="true" /><span className="new-site-cross" aria-hidden="true" />
        <Surface className={`setup-card${created ? " site-success-card" : ""}`}>
        {step === 1 ? (
          <form
            className="space-y-6"
            onSubmit={async (e) => {
              e.preventDefault()
              setError("")
              setPending(true)
              try {
                const prepared = await prepareSiteDraftFn({ data: { domain: cleanDomainInput(domain), timezone, name, check, replace: draftRef.current } })
                setDomain(prepared.domain)
                setName(prepared.name)
                setTimezone(prepared.timezone)
                setDraft(prepared.draft)
                draftRef.current = prepared.draft
                setReady(false)
                setStep(2)
              } catch (err) {
                setError(err instanceof Error ? err.message : t("无法创建站点"))
              } finally {
                setPending(false)
              }
            }}
          >
            <label className="block text-sm font-medium text-gray-900">
              {t("站点名称")}
              <span className="login-input mt-2">
                <UIIcon name="browser" className="login-input-icon" />
                <input className="squircle input" title={t("在站点列表中显示，留空则默认使用域名。")} placeholder={t("如：我的博客")} value={name} onChange={(e) => setName(e.target.value)} />
              </span>
            </label>
            <label className="block text-sm font-medium text-gray-900">
              {t("site.domain")}
              <span className="mt-1 block text-xs font-normal text-gray-500">{t("site.domain_hint")}</span>
              <span className="login-input mt-2">
                <UIIcon name="globe" className="login-input-icon" />
                <input className="squircle input font-mono" autoFocus autoCapitalize="none" spellCheck={false} placeholder="example.com" value={domain} onChange={(e) => setDomain(e.target.value)}
                  // A pasted address shows as its bare host at once; anything typed is tidied on leaving the field.
                  onPaste={(e) => { e.preventDefault(); setDomain(cleanDomainInput(e.clipboardData.getData("text"))) }}
                  onBlur={() => setDomain(cleanDomainInput(domain))} required />
              </span>
            </label>
            <label className="block text-sm font-medium text-gray-900">
              {t("site.timezone")}
              <span className="login-input mt-2">
                <UIIcon name="clock" className="login-input-icon" />
                <Select aria-label={t("报表时区")} className="squircle input" value={timezone} onValueChange={setTimezone}>
                  {ZONES.map((zone) => <option key={zone.value} value={zone.value}>{t(zone.label)}</option>)}
                </Select>
              </span>
            </label>
            <div className="wizard-toggle-row text-sm font-medium text-gray-900"><span>{t("站点检查")}</span><Toggle checked={check} onChange={setCheck} hideLabel>{t("开启检查")}</Toggle></div>
            {error ? <p role="alert" className="min-w-0 break-words text-sm text-red-600">{t(error || "")}</p> : null}
            <div className="wizard-actions flex min-w-0 flex-wrap justify-end gap-2">
              <ActionLink to="/dashboard" className="btn btn-secondary">{t("settings.back_sites")}</ActionLink>
              <ActionButton className="btn btn-primary" disabled={pending} type="submit">{pending ? t("检查中…") : t("site.next")}</ActionButton>
            </div>
          </form>
        ) : null}
        {step === 2 ? (
          <div className="space-y-4">
            <p className="text-sm text-gray-600">{t("site.snippet")}</p>
            <TrackingSnippet code={snippet} />
            <p className="text-xs text-gray-500">{t("确认添加后开始统计访问；现在只检查代码是否安装。")}</p>
            {error ? <p role="alert" className="min-w-0 break-words text-sm text-red-600">{t(error || "")}</p> : null}
            <div className="wizard-actions flex min-w-0 flex-wrap justify-end gap-2">
              <ActionButton type="button" className="btn btn-secondary" disabled={pending} onClick={() => back(1)}>{t("上一步")}</ActionButton>
              <ActionButton type="button" className="btn btn-secondary" disabled={pending} onClick={() => { setReady(false); setError(""); setStep(3) }}>{t("site.skip")}</ActionButton>
              <ActionButton
                type="button"
                className="btn btn-primary"
                
                disabled={pending}
                onClick={async () => {
                  setPending(true)
                  setError("")
                  try {
                    const result = await siteDraftReadyFn(draft)
                    if (result.ready) {
                      setReady(true)
                      setStep(3)
                    } else {
                      setError(t("site.waiting"))
                    }
                  } catch (err) {
                    setError(err instanceof Error ? err.message : t("site.waiting"))
                  } finally {
                    setPending(false)
                  }
                }}
              >
                {pending ? t("检查中…") : t("site.check")}
              </ActionButton>
            </div>
          </div>
        ) : null}
        {step === 3 ? (
          <div className="space-y-4">
            {created ? <div className="wizard-complete"><SuccessCheck className="wizard-complete-check"/><h2>{t("网站添加成功")}</h2><p className="text-sm text-gray-600">{t(ready ? "已检测到代码安装，后续访问将开始统计。" : "网站已添加，安装代码后即可开始统计。")}</p><SiteSuccessCelebration/></div> : <>
              <dl className="wizard-review">
                <div><dt>{t("站点名称")}</dt><dd>{name || domain}</dd></div>
                <div><dt>{t("site.domain")}</dt><dd>{domain}</dd></div>
                <div><dt>{t("site.timezone")}</dt><dd>{timezone}</dd></div>
                <div><dt>{t("站点检查")}</dt><dd>{t(check ? "已开启" : "已关闭")}</dd></div>
                <div><dt>{t("安装状态")}</dt><dd>{t(ready ? "已检测到代码安装" : "稍后安装")}</dd></div>
              </dl>
              <p className="text-sm text-gray-500">{t("确认后才会正式添加网站，返回修改会保留已填写的信息。")}</p>
            </>}
            {error ? <p role="alert" className="text-sm text-red-600">{t(error)}</p> : null}
            <div className={`wizard-actions flex min-w-0 flex-wrap justify-end gap-2${created ? " is-complete" : ""}`}>
              {created ? <ActionLink to="/sites/$domain" params={{ domain: created }} className="btn btn-primary">{t("site.done_go")}</ActionLink> : <>
                <ActionButton type="button" className="btn btn-secondary" disabled={pending} onClick={() => back(2)}>{t("上一步")}</ActionButton>
                <ActionButton type="button" className="btn btn-primary" disabled={pending} onClick={async () => {
                  if (pending) return
                  setPending(true); setError("")
                  try { const result = await commitSiteDraftFn(draft); clearSettingsCache(); setCreated(result.domain); draftRef.current = "" }
                  catch (error) { setError(error instanceof Error ? error.message : "无法创建站点") }
                  finally { setPending(false) }
                }}>{t(pending ? "添加中…" : "确认添加网站")}</ActionButton>
              </>}
            </div>
          </div>
        ) : null}
        </Surface>
        </div>
      </div>
      </div>
    </Shell>
  )
}
