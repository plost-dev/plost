import { useRef, useState } from "react"
import { ActionButton, ActionUpload } from "./ActionButton"
import { Field, SettingsForm } from "./SettingsForm"
import { useT } from "~/lib/i18n"
import { restoreValidatedBackup, validateBackup } from "~/lib/backup-transfer"
import { PasswordInput } from "~/components/PasswordInput"

/** Verify, then restore. The backup is either an uploaded file or a listed one named by `source` ("local:<name>" / "cloud:<name>"). */
export function RestoreForm({ source, label, onCancel, onPendingChange }: { source?: string, label?: string, onCancel: () => void, onPendingChange?: (pending: boolean) => void }) {
  const { t } = useT()
  const [current, setCurrent] = useState("")
  const [password, setPassword] = useState("")
  const [file, setFile] = useState<File | null>(null)
  const [validationToken, setValidationToken] = useState("")
  const verified = !!validationToken
  const [confirmation, setConfirmation] = useState("")
  const [notice, setNotice] = useState("")
  const [pending, setPending] = useState(false)
  const pendingRef = useRef(false)
  const stale = () => { setValidationToken(""); setConfirmation(""); setNotice("") }

  return <SettingsForm className="squircle full-backup-confirm" onSubmit={async () => {
    if (pendingRef.current) return
    if (!source && !file) throw Error(t("请选择备份文件"))
    if (verified && confirmation !== "RESTORE") throw Error(t("输入 RESTORE 确认恢复"))
    pendingRef.current = true; setPending(true); onPendingChange?.(true)
    try {
      if (verified) {
        try { await restoreValidatedBackup({ validationToken, currentPassword: current, confirmation }) }
        catch (error) { stale(); throw error }
        location.assign("/login")
      } else {
        const token = await validateBackup({ currentPassword: current, password, source, file })
        setValidationToken(token); setNotice("校验通过，可以恢复此备份。")
      }
    } finally { pendingRef.current = false; setPending(false); onPendingChange?.(false) }
  }}>
    <h3>{t("校验与恢复")}</h3>
    {notice ? <p role="status" className="squircle settings-feedback">{t(notice)}</p> : null}
    {source
      ? <>
        <p className="settings-hint">{t("将使用列表中的这份备份，仍需输入创建它时的备份密码。")}</p>
        <p className="full-backup-filename">{label}</p>
      </>
      : <>
        <Field as="div" label={t("上传备份文件")}>
          <div className="flex flex-wrap items-center gap-3">
            <ActionUpload className="btn btn-secondary" accept=".plostbk" onChange={e => { setFile(e.target.files?.[0] || null); stale() }}>{t("选择文件")}</ActionUpload>
            <span className="text-sm text-gray-500 [overflow-wrap:anywhere]">{file ? file.name : t("尚未选择文件")}</span>
          </div>
        </Field>
      </>}
    <Field label={t("当前管理员密码")}><PasswordInput className="squircle input" required autoComplete="current-password" value={current} onChange={e => { setCurrent(e.target.value); stale() }} /></Field>
    <Field label={t("备份密码")}><PasswordInput className="squircle input" required minLength={12} autoComplete="off" value={password} onChange={e => { setPassword(e.target.value); stale() }} /></Field>
    {verified ? <Field label={t("输入 RESTORE 确认恢复")}><input className="squircle input" required pattern="RESTORE" autoComplete="off" spellCheck={false} value={confirmation} onChange={e => setConfirmation(e.target.value)} /></Field> : null}
    <div className="backup-run-actions">
      <ActionButton className={verified ? "btn btn-danger" : ""} type="submit" loading={pending}>{t(pending ? (verified ? "处理中…" : "正在校验备份") : verified ? "恢复此完整备份" : "校验备份文件")}</ActionButton>
      <ActionButton onClick={onCancel}>{t("取消")}</ActionButton>
    </div>
  </SettingsForm>
}
