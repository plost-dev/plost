import { useEffect, useState } from "react"
import { BackupSchedulePanel } from "./BackupSchedulePanel"
import { FullBackupPanel } from "./FullBackupPanel"
import { Select } from "./Select"
import { SettingsForm, Field, FormActions } from "./SettingsForm"
import { ActionButton } from "./ActionButton"
import { Tile } from "./Tile"
import { retentionFn, saveRetentionFn } from "~/lib/actions"
import { useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"

const RETENTION_OPTIONS = [
  { days: 0, label: "永久保留" },
  { days: 90, label: "90 天" },
  { days: 180, label: "180 天" },
  { days: 365, label: "1 年" },
  { days: 730, label: "2 年" },
]

function RetentionPanel() {
  const { t } = useT()
  const [days, setDays] = useState(0)
  const [loaded, setLoaded] = useState(false)
  const [loadError, setLoadError] = useState("")
  useEffect(() => {
    let active = true
    void retentionFn().then(
      r => { if (active) { setDays(r.days); setLoaded(true); setLoadError("") } },
      () => { if (active) setLoadError("读取失败") },
    )
    return () => { active = false }
  }, [])
  return <Tile icon="clock" title={t("数据保留")}>
    <SettingsForm onSubmit={async () => {
      const saved = await saveRetentionFn(days)
      setDays(saved.days)
      showToast("设置已保存")
    }}>
      {loadError ? <p role="alert" className="text-sm text-red-600">{t(loadError)}</p> : null}
      <Field label={t("历史事件保留期")} hint={t("到期事件将每小时分批自动清理；不会压缩站点统计或删除站点本身")}>
        <Select aria-label={t("历史事件保留期")} className="squircle input" disabled={!loaded} value={days} onValueChange={v => setDays(+v)}>
          {RETENTION_OPTIONS.map(opt => <option key={opt.days} value={opt.days}>{t(opt.label)}</option>)}
        </Select>
      </Field>
      <FormActions><ActionButton className="btn btn-primary" type="submit" disabled={!loaded}>{t("保存设置")}</ActionButton></FormActions>
    </SettingsForm>
  </Tile>
}

export function BackupPanel() {
  return <div className="backup-panel">
    <FullBackupPanel />
    <BackupSchedulePanel />
    <RetentionPanel />
  </div>
}
