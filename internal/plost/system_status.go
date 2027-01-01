package plost

import (
	"net/http"
	"runtime"
	"time"
)

func (a *App) systemStatusGet(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	uptimeSeconds := int64(time.Since(a.startedAt).Seconds())
	if uptimeSeconds < 0 {
		uptimeSeconds = 0
	}
	dbSizeBytes, _ := a.backupDatabaseBytes(ctx)
	diskFreeBytes, diskTotalBytes := diskUsage(a.cfg.DataDir)

	var siteCount, eventCount int64
	_ = a.db.QueryRowContext(ctx, "SELECT count(*) FROM sites").Scan(&siteCount)
	q := a.rdb
	if q == nil {
		q = a.db
	}
	_ = q.QueryRowContext(ctx, "SELECT count(*) FROM events_v2").Scan(&eventCount)

	geo := a.geoViewOf(ctx)
	retentionDays := a.retentionDays(ctx)

	var storage map[string]int64
	if a.isOpenDB() {
		var total, wal, free int64
		if a.db.QueryRowContext(ctx, "SELECT total_bytes,wal_bytes,freelist_bytes FROM opendb_storage_stats()").Scan(&total, &wal, &free) == nil {
			storage = map[string]int64{
				"totalBytes":    total,
				"walBytes":      wal,
				"freelistBytes": free,
			}
		}
	}

	payload := map[string]any{
		"version":          a.cfg.Version,
		"engine":           a.cfg.DatabaseEngine,
		"goVersion":        runtime.Version(),
		"uptimeSeconds":    uptimeSeconds,
		"memoryAllocBytes": mem.Alloc,
		"memorySysBytes":   mem.Sys,
		"goroutines":       runtime.NumGoroutine(),
		"dbSizeBytes":      dbSizeBytes,
		"diskFreeBytes":    diskFreeBytes,
		"diskTotalBytes":   diskTotalBytes,
		"siteCount":        siteCount,
		"eventCount":       eventCount,
		"queueLength":      len(a.queue),
		"queueCapacity":    cap(a.queue),
		"ingest": map[string]int64{
			"botBlocked":         a.ingestStats.botBlocked.Load(),
			"excluded":           a.ingestStats.excluded.Load(),
			"rateLimited":        a.ingestStats.rateLimited.Load(),
			"dropped":            a.ingestStats.dropped.Load(),
			"pageviewSend":       a.ingestStats.pageviewSend.Load(),
			"pageviewImage":      a.ingestStats.pageviewImage.Load(),
			"pageviewBeacon":     a.ingestStats.pageviewBeacon.Load(),
			"pageviewOther":      a.ingestStats.pageviewOther.Load(),
			"pageviewDuplicates": a.ingestStats.pageviewDuplicates.Load(),
			"pageviewFailed":     a.ingestStats.pageviewFailed.Load(),
			"pageviewWaitEnded":  a.ingestStats.pageviewWaitEnded.Load(),
		},
		"geoip": map[string]any{
			"managed":  geo.Managed,
			"source":   geo.Source,
			"edition":  geo.Edition,
			"loaded":   geo.Loaded,
			"updating": geo.Updating,
		},
		"retentionDays": retentionDays,
		"retention": map[string]int64{
			"deleted":           a.retentionDeleted.Load(),
			"failures":          a.retentionFailures.Load(),
			"lastSuccessfulRun": a.retentionSuccess.Load(),
		},
	}
	if storage != nil {
		payload["storage"] = storage
	}
	return jsonResponse(w, payload)
}
