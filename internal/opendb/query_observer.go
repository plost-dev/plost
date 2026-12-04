package opendb

import (
	"context"
	"crypto/sha256"
	"fmt"
	"runtime"
	"strings"
	"time"
)

// QueryObservation deliberately contains neither SQL text nor parameter values.
type QueryObservation struct {
	SHA256  string        `json:"querySHA256"`
	Caller  string        `json:"caller"`
	Elapsed time.Duration `json:"elapsedNanoseconds"`
	Failed  bool          `json:"streamFailed"`
}
type queryObserverKey struct{}

// ObserveSQLQueries scopes diagnostics to this context. The callback must return
// promptly and be safe for concurrent calls. No global logging is enabled.
func ObserveSQLQueries(ctx context.Context, observe func(QueryObservation)) context.Context {
	return context.WithValue(ctx, queryObserverKey{}, observe)
}

func observeSQLQuery(ctx context.Context, query string) func(error) {
	observe, _ := ctx.Value(queryObserverKey{}).(func(QueryObservation))
	if observe == nil {
		return nil
	}
	hash := sha256.Sum256([]byte(query))
	observation := QueryObservation{SHA256: fmt.Sprintf("%x", hash)}
	var pcs [24]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		if !strings.Contains(frame.Function, "/internal/opendb.") && !strings.HasPrefix(frame.Function, "database/sql.") && !strings.HasPrefix(frame.Function, "runtime.") {
			observation.Caller = fmt.Sprintf("%s:%d", frame.Function, frame.Line)
			break
		}
		if !more {
			break
		}
	}
	start := time.Now()
	return func(err error) {
		observation.Elapsed = time.Since(start)
		observation.Failed = err != nil
		observe(observation)
	}
}
