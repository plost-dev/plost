import { createFileRoute } from "@tanstack/react-router"
import { useCallback, useEffect, useMemo, useState } from "react"
import { ActionButton } from "~/components/ActionButton"
import { Tile } from "~/components/Tile"
import { type SystemStatus } from "~/lib/actions"
import { formatBytes, formatTimestamp } from "~/lib/format"
import { intlLocale, useT } from "~/lib/i18n"
import { readSettings, useCachedState } from "~/lib/settings-cache"

export const Route = createFileRoute("/settings/system")({ component: SystemStatusPanel })

function formatUptime(seconds: number, t: (key: string, params?: Record<string, string | number>) => string) {
  if (!Number.isFinite(seconds) || seconds < 60) return t("不到 1 分钟")
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const mins = Math.floor((seconds % 3600) / 60)
  if (days > 0) return t("{0} 天 {1} 小时", { 0: days, 1: hours })
  if (hours > 0) return t("{0} 小时 {1} 分钟", { 0: hours, 1: mins })
  return t("{0} 分钟", { 0: mins })
}

function StatusRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center justify-between gap-4 py-2 text-sm">
      <span className="text-gray-500">{label}</span>
      <span className="text-end font-medium tabular-nums text-gray-900 [overflow-wrap:anywhere]">{value}</span>
    </div>
  )
}

function SystemStatusPanel() {
  const { t, locale } = useT()
  const [status, setStatus] = useCachedState<SystemStatus | null>("systemStatus", null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")
  const num = useMemo(() => new Intl.NumberFormat(intlLocale(locale)), [locale])

  const load = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      setStatus(await readSettings<SystemStatus>("systemStatus"))
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载失败，请刷新页面重试")
    } finally {
      setLoading(false)
    }
  }, [setStatus])

  useEffect(() => {
    void load()
  }, [load])

  const geoLabel = !status
    ? "—"
    : status.geoip.source === "off"
      ? t("已关闭")
      : (() => {
          const sourceLabel =
            status.geoip.managed === false
              ? t("自定义文件")
              : status.geoip.source === "online"
                ? t("在线查询")
                : t("本地数据库")
          const stateLabel = status.geoip.updating
            ? t("正在更新")
            : status.geoip.loaded
              ? t("已加载")
              : t("未加载")
          return `${sourceLabel} · ${stateLabel}`
        })()

  const retentionLabel = !status
    ? "—"
    : status.retentionDays > 0
      ? t("{0} 天", { 0: status.retentionDays })
      : t("永久保留")

  return (
    <>
      <Tile
        icon="activity"
        title="运行状态"
        titleAddon={
          <ActionButton className="btn btn-secondary" loading={loading} onClick={() => void load()}>
            {t("刷新")}
          </ActionButton>
        }
      >
        {error ? <p role="alert" className="mb-3 text-sm text-red-600">{t(error)}</p> : null}
        <div className="divide-y divide-gray-100">
          <StatusRow label={t("服务版本")} value={status ? status.version || "—" : "—"} />
          <StatusRow label={t("存储引擎")} value={status ? status.engine : "—"} />
          <StatusRow label={t("Go 运行时")} value={status ? status.goVersion : "—"} />
          <StatusRow label={t("连续运行时长")} value={status ? formatUptime(status.uptimeSeconds, t) : "—"} />
          <StatusRow label={t("内存占用")} value={status ? `${formatBytes(status.memoryAllocBytes)} / ${formatBytes(status.memorySysBytes)}` : "—"} />
          <StatusRow label={t("活跃协程")} value={status ? num.format(status.goroutines) : "—"} />
          <StatusRow label={t("写入缓冲队列")} value={status ? `${num.format(status.queueLength)} / ${num.format(status.queueCapacity)}` : "—"} />
        </div>
      </Tile>

      <Tile icon="save" title="存储与数据">
        <div className="divide-y divide-gray-100">
          <StatusRow label={t("站点总数")} value={status ? num.format(status.siteCount) : "—"} />
          <StatusRow label={t("事件总数")} value={status ? num.format(status.eventCount) : "—"} />
          <StatusRow label={t("数据库大小")} value={status ? formatBytes(status.dbSizeBytes) : "—"} />
          {status?.storage ? (
            <>
              <StatusRow label={t("WAL 占用")} value={formatBytes(status.storage.walBytes)} />
              <StatusRow label={t("可复用空闲页")} value={formatBytes(status.storage.freelistBytes)} />
            </>
          ) : null}
          <StatusRow label={t("磁盘可用空间")} value={status && status.diskTotalBytes > 0 ? `${formatBytes(status.diskFreeBytes)} / ${formatBytes(status.diskTotalBytes)}` : "—"} />
          <StatusRow label={t("数据保留策略")} value={retentionLabel} />
          {status && (status.retentionDays > 0 || (status.retention?.deleted ?? 0) > 0) ? (
            <>
              <StatusRow label={t("已清理过期事件")} value={num.format(status.retention?.deleted ?? 0)} />
              <StatusRow
                label={t("最近清理时间")}
                value={status.retention?.lastSuccessfulRun ? formatTimestamp(status.retention.lastSuccessfulRun * 1000, locale) : "—"}
              />
            </>
          ) : null}
          <StatusRow label={t("IP 数据库状态")} value={geoLabel} />
        </div>
      </Tile>

      <Tile icon="shield" title="采集过滤统计" subtitle="自服务本次启动以来的内存计数，重启后归零。">
        <div className="divide-y divide-gray-100">
          <StatusRow label={t("已拦截爬虫与机器人")} value={status ? num.format(status.ingest.botBlocked) : "—"} />
          <StatusRow label={t("已按站点规则忽略")} value={status ? num.format(status.ingest.excluded) : "—"} />
          <StatusRow label={t("触发采集限流")} value={status ? num.format(status.ingest.rateLimited) : "—"} />
          <StatusRow label={t("队列满丢弃")} value={status ? num.format(status.ingest.dropped) : "—"} />
          <StatusRow label={t("标准采集（/api/send）")} value={status ? num.format(status.ingest.pageviewSend ?? 0) : "—"} />
          <StatusRow label={t("降级救回（/e）")} value={status ? num.format((status.ingest.pageviewImage ?? 0) + (status.ingest.pageviewBeacon ?? 0)) : "—"} />
          <StatusRow label={t("重复事件去重")} value={status ? num.format(status.ingest.pageviewDuplicates ?? 0) : "—"} />
          <StatusRow label={t("写入失败")} value={status ? num.format(status.ingest.pageviewFailed ?? 0) : "—"} />
        </div>
      </Tile>
    </>
  )
}
