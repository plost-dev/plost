import {test, expect} from "bun:test"
import {readFileSync} from "node:fs"
import {runInNewContext} from "node:vm"

const source = readFileSync(new URL("../public/script.js", import.meta.url), "utf8")

// The only server response is the normal pageview. Simulate user actions after it resolves.
async function track(flags, attrs = {}) {
  const calls = [], handlers = {}
  const addEventListener = (key, handler) => (handlers[key] ||= []).push(handler)
  const emit = (key, target) => (handlers[key] || []).forEach(fn => fn({target}))
  const win = {addEventListener, innerHeight:600, scrollY:100}
  const script = {src:"https://plost.example/script.js",getAttribute:key=>attrs[key] ?? null}
  const document = {
    currentScript:script, readyState:"complete", addEventListener,
    documentElement:{scrollHeight:1000}, title:"Test",
  }
  const request = async (url,options) => {
    const body=JSON.parse(options.body)
    calls.push(body.payload ? (body.payload.name || "pageview") : new URL(url).pathname)
    return {ok:true, status:200, headers:{get:name=>name==="X-Plost-Collect" ? flags : null}}
  }
  runInNewContext(source, {
    window:win, history:{}, location:new URL("https://example.com/"), document,
    URL, URLSearchParams, navigator:{}, screen:{}, innerWidth:1200, fetch:request,
    PerformanceObserver: class { observe() {} },
    performance:{getEntriesByType:()=>[{responseStart:120}]},
  })
  await Promise.resolve()
  expect(calls).toEqual(["pageview"])
  win.plost.track("Signup")
  emit("click",{closest:selector=>selector==="a" ? null : {getAttribute:()=>null,innerText:"Start"}})
  emit("submit",{tagName:"FORM",getAttribute:()=>"signup"})
  emit("pagehide")
  return calls
}

test("missing plugin flags keep basic collection only", async () => {
  expect(await track(null)).toEqual(["pageview","Signup"])
})
test("events and vitals activate independently", async () => {
  expect(await track("e")).toEqual(["pageview","Signup","Button Click","Form Submit","Scroll Depth"])
  expect(await track("v")).toEqual(["pageview","Signup","/api/vital"])
})
test("explicit site script opt-outs override enabled plugins", async () => {
  expect(await track("ev",{"data-scroll":"false","data-buttons":"false","data-forms":"false","data-vitals":"false"})).toEqual(["pageview","Signup"])
})

test("zero-scroll pagehide does not emit Scroll Depth until user scrolls", async () => {
  async function runScrollCase(scrollAfterLoad) {
    const calls = [], handlers = {}
    const addEventListener = (key, handler) => (handlers[key] ||= []).push(handler)
    const emit = (key) => (handlers[key] || []).forEach(fn => fn({}))
    const win = {addEventListener, innerHeight:600, scrollY:0, setTimeout: (fn) => { fn(); return 1 }}
    const script = {src:"https://plost.example/script.js",getAttribute:()=>null}
    const document = {
      currentScript:script, readyState:"complete", addEventListener,
      documentElement:{scrollHeight:1000}, title:"Test",
    }
    const request = async (url,options) => {
      const body=JSON.parse(options.body)
      calls.push(body.payload ? (body.payload.name || "pageview") : new URL(url).pathname)
      return {ok:true, status:200, headers:{get:name=>name==="X-Plost-Collect" ? "e" : null}}
    }
    runInNewContext(source, {
      window:win, history:{}, location:new URL("https://example.com/"), document,
      URL, URLSearchParams, navigator:{}, screen:{}, innerWidth:1200, fetch:request,
      PerformanceObserver: class { observe() {} },
      performance:{getEntriesByType:()=>[{responseStart:120}]},
    })
    await Promise.resolve()
    if (scrollAfterLoad) {
      win.scrollY = 250
      emit("scroll")
    }
    emit("pagehide")
    return calls
  }
  expect(await runScrollCase(false)).toEqual(["pageview"])
  expect(await runScrollCase(true)).toEqual(["pageview","Scroll Depth"])
})
