function initialResponses(): Record<string, unknown> {
  const element = typeof document === "undefined" ? null : document.getElementById("plost-initial")
  if (!element) return {}
  try {
    const initial = JSON.parse(element.textContent || "{}")
    return initial && typeof initial === "object" && !Array.isArray(initial) ? initial : {}
  } catch {
    return {}
  } finally {
    element.remove()
  }
}

let initial = initialResponses()
const initialLocation = typeof location === "undefined" ? "" : location.href

export async function rpc<T>(path: string, method = "GET", body?: unknown, signal?: AbortSignal): Promise<T> {
  // The embedded responses belong to the navigation and session that produced this HTML.
  if (method !== "GET" || typeof location === "undefined" || location.href !== initialLocation || performance.now() > 5000) {
    initial = {}
  }
  if (Object.hasOwn(initial, path)) {
    signal?.throwIfAborted()
    const value = initial[path] as T
    delete initial[path]
    return value
  }

  const headers: Record<string, string> = {"X-Plost-Request": "1"}
  let payload: BodyInit | undefined
  if (body instanceof FormData) {
    payload = body
  } else if (body !== undefined) {
    headers["Content-Type"] = "application/json"
    payload = JSON.stringify(body)
  }
  const response = await fetch(path, {method, credentials: "same-origin", signal, headers, body: payload})
  if (!response.ok) {
    const result = await response.json().catch(() => ({}))
    const message = typeof result.error === "string" ? result.error : result.error?.message
    throw Object.assign(new Error(message || "暂时无法完成操作，请重试"), {status: response.status})
  }
  return response.json()
}
