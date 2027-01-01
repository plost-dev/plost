import { useState } from "react"
import { useT } from "~/lib/i18n"
import { ActionButton } from "./ActionButton"
import { BrandMark } from "./BrandMark"
import { PasswordInput } from "./PasswordInput"

const databases = { opendb: "OpenDB", postgres: "PostgreSQL", sqlite: "SQLite" }
type Driver = keyof typeof databases

export function InstallDatabase({ limit, openDBReady = true }: { limit: number; openDBReady?: boolean }) {
  const { t } = useT()
  const [pv, setPV] = useState("")
  const [manual, setManual] = useState<Driver>()
  const [url, setURL] = useState("")
  const [pending, setPending] = useState(false)
  const [error, setError] = useState("")
  const valid = /^\d*$/.test(pv) && Number.isSafeInteger(Number(pv))
  const recommended = Number(pv) > limit ? "postgres" : "opendb"
  const selected = manual ?? recommended
  const n = limit.toLocaleString("en-US")
  const hints = {
    opendb: openDBReady
      ? t("日均 PV 不超过 {n}，数据保存在本机。", { n })
      : t("未检测到本机原生库，请先放置 libopendb_ffi 或改选 SQLite。"),
    postgres: t("日均 PV 超过 {n}，需准备专用空数据库。", { n }),
    sqlite: t("内置本地数据库，无需安装原生库。"),
  }

  return <main className="auth-main install-page">
    <form className="squircle ui-surface install-card" data-radius="large" onSubmit={async event => {
      event.preventDefault()
      if (!valid || pending) return
      setPending(true)
      setError("")
      try {
        const response = await fetch("/api/install", {
          method: "POST", credentials: "omit", redirect: "error",
          headers: { "Content-Type": "application/json", "X-Plost-Request": "1" },
          body: JSON.stringify({ driver: selected, url: selected === "postgres" ? url.trim() : "" }),
        })
        if (response.status === 204) {
          window.location.replace("/setup?installed=1")
          return
        }
        if (response.status === 409) setError(t("请检查配置文件和数据目录是否可用。"))
        else if (selected === "postgres") setError(t("请检查 PostgreSQL 连接地址、权限和数据库。"))
        else if (selected === "opendb" && response.status === 422) setError(t("请检查程序旁的 OpenDB 原生库和数据目录。"))
        else setError(t("无法初始化数据库，请重试。"))
      } catch {
        setError(t("无法初始化数据库，请重试。"))
      }
      setPending(false)
    }}>
      <header><BrandMark /><span>{t("第 1 步，共 2 步")}</span></header>
      <h1 className="page-heading">{t("选择数据库")}</h1>
      <fieldset disabled={pending} onChange={() => setError("")}>
        <label className="login-field">
          <span className="login-label">{t("所有网站日均浏览量（PV）")}</span>
          <input className="squircle input" inputMode="numeric" autoComplete="off" value={pv}
            placeholder={t("不确定可留空")} aria-invalid={!valid}
            onChange={event => setPV(event.target.value.trim().replace(/^(\d{1,3})(,\d{3})+$/, value => value.replaceAll(",", "")))} />
          {!valid && <span role="alert">{t("请输入非负整数。")}</span>}
        </label>
        <div className="install-options" role="radiogroup" aria-label={t("选择数据库")}>
          {(Object.keys(databases) as Driver[]).map(driver =>
            <label key={driver} className="squircle install-option">
              <input type="radio" name="driver" value={driver} checked={selected === driver}
                onChange={() => setManual(driver)} onClick={() => setManual(driver)} />
              <span>
                <strong>
                  {databases[driver]}
                  {driver === "opendb" && <span className="install-origin">{t("自研")}</span>}
                  {valid && driver === recommended && <em>{t("推荐")}</em>}
                </strong>
                <span>{hints[driver]}</span>
              </span>
            </label>
          )}
        </div>
        {selected === "postgres" && <label className="login-field">
          <span className="login-label">{t("PostgreSQL 连接地址")}</span>
          <PasswordInput className="squircle input font-mono" value={url} onChange={event => setURL(event.target.value)}
            autoComplete="off" placeholder="postgresql://user:password@host:5432/plost" required />
        </label>}
        {error && <p role="alert">{error}</p>}
        <ActionButton type="submit" className="btn btn-primary w-full" loading={pending} disabled={!valid}>
          {t("下一步，创建管理员")}
        </ActionButton>
      </fieldset>
    </form>
  </main>
}
