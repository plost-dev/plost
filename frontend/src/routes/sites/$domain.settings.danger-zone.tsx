import { ActionButton } from "~/components/ActionButton"
import { Field, ConfirmModal } from "~/components/SettingsForm"
import { createFileRoute, getRouteApi, useRouter } from "@tanstack/react-router"
import { useState } from "react"
import { useClipboardFeedback } from "~/lib/use-clipboard-feedback"
import { useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"
import { clearSiteEventsFn, rawEventsCsvUrl, removeSiteFn } from "~/lib/actions"
import { clearSettingsCache } from "~/lib/settings-cache"

const settings = getRouteApi("/sites/$domain/settings")

export const Route = createFileRoute("/sites/$domain/settings/danger-zone")({ component: DangerZonePage })

function DangerZonePage() {
  const { domain } = settings.useParams()
  const router = useRouter()
  const { t } = useT()
  const [modal, setModal] = useState<"clear" | "remove" | null>(null)
  const [confirmation, setConfirmation] = useState("")
  const [pending, setPending] = useState(false)
  const { copied, copy } = useClipboardFeedback(2000)

  const openModal = (kind: "clear" | "remove") => {
    setConfirmation("")
    setModal(kind)
  }
  const isClear = modal === "clear"

  return (
    <div className="space-y-4">
      <section className="squircle settings-danger-row">
        <div className="min-w-0">
          <h2>{t("导出原始事件 CSV")}</h2>
          <p>{t("下载该站点的全部原始访问事件记录（UTF-8 CSV，最多 100,000 条），可用于离线分析或备份。")}</p>
        </div>
        <ActionButton
          className="btn btn-secondary shrink-0"
          type="button"
          icon="download"
          onClick={() => window.location.assign(rawEventsCsvUrl(domain, { period: "all" }))}
        >{t("下载 CSV")}</ActionButton>
      </section>
      <section className="squircle settings-danger-row">
        <div className="min-w-0">
          <h2>{t("清空访问数据")}</h2>
          <p>{t("清除该站点的全部历史访问事件，保留站点配置、分享链接与监控设置。")}</p>
        </div>
        <ActionButton
          className="btn btn-secondary shrink-0"
          type="button"
          onClick={() => openModal("clear")}
        >{t("清空访问数据")}</ActionButton>
      </section>
      <section className="squircle settings-danger-row">
        <div className="min-w-0">
          <h2>{t("删除站点")}</h2>
          <p>{t("删除后会移除此站点及访问历史，无法撤销。")}</p>
        </div>
        <ActionButton
          className="btn btn-danger shrink-0"
          type="button"
          onClick={() => openModal("remove")}
        >{t("删除站点")}</ActionButton>
      </section>
      <ConfirmModal
        open={modal !== null}
        title={t(isClear ? "清空访问数据" : "删除站点")}
        confirmLabel={t(isClear ? "确认清空" : "确认删除")}
        danger
        pending={pending}
        onClose={() => { if (!pending) setModal(null) }}
        onSubmit={async () => {
          if (pending) return
          if (confirmation.trim() !== domain) throw Error(t(isClear ? "请输入完整域名以确认清空" : "请输入完整域名以确认删除"))
          setPending(true)
          try {
            if (isClear) {
              await clearSiteEventsFn({ data: { domain } })
              setModal(null)
              await router.invalidate()
              showToast("访问数据已清空")
            } else {
              await removeSiteFn({ data: { domain } })
              clearSettingsCache()
              await router.navigate({ to: "/dashboard" })
            }
          } finally {
            setPending(false)
          }
        }}
      >
        <div className="squircle settings-confirm-target">
          <code>{domain}</code>
          <ActionButton
            type="button"
            className="btn btn-ghost"
            icon={copied ? "check" : "copy"}
            data-copied={copied || undefined}
            aria-label={t(copied ? "已复制" : "复制")}
            onClick={() => void copy(domain, () => showToast("无法复制，请手动选中链接", "error"))}
          />
        </div>
        <Field label={t(isClear ? "请输入完整域名以确认清空" : "请输入完整域名以确认删除")}>
          <input className="squircle input" value={confirmation} onChange={event => setConfirmation(event.target.value)} autoComplete="off" autoCapitalize="none" spellCheck={false} required />
        </Field>
      </ConfirmModal>
    </div>
  )
}
