import { usePlugins } from "~/lib/plugins"
import { Select } from "~/components/Select"
import { createFileRoute, Link, redirect } from "@tanstack/react-router"
import { useMemo, useState } from "react"
import { ActionButton } from "~/components/ActionButton"
import { SettingsForm, Field, FormActions } from "~/components/SettingsForm"
import { PasswordInput } from "~/components/PasswordInput"
import { Toggle } from "~/components/Toggle"
import { Tile } from "~/components/Tile"
import { formatTimestamp } from "~/lib/format"
import { useT } from "~/lib/i18n"
import { rpc } from "~/lib/rpc"
import { timezoneOptions } from "~/lib/timezones"
import { showToast } from "~/lib/toast"

type NotificationLogEntry = { at: number; kind: string; channel: string; ok: boolean; summary?: string; error?: string }
type Settings = {daily:boolean;provider:string;from:string;to:string;hour:number;timezone:string;smtpHost:string;smtpPort:number;smtpUser:string;smtpPassword:string;resendKey:string;telegram:boolean;botToken:string;chatId:string;downMinutes:number;webhook:boolean;webhookUrl:string;webhookSecret:string;expiryAlerts:boolean;certWarnDays:number;domainWarnDays:number;zeroTrafficHours:number;dailyTelegram:boolean;dailyWebhook:boolean;spikeMultiplier:number;anomalyAlerts?:boolean;aiEnabled?:boolean;aiBaseUrl?:string;aiModel?:string;aiApiKey?:string}
type Config = {settings:Settings;hasSMTPPassword:boolean;hasResendKey:boolean;hasBotToken:boolean;hasWebhookUrl:boolean;hasWebhookSecret:boolean;hasAIKey?:boolean;editable:boolean;lastError:string;recent?:NotificationLogEntry[]}
export const Route = createFileRoute("/settings/notifications")({loader:async()=>{
 if (!(await rpc<{enabled:Record<string,boolean>}>("/api/plugins")).enabled.notifications) throw redirect({to:"/settings/plugins"})
 return rpc<Config>("/api/notifications")
},component:Notifications})
const KIND_LABELS: Record<string, string> = {
  test: "测试通知",
  daily: "每日汇总",
  uptime: "可用率告警",
  expiry: "到期提醒",
  zero_traffic: "无流量告警",
  spike: "流量突增告警",
  anomaly: "异常波动告警",
  alert: "站点告警",
}
function Notifications() {
 const {config:{enabled}}=usePlugins()
 const initial=Route.useLoaderData()
 const [config,setConfig]=useState(initial)
 const [s,set]=useState(initial.settings)
 const {t,locale}=useT()
 const ZONES=useMemo(()=>timezoneOptions(s.timezone),[s.timezone])
 const update=<K extends keyof Settings>(key:K,value:Settings[K])=>set(old=>({...old,[key]:value}))
 const refresh=async()=>{const next=await rpc<Config>("/api/notifications");setConfig(next);return next}
 const save=async()=>{await rpc("/api/notifications","PUT",s);const next=await refresh();set(next.settings);showToast("设置已保存")}
 const test=async(channel:string)=>{try{await rpc("/api/notifications/test","POST",{channel});showToast("测试通知已发送")}finally{void refresh().catch(()=>{})}}
 const savedHint=t("已配置，留空保留")
 return <>
  <Tile icon="mail" title={t("通知推送")}>
   <SettingsForm onSubmit={save}>
    {!config.editable?<p className="settings-hint">{t("请通过 -env-file 指定通知配置文件")}</p>:null}
    {config.lastError?<p role="alert" className="text-sm text-red-600">{t(config.lastError)}</p>:null}
    <fieldset disabled={!config.editable} className="contents">
     <div className="settings-field"><span className="settings-label">{t("每日邮件汇总")}</span><Toggle checked={s.daily} onChange={v=>update("daily",v)} hideLabel>{t("每日邮件汇总")}</Toggle></div>
     {s.daily?<>
      <Field label={t("邮件服务")}><Select aria-label={t("邮件服务")}  className="squircle input" value={s.provider} onValueChange={value =>update("provider",value)}><option value="smtp">SMTP</option><option value="resend">Resend</option></Select></Field>
      <Field label={t("发件邮箱")}><input required type="email" className="squircle input" value={s.from} onChange={e=>update("from",e.target.value)}/></Field>
      <Field label={t("收件邮箱")}><input required type="email" className="squircle input" value={s.to} onChange={e=>update("to",e.target.value)}/></Field>
      {s.provider==="smtp"?<>
       <Field label="SMTP Host"><input required className="squircle input" value={s.smtpHost} onChange={e=>update("smtpHost",e.target.value)} /></Field>
       <Field label={t("SMTP 端口")}><Select aria-label={t("SMTP 端口")}  className="squircle input" value={s.smtpPort} onValueChange={value =>update("smtpPort",+value)}><option value={587}>587 · STARTTLS</option><option value={465}>465 · TLS</option></Select></Field>
       <Field label={t("SMTP 用户名")}><input autoComplete="off" className="squircle input" value={s.smtpUser} onChange={e=>update("smtpUser",e.target.value)}/></Field>
       <Field label={t("SMTP 密码")}><PasswordInput autoComplete="new-password" className="squircle input" placeholder={config.hasSMTPPassword?savedHint:""} value={s.smtpPassword} onChange={e=>update("smtpPassword",e.target.value)}/></Field>
      </>:<Field label="Resend API Key"><PasswordInput autoComplete="new-password" required={!config.hasResendKey} className="squircle input" placeholder={config.hasResendKey?savedHint:"re_…"} value={s.resendKey} onChange={e=>update("resendKey",e.target.value)}/></Field>}
     </>:null}
     <div className="settings-field"><span className="settings-label">{t("Telegram 离线告警")}</span><Toggle checked={s.telegram} onChange={v=>update("telegram",v)} hideLabel>{t("Telegram 离线告警")}</Toggle></div>
     <div className="settings-field"><span className="settings-label">{t("Telegram 每日汇总")}</span><Toggle checked={!!s.dailyTelegram} onChange={v=>update("dailyTelegram",v)} hideLabel>{t("Telegram 每日汇总")}</Toggle></div>
     {(s.telegram||s.dailyTelegram)?<>
      <Field label="Bot Token"><PasswordInput autoComplete="new-password" required={!config.hasBotToken} className="squircle input" placeholder={config.hasBotToken?savedHint:""} value={s.botToken} onChange={e=>update("botToken",e.target.value)}/></Field>
      <Field label="Chat ID" hint={t("先在 Telegram 中向机器人发送 /start，或将其加入群组")}><input required className="squircle input" value={s.chatId} onChange={e=>update("chatId",e.target.value)}/></Field>
     </>:null}
     <div className="settings-field"><span className="settings-label">{t("Webhook 通知")}</span><Toggle checked={s.webhook} onChange={v=>update("webhook",v)} hideLabel>{t("Webhook 通知")}</Toggle></div>
     <div className="settings-field"><span className="settings-label">{t("Webhook 每日汇总")}</span><Toggle checked={!!s.dailyWebhook} onChange={v=>update("dailyWebhook",v)} hideLabel>{t("Webhook 每日汇总")}</Toggle></div>
     {(s.webhook||s.dailyWebhook)?<>
      <Field label="Webhook URL" hint={t("自动适配飞书、钉钉、Discord、Bark（支持 /push）及自定义 JSON POST 接口")}><PasswordInput autoComplete="new-password" required={!config.hasWebhookUrl} className="squircle input font-mono" placeholder={config.hasWebhookUrl?savedHint:"https://…"} value={s.webhookUrl} onChange={e=>update("webhookUrl",e.target.value)}/></Field>
      <Field label={t("Webhook 签名密钥")} hint={t("可选；设置后将附带 X-Plost-Signature HMAC-SHA256 请求头")}><PasswordInput autoComplete="new-password" className="squircle input" placeholder={config.hasWebhookSecret?savedHint:""} value={s.webhookSecret} onChange={e=>update("webhookSecret",e.target.value)}/></Field>
     </>:null}
     {(s.daily||s.dailyTelegram||s.dailyWebhook)?<>
      <Field label={t("汇总时区")} hint={t("每天汇总该时区的前一天数据")}><Select aria-label={t("汇总时区")} className="squircle input" value={s.timezone} onValueChange={value =>update("timezone",value)}>{ZONES.map(zone => <option key={zone.value} value={zone.value}>{t(zone.label)}</option>)}</Select></Field>
      <Field label={t("发送时间")}><Select aria-label={t("发送时间")}  className="squircle input" value={s.hour} onValueChange={value =>update("hour",+value)}>{Array.from({length:24},(_,hour)=><option key={hour} value={hour}>{String(hour).padStart(2,"0")}:00</option>)}</Select></Field>
     </>:null}
     {(s.telegram||s.webhook)?<Field label={t("异常持续分钟数")} hint={t("每分钟检查；持续异常后告警，恢复后再通知一次")}><input required type="number" min={1} max={120} className="squircle input" value={s.downMinutes} onChange={e=>update("downMinutes",+e.target.value)}/></Field>:null}
     <div className="settings-field"><span className="settings-label">{t("证书与域名到期提醒")}</span><Toggle checked={s.expiryAlerts} onChange={v=>update("expiryAlerts",v)} hideLabel>{t("证书与域名到期提醒")}</Toggle></div>
     {s.expiryAlerts?<>
      <Field label={t("证书提前提醒天数")} hint={t("当 HTTPS 证书剩余天数达到阈值（如 14、7、3、1 天）时通过已开启渠道通知")}><input required type="number" min={1} max={90} className="squircle input" value={s.certWarnDays} onChange={e=>update("certWarnDays",+e.target.value)}/></Field>
      <Field label={t("域名提前提醒天数")} hint={t("当域名注册剩余天数达到阈值（如 30、14、7、3 天）时通过已开启渠道通知")}><input required type="number" min={1} max={180} className="squircle input" value={s.domainWarnDays} onChange={e=>update("domainWarnDays",+e.target.value)}/></Field>
     </>:null}
     <Field label={t("无流量异常告警（小时）")} hint={t("近 7 天有访问但连续超过指定小时数为零流量时告警，设为 0 关闭")}><input required type="number" min={0} max={168} className="squircle input" value={s.zeroTrafficHours} onChange={e=>update("zeroTrafficHours",+e.target.value)}/></Field>
     <Field label={t("流量突增告警（倍数）")} hint={t("最近 1 小时访客达到近 7 天小时均值指定倍数时告警，设为 0 关闭")}><Select aria-label={t("流量突增告警（倍数）")} className="squircle input" value={s.spikeMultiplier||0} onValueChange={value=>update("spikeMultiplier",+value)}>{([0,2,3,5,8,10,15,20].includes(s.spikeMultiplier||0)?[0,2,3,5,8,10,15,20]:[0,2,3,5,8,10,15,20,s.spikeMultiplier].sort((a,b)=>a-b)).map(n=><option key={n} value={n}>{n===0?t("关闭"):t("{0} 倍",{0:n})}</option>)}</Select></Field>
     {enabled.pulse && <Field as="div" label={t("智能异常波动告警")} hint={t("自动检测 24 小时断崖下跌、404 暴增、AI 爬虫突袭与 LCP 性能劣化并推送通知")}><Toggle checked={!!s.anomalyAlerts} onChange={v=>update("anomalyAlerts",v)} hideLabel>{t("智能异常波动告警")}</Toggle></Field>}
     {enabled.ai && <div className="settings-field">
      <span className="settings-label">{t("每日简报 AI 总结")}</span>
      <p className="settings-hint">
       {t("模型与 API Key 已统一收口至「")}<Link to="/settings/ai" className="text-indigo-600 hover:underline">{t("系统设置 → AI 模型")}</Link>{t("」，配置一次全站共用。")}
      </p>
     </div>}
     <FormActions><ActionButton className="btn btn-primary" type="submit">{t("保存设置")}</ActionButton></FormActions>
    </fieldset>
   </SettingsForm>
  </Tile>
  <Tile icon="shield" title={t("测试通知")}>
   <p className="settings-hint mb-4">{t("测试使用已保存的配置")}</p>
   <SettingsForm onSubmit={async e=>{const submitter=(e.nativeEvent as SubmitEvent).submitter as HTMLButtonElement | null;if(submitter?.value)await test(submitter.value)}}>
    <FormActions><ActionButton type="submit" value="email" className="btn btn-secondary" disabled={!config.settings.daily}>{t("发送测试邮件")}</ActionButton><ActionButton type="submit" value="telegram" className="btn btn-secondary" disabled={!config.settings.telegram&&!config.settings.dailyTelegram}>{t("测试 Telegram")}</ActionButton><ActionButton type="submit" value="webhook" className="btn btn-secondary" disabled={!config.settings.webhook&&!config.settings.dailyWebhook}>{t("测试 Webhook")}</ActionButton></FormActions>
   </SettingsForm>
  </Tile>
  <Tile icon="activity" title={t("最近投递记录")}>
   {!config.recent || config.recent.length === 0 ? (
    <p className="text-sm text-gray-500">{t("暂无发送记录")}</p>
   ) : (
    <ul className="divide-y divide-gray-100 text-sm">
     {config.recent.map((item, index) => (
      <li key={`${item.at}-${item.kind}-${item.channel}-${index}`} className="settings-list-row flex min-w-0 flex-wrap items-center justify-between gap-2 py-2">
       <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
        <span className="font-medium text-gray-900">{t(KIND_LABELS[item.kind] || item.kind)}</span>
        <span className="text-gray-500"> · {item.channel}</span>
        {item.summary ? <span className="block text-xs text-gray-500">{item.summary}</span> : null}
        {!item.ok && item.error ? <span className="block text-xs text-red-600">{t(item.error)}</span> : null}
       </span>
       <span className="flex shrink-0 items-center gap-2">
        <span className={`squircle settings-badge${item.ok ? "" : " text-red-600"}`}>{t(item.ok ? "已发送" : "失败")}</span>
        <time className="text-xs tabular-nums text-gray-500">{formatTimestamp(item.at * 1000, locale)}</time>
       </span>
      </li>
     ))}
    </ul>
   )}
  </Tile>
 </>
}
