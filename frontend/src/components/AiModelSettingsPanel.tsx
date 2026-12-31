import { useEffect, useState } from "react"
import { ActionButton } from "./ActionButton"
import { PasswordInput } from "./PasswordInput"
import { Field, FormActions, SettingsForm } from "./SettingsForm"
import { Tile } from "./Tile"
import { Toggle } from "./Toggle"
import { aiConfigFn, saveAIConfigFn, testAIConfigFn, type AIConfigView } from "~/lib/actions"
import { useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"

const AI_PRESETS = [
  { label: "OpenAI", baseUrl: "https://api.openai.com/v1", model: "gpt-4o-mini" },
  { label: "DeepSeek", baseUrl: "https://api.deepseek.com/v1", model: "deepseek-chat" },
  { label: "OpenRouter", baseUrl: "https://openrouter.ai/api/v1", model: "openai/gpt-4o-mini" },
  { label: "Ollama", baseUrl: "http://127.0.0.1:11434/v1", model: "qwen2.5:14b" },
] as const

export function AiModelSettingsPanel() {
  const { t } = useT()
  const [cfg, setCfg] = useState<AIConfigView | null>(null)
  const [loading, setLoading] = useState(true)
  const [enabled, setEnabled] = useState(false)
  const [baseUrl, setBaseUrl] = useState("https://api.openai.com/v1")
  const [model, setModel] = useState("gpt-4o-mini")
  const [apiKey, setApiKey] = useState("")
  const [busy, setBusy] = useState(false)
  const [testing, setTesting] = useState(false)
  const [testResult, setTestResult] = useState<{ ok: boolean; message: string } | null>(null)

  function hydrate(next: AIConfigView) {
    setCfg(next)
    setEnabled(next.enabled)
    if (next.baseUrl) setBaseUrl(next.baseUrl)
    if (next.model) setModel(next.model)
    setApiKey("")
  }

  useEffect(() => {
    let live = true
    void aiConfigFn().then(
      res => {
        if (live) {
          hydrate(res)
          setLoading(false)
        }
      },
      err => {
        if (live) {
          setLoading(false)
          showToast(err instanceof Error ? err.message : "读取失败", "error")
        }
      },
    )
    return () => { live = false }
  }, [])

  if (loading || !cfg) {
    return (
      <Tile icon="sparkles" title={t("AI 模型")}>
        <p className="text-sm text-gray-500">{t("加载中…")}</p>
      </Tile>
    )
  }

  const ro = !cfg.editable

  return (
    <div className="space-y-4">
      <Tile
        icon="sparkles"
        title={t("AI 模型")}
        subtitle={t("全局配置一份 OpenAI 兼容模型接口，统一用于 AI 爬虫诊断、看板智能摘要与每日简报；密钥仅保存在 -env-file 文件中。")}
      >
        <SettingsForm
          onSubmit={async () => {
            if (ro || busy) return
            setBusy(true)
            setTestResult(null)
            try {
              const next = await saveAIConfigFn({ enabled, baseUrl, model, apiKey })
              hydrate(next)
              showToast("AI 模型配置已保存至 env 文件")
            } finally {
              setBusy(false)
            }
          }}
        >
          {ro ? (
            <p className="mb-4 squircle rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
              {t("启动 Plost 时没有指定 -env-file，当前无法从界面保存 API Key。")}
            </p>
          ) : null}
          <fieldset disabled={ro || busy} className="contents">
            <div className="settings-field">
              <span className="settings-label">{t("启用自定义 AI 模型")}</span>
              <Toggle checked={enabled} onChange={setEnabled} hideLabel>
                {t("启用自定义 AI 模型")}
              </Toggle>
            </div>

            <div className="mb-4 flex flex-wrap items-center gap-2 text-xs">
              <span className="text-gray-500">{t("常用预设")}：</span>
              {AI_PRESETS.map(p => (
                <button
                  key={p.label}
                  type="button"
                  disabled={ro || busy}
                  className="squircle rounded-md border border-gray-200 bg-gray-50 px-2.5 py-1 font-medium text-gray-700 hover:border-gray-300 hover:bg-gray-100"
                  onClick={() => {
                    setEnabled(true)
                    setBaseUrl(p.baseUrl)
                    setModel(p.model)
                  }}
                >
                  {p.label}
                </button>
              ))}
            </div>

            <Field
              label={t("接口地址 (Base URL)")}
              hint={t("OpenAI 兼容接口地址，如 https://api.openai.com/v1 或 https://api.deepseek.com/v1")}
            >
              <input
                required={enabled}
                type="url"
                className="squircle input font-mono"
                value={baseUrl}
                onChange={e => setBaseUrl(e.target.value)}
                placeholder="https://api.openai.com/v1"
              />
            </Field>

            <Field
              label={t("模型名称")}
              hint={t("例如 gpt-4o-mini、deepseek-chat 或本地 Ollama 模型名")}
            >
              <input
                required={enabled}
                type="text"
                className="squircle input"
                value={model}
                onChange={e => setModel(e.target.value)}
                placeholder="gpt-4o-mini"
              />
            </Field>

            <Field
              label="AI API Key"
              hint={cfg.hasKey ? `${t("已保存")}: ${cfg.maskedKey}（${t("留空保留原密钥")}）` : t("可选；本地 Ollama 等免密钥服务可留空")}
            >
              <PasswordInput
                autoComplete="new-password"
                className="squircle input"
                value={apiKey}
                onChange={e => setApiKey(e.target.value)}
                placeholder={cfg.hasKey ? t("留空保留已保存的密钥") : "sk-…"}
              />
            </Field>

            <FormActions>
              <ActionButton type="submit" className="btn btn-primary" disabled={ro || busy || testing}>
                {t("保存 AI 配置")}
              </ActionButton>
              <ActionButton
                type="button"
                className="btn btn-secondary"
                loading={testing}
                disabled={ro || busy || testing || !baseUrl.trim() || !model.trim()}
                onClick={async () => {
                  setTesting(true)
                  setTestResult(null)
                  try {
                    const res = await testAIConfigFn({
                      baseUrl: baseUrl.trim(),
                      model: model.trim(),
                      apiKey: apiKey.trim() || undefined,
                    })
                    setTestResult({
                      ok: true,
                      message: t("连接测试成功：{0}（{1} ms）", { 0: res.model, 1: res.latencyMs }),
                    })
                    showToast("AI 接口连接成功")
                  } catch (err) {
                    setTestResult({
                      ok: false,
                      message: err instanceof Error ? err.message : t("连接失败"),
                    })
                  } finally {
                    setTesting(false)
                  }
                }}
              >
                {t("测试连接")}
              </ActionButton>
              {cfg.hasKey ? (
                <ActionButton
                  type="button"
                  className="btn btn-danger"
                  disabled={ro || busy || testing}
                  onClick={async () => {
                    setBusy(true)
                    setTestResult(null)
                    try {
                      const next = await saveAIConfigFn({
                        enabled: false,
                        baseUrl,
                        model,
                        clearKey: true,
                      })
                      hydrate(next)
                      showToast("已移除 AI API Key")
                    } finally {
                      setBusy(false)
                    }
                  }}
                >
                  {t("移除密钥")}
                </ActionButton>
              ) : null}
            </FormActions>
            {testResult ? (
              <p
                role={testResult.ok ? "status" : "alert"}
                className={`mt-3 text-xs leading-relaxed ${testResult.ok ? "text-green-600" : "text-red-600"}`}
              >
                {testResult.message}
              </p>
            ) : null}
          </fieldset>
        </SettingsForm>
      </Tile>

      <Tile
        icon="info"
        title={t("全局生效范围")}
        subtitle={t("配置后自动覆盖所有站点，未启用或调用失败时仍可直接使用内置高速规则引擎。")}
      >
        <ul className="space-y-1.5 text-xs text-gray-600">
          <li>• {t("各站点「AI 爬虫」看板：智能研判风险、区分恶意/训练/搜索爬虫，并生成一键拦截提示词与防火墙规则。")}</li>
          <li>• {t("各站点「AI 流量质量」看板：生成综合流量、GEO 与营收洞察摘要。")}</li>
          <li>• {t("「通知推送」每日简报：在邮件、Telegram 或 Webhook 简报中附带趋势总结与优化建议。")}</li>
        </ul>
      </Tile>
    </div>
  )
}
