package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
	"github.com/plost-dev/plost/internal/plost"
)

func main() {
	source := flag.String("source", "", "read-only SQLite source")
	target := flag.String("target", "", "unpublished OpenDB candidate")
	lib := flag.String("opendb-library", "", "native library")
	export := flag.String("export-sqlite", "", "export stopped native candidate to a new verified rollback SQLite file")
	syncData := flag.Bool("sync", false, "synchronize unpublished candidate; source must be stopped")
	reports := flag.Bool("reports", false, "compare complete report matrix after row audit")
	reportsOnly := flag.Bool("reports-only", false, "diagnose fixed report matrix only; not a row/integrity audit or cutover proof")
	queryTimings := flag.Bool("query-timings", false, "write native query hashes, callers and elapsed times to stderr; no SQL or parameters")
	at := flag.String("at", "", "fixed report cutoff RFC3339; required with -reports")
	referenceTimeout := flag.Duration("reference-timeout", 3*time.Minute, "offline SQLite reference budget only; native report limit stays three minutes")
	flag.Parse()
	if (*source == "" && *export == "") || *target == "" || *lib == "" {
		flag.Usage()
		os.Exit(2)
	}
	var cutoff time.Time
	if *reports || *reportsOnly {
		var err error
		cutoff, err = time.Parse(time.RFC3339, *at)
		if err != nil {
			fmt.Fprintln(os.Stderr, "reports require valid -at RFC3339")
			os.Exit(2)
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	var timeoutErr error
	ctx, timeoutErr = plost.WithNativeReferenceTimeout(ctx, *referenceTimeout)
	if timeoutErr != nil {
		fmt.Fprintln(os.Stderr, timeoutErr)
		os.Exit(2)
	}
	if *queryTimings {
		var stderrMu sync.Mutex
		writeTiming := func(event any) {
			stderrMu.Lock()
			defer stderrMu.Unlock()
			_ = json.NewEncoder(os.Stderr).Encode(event)
		}
		ctx = opendb.ObserveSQLQueries(ctx, func(event opendb.QueryObservation) { writeTiming(event) })
		ctx = plost.ObserveReportTasks(ctx, func(event plost.ReportTaskObservation) { writeTiming(event) })
	}
	if *reportsOnly {
		if *syncData || *reports || *export != "" {
			fmt.Fprintln(os.Stderr, "reports-only cannot combine sync/reports/export")
			os.Exit(2)
		}
		results, err := plost.AuditNativeReports(ctx, *source, *target, *lib, cutoff)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Report diagnosis failed:", err)
			os.Exit(1)
		}
		json.NewEncoder(os.Stdout).Encode(results)
		return
	}
	if *export != "" {
		if *syncData || *reports {
			fmt.Fprintln(os.Stderr, "export cannot combine sync/reports")
			os.Exit(2)
		}
		if err := plost.ExportNativeSQLite(ctx, *target, *export, *lib); err != nil {
			fmt.Fprintln(os.Stderr, "Rollback export failed:", err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stdout, "Verified native-to-SQLite rollback export")
		return
	}
	report, err := plost.AuditNativeData(ctx, *source, *target, *lib, *syncData)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Audit failed:", err)
		os.Exit(1)
	}
	json.NewEncoder(os.Stdout).Encode(report)
	if report.Equal && *reports {
		results, e := plost.AuditNativeReports(ctx, *source, *target, *lib, cutoff)
		if e != nil {
			fmt.Fprintln(os.Stderr, "Report audit failed:", e)
			os.Exit(1)
		}
		json.NewEncoder(os.Stdout).Encode(results)
	}
	if !report.Equal {
		os.Exit(3)
	}
}
