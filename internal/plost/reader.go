package plost

import (
	"context"
	"database/sql"
	"fmt"
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

// Report queries run on a separate pool of read-only connections. With WAL they see every committed event, a long
// report no longer queues collection writes and logins behind it on the single writing connection, and a report's
// independent queries can run side by side: a 28-day dashboard of a busy site is two dozen scans of the same range,
// which one connection after another took longer than the request deadline.
func readerConns() int {
	return min(max(runtime.NumCPU(), 2), 6)
}

func readerPragmas() []string {
	limit := debug.SetMemoryLimit(-1)
	switch {
	case limit <= 0 || limit >= 256<<20:
		return []string{"query_only(ON)", "cache_size(-16384)", "mmap_size(134217728)"}
	case limit >= 128<<20:
		return []string{"query_only(ON)", "cache_size(-8192)", "mmap_size(67108864)"}
	default:
		return []string{"query_only(ON)", "cache_size(-4096)", "mmap_size(33554432)"}
	}
}

func openReader(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", sqliteURL(path, readerPragmas()...))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(readerConns())
	db.SetMaxIdleConns(readerConns())
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// parallel runs the tasks at once and returns the first error; a failure cancels the context the others run under.
// The reader pool's size bounds how many queries really run together.
func parallel(ctx context.Context, tasks ...func(context.Context) error) error {
	observe, _ := ctx.Value(reportObserverKey{}).(func(ReportTaskObservation))
	var caller, engine string
	if observe != nil {
		pc, _, line, _ := runtime.Caller(1)
		if function := runtime.FuncForPC(pc); function != nil {
			caller = fmt.Sprintf("%s:%d", function.Name(), line)
		}
		engine, _ = ctx.Value(reportEngineKey{}).(string)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var once sync.Once
	var first error
	for index, task := range tasks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var started time.Time
			if observe != nil {
				started = time.Now()
				observe(ReportTaskObservation{Engine: engine, Caller: caller, Task: index, Started: true})
			}
			err := task(ctx)
			if observe != nil {
				observe(ReportTaskObservation{Engine: engine, Caller: caller, Task: index, Elapsed: time.Since(started), Failed: err != nil})
			}
			if err != nil {
				once.Do(func() { first = err; cancel() })
			}
		}()
	}
	wg.Wait()
	return first
}

// collectRows reads name/value rows, the shape most report lists share.
func collectRows(rows *sql.Rows, err error) ([]Row, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var v Row
		if err := rows.Scan(&v.Name, &v.Value); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
