package plost

import (
	"context"
	"time"

	"github.com/plost-dev/plost/internal/geoip"
)

const cnipStatsFlush = geoip.CNIPStatsFlush

type cnipStatsView = geoip.CNIPStatsView

type cnipStats struct {
	geoip.CNIPStats
}

func (a *App) loadCNIPStats() *cnipStats {
	raw := a.setting(context.Background(), "cnip_stats", "{}")
	return &cnipStats{CNIPStats: *geoip.LoadCNIPStatsFromJSON(raw, time.Now())}
}

func (s *cnipStats) record(p onlinePlace, ok bool) {
	s.CNIPStats.Record(geoip.OnlinePlace{
		Country: p.country,
		Region:  p.region,
		City:    p.city,
		Lat:     p.lat,
		Lon:     p.lon,
		Placed:  p.placed,
	}, ok)
}

func (s *cnipStats) view() cnipStatsView { return s.CNIPStats.View() }

func (a *App) flushCNIPStats(ctx context.Context) {
	body, ok := a.cnipStats.TakeDirtyJSON()
	if !ok {
		return
	}
	if err := a.setSetting(ctx, "cnip_stats", body); err != nil {
		a.cnipStats.RestoreDirty()
	}
}

func (a *App) cnipStatsLoop() {
	defer a.workers.Done()
	ticker := time.NewTicker(cnipStatsFlush)
	defer ticker.Stop()
	for {
		select {
		case <-a.stop:
			a.mu.RLock()
			a.flushCNIPStats(context.Background())
			a.mu.RUnlock()
			return
		case <-ticker.C:
			a.mu.RLock()
			a.flushCNIPStats(a.jobCtx)
			a.mu.RUnlock()
		}
	}
}
