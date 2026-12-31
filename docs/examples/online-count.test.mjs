import test from "node:test"
import assert from "node:assert/strict"
import { onlineCount } from "./online-count.mjs"

const local = "http://127.0.0.1:3313"
test("read the scoped live report, including zero visitors", async () => {
  const count = await onlineCount(local, "test-only", async (url, opts) => {
    assert.equal(url.href, local + "/api/v1/stats?period=live")
    assert.equal(opts.redirect, "error")
    assert.equal(opts.headers.Authorization, "Bearer test-only")
    return Response.json({apiVersion:"1", period:"live", data:{online:0}})
  })
  assert.equal(count, 0)
})
test("do not report a failed request as zero", async () => {
  for (const status of [401,403,429,503]) {
    await assert.rejects(onlineCount(local, "test-only", async () => new Response(null,{status})), new RegExp(String(status)))
  }
  await assert.rejects(onlineCount(local, "test-only", async () => Response.json({})), /Unexpected/)
  await assert.rejects(onlineCount("http://remote.example", "test-only", assert.fail), /HTTPS/)
})
