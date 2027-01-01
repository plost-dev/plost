import { ActionButton } from "~/components/ActionButton"
import { useEffect, useState } from "react"
import { ConfirmModal, Field, FormActions, SettingsForm } from "~/components/SettingsForm"
import { Tile } from "~/components/Tile"
import { updateProfileFn } from "~/lib/actions"
import {
  accountAuditFn,
  accountSessionsFn,
  confirm2faFn,
  disable2faFn,
  initiate2faFn,
  regenRecoveryFn,
  revokeOtherSessionsFn,
  type SecurityAuditEvent,
} from "~/lib/auth-actions"
import { formatTimestamp } from "~/lib/format"
import { useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"
import { PasswordInput } from "~/components/PasswordInput"

const AUDIT_LABELS: Record<string, string> = {
  login_ok: "登录成功",
  login_failed: "登录失败",
  totp_failed: "两步验证失败",
  password_changed: "修改密码",
  email_changed: "修改邮箱",
  totp_enabled: "开启两步验证",
  totp_disabled: "关闭两步验证",
  recovery_regenerated: "重新生成恢复码",
  sessions_revoked: "退出其他设备",
  passkey_login: "Passkey 登录",
  passkey_added: "添加 Passkey",
  passkey_deleted: "删除 Passkey",
  api_key_created: "创建 API Key",
  api_key_deleted: "删除 API Key",
  backup_restored: "恢复备份",
  cli_password_reset: "命令行重置密码",
  cli_2fa_disabled: "命令行关闭两步验证",
}

export function AccountSecurity({
  user,
  onSaved,
}: {
  user: { email: string, totp_enabled?: boolean }
  onSaved: () => void
}) {
  const { t, locale } = useT()
  const [email, setEmail] = useState("")
  const [emailPassword, setEmailPassword] = useState("")
  const [oldPassword, setOldPassword] = useState("")
  const [password, setPassword] = useState("")
  const [confirm, setConfirm] = useState("")
  const [error, setError] = useState("")
  const [emailError, setEmailError] = useState("")
  const [passwordError, setPasswordError] = useState("")
  const [setup, setSetup] = useState<{ qr: string, secret: string } | null>(null)
  const [code, setCode] = useState("")
  const [codes, setCodes] = useState<string[] | null>(null)
  const [verificationAction, setVerificationAction] = useState<"enable" | "disable" | "recovery" | null>(null)
  const [securePassword, setSecurePassword] = useState("")
  const [secureCode, setSecureCode] = useState("")
  const [pending, setPending] = useState(false)
  const [sessions, setSessions] = useState<{ total: number, others: number } | null>(null)
  const [audit, setAudit] = useState<SecurityAuditEvent[] | null>(null)
  const [revoking, setRevoking] = useState(false)

  useEffect(() => {
    let active = true
    void accountSessionsFn().then(res => { if (active) setSessions(res) }, () => {})
    void accountAuditFn().then(res => { if (active) setAudit(res.events || []) }, () => { if (active) setAudit([]) })
    return () => { active = false }
  }, [])

  const verificationTitle = t(verificationAction === "disable" ? "security.disable_2fa"
    : verificationAction === "recovery" ? "security.generate_new" : "security.enable_2fa")

  function closeVerification() {
    setVerificationAction(null)
    setSecurePassword("")
    setSecureCode("")
  }

  async function submitVerification() {
    if (!verificationAction) return
    setPending(true)
    try {
      if (verificationAction === "enable") {
        setSetup(await initiate2faFn({ data: { password: securePassword } }))
        // The QR confirmation step also requires the current password.
        setVerificationAction(null)
      } else {
        const data = { password: securePassword, code: secureCode }
        if (verificationAction === "disable") {
          await disable2faFn({ data })
          closeVerification()
          onSaved()
        } else {
          const result = await regenRecoveryFn({ data })
          closeVerification()
          setCodes(result.codes)
        }
      }
    } finally {
      setPending(false)
    }
  }

  return (
    <>
      <Tile icon="mail" title={t("security.email")}>
        <SettingsForm
          onSubmit={async (e) => {
            e.preventDefault()
            setEmailError("")
            try {
              await updateProfileFn({ data: { email, oldPassword: emailPassword } })
              setEmail("")
              setEmailPassword("")
              showToast("邮箱已更新")
              onSaved()
            } catch (err) {
              setEmailError(err instanceof Error ? err.message : t("无法更改邮箱"))
            }
          }}
        >
          <Field label={t("security.current_email")}>
            <input className="squircle input bg-gray-50" value={user.email} disabled />
          </Field>
          <Field label={t("security.new_email")}>
            <input className="squircle input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} required />
          </Field>
          <Field label={t("security.confirm_password")}>
            <PasswordInput className="squircle input" value={emailPassword} onChange={(e) => setEmailPassword(e.target.value)} required />
          </Field>
          {emailError ? <p role="alert" className="mt-3 text-sm text-red-600">{t(emailError)}</p> : null}
          <FormActions>
            <ActionButton className="btn btn-primary" type="submit">{t("security.change_email")}</ActionButton>
          </FormActions>
        </SettingsForm>
      </Tile>
      <Tile icon="lock" title={t("security.password")}>
        <SettingsForm
          onSubmit={async (e) => {
            e.preventDefault()
            setPasswordError("")
            if (password !== confirm) {
              setPasswordError(t("两次输入的新密码不一致"))
              return
            }
            try {
              await updateProfileFn({ data: { oldPassword, password } })
              setOldPassword("")
              setPassword("")
              setConfirm("")
              showToast("密码已更新")
            } catch (err) {
              setPasswordError(err instanceof Error ? err.message : t("无法更改密码"))
            }
          }}
        >
          <Field label={t("security.old_password")}>
            <PasswordInput className="squircle input" value={oldPassword} onChange={(e) => setOldPassword(e.target.value)} required />
          </Field>
          <Field label={t("security.new_password")}>
            <PasswordInput className="squircle input" value={password} onChange={(e) => setPassword(e.target.value)} required />
          </Field>
          <Field label={t("security.confirm_new_password")}>
            <PasswordInput className="squircle input" value={confirm} onChange={(e) => setConfirm(e.target.value)} required />
          </Field>
          {passwordError ? <p role="alert" className="mt-3 text-sm text-red-600">{t(passwordError)}</p> : null}
          <FormActions>
            <ActionButton className="btn btn-primary" type="submit">{t("security.change_password")}</ActionButton>
          </FormActions>
        </SettingsForm>
      </Tile>
      <Tile icon="shield" title={t("security.2fa")}>
        {codes ? (
          <div>
            <p className="text-sm font-medium text-gray-900">{t("security.2fa_codes")}</p>
            <p className="mt-1 text-sm text-gray-500">{t("security.2fa_codes_sub")}</p>
            <div className="squircle recovery-codes">
              {codes.map((item) => <div key={item} className="min-w-0 [overflow-wrap:anywhere]">{item}</div>)}
            </div>
            <ActionButton  type="button" className="btn btn-primary mt-4" onClick={() => { setCodes(null); onSaved() }}>{t("security.2fa_done")}</ActionButton>
          </div>
        ) : setup ? (
          <SettingsForm
            onSubmit={async (e) => {
              e.preventDefault()
              setPending(true)
              try {
                const result = await confirm2faFn({ data: { code, password: securePassword } })
                setSetup(null)
                setSecurePassword("")
                setCode("")
                setCodes(result.codes)
              } catch (err) {
                setError(err instanceof Error ? err.message : t("无法启用"))
              } finally {
                setPending(false)
              }
            }}
          >
            <p className="text-sm text-gray-600">{t("security.2fa_scan")}</p>
            <img src={setup.qr} alt="" className="squircle auth-qr mt-3 size-44 rounded-md border border-gray-200 p-2" />
            <p className="mt-2 min-w-0 text-xs text-gray-500">{t("security.2fa_secret")}：<code className="[overflow-wrap:anywhere]">{setup.secret}</code></p>
            <Field label={t("security.2fa_code")}>
              <input className="squircle input" inputMode="numeric" maxLength={6} value={code} onChange={(e) => setCode(e.target.value)} required />
            </Field>
            <FormActions>
              <ActionButton className="btn btn-primary" type="submit" disabled={pending}>{t("security.2fa_confirm")}</ActionButton>
              <ActionButton type="button" className="btn btn-secondary" onClick={() => { setSetup(null); setSecurePassword(""); setError("") }}>{t("取消")}</ActionButton>
            </FormActions>
          </SettingsForm>
        ) : user.totp_enabled ? (
          <div className="flex flex-wrap gap-2">
            <ActionButton type="button" className="btn btn-danger" onClick={() => setVerificationAction("disable")}>{t("security.disable_2fa")}</ActionButton>
            <ActionButton  type="button" className="btn btn-secondary" onClick={() => setVerificationAction("recovery")}>{t("security.generate_new")}</ActionButton>
          </div>
        ) : (
          <ActionButton
            
            type="button"
            className="btn btn-primary"
            onClick={() => {
              setError("")
              setSecurePassword("")
              setVerificationAction("enable")
            }}
          >
            {t("security.enable_2fa")}
          </ActionButton>
        )}
        {error ? <p role="alert" className="mt-3 text-sm text-red-600">{t(error || "")}</p> : null}
      </Tile>

      <Tile
        icon="shield-check"
        title={t("登录设备与会话")}
        subtitle={t("查看当前有效登录会话数量，并可一键下线其他浏览器或设备。")}
      >
        <div className="flex flex-wrap items-center justify-between gap-4">
          <p className="text-sm text-gray-600">
            {sessions
              ? sessions.others > 0
                ? t("当前共有 {0} 个活跃会话，其中 {1} 个为其他设备。", { 0: sessions.total, 1: sessions.others })
                : t("当前仅本机已登录（共 1 个活跃会话）。")
              : t("正在读取当前会话…")}
          </p>
          <ActionButton
            type="button"
            className="btn btn-secondary shrink-0"
            icon="logout"
            loading={revoking}
            disabled={!sessions || sessions.others === 0}
            onClick={async () => {
              setRevoking(true)
              try {
                const res = await revokeOtherSessionsFn()
                const next = await accountSessionsFn().catch(() => ({ total: 1, others: 0 }))
                setSessions(next)
                showToast(res.revoked > 0 ? t("已退出其他 {0} 台设备", { 0: res.revoked }) : t("没有其他在线设备"))
              } catch (err) {
                showToast(err instanceof Error ? err.message : "操作失败", "error")
              } finally {
                setRevoking(false)
              }
            }}
          >
            {t("退出其他设备")}
          </ActionButton>
        </div>
      </Tile>

      <Tile
        icon="activity"
        title={t("最近安全活动")}
        subtitle={t("仅记录时间、操作类型和浏览器/系统摘要，不保存原始 IP。")}
      >
        {!audit || audit.length === 0 ? (
          <p className="text-sm text-gray-500">{t("暂无安全活动记录")}</p>
        ) : (
          <ul className="divide-y divide-gray-100 text-sm">
            {audit.map((item, index) => (
              <li key={`${item.at}-${item.action}-${index}`} className="settings-list-row flex min-w-0 flex-wrap items-center justify-between gap-2 py-2">
                <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
                  <span className="font-medium text-gray-900">{t(AUDIT_LABELS[item.action] || item.action)}</span>
                  {item.detail ? <span className="text-gray-500"> · {item.detail}</span> : null}
                  {item.client ? <span className="block text-xs text-gray-500">{item.client}</span> : null}
                </span>
                <time className="shrink-0 text-xs tabular-nums text-gray-500">{formatTimestamp(item.at * 1000, locale)}</time>
              </li>
            ))}
          </ul>
        )}
      </Tile>

      <ConfirmModal
        open={verificationAction !== null}
        title={verificationTitle}
        confirmLabel={verificationAction === "enable" ? t("继续") : verificationTitle}
        danger={verificationAction === "disable"}
        pending={pending}
        onClose={closeVerification}
        onSubmit={submitVerification}
      >
        {verificationAction === "disable" && <p>{t("security.disable_confirm")}</p>}
        {verificationAction === "recovery" && <p>{t("security.recovery_confirm")}</p>}
        <Field label={t("security.confirm_password")}>
          <PasswordInput className="squircle input" required autoComplete="current-password" value={securePassword} onChange={event => setSecurePassword(event.target.value)} />
        </Field>
        {verificationAction !== "enable" && (
          <Field label={t("security.verify_2fa")}>
            <input className="squircle input" required autoComplete="one-time-code" value={secureCode} onChange={event => setSecureCode(event.target.value)} />
          </Field>
        )}
      </ConfirmModal>
    </>
  )
}
