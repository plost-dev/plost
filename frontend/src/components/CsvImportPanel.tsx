import { useEffect, useMemo, useState } from "react"
import { ActionButton, ActionUpload } from "./ActionButton"
import { Select } from "./Select"
import { Field, FormActions, SettingsForm } from "./SettingsForm"
import { Tile } from "./Tile"
import { UIIcon } from "./UIIcon"
import { importCsvFileFn, type Site } from "~/lib/actions"
import { intlLocale, useT } from "~/lib/i18n"
import { readSettings, useCachedState } from "~/lib/settings-cache"

const MAX_CSV_BYTES = 10 * 1024 * 1024

export function CsvImportPanel() {
  const { t, locale } = useT()
  const [sites, setSites] = useCachedState<Site[]>("siteDomains", [])
  const [domain, setDomain] = useState(() => sites[0]?.domain || "")
  const [fileName, setFileName] = useState("")
  const [selectedFile, setSelectedFile] = useState<File | null>(null)
  const [error, setError] = useState("")
  const [result, setResult] = useState<{ imported: number; alreadyImported: number; skipped: number } | null>(null)
  const number = useMemo(() => new Intl.NumberFormat(intlLocale(locale)), [locale])

  useEffect(() => {
    void readSettings<Site[]>("siteDomains").then(list => {
      setSites(list)
      setDomain(current => current || list[0]?.domain || "")
    }, () => {})
  }, [setSites])

  return (
    <Tile icon="upload" title="从 CSV 导入" subtitle="支持导入 Plost 或 Plausible 导出的历史事件 CSV（最大 10 MB），重复导入会自动去重。">
      {sites.length ? (
        <SettingsForm
          onSubmit={async () => {
            if (!selectedFile) return
            setError("")
            setResult(null)
            const res = await importCsvFileFn(domain, selectedFile)
            setResult(res)
          }}
        >
          <Field label="目标站点">
            <Select aria-label={t("目标站点")} className="squircle input" value={domain} onValueChange={setDomain}>
              {sites.map(site => (
                <option key={site.domain} value={site.domain}>
                  {site.name && site.name !== site.domain ? `${site.name}（${site.domain}）` : site.domain}
                </option>
              ))}
            </Select>
          </Field>
          <Field as="div" label="选择 CSV 文件" hint="支持列：timestamp/date、pathname/page、name、referrer/source、country、region、city、browser、os、device、visitor、title。">
            <div className="flex flex-wrap items-center gap-3">
              <ActionUpload
                className="btn btn-secondary"
                accept=".csv,text/csv"
                onChange={event => {
                  const input = event.currentTarget
                  const file = input.files?.[0]
                  if (!file) return
                  setError("")
                  setResult(null)
                  if (file.size > MAX_CSV_BYTES) {
                    setFileName("")
                    setSelectedFile(null)
                    setError("CSV 文件不能超过 10 MB")
                    input.value = ""
                    return
                  }
                  setFileName(file.name)
                  setSelectedFile(file)
                  input.value = ""
                }}
              >
                {t("选择文件")}
              </ActionUpload>
              <span className="text-sm text-gray-500">{fileName || t("尚未选择文件")}</span>
            </div>
          </Field>
          <FormActions>
            <ActionButton type="submit" className="btn btn-primary" disabled={!domain || !selectedFile}>
              {t("开始导入")}
            </ActionButton>
          </FormActions>
        </SettingsForm>
      ) : (
        <div className="settings-empty">
          <UIIcon name="upload" />
          <span>{t("还没有站点，请先在站点列表中添加网站。")}</span>
        </div>
      )}
      {result ? (
        <p role="status" className="mt-3 text-sm font-medium text-gray-900">
          {t("导入完成：新增 {0} 条，已存在 {1} 条，跳过 {2} 条", {
            0: number.format(result.imported),
            1: number.format(result.alreadyImported),
            2: number.format(result.skipped),
          })}
        </p>
      ) : null}
      {error ? <p role="alert" className="mt-3 text-sm text-red-600">{t(error)}</p> : null}
    </Tile>
  )
}
