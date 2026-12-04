import { Select } from "~/components/Select"
import { createFileRoute } from "@tanstack/react-router"
import { useState } from "react"
import { ActionButton } from "~/components/ActionButton"
import { SettingsForm, Field, FormActions } from "~/components/SettingsForm"
import { PasswordInput } from "~/components/PasswordInput"
import { Toggle } from "~/components/Toggle"
import { Tile } from "~/components/ui"
import { useT } from "~/lib/i18n"
import { rpc } from "~/lib/rpc"
import { showToast } from "~/lib/toast"

type Settings = {daily:boolean;provider:string;from:string;to:string;hour:number;timezone:string;smtpHost:string;smtpPort:number;smtpUser:string;smtpPassword:string;resendKey:string;telegram:boolean;botToken:string;chatId:string;downMinutes:number}
type Config = {settings:Settings;hasSMTPPassword:boolean;hasResendKey:boolean;hasBotToken:boolean;editable:boolean;lastError:string}
export const Route = createFileRoute("/settings/notifications")({loader:()=>rpc<Config>("/api/notifications"),component:Notifications})
function Notifications() {
 const initial=Route.useLoaderData()
 const [config,setConfig]=useState(initial)
 const [s,set]=useState(initial.settings)
 const {t}=useT()
 const update=<K extends keyof Settings>(key:K,value:Settings[K])=>set(old=>({...old,[key]:value}))
 const save=async()=>{await rpc("/api/notifications","PUT",s);const next=await rpc<Config>("/api/notifications");setConfig(next);set(next.settings);showToast("设置已保存")}
 const test=async(channel:string)=>{await rpc("/api/notifications/test","POST",{channel});showToast("测试通知已发送")}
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
      <Field label={t("汇总时区")} hint={t("每天汇总该时区的前一天数据")}><input required className="squircle input" value={s.timezone} placeholder="Asia/Shanghai" onChange={e=>update("timezone",e.target.value)}/></Field>
      <Field label={t("发送时间")}><Select aria-label={t("发送时间")}  className="squircle input" value={s.hour} onValueChange={value =>update("hour",+value)}>{Array.from({length:24},(_,hour)=><option key={hour} value={hour}>{String(hour).padStart(2,"0")}:00</option>)}</Select></Field>
     </>:null}
     <div className="settings-field"><span className="settings-label">{t("Telegram 离线告警")}</span><Toggle checked={s.telegram} onChange={v=>update("telegram",v)} hideLabel>{t("Telegram 离线告警")}</Toggle></div>
     {s.telegram?<>
      <Field label="Bot Token"><PasswordInput autoComplete="new-password" required={!config.hasBotToken} className="squircle input" placeholder={config.hasBotToken?savedHint:""} value={s.botToken} onChange={e=>update("botToken",e.target.value)}/></Field>
      <Field label="Chat ID" hint={t("先在 Telegram 中向机器人发送 /start，或将其加入群组")}><input required className="squircle input" value={s.chatId} onChange={e=>update("chatId",e.target.value)}/></Field>
      <Field label={t("异常持续分钟数")} hint={t("每分钟检查；持续异常后告警，恢复后再通知一次")}><input required type="number" min={1} max={120} className="squircle input" value={s.downMinutes} onChange={e=>update("downMinutes",+e.target.value)}/></Field>
     </>:null}
     <FormActions><ActionButton className="btn btn-primary" type="submit">{t("保存设置")}</ActionButton></FormActions>
    </fieldset>
   </SettingsForm>
  </Tile>
  <Tile icon="shield" title={t("测试通知")}>
   <p className="settings-hint mb-4">{t("测试使用已保存的配置")}</p>
   <SettingsForm onSubmit={async e=>{const submitter=(e.nativeEvent as SubmitEvent).submitter as HTMLButtonElement;await test(submitter.value)}}>
    <FormActions><ActionButton type="submit" value="email" className="btn btn-secondary" disabled={!config.settings.daily}>{t("发送测试邮件")}</ActionButton><ActionButton type="submit" value="telegram" className="btn btn-secondary" disabled={!config.settings.telegram}>{t("测试 Telegram")}</ActionButton></FormActions>
   </SettingsForm>
  </Tile>
 </>
}
