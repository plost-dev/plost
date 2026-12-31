package plost

import (
	"context"
	"database/sql"
	"errors"
	"math/bits"
	"net/url"
)

// Building the country index on an existing database can sort millions
// of keys. Let just this migration spill, on one pinned writer connection.
// Country first keeps the index out of unfiltered plans.
func ensureSQLiteCountryIndex(db *sql.DB) (err error) {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var exists bool
	if err = conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='index' AND name='events_country_time')").Scan(&exists); err != nil || exists {
		return err
	}
	var mode int
	if err = conn.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&mode); err != nil {
		return err
	}
	if mode == 2 {
		if _, err = conn.ExecContext(ctx, "PRAGMA temp_store=FILE"); err != nil {
			return err
		}
		defer func() {
			_, restore := conn.ExecContext(ctx, "PRAGMA temp_store=MEMORY")
			err = errors.Join(err, restore)
		}()
	}
	_, err = conn.ExecContext(ctx, "CREATE INDEX IF NOT EXISTS events_country_time ON events_v2(country_code,site_id,timestamp,name)")
	return err
}

func sqliteFilterSlots(maxID int64) int {
	return 1 << min(20, max(8, bits.Len64(uint64(maxID))))
}

// These are the same recognized query parameters as where(), including
// explicit empty dimension values such as unknown country.
func sqliteHasFilter(q url.Values) bool {
	if q.Get("channel") != "" {
		return true
	}
	for k := range filterColumns {
		if len(q[k]) != 0 {
			return true
		}
	}
	return false
}

// With no ANALYZE statistics SQLite may favor events_site_time even
// when both equality keys of the country index are available.
func sqliteFilterTable(q url.Values) string {
	if len(q["country"]) > 0 {
		return "events_v2 INDEXED BY events_country_time"
	}
	return "events_v2"
}

// Scan in timestamp order, so one last-seen bucket per visitor suffices.
// Both scratch tables compare complete, reversibly encoded keys. The normal
// index-ordered reducer remains the fallback for too many distinct keys.
func (a *App) sqliteFilteredCalendar(ctx context.Context, q url.Values, w string, args []any, points []Point, maxID int64) (Overview, error) {
	slots := sqliteFilterSlots(maxID)
	var offsets, pool []byte
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	var total Overview
	suffix := " FROM " + sqliteFilterTable(q) + " WHERE " + w + " ORDER BY timestamp"
	type reader interface {
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	}
	scan := func(db reader, countVisitors, countSessions bool) error {
		var at int64
		var visitor, session string
		fields := "timestamp"
		dest := []any{&at}
		if countVisitors {
			fields += "," + visitorSQL
			dest = append(dest, &visitor)
		}
		if countSessions {
			fields += "," + visitSQL
			dest = append(dest, &session)
		}
		rows, err := db.QueryContext(ctx, "SELECT "+fields+suffix, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var visitors, sessions coldIndex
		bucket := 0
		for rows.Next() {
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			if visitors.slots == nil && sessions.slots == nil {
				// A broad time scan can be costly to repeat. On Linux with
				// verified headroom, reuse the bounded report workspace for more
				// sessions. This anonymous mapping is charged to the same cgroup.
				if offsets == nil && slots == 1<<20 && len(q["country"]) == 0 {
					var scratch []byte
					scratch, release = reportWorkspace(64<<20, 512<<20)
					if scratch != nil {
						offsets = scratch[:12*slots]
						pool = scratch[12*slots:][:1]
					}
				}
				if offsets == nil {
					// Portable fallback: at most 8 MiB of offsets and 40 MiB
					// of payload, reused across retries.
					offsets = make([]byte, 8*slots)
					pool = make([]byte, 1, min(40<<20, slots*64))
				}
				pool = pool[:1]
				switch {
				case countVisitors && countSessions:
					visitors.reset(offsets[:4*slots], 2)
					sessions.reset(offsets[4*slots:], 11)
				case countVisitors:
					visitors.reset(offsets[:8*slots], 2)
				default:
					sessions.reset(offsets[:8*slots], 11)
				}
			}
			for bucket+1 < len(points) && at >= points[bucket+1].At {
				bucket++
			}
			p := &points[bucket]
			if countVisitors {
				p.Pageviews++
				total.Pageviews++
				_, seen, fresh := visitors.lookup(&pool, nativeKey(visitor))
				if seen == nil {
					return errSummaryBudget
				}
				if fresh {
					total.Visitors++
				}
				if fresh || coldOrder.Uint16(seen) != uint16(bucket) {
					p.Visitors++
					coldOrder.PutUint16(seen, uint16(bucket))
				}
			}
			if countSessions {
				// Attribute the entire visit to the first matching pageview. Summing
				// consecutive gaps gives last-first, including cross-bucket sessions.
				_, state, first := sessions.lookup(&pool, nativeKey(session))
				if state == nil {
					return errSummaryBudget
				}
				if first {
					coldOrder.PutUint16(state, uint16(bucket))
					total.Visits++
					p.Visits++
					total.BounceRate++
					p.BounceRate++
				} else {
					owner := &points[coldOrder.Uint16(state)]
					gap := float64(at - int64(coldOrder.Uint64(state[2:])))
					total.Duration += gap
					owner.Duration += gap
					// Separate flag: two pageviews may have the same timestamp.
					if state[10] == 0 {
						total.BounceRate--
						owner.BounceRate--
						state[10] = 1
					}
				}
				coldOrder.PutUint64(state[2:], uint64(at))
			}
		}
		return rows.Err()
	}
	err := scan(a.rdb, true, true)
	// If the shared pool filled, try the two populations separately using
	// the very same bytes. A read transaction keeps both scans consistent.
	// If there is still plenty of space, retrying cannot fix an oversized key.
	if err == errSummaryBudget && len(pool) > cap(pool)*9/10 {
		total = Overview{}
		for i := range points {
			points[i] = Point{At: points[i].At}
		}
		tx, e := a.rdb.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if e != nil {
			return Overview{}, e
		}
		defer tx.Rollback()
		err = scan(tx, true, false)
		if err == nil {
			err = scan(tx, false, true)
		}
	}
	if err != nil {
		return Overview{}, err
	}
	averageVisits(&total, points)
	return total, ctx.Err()
}
