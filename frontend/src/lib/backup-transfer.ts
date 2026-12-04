import { rpc } from "./rpc"

type Passwords = { currentPassword: string, password: string }

export async function downloadBackup(body: Passwords) {
  const prepared = await rpc<{ downloadUrl: string }>("/api/backup/download", "POST", body)
  const url = new URL(prepared.downloadUrl, location.origin)
  if (url.origin !== location.origin || url.username || url.password || !/^\/api\/backup\/download\/[A-Za-z0-9_-]+$/.test(url.pathname) || url.search || url.hash) {
    throw Error("备份失败")
  }
  // The browser downloads the attachment directly; JavaScript never buffers the backup.
  location.assign(url.href)
}

export async function validateBackup({ currentPassword, password, source, file }: Passwords & { source?: string, file?: File | null }) {
  const data = new FormData()
  data.set("currentPassword", currentPassword)
  data.set("password", password)
  if (source) data.set("source", source)
  else if (file) data.set("file", file)
  else throw Error("请选择备份文件")
  const result = await rpc<{ validationToken: string }>("/api/backup/validate", "POST", data)
  if (typeof result.validationToken !== "string" || !result.validationToken) throw Error("暂时无法完成操作，请重试")
  return result.validationToken
}

export async function restoreValidatedBackup({ validationToken, currentPassword, confirmation }: { validationToken: string, currentPassword: string, confirmation: string }) {
  const data = new FormData()
  data.set("validationToken", validationToken)
  data.set("currentPassword", currentPassword)
  data.set("confirmation", confirmation)
  // Restore the server's validated snapshot instead of uploading or fetching the file again.
  await rpc("/api/backup/restore", "POST", data)
}
