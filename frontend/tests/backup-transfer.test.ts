import { afterEach, describe, expect, mock, test } from "bun:test"
import { downloadBackup, restoreValidatedBackup, validateBackup } from "../src/lib/backup-transfer"

const originalFetch = globalThis.fetch
const originalLocation = Object.getOwnPropertyDescriptor(globalThis, "location")

afterEach(() => {
  globalThis.fetch = originalFetch
  if (originalLocation) Object.defineProperty(globalThis, "location", originalLocation)
  else Reflect.deleteProperty(globalThis, "location")
})

function browserLocation() {
  const assign = mock(() => {})
  Object.defineProperty(globalThis, "location", { configurable: true, value: { origin: "https://stats.example.com", assign } })
  return assign
}

describe("large backup transfers", () => {
  test("prepares a native download without reading a binary response or putting passwords in its URL", async () => {
    const assign = browserLocation()
    const fetcher = mock(async () => ({
      ok: true,
      json: async () => ({ downloadUrl: "/api/backup/download/one-time-token" }),
      blob: () => { throw Error("must not buffer a backup") },
      arrayBuffer: () => { throw Error("must not buffer a backup") },
    }) as unknown as Response)
    globalThis.fetch = fetcher as unknown as typeof fetch

    await downloadBackup({ currentPassword: "test-admin", password: "test-backup-password" })

    expect(fetcher).toHaveBeenCalledTimes(1)
    expect(fetcher.mock.calls[0][0]).toBe("/api/backup/download")
    expect(assign).toHaveBeenCalledWith("https://stats.example.com/api/backup/download/one-time-token")
  })

  test("does not navigate on preparation errors or unexpected download destinations", async () => {
    const assign = browserLocation()
    globalThis.fetch = mock(async () => Response.json({ error: "备份失败" }, { status: 400 })) as unknown as typeof fetch
    await expect(downloadBackup({ currentPassword: "test-admin", password: "test-backup-password" })).rejects.toThrow("备份失败")
    for (const downloadUrl of ["https://other.example/api/backup/download/token", "/api/account", "/api/backup/download/token?password=secret"]) {
      globalThis.fetch = mock(async () => Response.json({ downloadUrl })) as unknown as typeof fetch
      await expect(downloadBackup({ currentPassword: "test-admin", password: "test-backup-password" })).rejects.toThrow("备份失败")
    }
    expect(assign).not.toHaveBeenCalled()
  })

  test("uploads the File only for validation and restores with the returned token", async () => {
    const calls: { path: string, body: FormData }[] = []
    globalThis.fetch = mock(async (path: string, options: RequestInit) => {
      calls.push({ path, body: options.body as FormData })
      return Response.json(path.endsWith("/validate") ? { validationToken: "validated-once" } : { ok: true })
    }) as unknown as typeof fetch
    const file = new File(["test-encrypted-backup"], "test.plostbk")
    Object.defineProperty(file, "arrayBuffer", { value: () => { throw Error("must pass the File to the browser") } })

    const validationToken = await validateBackup({ file, currentPassword: "test-admin", password: "test-backup-password" })
    await restoreValidatedBackup({ validationToken, currentPassword: "test-admin", confirmation: "RESTORE" })

    expect(calls.map(call => call.path)).toEqual(["/api/backup/validate", "/api/backup/restore"])
    expect(calls[0].body.get("file")).toBeInstanceOf(File)
    expect(calls[0].body.get("password")).toBe("test-backup-password")
    expect([...calls[1].body.keys()].sort()).toEqual(["confirmation", "currentPassword", "validationToken"])
    expect(calls[1].body.get("validationToken")).toBe("validated-once")
    expect(calls[1].body.get("file")).toBeNull()
    expect(calls[1].body.get("password")).toBeNull()
  })

  test("validates a listed source once and rejects responses without a validation token", async () => {
    let sent: FormData | undefined
    globalThis.fetch = mock(async (_path: string, options: RequestInit) => {
      sent = options.body as FormData
      return Response.json({ validationToken: "listed-source" })
    }) as unknown as typeof fetch
    expect(await validateBackup({ source: "cloud:test.plostbk", currentPassword: "test-admin", password: "test-backup-password" })).toBe("listed-source")
    expect(sent?.get("source")).toBe("cloud:test.plostbk")
    expect(sent?.get("file")).toBeNull()

    globalThis.fetch = mock(async () => Response.json({ ok: true })) as unknown as typeof fetch
    await expect(validateBackup({ source: "local:test.plostbk", currentPassword: "test-admin", password: "test-backup-password" })).rejects.toThrow("暂时无法完成操作，请重试")
  })
})
