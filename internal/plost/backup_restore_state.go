package plost

import "context"

// reloadRestoredState runs only after the replacement database is ready, with collectMu and mu held exclusively.
// Keys and deployment options belong to the running process, not the backup. Everything derived from the database
// must instead follow the restored copy immediately, as it would after starting the service with that database.
func (a *App) reloadRestoredState(previousGeoSource string) {
	ctx := context.Background()
	a.loadPlugins(ctx)
	_, googleKey := a.mapKeys()
	a.googleMaps.Store(googleKey != "" && a.setting(ctx, "google_maps_enabled", "false") == "true")
	source, _, _ := a.geoSettings(ctx)
	a.geoOnline.Store(a.geoManaged() && source == "online")
	if a.geoManaged() {
		if source == "off" || source == "online" {
			a.geo.unload()
		} else if !a.geo.ready() {
			// The GeoIP file is outside the backup. Reuse it when available; downloads remain background work.
			_ = a.geo.load()
		}
	}

	// Keep this object's address: the cnip client holds the same pointer. Otherwise its next query or periodic
	// flush could keep incrementing and write the pre-restore counts into the new database.
	restored := a.loadCNIPStats()
	a.cnipStats.ReplaceFrom(&restored.CNIPStats)
	a.online.clear()
	a.cnip.clear()

	a.summaries.mu.Lock()
	a.summaries.viewed = nil
	a.summaries.mu.Unlock()
	a.live.mu.Lock()
	clear(a.live.sites)
	a.live.mu.Unlock()
	a.recent.clear()
	a.invalidateComputedCaches()
	a.vitalsFlushMu.Lock()
	a.vitalsMu.Lock()
	clear(a.vitalsCache)
	clear(a.vitalsDirty)
	a.vitalsMu.Unlock()
	a.vitalsFlushMu.Unlock()
	a.aiBotsFlushMu.Lock()
	a.aiBotsMu.Lock()
	clear(a.aiBotsCache)
	clear(a.aiBotsDirty)
	a.aiBotsMu.Unlock()
	a.aiBotsFlushMu.Unlock()
	a.ceremonyMu.Lock()
	clear(a.ceremonies)
	a.ceremonyMu.Unlock()

	if a.geoManaged() && (source != previousGeoSource || a.geoUpdating.Load()) {
		// A download started against the old database cannot install or save its result (the epoch checks in
		// geoip_update.go enforce that). Reconcile the external file with the restored source after it finishes.
		a.startGeoUpdate()
	}
	a.changes.notify()
}
