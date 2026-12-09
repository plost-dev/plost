package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
	"github.com/plost-dev/plost/internal/plost"
)

func main() {
	action := flag.String("action", "", "snapshot, prove, complete-proof, advance, finalize, verify-http, verification-session, check-env or diagnose-native")
	source := flag.String("source", "", "original SQLite source")
	snapshot := flag.String("snapshot", "", "new fixed SQLite migration snapshot")
	binary := flag.String("source-binary", "", "audited source executable; pinned by SHA256")
	target := flag.String("target", "", "unpublished OpenDB candidate")
	library := flag.String("opendb-library", "", "native library")
	checkpoint := flag.String("checkpoint", "", "private exact append-only checkpoint extending the full proof")
	dataProof := flag.String("data-proof", "", "completed full-field/deep-index stage proof for read-only report retry")
	proof := flag.String("proof", "", "private full-verification proof file")
	appendOnly := flag.Bool("append-only-events", false, "operator has audited that the running source only appends events; not for mutable event logs")
	at := flag.String("reports-at", "", "required full report audit cutoff RFC3339 for prove")
	cookie := flag.String("verification-cookie-file", "", "private root-only verification session file")
	host := flag.String("verification-host", "", "session host for post-cutover checks")
	endpoint := flag.String("verification-url", "http://127.0.0.1:13101", "loopback native service URL")
	domain := flag.String("domain", "", "site domain for HTTP report verification")
	query := flag.String("verification-query", "period=yesterday&ui=1", "closed historical report query")
	reportQuery := flag.String("report-query", "period=all&ui=1", "complete native diagnostic report query; not a cutover proof")
	referenceTimeout := flag.Duration("reference-timeout", 3*time.Minute, "offline SQLite reference budget only; native report limit stays three minutes")
	queryTimings := flag.Bool("query-timings", false, "write query hashes, static callers and elapsed times to stderr; no SQL or parameters")
	flag.Parse()
	fail := func(err error) { fmt.Fprintln(os.Stderr, "Cutover check failed:", err); os.Exit(1) }
	var cutoff time.Time
	if *at != "" {
		var err error
		cutoff, err = time.Parse(time.RFC3339, *at)
		if err != nil {
			fail(err)
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, errTimeout := plost.WithNativeReferenceTimeout(ctx, *referenceTimeout)
	if errTimeout != nil {
		fail(errTimeout)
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
	var result any
	var err error
	switch *action {
	case "verification-session":
		if *target == "" || *library == "" || *host == "" || *cookie == "" {
			flag.Usage()
			os.Exit(2)
		}
		err = plost.CreateNativeVerificationSession(ctx, *target, *library, *host, *cookie)
		result = map[string]bool{"verificationSessionCreated": err == nil}
	case "diagnose-native":
		if *target == "" || *library == "" || *domain == "" || cutoff.IsZero() {
			flag.Usage()
			os.Exit(2)
		}
		result, err = plost.DiagnoseNativeReport(ctx, *target, *library, *domain, *reportQuery, cutoff)
	case "check-env":
		// Validate exactly the application's environment parser, without opening
		// a database, starting workers, connecting to providers or returning values.
		cfg := plost.Config{DatabaseEngine: "opendb", OpenDBLibrary: *library, EnvFile: os.Getenv("PLOST_ENV_FILE")}
		err = plost.DatabaseEnv(&cfg)
		if err == nil {
			err = plost.EnvKeys(&cfg)
		}
		result = struct {
			Valid bool `json:"environmentConfigurationValid"`
		}{err == nil}
	case "snapshot":
		if *source == "" || *snapshot == "" || *binary == "" {
			flag.Usage()
			os.Exit(2)
		}
		result, err = plost.CaptureNativeMigrationSource(ctx, *source, *snapshot, *binary)
	case "prove":
		if *snapshot == "" || *target == "" || *library == "" || *proof == "" || !*appendOnly || cutoff.IsZero() {
			flag.Usage()
			os.Exit(2)
		}
		var p plost.NativeCutoverProof
		p, err = plost.ProveNativeCutoverWithReports(ctx, *snapshot, *target, *library, *proof, cutoff)
		result = struct {
			Proof     plost.NativeCutoverProof
			Reports   []plost.NativeReportAudit
			CutoffUTC time.Time
		}{p, p.Reports, cutoff.UTC()}
	case "complete-proof":
		if *snapshot == "" || *target == "" || *library == "" || *dataProof == "" || *proof == "" || cutoff.IsZero() {
			flag.Usage()
			os.Exit(2)
		}
		result, err = plost.CompleteNativeCutoverReportProof(ctx, *snapshot, *target, *library, *dataProof, *proof, cutoff)
	case "advance":
		if *snapshot == "" || *target == "" || *library == "" || *proof == "" || *checkpoint == "" || !*appendOnly {
			flag.Usage()
			os.Exit(2)
		}
		result, err = plost.AdvanceNativeCutoverCheckpoint(ctx, *snapshot, *target, *library, *proof, *checkpoint)
	case "finalize":
		if *source == "" || *target == "" || *library == "" || *proof == "" || !*appendOnly {
			flag.Usage()
			os.Exit(2)
		}
		proofBytes, e := os.ReadFile(*proof)
		if e != nil {
			fail(e)
		}
		var verifiedProof plost.NativeCutoverProof
		if e = json.Unmarshal(proofBytes, &verifiedProof); e != nil {
			fail(e)
		}
		if verifiedProof.ReportsAt.IsZero() {
			fail(fmt.Errorf("cutover requires a proof with the fixed complete report audit"))
		}
		if *checkpoint != "" {
			result, err = plost.FinalizeNativeCutoverWithCheckpoint(ctx, *source, *target, *library, *proof, *checkpoint)
		} else {
			result, err = plost.FinalizeNativeCutover(ctx, *source, *target, *library, *proof)
		}
		if err == nil && *cookie != "" {
			err = plost.CreateNativeVerificationSession(ctx, *target, *library, *host, *cookie)
		}
	case "verify-http":
		if *source == "" || *cookie == "" || *domain == "" {
			flag.Usage()
			os.Exit(2)
		}
		result, err = plost.VerifyServedNativeReport(ctx, *source, *endpoint, *domain, *cookie, *query)
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fail(err)
	}
	if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fail(err)
	}
}
