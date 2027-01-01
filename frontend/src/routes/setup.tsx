import { ActionButton } from "~/components/ActionButton"
import { BrandMark } from "~/components/BrandMark"
import { SiteFooter } from "~/components/Shell"
import { instanceSetupFn, meFn, setupAdminFn } from "~/lib/actions"
import { useT } from "~/lib/i18n"
import { createFileRoute, Link, redirect, useRouter } from "@tanstack/react-router"
import { useState } from "react"
import { PasswordInput } from "~/components/PasswordInput"
import { UIIcon } from "~/components/UIIcon"
import { LoginBandEffect } from "~/components/LoginBandEffect"
import { resolveLoginEffect } from "~/lib/login-effect"

export const Route = createFileRoute("/setup")({
  loader: async () => {
    if (await meFn()) throw redirect({to: "/dashboard", replace: true})
    if (!(await instanceSetupFn()).needsSetup) throw redirect({to: "/login", replace: true})
    return {}
  },
  component: SetupPage,
})

function SetupPage() {
  const { t, locale } = useT()
  const router = useRouter()
  const [name, setName] = useState("")
  const [email, setEmail] = useState("")
  const [password, setPassword] = useState("")
  const [error, setError] = useState("")
  const [pending, setPending] = useState(false)
  const installing = new URLSearchParams(window.location.search).get("installed") === "1"
  const [effect] = useState(() => resolveLoginEffect())

  return (
    <div className="auth-page">
      <main className={installing ? "auth-main install-page" : "auth-main"}>
        <section className={installing ? "install-admin" : "auth-panel"}>
          <div data-radius="large" className={installing ? "squircle ui-surface install-card" : "squircle ui-surface login-card"}>
            {installing ? <>
              <header><BrandMark /><span>{t("第 2 步，共 2 步")}</span></header>
              <h1 className="page-heading">{t("创建管理员")}</h1>
              <p className="mt-1 text-xs leading-5 text-gray-500">{t("创建完成后请去掉 -install，保留相同的 -data 与 -env-file 参数启动。")}</p>
            </> : (
            <header className={`login-band login-band--${effect}`}>
              <LoginBandEffect effect={effect} />
              <Link to="/" className="login-band-logo" aria-label="Plost"><BrandMark animated /></Link>
              <h1>{t("创建管理员")}</h1>
              <p>{t("footer.own")}</p>
            </header>
            )}
            <form
              className="login-body"
              onSubmit={async event => {
                event.preventDefault()
                setPending(true)
                setError("")
                try {
                  await setupAdminFn({data: {name, email, password, locale}})
                  await router.invalidate()
                  await router.navigate({to: "/dashboard", replace: true})
                } catch (failure) {
                  setError(failure instanceof Error ? failure.message : t("创建管理员失败，请重试。"))
                } finally {
                  setPending(false)
                }
              }}
            >
              <label className="login-field">
                <span className="login-label">{t("profile.nickname")}</span>
                <span className="login-input">
                  <UIIcon name="user" className="login-input-icon" />
                  <input className="squircle input" name="name" autoComplete="name" value={name} onChange={event => setName(event.target.value)} maxLength={255} required />
                </span>
              </label>
              <label className="login-field">
                <span className="login-label">{t("邮箱")}</span>
                <span className="login-input">
                  <UIIcon name="mail" className="login-input-icon" />
                  <input className="squircle input" name="email" type="email" autoComplete="email" value={email} onChange={event => setEmail(event.target.value)} maxLength={255} required />
                </span>
              </label>
              <label className="login-field">
                <span className="login-label">{t("密码")}</span>
                <span className="login-input">
                  <UIIcon name="lock" className="login-input-icon" />
                  <PasswordInput className="squircle input" name="password" autoComplete="new-password" value={password} onChange={event => setPassword(event.target.value)} minLength={8} maxLength={72} required />
                </span>
              </label>
              {error ? <p role="alert" className={installing ? "text-sm" : "text-sm text-red-600"}>{t(error)}</p> : null}
              <div className="login-actions">
                <ActionButton className="btn btn-primary setup-submit w-full" loading={pending} type="submit">
                  {pending ? t("创建中…") : t("创建管理员")}
                </ActionButton>
              </div>
            </form>
          </div>
        </section>
      </main>
      {!installing && <SiteFooter />}
    </div>
  )
}
