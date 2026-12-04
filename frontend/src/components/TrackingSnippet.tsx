import { useClipboardFeedback } from "~/lib/use-clipboard-feedback"
import { ActionButton } from "./ActionButton"
import { useT } from "~/lib/i18n"

export function TrackingSnippet({code, language = "HTML"}:{code:string, language?: string}) {
  const {t}=useT()
  const { copied, error, copy } = useClipboardFeedback(2500)
  return <div className="squircle tracking-snippet">
    <div className="squircle tracking-snippet-toolbar"><span>{language}</span><ActionButton className="snippet-copy" aria-label={t(copied ? "已复制" : "复制代码")} title={t(copied ? "已复制" : "复制代码")} icon={copied ? "check" : "copy"} onClick={() => void copy(code)}></ActionButton></div>
    <pre className="squircle"><code>{code}</code></pre>
    {error ? <p role="alert">{t("复制失败，请手动选择代码复制。")}</p> : null}
    <span className="sr-only" role="status">{copied ? t("已复制") : ""}</span>
  </div>
}
