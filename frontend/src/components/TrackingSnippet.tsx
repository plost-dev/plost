import type { ReactNode } from "react"
import { useClipboardFeedback } from "~/lib/use-clipboard-feedback"
import { ActionButton } from "./ActionButton"
import { SuccessCheck } from "./SuccessCheck"
import { UIIcon } from "./UIIcon"
import { useT } from "~/lib/i18n"

// Each pattern's capture groups map, in order, to these token classes; unmatched text keeps the default colour.
const GRAMMARS: Record<string, { pattern: RegExp, classes: string[] }> = {
  HTML: { pattern: /(<\/?[a-zA-Z][\w-]*|\/?>)|("[^"]*")|([a-zA-Z][\w-]*)/g, classes: ["tag", "str", "attr"] },
  JavaScript: { pattern: /(\/\/[^\n]*)|("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')|\b(if|else|const|let|var|function|return|new|await|async)\b|\b(window|document)\b|\b(\d+)\b|([a-zA-Z_]\w*)(?=\()/g, classes: ["com", "str", "kw", "attr", "num", "fn"] },
  cURL: { pattern: /("(?:[^"\\]|\\.)*")|((?<=\s)-{1,2}[A-Za-z][\w-]*)|\b(curl)\b|\b(POST|GET|PUT|DELETE)\b|\b(\d+)\b|(https?:\/\/[^\s\\'"]+)/g, classes: ["str", "attr", "fn", "kw", "num", "str"] },
}

function highlight(code: string, language: string): ReactNode[] {
  const grammar = GRAMMARS[language]
  if (!grammar) return [code]
  const out: ReactNode[] = []
  let last = 0
  for (const match of code.matchAll(grammar.pattern)) {
    const index = match.index ?? 0
    if (index > last) out.push(code.slice(last, index))
    const group = match.slice(1).findIndex(part => part !== undefined)
    out.push(<span key={index} className={`tok-${grammar.classes[group]}`}>{match[0]}</span>)
    last = index + match[0].length
  }
  if (last < code.length) out.push(code.slice(last))
  return out
}

export function TrackingSnippet({code, language = "HTML"}:{code:string, language?: string}) {
  const {t}=useT()
  const { copied, error, copy } = useClipboardFeedback(2500)
  return <div className="squircle tracking-snippet">
    <div className="squircle tracking-snippet-toolbar"><span>{language}</span><ActionButton className="snippet-copy" data-copied={copied || undefined} aria-label={t(copied ? "已复制" : "复制代码")} title={t(copied ? "已复制" : "复制代码")} onClick={() => void copy(code)}>
      <span className="snippet-copy-icon"><UIIcon name="copy" /></span>
      {copied ? <span className="snippet-copy-done"><SuccessCheck className="snippet-copy-check" /></span> : null}
    </ActionButton></div>
    <pre className="squircle"><code>{highlight(code, language)}</code></pre>
    {error ? <p role="alert">{t("复制失败，请手动选择代码复制。")}</p> : null}
    <span className="sr-only" role="status">{copied ? t("已复制") : ""}</span>
  </div>
}
