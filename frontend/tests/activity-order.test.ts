import { expect, test } from "bun:test"
import { orderActivityRows } from "../src/lib/activity-order"

test("orders the full result across page boundaries without mutating input", () => {
  const rows = Array.from({length:45},(_,i)=>({time:new Date(Date.UTC(2026,10,1,0,i)).toISOString(),id:i}))
  expect(orderActivityRows(rows,"desc").slice(0,20).map(row=>row.id)).toEqual(Array.from({length:20},(_,i)=>44-i))
  expect(orderActivityRows(rows,"asc").slice(0,20).map(row=>row.id)).toEqual(Array.from({length:20},(_,i)=>i))
  expect(rows[0]?.id).toBe(0)
})

test("compares timestamps across dates and zones, and preserves equal-time order", () => {
  const rows = [{id:1,time:"2026-11-10T00:00:00Z"},{id:2,time:"2026-11-09 23:59:00"},{id:3,time:"2026-11-10T05:00:00+05:00"}]
  expect(orderActivityRows(rows,"asc").map(row=>row.id)).toEqual([2,1,3])
  expect(orderActivityRows(rows,"desc").map(row=>row.id)).toEqual([1,3,2])
})

test("places invalid times last for either order", () => {
  const rows = [{time:"invalid"},{time:"2026-11-10T00:00:00Z"}]
  for (const order of ["asc","desc"] as const) expect(orderActivityRows(rows,order)[1]?.time).toBe("invalid")
})
