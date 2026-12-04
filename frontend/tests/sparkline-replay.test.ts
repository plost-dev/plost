import { expect, test } from "bun:test"
import { createSparklineReplay } from "../src/lib/sparkline-replay"

function fixture() {
  let now = 0, id = 0, starts = 0, enabled = true
  const queue = new Map<number, { at: number; callback: () => void }>()
  let finish!: () => void
  let playback: Promise<void>
  const replay = createSparklineReplay({
    enabled: () => enabled,
    play: () => { starts++; playback = new Promise<void>(resolve => { finish = resolve }); return playback },
    after: (callback, delay) => { const key = ++id; queue.set(key, { at:now+delay, callback }); return () => { queue.delete(key) } },
  })
  function advance(ms: number) {
    const end = now + ms
    for (;;) {
      const next = [...queue.entries()].filter(([,entry]) => entry.at <= end).sort((a,b) => a[1].at-b[1].at)[0]
      if (!next) break
      now = next[1].at; queue.delete(next[0]); next[1].callback()
    }
    now = end
  }
  return { replay, advance, starts: () => starts, disable: () => { enabled = false }, finish: async () => { finish(); await playback! } }
}

test("rapid pointer passes never hide or restart the graph", () => {
  const f = fixture()
  for (let i=0;i<12;i++) { f.replay.enter(); f.advance(60); f.replay.leave(); f.advance(40) }
  f.advance(2000)
  expect(f.starts()).toBe(0)
  f.replay.enter(); f.advance(159); expect(f.starts()).toBe(0)
  f.advance(1); expect(f.starts()).toBe(1)
})

test("leaving and repeatedly reentering cannot restart an active drawing", async () => {
  const f = fixture(); f.replay.enter(); f.advance(160)
  for (let i=0;i<8;i++) { f.replay.leave(); f.advance(80); f.replay.enter(); f.advance(160) }
  expect(f.starts()).toBe(1)
  await f.finish(); f.advance(2000)
  expect(f.starts()).toBe(1)
})

test("a just-finished drawing is protected from boundary jitter", async () => {
  const f = fixture(); f.replay.enter(); f.advance(160); await f.finish()
  for (let i=0;i<8;i++) { f.replay.leave(); f.advance(239); f.replay.enter(); f.advance(200) }
  expect(f.starts()).toBe(1)
  f.replay.leave(); f.advance(240); f.replay.enter(); f.advance(160)
  expect(f.starts()).toBe(2)
})

test("a long absence still cannot interrupt a drawing that has not finished", async () => {
  const f = fixture(); f.replay.enter(); f.advance(160)
  f.replay.leave(); f.advance(3000); f.replay.enter(); f.advance(300)
  expect(f.starts()).toBe(1)
  await f.finish()
  f.replay.leave(); f.advance(100); f.replay.enter(); f.advance(300)
  expect(f.starts()).toBe(1)
})

test("reduced motion or sorting cancels a pending hover intent", () => {
  const f = fixture(); f.replay.enter(); f.advance(100); f.disable(); f.advance(1000)
  expect(f.starts()).toBe(0)
})

test("unmount cancels pending work and ignores late animation completion", async () => {
  const pending = fixture(); pending.replay.enter(); pending.replay.dispose(); pending.advance(2000)
  expect(pending.starts()).toBe(0)
  const active = fixture(); active.replay.enter(); active.advance(160); active.replay.dispose(); await active.finish()
  active.replay.leave(); active.advance(300); active.replay.enter(); active.advance(2000)
  expect(active.starts()).toBe(1)
})
