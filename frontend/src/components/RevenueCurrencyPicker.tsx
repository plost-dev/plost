import { Select } from "./Select"
import type { RevenueReport } from "~/lib/actions"
import { intlLocale, useT } from "~/lib/i18n"

export function RevenueCurrencyPicker({ report, onChange, compact }: {
  report: RevenueReport
  onChange?: (currency: string) => void
  compact?: boolean
}) {
  const { t, locale } = useT()
  if (!onChange || !(report.byCurrency?.length > 1)) return null
  if (compact) {
    return (
      <Select aria-label={t("收入")} value={report.currency} onValueChange={onChange} className="text-xs font-semibold text-blue-600">
        {report.byCurrency.map(({ currency }) => <option key={currency} value={currency}>{currency}</option>)}
      </Select>
    )
  }
  const amount = new Intl.NumberFormat(intlLocale(locale), { minimumFractionDigits: 2, maximumFractionDigits: 2 })
  return (
    <div role="group" aria-label={t("收入")} className="flex flex-wrap gap-2">
      {report.byCurrency.map(({ currency, totalRevenue, orders }) => (
        <button type="button" key={currency} onClick={() => onChange(currency)} aria-pressed={currency === report.currency}
          className="border border-gray-200 px-3 py-2 text-xs font-medium tabular-nums text-gray-700 hover:border-blue-600 aria-pressed:border-blue-600 aria-pressed:text-blue-600">
          {currency} {amount.format(totalRevenue)} · {orders} {t("单")}
        </button>
      ))}
    </div>
  )
}
