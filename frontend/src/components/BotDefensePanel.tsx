import { useEffect, useMemo, useState } from "react"
import { ActionButton } from "./ActionButton"
import { AISparkleBadge } from "./AIIndicators"
import type { BotAnalysisResult, BotBlockSnippets } from "~/lib/actions"
import { intlLocale, useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"
import { useClipboardFeedback } from "~/lib/use-clipboard-feedback"

export type RuleTarget = "auto" | "nginx" | "cloudflare" | "caddy" | "apache"
type SnippetTab = "robots" | "cloudflare" | "nginx" | "caddy" | "apache"

const TARGET_STORAGE_PREFIX = "plost:bot-target:"
const VALID_TARGETS: ReadonlySet<string> = new Set(["auto", "nginx", "cloudflare", "caddy", "apache"])

export function loadSavedBotTarget(domain: string): RuleTarget {
  try {
    const saved = localStorage.getItem(TARGET_STORAGE_PREFIX + domain)
    if (saved && VALID_TARGETS.has(saved)) return saved as RuleTarget
  } catch {}
  return "auto"
}

function saveTarget(domain: string, target: RuleTarget) {
  try {
    localStorage.setItem(TARGET_STORAGE_PREFIX + domain, target)
  } catch {}
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")
}

function buildDynamicArtifacts(
  domain: string,
  target: RuleTarget,
  selectedBlock: string[],
  allowBots: string[],
  scanPaths: string[],
  locale: string,
): { snippets: BotBlockSnippets; agentPrompt: string } {
  const effective = selectedBlock.length ? selectedBlock : ["GPTBot", "ClaudeBot", "CCBot", "Bytespider", "AhrefsBot", "SemrushBot"]
  const uaAlt = effective.map(b => escapeRegExp(b.trim())).filter(Boolean).join("|")

  const robotsTxt = [
    "# Added by Plost Crawler Defense",
    ...effective.flatMap(b => [`User-agent: ${b}`, "Disallow: /", ""]),
  ].join("\n")

  const scanBlock = scanPaths.length
    ? `\n# Block repeated 404 probe paths\nlocation ~* "^(${scanPaths.map(escapeRegExp).join("|")})$" {\n    return 444;\n}`
    : ""
  const nginx = `# Place inside server { ... } for ${domain}\nif ($http_user_agent ~* "(${uaAlt})") {\n    return 403;\n}${scanBlock}`

  const cfParts = effective.map(b => `lower(http.user_agent) contains "${b.trim().toLowerCase().replaceAll('"', "")}"`)
  const cfPath = scanPaths.length ? `\nor (http.request.uri.path in {${scanPaths.map(p => `"${p.replaceAll('"', "")}"`).join(" ")}})` : ""
  const cloudflareWaf = `(${cfParts.join(" or ")})${cfPath}`

  const caddy = `${domain} {\n    @blocked_bots header_regexp User-Agent (?i)(${uaAlt})\n    respond @blocked_bots 403\n}`
  const apache = `<IfModule mod_rewrite.c>\nRewriteEngine On\nRewriteCond %{HTTP_USER_AGENT} (${uaAlt}) [NC]\nRewriteRule .* - [F,L]\n</IfModule>`

  const snippets: BotBlockSnippets = { robotsTxt, nginx, cloudflareWaf, caddy, apache }
  const blockList = effective.join(", ")
  const allowList = (allowBots.length ? allowBots : ["OAI-SearchBot", "ChatGPT-User", "PerplexityBot", "Googlebot", "Bingbot", "DuckDuckBot"]).join(", ")

  const targetSnippet = target === "cloudflare" ? cloudflareWaf : target === "caddy" ? caddy : target === "apache" ? apache : nginx
  const zh = locale.toLowerCase().startsWith("zh")
  const targetNameZh: Record<RuleTarget, string> = {
    auto: "Nginx / Caddy / Cloudflare WAF (先自动检查当前站点使用哪种方案)",
    nginx: "Nginx",
    cloudflare: "Cloudflare WAF 自定义规则",
    caddy: "Caddy",
    apache: "Apache (.htaccess)",
  }

  const agentPrompt = zh
    ? `请帮我为站点 ${domain} 配置自动化爬虫与异常请求拦截规则（执行环境：${targetNameZh[target]}）：\n\n1. 修改任何配置前，请先查看当前服务器 Web 服务配置或边缘规则，并自动做好原配置备份。\n2. 需要拦截的用户代理 / 爬虫名单：\n   ${blockList}${scanPaths.length ? `\n- 同时封禁以下高频 404 恶意探测路径（直接返回 403/444）：${scanPaths.join(", ")}` : ""}\n3. 请务必**保留放行**以下真实搜索或 AI 实时引用爬虫（不要误杀 SEO 与 AI 推荐流量）：\n   ${allowList}\n4. 参考配置模板：\n${targetSnippet}\n\n5. 应用修改后先执行配置语法校验并平滑重载服务，最后分别用正常浏览器 UA、放行爬虫 UA 和被拦截爬虫 UA 执行 curl -I 验证返回状态码（正常/放行应为 200，被拦截应为 403/444）。`
    : `Please configure automated crawler and scanner blocking rules for ${domain} (target: ${target}):\n\n1. Inspect my current web server / edge WAF configuration first and create a backup before making any edits.\n2. Block these identified crawlers / scrapers:\n   ${blockList}${scanPaths.length ? `\n- Also block these repeated 404 probe paths with 403/444: ${scanPaths.join(", ")}` : ""}\n3. Explicitly KEEP these high-value search & real-time AI assistant bots ALLOWED (do not harm SEO or AI referral traffic):\n   ${allowList}\n4. Reference rule snippet:\n${targetSnippet}\n\n5. Validate syntax, reload safely, and verify with curl -I tests using both an allowed bot UA (expect 200) and a blocked bot UA (expect 403/444).`

  return { snippets, agentPrompt }
}

export function BotDefensePanel({ domain, analysis }: { domain: string; analysis: BotAnalysisResult }) {
  const { t, locale } = useT()
  const num = useMemo(() => new Intl.NumberFormat(intlLocale(locale)), [locale])

  const [selectedBots, setSelectedBots] = useState<string[]>(analysis.recommendedBlock)
  const [target, setTarget] = useState<RuleTarget>(() => loadSavedBotTarget(domain))
  const [snippetTab, setSnippetTab] = useState<SnippetTab>(() => {
    const saved = loadSavedBotTarget(domain)
    return saved === "auto" ? "cloudflare" : saved
  })

  const promptClip = useClipboardFeedback(2000)
  const ruleClip = useClipboardFeedback(2000)

  useEffect(() => {
    setSelectedBots(analysis.recommendedBlock)
  }, [analysis])

  useEffect(() => {
    const saved = loadSavedBotTarget(domain)
    setTarget(saved)
    if (saved !== "auto") setSnippetTab(saved)
  }, [domain])

  function changeTarget(next: RuleTarget) {
    setTarget(next)
    saveTarget(domain, next)
    if (next !== "auto") setSnippetTab(next)
  }

  function toggleBot(name: string) {
    setSelectedBots(prev => (prev.includes(name) ? prev.filter(x => x !== name) : [...prev, name]))
  }

  const artifacts = useMemo(() => {
    const allowBots = analysis.verdicts.filter(v => !selectedBots.includes(v.bot) && v.action === "allow").map(v => v.bot)
    return buildDynamicArtifacts(domain, target, selectedBots, allowBots, analysis.scanPaths, locale)
  }, [analysis, domain, target, selectedBots, locale])

  const activeSnippet = useMemo(() => {
    const s = artifacts.snippets
    switch (snippetTab) {
      case "robots": return s.robotsTxt
      case "cloudflare": return s.cloudflareWaf
      case "nginx": return s.nginx
      case "caddy": return s.caddy
      case "apache": return s.apache
    }
  }, [artifacts, snippetTab])

  return (
    <div className="squircle rounded-xl border border-gray-200 p-4 space-y-4">
      <div className="squircle rounded-xl border border-gray-200 bg-gray-50 p-3.5 text-xs space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="inline-flex items-center gap-1.5 font-medium text-gray-900">
            {analysis.mode === "llm" ? (
              <>
                <AISparkleBadge size="sm" />
                <span>{t("AI 深度研判结论")}</span>
              </>
            ) : (
              t("内置规则智能研判结果")
            )}
          </span>
          {analysis.llmError ? (
            <span className="text-amber-700">{t("自定义 AI 调用失败，已自动回退到内置规则引擎")}</span>
          ) : null}
        </div>
        <p className="text-sm leading-relaxed text-gray-800">{analysis.summary}</p>
        {analysis.extraAdvice ? <p className="text-gray-600">{analysis.extraAdvice}</p> : null}
      </div>

      {analysis.verdicts.length ? (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <span className="font-medium text-gray-800">
              {t("勾选加入拦截名单")} ({selectedBots.length} / {analysis.verdicts.length})
            </span>
            <div className="flex items-center gap-2">
              <button type="button" className="text-indigo-600 hover:underline" onClick={() => setSelectedBots(analysis.recommendedBlock)}>
                {t("恢复推荐拦截项")}
              </button>
              <button type="button" className="text-gray-600 hover:underline" onClick={() => setSelectedBots([])}>
                {t("清空")}
              </button>
            </div>
          </div>
          <div className="divide-y divide-gray-100 rounded-xl border border-gray-200 text-xs">
            {analysis.verdicts.map(v => {
              const checked = selectedBots.includes(v.bot)
              const riskCls = v.risk === "high" ? "bg-red-50 text-red-700" : v.risk === "medium" ? "bg-amber-50 text-amber-700" : "bg-green-50 text-green-700"
              return (
                <label key={v.bot} className="flex cursor-pointer items-start justify-between gap-3 px-3.5 py-2.5 hover:bg-gray-50">
                  <div className="flex items-start gap-2.5 min-w-0">
                    <input type="checkbox" className="mt-1" checked={checked} onChange={() => toggleBot(v.bot)} />
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-medium text-gray-900">{v.bot}</span>
                        <span className="text-gray-500">{v.vendor}</span>
                        <span className={`squircle rounded px-1.5 py-0.5 text-[10px] font-medium ${riskCls}`}>
                          {t(v.risk === "high" ? "高风险" : v.risk === "medium" ? "中风险" : "低风险")}
                        </span>
                        <span className="squircle rounded bg-gray-100 px-1.5 py-0.5 text-[10px] text-gray-700">
                          {t(v.action === "block" ? "建议拦截" : v.action === "allow" ? "建议放行" : "建议限流")}
                        </span>
                      </div>
                      <p className="mt-0.5 text-gray-600">{v.reason}</p>
                    </div>
                  </div>
                  <span className="shrink-0 font-medium text-gray-700 tabular-nums">
                    {num.format(v.hits)} {v.spoof > 0 ? `(${t("存疑")} ${v.spoof})` : ""}
                  </span>
                </label>
              )
            })}
          </div>
        </div>
      ) : null}

      {analysis.anomalies.length ? (
        <div className="space-y-1.5">
          <div className="text-xs font-medium text-gray-800">{t("站内异常行为线索（将同步写入下方拦截提示词）")}</div>
          <ul className="divide-y divide-gray-100 rounded-xl border border-amber-200 bg-amber-50/40 text-xs">
            {analysis.anomalies.map((an, idx) => (
              <li key={`${an.kind}-${idx}`} className="flex items-center justify-between gap-2 px-3.5 py-2">
                <div className="min-w-0">
                  <div className="font-medium text-gray-900">{an.title}</div>
                  <div className="text-gray-600">{an.detail}</div>
                </div>
                <span className="shrink-0 font-semibold text-amber-800 tabular-nums">{num.format(an.count)}</span>
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      <div className="grid gap-4 lg:grid-cols-2">
        <div className="squircle rounded-xl border border-indigo-200 bg-indigo-50/30 p-3.5 space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div className="text-xs font-semibold text-gray-900">{t("一键复制给 AI 助手执行的拦截提示词")}</div>
              <div className="text-[11px] text-gray-500">{t("发给 Claude Code / Cursor / 运维助手，自动帮你改配置并验证不误杀搜索收录")}</div>
            </div>
            <select className="squircle input bg-white py-1 text-xs" value={target} onChange={e => changeTarget(e.target.value as RuleTarget)} aria-label={t("目标服务器")}>
              <option value="auto">{t("自动检测环境")}</option>
              <option value="nginx">Nginx</option>
              <option value="cloudflare">Cloudflare WAF</option>
              <option value="caddy">Caddy</option>
              <option value="apache">Apache</option>
            </select>
          </div>
          <pre className="max-h-56 overflow-auto whitespace-pre-wrap rounded-lg border border-gray-200 bg-white p-2.5 font-mono text-[11px] leading-relaxed text-gray-800">
            {artifacts.agentPrompt}
          </pre>
          <ActionButton
            type="button"
            className="btn btn-primary w-full text-xs"
            icon={promptClip.copied ? "check" : "copy"}
            onClick={() => void promptClip.copy(artifacts.agentPrompt, () => showToast("复制失败", "error"))}
          >
            {t(promptClip.copied ? "已复制提示词，可直接粘贴给 AI 助手" : "复制拦截提示词给 AI 助手")}
          </ActionButton>
        </div>

        <div className="squircle rounded-xl border border-gray-200 p-3.5 space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="text-xs font-semibold text-gray-900">{t("直贴服务器 / 防火墙规则代码")}</div>
            <div className="flex flex-wrap gap-1 text-[11px]">
              {(["cloudflare", "nginx", "caddy", "apache", "robots"] as const).map(tabItem => (
                <button
                  key={tabItem}
                  type="button"
                  onClick={() => setSnippetTab(tabItem)}
                  className={`squircle rounded px-2 py-0.5 ${snippetTab === tabItem ? "bg-gray-900 text-white" : "bg-gray-100 text-gray-700"}`}
                >
                  {tabItem === "cloudflare" ? "Cloudflare" : tabItem === "robots" ? "robots.txt" : tabItem.charAt(0).toUpperCase() + tabItem.slice(1)}
                </button>
              ))}
            </div>
          </div>
          <pre className="max-h-56 overflow-auto whitespace-pre-wrap rounded-lg border border-gray-200 bg-gray-50 p-2.5 font-mono text-[11px] leading-relaxed text-gray-800">
            {activeSnippet}
          </pre>
          <ActionButton
            type="button"
            className="btn btn-secondary w-full text-xs"
            icon={ruleClip.copied ? "check" : "copy"}
            onClick={() => void ruleClip.copy(activeSnippet, () => showToast("复制失败", "error"))}
          >
            {t(ruleClip.copied ? "已复制规则代码" : "复制当前规则代码")}
          </ActionButton>
        </div>
      </div>
    </div>
  )
}
