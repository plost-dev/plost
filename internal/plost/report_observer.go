package plost

import (
	"context"
	"time"
)

// ReportTaskObservation exposes code locations and task timing only, never
// SQL, filters, site metadata, report values or error messages.
type ReportTaskObservation struct {
	Engine  string        `json:"engine"`
	Caller  string        `json:"caller"`
	Task    int           `json:"task"`
	Started bool          `json:"started"`
	Elapsed time.Duration `json:"elapsedNanoseconds"`
	Failed  bool          `json:"failed"`
}
type reportObserverKey struct{}
type reportEngineKey struct{}

func ObserveReportTasks(ctx context.Context, observe func(ReportTaskObservation)) context.Context {
	return context.WithValue(ctx, reportObserverKey{}, observe)
}
