import { useEffect, useState, type ReactNode } from "react"
import { HelpHint } from "./HelpHint"
import { List, ReportCard, ReportMenu, type DetailsSpec, type ListRow } from "./ui"
import { UIIcon } from "./UIIcon"
import { useT } from "~/lib/i18n"

type PageReportData = {
  pages: ListRow[]
  entryPages: ListRow[]
  exitPages: ListRow[]
  hostnames: ListRow[]
  titles?: ListRow[]
  notFoundPages?: ListRow[]
  eventSummary?: {
    total: number
    downloadsTotal: number
    outboundTotal: number
    events: ListRow[]
    properties: ListRow[]
    downloads: ListRow[]
    outbound: ListRow[]
    buttons?: ListRow[]
    buttonsTotal?: number
    forms?: ListRow[]
    formsTotal?: number
  }
}

/** One view spec keeps the card and its searchable detail sheet in agreement. */
function pageReportView(data: PageReportData, tab: string, mode: string, eventMode: string, domain: string, selectedEvent: string | null, overviewVisitors = 0): DetailsSpec {
  if (tab === "404") return {
    title: "404 页面", kind: "notfound", rows: data.notFoundPages || [], valueLabel: "次数", showPercent: false,
    description: "按页面标题识别或显式上报的 404 事件，不代表服务端状态检查。",
    emptyMessage: "此时段未收到 404 页面事件",
  }
  if (tab === "events") {
    const summary = data.eventSummary
    const common = {valueLabel: "次数", emptyMessage: "此时段未收到事件，安装埋点后可记录点击和下载。"}
    if (eventMode === "buttons") return {
      title: "按钮点击", kind: "button", rows: summary?.buttons || [], valueLabel: "访客",
      percentageTotal: overviewVisitors > 0 ? overviewVisitors : (summary?.buttonsTotal || 0),
      description: "自动识别的页面按钮与 CTA 点击访客及点击率。",
      emptyMessage: "此时段未收到按钮点击事件",
    }
    if (eventMode === "forms") return {
      title: "表单提交", kind: "form", rows: summary?.forms || [], valueLabel: "访客",
      percentageTotal: overviewVisitors > 0 ? overviewVisitors : (summary?.formsTotal || 0),
      description: "自动识别的表单提交访客及转化率，不记录任何输入内容。",
      emptyMessage: "此时段未收到表单提交事件",
    }
    if (eventMode === "properties") {
      const allProps = summary?.properties || []
      const prefix = selectedEvent ? `${selectedEvent} · ` : ""
      const rows = selectedEvent
        ? allProps
          .filter(row => row.name.startsWith(prefix))
          .map(row => ({...row, label: row.name.slice(prefix.length)}))
        : allProps
      return {
        ...common,
        title: "事件属性",
        kind: "property",
        rows,
        showPercent: false,
        description: "按事件、属性和值统计次数；同一事件可以包含多个属性。",
        emptyMessage: selectedEvent ? "该事件在此时段没有已记录的属性" : "此时段没有已记录的事件属性",
      }
    }
    if (eventMode === "downloads") return {
      ...common, title: "文件下载", kind: "download", rows: linkRows(summary?.downloads || []), percentageTotal: summary?.downloadsTotal || 0,
      description: "文件下载点击次数；占比按此时段全部下载事件计算。",
      emptyMessage: "此时段未收到文件下载事件",
    }
    if (eventMode === "outbound") return {
      ...common, title: "外链点击", kind: "outbound", rows: linkRows(summary?.outbound || []), percentageTotal: summary?.outboundTotal || 0,
      description: "外部链接点击次数；占比按此时段全部外链点击计算。",
      emptyMessage: "此时段未收到外链点击事件",
    }
    return {
      ...common, title: "事件汇总", kind: "event", rows: summary?.events || [], percentageTotal: summary?.total || 0,
      description: "事件触发次数及占全部事件的比例，不包含页面浏览与 404。",
    }
  }
  if (mode === "hostname") return {title: "主机名", kind: "hostname", rows: data.hostnames}
  if (tab === "title") return {title: "标题", kind: "title", rows: data.titles || []}
  const rows = tab === "entry" ? data.entryPages : tab === "exit" ? data.exitPages : data.pages
  return {
    title: tab === "entry" ? "进入页" : tab === "exit" ? "退出页" : "热门页面", kind: "page",
    rows: rows.map(row => ({...row, href: safeWebLink(row.name.startsWith("http") ? row.name : `https://${domain}${row.name.startsWith("/") ? "" : "/"}${row.name}`)})),
  }
}

