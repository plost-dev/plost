import { DropdownPanel, DropdownChevron, useOutsidePress } from "~/components/DropdownPanel"
import { UIIcon, BrandIcon, type BrandName } from "./UIIcon"
import { Surface } from "~/components/Surface"
import { useT } from "~/lib/i18n"
import { useEffect, useId, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react"
import { ReportDialog } from "./ReportDialog"
import { CountryFlag, type RowIconKind } from "~/components/icons"
import { numberShort, percentShort } from "~/lib/format"
import { delta } from "~/lib/range"
import { ReportValue } from "./ReportValue"
import { reportSearchText } from "~/lib/report-values"

// Every report list uses the chosen accent's soft tint for its bars, so the cards read as one set.

export { formatDuration } from "~/lib/format"

export function Card({
  label,
  value,
  suffix = "",
  prev,
  selected,
  onSelect,
  text,
  index = 0,
  invertChange = false,
}: {
  label: string
  value: number
  suffix?: string
  prev?: number
  selected?: boolean
  onSelect?: () => void
  text?: string
  index?: number
  invertChange?: boolean
}) {
  const { t } = useT()
  const d = delta(value, prev)
  const up = invertChange ? (d ? d.diff < 0 : false) : (d ? d.diff > 0 : false)
  const down = invertChange ? (d ? d.diff > 0 : false) : (d ? d.diff < 0 : false)
  return (
    <div className={`metric-item group my-2 w-1/2 select-none px-4 lg:w-auto lg:flex-1 ${index > 0 ? "lg:border-l border-gray-200" : ""} ${index % 2 === 0 ? "border-r lg:border-r-0" : ""}`}>
      <button
        type="button"
        aria-pressed={selected}
        disabled={!onSelect}
        onClick={onSelect}
        className={`squircle -mx-2 flex w-full flex-col gap-y-1 rounded-md p-2 text-start ${onSelect ? "cursor-pointer hover:bg-gray-100/80" : "cursor-default"}`}
      >
        <div className={`flex w-fit text-xs uppercase whitespace-nowrap ${selected ? "font-bold tracking-[-.01em] text-gray-900" : "font-semibold text-gray-500 group-hover:text-gray-900"}`}>
          {t(label || "")}
        </div>
        <span className="metric-value-row flex items-baseline whitespace-nowrap">
          <p className="metric-value text-[1.2rem] font-semibold text-gray-900">
            {text ?? `${numberShort(value)}${suffix}`}
          </p>
          {d ? (
            <span className="metric-change ms-2 text-xs font-medium text-gray-500">
              {d.diff !== 0 ? (
                <UIIcon name={d.diff > 0 ? "arrow-up-right" : "arrow-down-right"} className={`mb-0.5 me-0.5 inline-block size-2.5 ${up ? "text-green-500" : down ? "text-red-500" : "text-gray-400"}`} />
              ) : null}
              {Math.abs(d.pct)}%
            </span>
          ) : null}
        </span>
      </button>
    </div>
  )
}

const DIM_LABEL: Record<string, string> = {
  source: "来源",
  channel: "渠道",
  campaign: "活动",
  page: "页面",
  country: "国家/地区",
  region: "地区",
  city: "城市",
  browser: "浏览器",
  os: "操作系统",
  device: "设备",
  language: "语言",
  screen: "屏幕",
  title: "标题",
  query: "查询",
  hostname: "主机名",
  event: "事件",
  property: "事件属性",
  download: "下载文件",
  outbound: "外链",
  notfound: "404 页面",
  ai: "AI 来源",
}

type ListKind = RowIconKind | "page" | "channel" | "campaign" | "region" | "city" | "hostname" | "title" | "query" | "language" | "screen" | "event" | "property" | "download" | "outbound" | "notfound" | "ai"

const MAX_ITEMS = 9
const ROW_HEIGHT = 32
const ROW_GAP = 4
const LIST_MIN_HEIGHT = 356
const DATA_HEIGHT = (ROW_HEIGHT + ROW_GAP) * (MAX_ITEMS - 1) + ROW_HEIGHT

export type ListRow = {
  name: string
  value: number
  label?: string
  href?: string
  code?: string
}

export function List({
  label,
  rows,
  onPick,
  kind,
  maxItems = MAX_ITEMS,
  expanded = false,
  referenceRows,
  valueLabel = "访客",
  percentageTotal,
  showPercent = true,
  emptyMessage = "暂无数据",
}: {
  /** Column heading; overrides the default label for `kind`. */
  label?: string
  rows: ListRow[]
  onPick?: (name: string) => void
  kind?: ListKind
  maxItems?: number
  expanded?: boolean
  /** Searching narrows visible rows without changing percentages or bar scale. */
  referenceRows?: ListRow[]
  valueLabel?: string
  /** Full aggregate count, including rows outside the query limit. */
  percentageTotal?: number
  showPercent?: boolean
  emptyMessage?: string
}) {
  const { t } = useT()
  const shown = maxItems > 0 ? rows.slice(0, maxItems) : rows
  const max = (referenceRows ?? shown).reduce((largest, row) => Math.max(largest, row.value), 1)
  const total = percentageTotal ?? (referenceRows || rows).reduce((n, r) => n + r.value, 0)
  const flagKind = kind === "region" || kind === "city"
  const valueWidth = expanded ? "w-24 min-w-24 sm:w-32 sm:min-w-32" : "w-16 min-w-16 md:w-32 md:min-w-32"

  const emptyMin = maxItems > 0 ? LIST_MIN_HEIGHT : 160
  return shown.length === 0 ? (
    <div className="report-list-empty flex h-full w-full flex-col justify-center" style={{ "--report-empty-height": `${emptyMin}px` } as CSSProperties}>
      <div className="mx-auto max-w-full px-4 text-center text-sm font-medium text-gray-500">{t(emptyMessage)}</div>
    </div>
  ) : (
    <div className={`flex flex-col ${expanded ? "" : "h-full"}`}>
      <div className="flex w-full items-center pt-3 text-xs font-medium text-gray-500" style={{ height: ROW_HEIGHT }}>
        <div className="w-full min-w-0 grow truncate">{t(label || DIM_LABEL[kind || ""] || "")}</div>
        <div className={`${valueWidth} shrink-0 text-end`}>{t(valueLabel)}</div>
      </div>
      <div className="report-list-rows group/report" style={maxItems > 0 ? { "--report-rows-height": `${DATA_HEIGHT}px` } as CSSProperties : undefined}>
        {shown.map((r) => {
          const width = Math.max(2, (r.value / max) * 100)
          const pct = total > 0 ? (r.value / total) * 100 : 0
          return (
            <div key={r.name} style={{ minHeight: ROW_HEIGHT }}>
              <div
                className={`squircle group/row flex w-full items-center rounded-sm hover:bg-gray-100/60 ${onPick ? "cursor-pointer" : ""}`}
                style={{ marginTop: ROW_GAP }}
                onClick={onPick ? () => onPick(r.name) : undefined}
                role={onPick ? "button" : undefined}
                tabIndex={onPick ? 0 : undefined}
                onKeyDown={onPick ? event => {if (event.target === event.currentTarget && (event.key === "Enter" || event.key === " ")) {event.preventDefault();onPick(r.name)}} : undefined}
              >
                <div className={`w-full min-w-0 grow ${expanded ? "" : "md:truncate"}`}>
                  <div className="relative h-full w-full">
                    <div className="squircle report-bar absolute top-0 start-0 h-full rounded-sm" style={{ width: `${width}%` }} />
                    <div className={`relative z-9 px-2 py-1.5 text-sm ${expanded ? "[overflow-wrap:anywhere]" : ""}`}>
                      <div className="flex w-full items-center justify-start gap-x-1.5">
                        <span className={`flex w-full min-w-0 max-w-full items-center gap-x-2 ${expanded || kind === "language" ? "" : "overflow-hidden"}`}>
                          {flagKind && r.code ? <CountryFlag code={r.code}/> : null}
                          <ReportValue kind={kind} name={r.name} label={r.label} code={r.code} wrap={expanded} interactive={Boolean(onPick || r.href)}/>
                        </span>
                        {r.href ? (
                          <a
                            href={r.href}
                            target="_blank"
                            rel="noreferrer"
                            aria-label={t("在新标签打开")}
                            className={expanded ? "shrink-0" : "invisible md:group-hover/row:visible"}
                            onClick={(e) => e.stopPropagation()}
                          >
                            <UIIcon name="external" className="mb-0.5 inline-flex size-3.5 text-gray-600 hover:text-gray-800" />
                          </a>
                        ) : null}
                      </div>
                    </div>
                  </div>
                </div>
                <div className={`${valueWidth} shrink-0 overflow-hidden text-end text-sm font-medium text-gray-800`}>
                  <div className="flex w-full">
                    <div className={!showPercent ? "w-full" : expanded ? "w-1/2" : "w-full md:w-1/2"}>
                      <span className={`block w-full tabular-nums ${expanded || !showPercent ? "" : "report-slide transition-all duration-150"}`}>{numberShort(r.value)}</span>
                    </div>
                    {showPercent ? <div className={expanded ? "w-1/2" : "hidden w-1/2 md:block"}>
                      <span className={`block w-full text-gray-500 tabular-nums ${expanded ? "" : "report-slide opacity-0 transition-all duration-150 md:group-hover/report:opacity-100"}`}>{percentShort(pct)}</span>
                    </div> : null}
                  </div>
                </div>
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}

export type ReportTab = {
  id: string
  label: string
  dropdown?: Array<{ id: string, label: string }>
}

function MoreLinkIcon() {
  return (
    <UIIcon name="expand" className="size-4" />
  )
}

export type DetailsSpec = {
  title: string
  kind?: ListKind
  label?: string
  rows: ListRow[]
  description?: string
  valueLabel?: string
  percentageTotal?: number
  showPercent?: boolean
  emptyMessage?: string
  onPick?: (name: string) => void
}

function DetailsModal({
  spec,
  onClose,
}: {
  spec: DetailsSpec
  onClose: () => void
}) {
  const { t, locale } = useT()
  const titleId = useId()
  const [q, setQ] = useState("")
  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase()
    if (!needle) return spec.rows
    return spec.rows.filter((r) => reportSearchText(spec.kind, r, locale).toLowerCase().includes(needle))
  }, [q, spec.rows, spec.kind, locale])

  return (
    <ReportDialog className="report-details-dialog" labelledBy={titleId} onClose={onClose}>
      <div className="report-details flex min-h-0 flex-col overflow-hidden">
        <div className="mb-3 flex items-center justify-between gap-3">
          <h2 id={titleId} className="dialog-heading min-w-0 text-gray-900">{t(spec.title)}</h2>
          <button type="button" className="squircle ui-icon-button text-gray-400 hover:text-gray-600" aria-label={t("关闭")} onClick={onClose}>
            <UIIcon name="close" className="size-[1.125rem]" />
          </button>
        </div>
        {spec.description ? <p className="mb-3 text-xs leading-relaxed text-gray-500 [overflow-wrap:anywhere]">{t(spec.description)}</p> : null}
        <input
          type="search"
          aria-label={t("搜索")}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder={t("搜索")}
          className="squircle input mb-2 placeholder:text-gray-400"
        />
        <div className="report-details-scroll min-h-0 min-w-0 flex-1 overflow-auto">
          <List expanded maxItems={0} kind={spec.kind} label={spec.label} rows={filtered} referenceRows={spec.rows} valueLabel={spec.valueLabel} percentageTotal={spec.percentageTotal} showPercent={spec.showPercent} emptyMessage={spec.emptyMessage} onPick={spec.onPick ? (name) => { spec.onPick?.(name); onClose() } : undefined} />
        </div>
      </div>
    </ReportDialog>
  )
}

export function ReportCard({
  tabs,
  active,
  onChange,
  extra,
  details,
  children,
  placeholder,
  className = "",
  autoRevealActive = false,
}: {
  tabs: ReportTab[]
  active: string
  onChange: (id: string) => void
  extra?: ReactNode
  details?: DetailsSpec
  children: ReactNode
  placeholder?: ReactNode
  className?: string
  /** Reveal a selected tab horizontally without moving the surrounding page. */
  autoRevealActive?: boolean
}) {
  const { t } = useT()
  const [open, setOpen] = useState<string | null>(null)
  const [detailsOpen, setDetailsOpen] = useState(false)
  const tabsElement = useRef<HTMLDivElement>(null)
  const showMore = !placeholder && !!details?.rows.length

  useEffect(() => {
    const element = tabsElement.current
    if (!autoRevealActive || !element) return
    function reveal() {
      const selected = element!.querySelector<HTMLElement>('button[aria-pressed="true"]')
      if (!selected) return
      const viewport = element!.getBoundingClientRect()
      const tab = selected.getBoundingClientRect()
      if (tab.left < viewport.left) element!.scrollLeft -= viewport.left - tab.left
      else if (tab.right > viewport.right) element!.scrollLeft += tab.right - viewport.right
    }
    reveal()
    const observer = new ResizeObserver(reveal)
    observer.observe(element)
    return () => observer.disconnect()
  }, [active, autoRevealActive, t])

  const menuRef = useOutsidePress(open !== null, () => setOpen(null))

  return (
    <Surface inset as="section" className={`report-card relative flex min-w-0 w-full flex-col bg-white ${className}`}>
      <div className="report-heading flex w-full justify-between border-b border-gray-200">
        {tabs.length ? (
          <div ref={tabsElement} className="report-tabs flex items-baseline gap-x-3.5 text-xs font-medium text-gray-500">
            {tabs.map((reportTab) => {
              const selected = reportTab.dropdown
                ? reportTab.id === active || reportTab.dropdown.some((d) => d.id === active)
                : reportTab.id === active
              const label = reportTab.dropdown?.find((d) => d.id === active)?.label || reportTab.label
              if (reportTab.dropdown) {
                return (
                  <div key={reportTab.id} ref={open === reportTab.id ? menuRef : undefined} className="relative" data-report-dropdown>
                    <div className="report-tab">
                      <button
                        type="button"
                        className="squircle report-tab-trigger group/tab relative inline-flex items-center rounded-sm"
                        aria-pressed={selected}
                        aria-expanded={open === reportTab.id}
                        onClick={() => setOpen(open === reportTab.id ? null : reportTab.id)}
                      >
                        <span className={`truncate text-start text-xs uppercase ${selected ? "font-bold tracking-[-.01em] text-gray-900" : "font-semibold text-gray-500 group-hover/tab:text-gray-800"}`}>
                          {t(label || "")}
                        </span>
                        <DropdownChevron open={open === reportTab.id} className=" ms-1" />
                      </button>
                    </div>
                    <DropdownPanel open={open === reportTab.id} onClose={() => setOpen(null)} className="absolute top-full start-0 z-20 mt-2 min-w-56 origin-top-left rtl:origin-top-right" surfaceClassName="squircle report-menu">
                        {reportTab.dropdown.map((d) => (
                          <button
                            key={d.id}
                            type="button"
                            data-selected={d.id === active}
                            aria-pressed={d.id === active}
                            className="squircle control-menu-item flex w-full items-center justify-between rounded-md px-4 py-2.5 text-start text-sm hover:bg-gray-100"
                            onClick={() => {
                              onChange(d.id)
                              setOpen(null)
                            }}
                          >
                            {t(d.label)}
                            {d.id === active ? <UIIcon name="check" className="selection-detail size-3.5" /> : null}
                          </button>
                        ))}
                      </DropdownPanel>
                  </div>
                )
              }
              return (
                <div key={reportTab.id} className="report-tab">
                  <button
                    type="button"
                    className="squircle report-tab-trigger group/tab relative rounded-sm"
                    aria-pressed={selected}
                    onClick={() => onChange(reportTab.id)}
                  >
                    <span className={`truncate text-start text-xs uppercase ${selected ? "font-bold tracking-[-.01em] text-gray-900" : "font-semibold text-gray-500 group-hover/tab:text-gray-800"}`}>
                      {t(reportTab.label)}
                    </span>
                  </button>
                </div>
              )
            })}
          </div>
        ) : null}
        <div className="flex items-start gap-x-3">
          {showMore ? (
            <button
              type="button"
              className="squircle ui-icon-button relative rounded text-gray-500 transition-colors duration-150 hover:text-gray-600"
              title={t("查看详情")}
              aria-label={t("查看详情")}
              onClick={() => { if (details) setDetailsOpen(true) }}
            >
              <MoreLinkIcon />
            </button>
          ) : null}
          {extra}
        </div>
      </div>
      <div className="min-h-0 flex-1">{placeholder ?? children}</div>
      {detailsOpen && details && !placeholder ? <DetailsModal spec={details} onClose={() => setDetailsOpen(false)} /> : null}
    </Surface>
  )
}

export function ReportMenu({
  options,
  value,
  onChange,
}: {
  options: Array<{ id: string, label: string }>
  value: string
  onChange: (id: string) => void
}) {
  const { t } = useT()
  const [open, setOpen] = useState(false)

  const menuRef = useOutsidePress(open, () => setOpen(false))

  return (
    <div ref={menuRef} className="relative" data-report-menu>
      <button
        type="button"
        className="squircle ui-icon-button relative rounded text-gray-500 transition-colors duration-150 hover:text-gray-600"
        aria-label={t("拆分选项")}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <UIIcon name="ellipsis-vertical" className="size-[1.125rem]" />
      </button>
      <DropdownPanel open={open} onClose={() => setOpen(false)} className="absolute top-full end-0 z-20 mt-2 min-w-48 origin-top-right" surfaceClassName="squircle">
          <p className="whitespace-nowrap px-4 py-2.5 text-xs font-medium text-gray-500 uppercase">{t("按此拆分")}</p>
          {options.map((o) => (
            <button
              key={o.id}
              type="button"
              data-selected={o.id === value}
              aria-pressed={o.id === value}
              className="squircle control-menu-item flex w-full items-center justify-between rounded-md px-4 py-2.5 text-start text-sm hover:bg-gray-100"
              onClick={() => { onChange(o.id); setOpen(false) }}
            >
              {t(o.label)}
              {o.id === value ? <UIIcon name="check" className="selection-detail size-3.5" /> : null}
            </button>
          ))}
        </DropdownPanel>
    </div>
  )
}

export function Tile({
  icon = "settings",
  brand,
  id,
  title,
  subtitle,
  titleAddon,
  actions,
  logo,
  children,
}: {
  icon?: string
  brand?: BrandName
  id?: string
  title: string
  subtitle?: string
  /** Shown right after the title, such as a link. */
  titleAddon?: React.ReactNode
  /** Shown at the right end of the heading, such as a switch. */
  actions?: React.ReactNode
  /** A brand logo in place of the icon and the title, which stays for screen readers. Drawn in the text colour, or
   *  in its own colours when `dark` names the variant for the dark theme. */
  logo?: { src: string; width: number; dark?: string }
  children: React.ReactNode
}) {
  const { t } = useT()
  return (
    <Surface id={id} className="settings-card scroll-mt-24 bg-white">
      <header className="settings-card-heading">
        {logo ? null : <span className="squircle settings-card-icon">{brand ? <BrandIcon name={brand}/> : <UIIcon name={icon}/>}</span>}
        <div className="settings-heading-copy min-w-0">{(() => {
          const heading = <h2 className="text-lg leading-7 font-medium text-gray-900">{logo ? <>{logo.dark ? <><img className="settings-brand-logo-color" src={logo.src} width={logo.width} alt=""/><img className="settings-brand-logo-color is-dark" src={logo.dark} width={logo.width} alt=""/></> : <span className="settings-brand-logo" aria-hidden="true" style={{width: logo.width, maskImage: `url(${logo.src})`, WebkitMaskImage: `url(${logo.src})`}}/>}<span className="sr-only">{t(title || "")}</span></> : t(title || "")}</h2>
          return titleAddon ? <div className="settings-heading-title-row">{heading}{titleAddon}</div> : heading
        })()}
        {subtitle ? <div className="mt-px text-sm leading-5 text-gray-500">{t(subtitle || "")}</div> : null}</div>
        {actions ? <div className="settings-heading-actions">{actions}</div> : null}
      </header>
      <div className="mx-6 border-b border-gray-200" />
      <div className="relative ui-card-inset">{children}</div>
    </Surface>
  )
}
