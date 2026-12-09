import { Select } from "~/components/Select"
import { UserAvatar } from "./UserAvatar"
import { ActionButton } from "~/components/ActionButton"
import { UIIcon } from "~/components/UIIcon"
import { useEffect, useState } from "react"
import { Field, FormActions, SettingsForm } from "~/components/SettingsForm"
import { Tile } from "~/components/Tile"
import { updateProfileFn } from "~/lib/actions"
import { LOCALES, isLocale, useT } from "~/lib/i18n"
import { showToast } from "~/lib/toast"

function resizeAvatar(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    if (!file.type.startsWith("image/")) {
      reject(new Error("请选择图片"))
      return
    }
    const img = new Image()
    const url = URL.createObjectURL(file)
    img.onload = () => {
      URL.revokeObjectURL(url)
      const canvas = document.createElement("canvas")
      canvas.width = 256
      canvas.height = 256
      const ctx = canvas.getContext("2d")
      if (!ctx) {
        reject(new Error("无法处理图片"))
        return
      }
      const min = Math.min(img.width, img.height)
      ctx.drawImage(img, (img.width - min) / 2, (img.height - min) / 2, min, min, 0, 0, 256, 256)
      const data = canvas.toDataURL("image/jpeg", 0.86)
      resolve(data.length > 200_000 ? canvas.toDataURL("image/jpeg", 0.7) : data)
    }
    img.onerror = () => {
      URL.revokeObjectURL(url)
      reject(new Error("无法读取图片"))
    }
    img.src = url
  })
}

export function AccountPreferences({ user, onSaved }: {
  user: { name: string, email: string, avatar?: string | null, gravatarUrl?: string }
  onSaved: () => void
}) {
  const { t, locale, setLocale } = useT()
  const [language,setLanguage] = useState(locale)
  useEffect(()=>setLanguage(locale),[locale])
  const [name, setName] = useState(user.name)
  const [avatar, setAvatar] = useState(user.avatar || "")
  const [avatarError, setAvatarError] = useState("")
  const [processing, setProcessing] = useState(false)
  useEffect(() => {setName(user.name);setAvatar(user.avatar || "")}, [user.name,user.avatar])
  // The avatar sits at the top right of the card: clicking it picks a new picture, which is saved straight away with
  // the saved name and language, so unsaved edits in the form below stay unsaved.
  async function saveAvatar(next: string) {
    setProcessing(true)
    try { await updateProfileFn({data:{avatar:next || null}}); setAvatar(next); onSaved(); showToast(next ? "头像已更新" : "头像已移除") }
    catch (err) { setAvatarError(err instanceof Error ? err.message : "保存失败") }
    finally { setProcessing(false) }
  }
  const avatarPicker = <div className="settings-avatar-picker">
    <label className="squircle settings-avatar-button" title={t("点击更换头像")} aria-busy={processing || undefined}>
      <UserAvatar avatar={avatar} gravatarUrl={user.gravatarUrl} name={name} className="squircle settings-avatar-preview" alt={t("profile.avatar")} />
      <span className="squircle settings-avatar-overlay" aria-hidden="true"><UIIcon name="upload" /></span>
      <span className="sr-only">{t("profile.change_avatar")}</span>
      <input type="file" accept="image/*" className="sr-only" disabled={processing} onChange={async event=>{
        const file=event.target.files?.[0];event.target.value="";if(!file)return
        setAvatarError("")
        let next: string
        try {next=await resizeAvatar(file)} catch(err){setAvatarError(err instanceof Error ? err.message : "无法读取图片");return}
        await saveAvatar(next)
      }} />
    </label>
    {avatar ? <ActionButton type="button" className="settings-avatar-remove" icon="close" disabled={processing} title={t("profile.remove_avatar")} aria-label={t("profile.remove_avatar")} onClick={()=>void saveAvatar("")} /> : null}
  </div>
  return <Tile icon="user" title={t("个人资料")} actions={avatarPicker}>
    <SettingsForm className="preferences-form" onSubmit={async event=>{event.preventDefault();await updateProfileFn({data:{name,locale:language}});await setLocale(language);onSaved();showToast("设置已保存")}}>
      {avatarError ? <p role="alert" className="mb-3 text-sm text-red-600">{t(avatarError)}</p> : null}
      <Field label={t("profile.nickname_label")}><input className="squircle input" required value={name} onChange={event=>setName(event.target.value)} /></Field>
      <Field label={t("邮箱")}><input className="squircle input bg-gray-50" value={user.email} disabled /></Field>
      <Field label={t("界面语言")}><Select aria-label={t("界面语言")}  className="squircle input" value={language} onValueChange={value =>{if(isLocale(value))setLanguage(value)}}>{LOCALES.map(item=><option key={item.code} value={item.code}>{item.name}</option>)}</Select></Field>
      <FormActions><ActionButton className="btn btn-primary" type="submit" disabled={processing}>{t("保存设置")}</ActionButton></FormActions>
    </SettingsForm>
  </Tile>
}