function safeWebLink(value: string): string | undefined {
  try {
    const url = new URL(value)
    return ["http:", "https:"].includes(url.protocol) ? url.href : undefined
  } catch { return undefined }
}

function linkRows(rows: ListRow[]): ListRow[] {
  return rows.map(row => ({...row, href: safeWebLink(row.name)}))
}

export function PageReport({autoEvents,data, domain, overviewVisitors = 0, active, onChange, mode, onMode, eventMode, onEventMode, onPick, onPickHostname, onPickTitle, placeholder}: {
  autoEvents?:boolean
  data: PageReportData
  placeholder?: ReactNode
  domain: string
  overviewVisitors?: number
  active: string
  onChange: (tab: string) => void
  mode: string
  onMode: (mode: string) => void
  eventMode: string
  onEventMode: (mode: string) => void
  onPick: (name: string) => void
  onPickHostname?: (name: string) => void
  onPickTitle?: (name: string) => void
}) {
  const { t } = useT()
  const [selectedEvent, setSelectedEvent] = useState<string | null>(null)
  useEffect(() => {
    setSelectedEvent(null)
  }, [domain])
  useEffect(() => {
    if (active !== "events" || eventMode !== "properties") setSelectedEvent(null)
  }, [active, eventMode])
  const spec = pageReportView(data, active, mode, eventMode, domain, selectedEvent, overviewVisitors)
  const pick = active === "events"
    ? (eventMode === "count" ? (name: string) => { setSelectedEvent(name); onEventMode("properties") } : undefined)
    : active === "404"
      ? undefined
      : mode === "hostname"
        ? onPickHostname
        : active === "title"
          ? onPickTitle
          : onPick
  return <ReportCard className="page-report" autoRevealActive placeholder={placeholder}
    tabs={[{id: "pages", label: "热门页面"}, {id: "entry", label: "进入页"}, {id: "exit", label: "退出页"}, {id: "404", label: "404"}, {id: "events", label: "事件"}, {id: "title", label: "标题"}]}
    active={active} onChange={onChange}
    extra={<>
      {spec.description ? <HelpHint>{t(spec.description)}</HelpHint> : null}
      {active === "events" ? <ReportMenu value={eventMode} onChange={id => { if (id !== "properties") setSelectedEvent(null); onEventMode(id) }} options={[{id: "count", label: "次数"}, ...(autoEvents ? [{id: "buttons", label: "按钮"}, {id: "forms", label: "表单"}] : []), {id: "outbound", label: "外链"}, {id: "downloads", label: "下载"}, {id: "properties", label: "属性"}]} />
        : active === "404" ? null : <ReportMenu value={mode} onChange={onMode} options={[{id: "path", label: "路径"}, {id: "hostname", label: "网址"}]} />}
    </>}
    details={{...spec, onPick: pick}}
  >
    {active === "events" && eventMode === "properties" && selectedEvent ? (
      <div className="mb-2 flex flex-wrap items-center justify-between gap-2 text-xs">
        <button type="button" className="squircle inline-flex items-center gap-1 rounded px-2 py-1 text-gray-600 hover:bg-gray-100 hover:text-gray-900" onClick={() => { setSelectedEvent(null); onEventMode("count") }}>
          <UIIcon name="arrow-left" className="size-3" />
          <span>{t("返回事件")}</span>
        </button>
        <button type="button" title={selectedEvent} className="squircle active-filter-chip inline-flex items-center gap-1.5 rounded px-2 py-1 text-xs" aria-label={t("清除筛选")} onClick={() => setSelectedEvent(null)}>
          <span className="max-w-[14rem] truncate">{selectedEvent}</span>
          <UIIcon name="close" className="size-3" />
        </button>
      </div>
    ) : null}
    <List {...spec} onPick={pick}/>
  </ReportCard>
}
