// Server-side integration. Keep the key in the calling process, never in a web page.
export async function onlineCount(origin, key, request = fetch) {
  const url = new URL(origin)
  const loopback = ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname)
  if (url.username || url.password || url.pathname !== "/" || url.search || url.hash ||
      !(url.protocol === "https:" || (loopback && url.protocol === "http:"))) {
    throw new Error("Expected an HTTPS origin or a local test server")
  }
  if (!key) throw new Error("Missing site API key")
  const res = await request(new URL("/api/v1/stats?period=live", url), {
    headers: {Authorization: "Bearer " + key},
    redirect: "error",
    signal: AbortSignal.timeout(5000),
  })
  if (!res.ok) throw new Error("Plost HTTP " + res.status)
  const report = await res.json()
  const count = report.data?.online
  if (report.apiVersion !== "1" || report.period !== "live" ||
      !Number.isSafeInteger(count) || count < 0) throw new Error("Unexpected Plost response")
  return count
}
