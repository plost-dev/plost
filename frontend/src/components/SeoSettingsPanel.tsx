import { useEffect, useState } from "react"
import { Link } from "@tanstack/react-router"
import { ActionButton } from "./ActionButton"
import { PasswordInput } from "./PasswordInput"
import { Field, FormActions, SettingsForm } from "./SettingsForm"
import { Tile } from "./Tile"
import { UIIcon } from "./UIIcon"
import { SEO_DOCS_URL } from "~/lib/api-docs"
import { saveSiteSEOSettingsFn, siteSEOSettingsFn, type SEOSettingsView } from "~/lib/actions"
import { useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"

function StatusTag({ ok }: { ok: boolean }) {
  const { t } = useT()
  return (
    <span className={`squircle inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium ${ok ? "bg-green-50 text-green-700" : "bg-gray-100 text-gray-500"}`}>
      <span className={`size-1.5 rounded-full ${ok ? "bg-green-500" : "bg-gray-400"}`} />
      {t(ok ? "已配置" : "未配置")}
    </span>
  )
}

function randomHexKey(len = 32): string {
  const bytes = new Uint8Array(len / 2)
  crypto.getRandomValues(bytes)
  return Array.from(bytes, b => b.toString(16).padStart(2, "0")).join("")
}

export function SeoSettingsPanel({ domain }: { domain: string }) {
  const { t } = useT()
  const [data, setData] = useState<SEOSettingsView | null>(null)
  const [loading, setLoading] = useState(true)

  const [gSiteUrl, setGSiteUrl] = useState(`sc-domain:${domain}`)
  const [gJson, setGJson] = useState("")
  const [gEmail, setGEmail] = useState("")
  const [gKey, setGKey] = useState("")

  const [bSiteUrl, setBSiteUrl] = useState(`https://${domain}/`)
  const [bApiKey, setBApiKey] = useState("")

  const [yToken, setYToken] = useState("")
  const [yHostId, setYHostId] = useState("")

  const [ixKey, setIxKey] = useState("")
  const [ixLoc, setIxLoc] = useState("")

  const [bdSiteUrl, setBdSiteUrl] = useState(`https://${domain}`)
  const [bdToken, setBdToken] = useState("")

  function hydrate(next: SEOSettingsView) {
    setData(next)
    if (next.google.siteUrl) setGSiteUrl(next.google.siteUrl)
    if (next.google.clientEmail) setGEmail(next.google.clientEmail)
    if (next.bing.siteUrl) setBSiteUrl(next.bing.siteUrl)
    if (next.yandex.hostId) setYHostId(next.yandex.hostId)
    if (next.baidu.siteUrl) setBdSiteUrl(next.baidu.siteUrl)
    setGJson("")
    setGKey("")
    setBApiKey("")
    setYToken("")
    setIxKey("")
    setBdToken("")
  }

  useEffect(() => {
    let live = true
    setLoading(true)
    void siteSEOSettingsFn(domain).then(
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
  }, [domain])

  if (loading || !data) {
    return (
      <Tile icon="search" title={t("搜索引擎与 SEO")}>
        <p className="text-sm text-gray-500">{t("加载中…")}</p>
      </Tile>
    )
  }

  const ro = !data.editable

  return (
    <div className="space-y-4">
      <Tile
        icon="search"
        title={t("搜索引擎与 SEO 接入")}
        subtitle={t("绑定搜索平台后可在站点看板查看关键词排名、机会词与主动推送收录；所有密钥仅保存于 -env-file 配置文件。")}
        titleAddon={
          <a className="settings-heading-link inline-flex items-center gap-1" href={SEO_DOCS_URL} target="_blank" rel="noreferrer">
            <span>{t("查看官网配置教程")}</span>
            <UIIcon name="external" />
          </a>
        }
        actions={
          <Link to="/sites/$domain" params={{ domain }} className="squircle btn btn-secondary">
            {t("返回统计")}
          </Link>
        }
      >
        {ro ? (
          <p className="squircle rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
            {t("启动 Plost 时没有指定 env 文件（-env-file），当前仅可查看状态；请通过 -env-file 挂载配置文件后保存密钥。")}
          </p>
        ) : (
          <p className="text-xs text-gray-500">
            {t("申请步骤与服务账号授权说明统一维护在官网文档中，填写完成后可回到站点看板「SEO 与关键词」同步或导入数据。")}
          </p>
        )}
      </Tile>

      <Tile
        brand="google"
        title="Google Search Console"
        subtitle={t("同步谷歌搜索词点击、展现量、CTR 与平均排名")}
        actions={<StatusTag ok={data.google.configured} />}
      >
        <SettingsForm onSubmit={async () => {
          const next = await saveSiteSEOSettingsFn(domain, {
            provider: "google",
            siteUrl: gSiteUrl,
            serviceAccountJson: gJson,
            clientEmail: gEmail,
            privateKey: gKey,
          })
          hydrate(next)
          showToast("Google Search Console 配置已保存")
        }}>
          <div className="space-y-4">
            <Field label={t("资源地址")} hint={t("与 Search Console 验证属性一致，如 sc-domain:example.com 或 https://example.com/")}>
              <input className="squircle input font-mono" type="text" required disabled={ro} value={gSiteUrl} onChange={e => setGSiteUrl(e.target.value)} placeholder={`sc-domain:${domain}`} />
            </Field>
            <Field label={t("服务账号 JSON（推荐直接粘贴）")} hint={data.google.configured ? `${t("当前账号")}: ${data.google.clientEmail}` : t("粘贴 Google Cloud 下载的 .json 密钥全文即可自动识别邮箱与私钥")}>
              <textarea className="squircle input font-mono text-xs" rows={3} disabled={ro} value={gJson} onChange={e => setGJson(e.target.value)} placeholder='{"client_email":"...","private_key":"-----BEGIN PRIVATE KEY-----..."}' />
            </Field>
            <details className="text-xs text-gray-500">
              <summary className="cursor-pointer select-none font-medium text-gray-700">{t("或分别填写服务账号邮箱与私钥")}</summary>
              <div className="mt-3 space-y-3">
                <Field label={t("服务账号邮箱")}>
                  <input className="squircle input" type="email" disabled={ro} value={gEmail} onChange={e => setGEmail(e.target.value)} placeholder="seo-bot@project.iam.gserviceaccount.com" />
                </Field>
                <Field label={t("RSA 私钥 (PEM)")} hint={data.google.hasPrivateKey ? t("留空保留已保存的私钥") : undefined}>
                  <textarea className="squircle input font-mono text-xs" rows={3} disabled={ro} value={gKey} onChange={e => setGKey(e.target.value)} placeholder="-----BEGIN PRIVATE KEY-----" />
                </Field>
              </div>
            </details>
            <FormActions>
              <ActionButton type="submit" className="btn btn-primary" disabled={ro}>{t("保存 Google 配置")}</ActionButton>
              {data.google.configured ? (
                <ActionButton type="button" className="btn btn-danger" disabled={ro} onClick={async () => {
                  hydrate(await saveSiteSEOSettingsFn(domain, { provider: "google", clear: true }))
                  showToast("已断开 Google Search Console")
                }}>{t("断开")}</ActionButton>
              ) : null}
            </FormActions>
          </div>
        </SettingsForm>
      </Tile>

      <Tile
        brand="bing"
        title="Bing Webmaster Tools"
        subtitle={t("同步必应关键词、页面表现与抓取索引统计，同时助力 DuckDuckGo 排名")}
        actions={<StatusTag ok={data.bing.configured} />}
      >
        <SettingsForm onSubmit={async () => {
          const next = await saveSiteSEOSettingsFn(domain, {
            provider: "bing",
            siteUrl: bSiteUrl,
            apiKey: bApiKey,
          })
          hydrate(next)
          showToast("Bing Webmaster 配置已保存")
        }}>
          <div className="space-y-4">
            <Field label={t("站点地址")} hint={t("填写在 Bing Webmaster 中验证的完整站点 URL")}>
              <input className="squircle input font-mono" type="url" required disabled={ro} value={bSiteUrl} onChange={e => setBSiteUrl(e.target.value)} />
            </Field>
            <Field label="API Key" hint={data.bing.hasApiKey ? `${t("已保存")}: ${data.bing.maskedKey}（${t("留空保留原密钥")}）` : undefined}>
              <PasswordInput className="squircle input" autoComplete="new-password" disabled={ro} required={!data.bing.hasApiKey} value={bApiKey} onChange={e => setBApiKey(e.target.value)} placeholder={data.bing.hasApiKey ? t("留空保留已保存的密钥") : t("输入 API Key")} />
            </Field>
            <FormActions>
              <ActionButton type="submit" className="btn btn-primary" disabled={ro}>{t("保存 Bing 配置")}</ActionButton>
              {data.bing.configured ? (
                <ActionButton type="button" className="btn btn-danger" disabled={ro} onClick={async () => {
                  hydrate(await saveSiteSEOSettingsFn(domain, { provider: "bing", clear: true }))
                  showToast("已断开 Bing Webmaster")
                }}>{t("断开")}</ActionButton>
              ) : null}
            </FormActions>
          </div>
        </SettingsForm>
      </Tile>

      <Tile
        brand="yandex"
        title="Yandex Webmaster"
        subtitle={t("同步 Yandex 搜索词、SQI 指数与已索引页数")}
        actions={<StatusTag ok={data.yandex.configured} />}
      >
        <SettingsForm onSubmit={async () => {
          const next = await saveSiteSEOSettingsFn(domain, {
            provider: "yandex",
            oauthToken: yToken,
            hostId: yHostId,
          })
          hydrate(next)
          showToast("Yandex Webmaster 配置已保存")
        }}>
          <div className="space-y-4">
            <Field label="OAuth Token" hint={data.yandex.hasToken ? `${t("已保存")}: ${data.yandex.maskedKey}（${t("留空保留原 Token")}）` : undefined}>
              <PasswordInput className="squircle input" autoComplete="new-password" disabled={ro} required={!data.yandex.hasToken} value={yToken} onChange={e => setYToken(e.target.value)} placeholder={data.yandex.hasToken ? t("留空保留已保存的密钥") : t("填写 Yandex OAuth Token")} />
            </Field>
            <Field label={t("Host ID（可选）")} hint={t("留空将在同步时按当前域名自动匹配，如 https:example.com:443")}>
              <input className="squircle input" type="text" disabled={ro} value={yHostId} onChange={e => setYHostId(e.target.value)} placeholder={`https:${domain}:443`} />
            </Field>
            <FormActions>
              <ActionButton type="submit" className="btn btn-primary" disabled={ro}>{t("保存 Yandex 配置")}</ActionButton>
              {data.yandex.configured ? (
                <ActionButton type="button" className="btn btn-danger" disabled={ro} onClick={async () => {
                  hydrate(await saveSiteSEOSettingsFn(domain, { provider: "yandex", clear: true }))
                  showToast("已断开 Yandex Webmaster")
                }}>{t("断开")}</ActionButton>
              ) : null}
            </FormActions>
          </div>
        </SettingsForm>
      </Tile>

      <Tile
        icon="rocket"
        title="IndexNow"
        subtitle={t("一键即时通知 Bing、Yandex、DuckDuckGo 等引擎抓取新发布或更新的网页")}
        actions={<StatusTag ok={data.indexNow.configured} />}
      >
        <SettingsForm onSubmit={async () => {
          const next = await saveSiteSEOSettingsFn(domain, {
            provider: "indexnow",
            key: ixKey,
            keyLocation: ixLoc,
          })
          hydrate(next)
          showToast("IndexNow 配置已保存")
        }}>
          <div className="space-y-4">
            <Field label="IndexNow Key" hint={data.indexNow.hasKey ? `${t("已保存")}: ${data.indexNow.maskedKey} · ${data.indexNow.keyLocation}` : t("须在站点根目录放置同名 .txt 文件（内容与 Key 完全一致）")}>
              <div className="flex flex-wrap items-center gap-2">
                <input className="squircle input min-w-0 flex-1 font-mono text-xs" type="text" disabled={ro} required={!data.indexNow.hasKey} value={ixKey} onChange={e => setIxKey(e.target.value)} placeholder={data.indexNow.hasKey ? t("留空保留已保存的 Key") : "8–128 位字母/数字/连字符"} />
                <button type="button" className="squircle btn btn-secondary shrink-0" disabled={ro} onClick={() => setIxKey(randomHexKey(32))}>
                  {t("生成随机 Key")}
                </button>
              </div>
            </Field>
            <Field label={t("验证文件地址（可选）")} hint={t("默认放在站点根目录的同名 .txt 路径")}>
              <input className="squircle input font-mono" type="url" disabled={ro} value={ixLoc} onChange={e => setIxLoc(e.target.value)} placeholder={`https://${domain}/${ixKey || "your-key"}.txt`} />
            </Field>
            <FormActions>
              <ActionButton type="submit" className="btn btn-primary" disabled={ro}>{t("保存 IndexNow 配置")}</ActionButton>
              {data.indexNow.configured ? (
                <ActionButton type="button" className="btn btn-danger" disabled={ro} onClick={async () => {
                  hydrate(await saveSiteSEOSettingsFn(domain, { provider: "indexnow", clear: true }))
                  showToast("已断开 IndexNow")
                }}>{t("断开")}</ActionButton>
              ) : null}
            </FormActions>
          </div>
        </SettingsForm>
      </Tile>

      <Tile
        brand="baidu"
        title={t("百度搜索资源平台")}
        subtitle={t("接入普通收录 API 主动推送网页；关键词报告可在看板导入百度导出的 CSV")}
        actions={<StatusTag ok={data.baidu.configured} />}
      >
        <SettingsForm onSubmit={async () => {
          const next = await saveSiteSEOSettingsFn(domain, {
            provider: "baidu",
            siteUrl: bdSiteUrl,
            token: bdToken,
          })
          hydrate(next)
          showToast("百度搜索资源配置已保存")
        }}>
          <div className="space-y-4">
            <Field label={t("站点地址")} hint={t("与百度搜索资源平台中绑定的站点一致，如 https://example.com")}>
              <input className="squircle input font-mono" type="url" required disabled={ro} value={bdSiteUrl} onChange={e => setBdSiteUrl(e.target.value)} />
            </Field>
            <Field label={t("普通收录 Token")} hint={data.baidu.hasToken ? `${t("已保存")}: ${data.baidu.maskedKey}（${t("留空保留原 Token")}）` : undefined}>
              <PasswordInput className="squircle input" autoComplete="new-password" disabled={ro} required={!data.baidu.hasToken} value={bdToken} onChange={e => setBdToken(e.target.value)} placeholder={data.baidu.hasToken ? t("留空保留已保存的 Token") : t("输入百度接口推送 Token")} />
            </Field>
            <FormActions>
              <ActionButton type="submit" className="btn btn-primary" disabled={ro}>{t("保存百度配置")}</ActionButton>
              {data.baidu.configured ? (
                <ActionButton type="button" className="btn btn-danger" disabled={ro} onClick={async () => {
                  hydrate(await saveSiteSEOSettingsFn(domain, { provider: "baidu", clear: true }))
                  showToast("已断开百度收录配置")
                }}>{t("断开")}</ActionButton>
              ) : null}
            </FormActions>
          </div>
        </SettingsForm>
      </Tile>

      <Tile
        brand="duckduckgo"
        title="DuckDuckGo"
        subtitle={t("DuckDuckGo 无独立站长平台，索引由 Bing + IndexNow + DuckDuckBot 联合覆盖")}
        actions={<StatusTag ok={data.bing.configured || data.indexNow.configured} />}
      >
        <div className="flex flex-wrap items-center gap-3 text-xs text-gray-600">
          <span className="squircle rounded-full bg-gray-100 px-2.5 py-1">
            Bing：{t(data.bing.configured ? "已配置" : "未配置")}
          </span>
          <span className="squircle rounded-full bg-gray-100 px-2.5 py-1">
            IndexNow：{t(data.indexNow.configured ? "已配置" : "未配置")}
          </span>
          <span>{t("在看板「GEO 体检」中还可查看 robots.txt 对 DuckDuckBot 的抓取放行状态。")}</span>
        </div>
      </Tile>
    </div>
  )
}
