import { useState } from "react"
import { Tile } from "./Tile"
import { ActionButton } from "./ActionButton"
import { RestoreForm } from "./RestoreForm"
import { Field, SettingsForm } from "./SettingsForm"
import { useT } from "~/lib/i18n"
import { downloadBackup } from "~/lib/backup-transfer"
import { PasswordInput } from "~/components/PasswordInput"

export function FullBackupPanel() {
  const { t } = useT()
  const [create, setCreate] = useState(false)
  const [restore, setRestore] = useState(false)
  const [current, setCurrent] = useState("")
  const [password, setPassword] = useState("")
  const [notice, setNotice] = useState("")
  const [pending, setPending] = useState(false)
  const clear = () => { setPassword(""); setCurrent(""); setNotice("") }

  return <Tile id="full-backup" icon="shield" title={t("完整备份与恢复")}>
    <div className="backup-run-actions">
      <ActionButton className="btn btn-primary" disabled={pending} onClick={() => { clear(); setCreate(true); setRestore(false) }}>{t("创建完整备份")}</ActionButton>
      <ActionButton disabled={pending} onClick={() => { clear(); setRestore(true); setCreate(false) }}>{t("上传备份文件")}</ActionButton>
    </div>
    {notice ? <p role="status" className="squircle settings-feedback">{t(notice)}</p> : null}
    {create ? <SettingsForm className="squircle full-backup-confirm" onSubmit={async () => {
      setPending(true)
      try {
        await downloadBackup({ currentPassword: current, password })
        setCreate(false); clear(); setNotice("下载已开始，请将备份密码另外妥善保存。")
      } finally { setPending(false) }
    }}>
      <Field label={t("当前管理员密码")}><PasswordInput className="squircle input" required autoComplete="current-password" value={current} onChange={e => setCurrent(e.target.value)} /></Field>
      <Field label={t("备份密码")} hint={t("至少 12 个字符。此密码用于恢复备份，不能找回。")}><PasswordInput className="squircle input" required minLength={12} maxLength={256} autoComplete="new-password" value={password} onChange={e => setPassword(e.target.value)} /></Field>
      <div className="backup-run-actions">
        <ActionButton className="btn btn-primary" type="submit" loading={pending}>{t(pending ? "正在备份…" : "创建并下载")}</ActionButton>
        <ActionButton onClick={() => { clear(); setCreate(false) }}>{t("取消")}</ActionButton>
      </div>
    </SettingsForm> : null}
    {restore ? <RestoreForm onPendingChange={setPending} onCancel={() => { clear(); setRestore(false) }} /> : null}
  </Tile>
}
