package plost

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
)

// True means a site can opt out. Deployment integrations have only one switch.
var pluginCatalog = map[string]bool{
	"ai": true, "seo": true, "revenue": true, "product": true, "bots": true,
	"vitals": true, "events": true, "pulse": true,
	"notifications": false, "cloud": false, "maps": false, "import": false, "mcp": false,
}

const pluginSetting = "plugins_v1"

// Snapshots are immutable. The collection path never queries settings or waits for writes.
type pluginConfig struct {
	// Missing = uninstalled, false = installed and paused, true = active.
	Enabled  map[string]bool
	Disabled map[int64]map[string]bool
}

func (a *App) loadPlugins(ctx context.Context) {
	var p pluginConfig
	if json.Unmarshal([]byte(a.setting(ctx, pluginSetting, "{}")), &p) != nil {
		p = pluginConfig{}
	}
	if p.Enabled == nil {
		p.Enabled = map[string]bool{}
	}
	if p.Disabled == nil {
		p.Disabled = map[int64]map[string]bool{}
	}
	a.plugins.Store(&p)
}

func (p *pluginConfig) on(name string, siteID int64) bool {
	return p != nil && p.Enabled[name] && !p.Disabled[siteID][name]
}

func (a *App) plugin(name string, siteID int64) bool {
	return a.plugins.Load().on(name, siteID)
}

func (p *pluginConfig) forSite(id int64) []string {
	out := []string{}
	for name, scoped := range pluginCatalog {
		if scoped && p.on(name, id) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// The caller holds pluginMu. Never publish a change before it has been saved.
func (a *App) savePlugins(ctx context.Context, p pluginConfig) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err = a.setSetting(ctx, pluginSetting, string(raw)); err != nil {
		return err
	}
	a.plugins.Store(&p)
	return nil
}

func (a *App) forgetPluginSite(ctx context.Context, id int64) {
	a.pluginMu.Lock()
	defer a.pluginMu.Unlock()
	p := *a.plugins.Load()
	if _, ok := p.Disabled[id]; !ok {
		return
	}
	p.Disabled = maps.Clone(p.Disabled)
	delete(p.Disabled, id)
	_ = a.savePlugins(ctx, p)
}

func (a *App) pluginSettings(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if r.Method == "PUT" {
		var in struct {
			Plugin, Domain, Action string
			Enabled                *bool
		}
		if err := readJSON(w, r, &in); err != nil {
			return err
		}
		scoped, known := pluginCatalog[in.Plugin]
		lifecycle := (in.Action == "install" || in.Action == "uninstall") && in.Enabled == nil && in.Domain == ""
		toggle := in.Action == "" && in.Enabled != nil && (in.Domain == "" || scoped)
		if !known || (!lifecycle && !toggle) {
			return failure(400, "插件设置无效")
		}
		a.pluginMu.Lock()
		defer a.pluginMu.Unlock()
		p := *a.plugins.Load()
		if in.Domain == "" {
			p.Enabled = maps.Clone(p.Enabled)
			_, installed := p.Enabled[in.Plugin]
			if !installed && in.Action != "install" {
				return failure(409, "请先安装插件")
			}
			if installed && in.Action == "install" {
				return failure(409, "插件已安装")
			}
			if in.Action == "uninstall" || (in.Enabled != nil && !*in.Enabled) {
				if (in.Plugin == "import" && a.umamiBusy()) || (in.Plugin == "cloud" && a.backupRunning.Load()) {
					return failure(409, "请等待当前任务完成")
				}
			}
			switch in.Action {
			case "install":
				p.Enabled[in.Plugin] = true
			case "uninstall":
				delete(p.Enabled, in.Plugin)
			default:
				p.Enabled[in.Plugin] = *in.Enabled
			}
		} else {
			if !p.Enabled[in.Plugin] {
				return failure(409, "请先在全部站点开启插件")
			}
			s, err := readSite(ctx, a.db, in.Domain)
			if err != nil {
				return failure(404, "网站不存在")
			}
			p.Disabled = maps.Clone(p.Disabled)
			disabled := map[string]bool{}
			maps.Copy(disabled, p.Disabled[s.ID])
			if *in.Enabled {
				delete(disabled, in.Plugin)
			} else {
				disabled[in.Plugin] = true
			}
			if len(disabled) == 0 {
				delete(p.Disabled, s.ID)
			} else {
				p.Disabled[s.ID] = disabled
			}
		}
		if err := a.savePlugins(ctx, p); err != nil {
			return err
		}
	}
	p := a.plugins.Load()
	sites := map[string][]string{}
	rows, err := a.db.QueryContext(ctx, "SELECT id,domain FROM sites ORDER BY domain")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var domain string
		if err = rows.Scan(&id, &domain); err != nil {
			return err
		}
		sites[domain] = p.forSite(id)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"enabled": p.Enabled, "sites": sites})
}

func pluginOff() error { return failure(404, "插件未开启") }

// Resolve site exceptions for both regular reports and token links. The wrapped
// handlers still perform their own authorization, including for write operations.
func (a *App) withPlugin(name string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := a.plugins.Load()
		if !p.on(name, 0) {
			writeError(w, pluginOff())
			return
		}
		if pluginCatalog[name] && len(p.Disabled) > 0 && (r.PathValue("domain") != "" || r.PathValue("token") != "") {
			a.mu.RLock()
			s, _, err := a.reportViewer(r)
			a.mu.RUnlock()
			if err != nil {
				writeError(w, err)
				return
			}
			if !p.on(name, s.ID) {
				writeError(w, pluginOff())
				return
			}
		}
		next(w, r)
	}
}

// A digest contains all sites. Don't send it to a model if any site opted out.
func (a *App) digestAIEnabled() bool {
	p := a.plugins.Load()
	if !p.on("ai", 0) {
		return false
	}
	for _, d := range p.Disabled {
		if d["ai"] {
			return false
		}
	}
	return true
}

func (a *App) mcpToolEnabled(siteID int64, name string) bool {
	switch name {
	case "plost_get_ai_insights":
		return a.plugin("ai", siteID)
	case "plost_get_ai_bots", "plost_get_geo_audit", "plost_get_geo_fix":
		return a.plugin("bots", siteID)
	case "plost_get_seo_overview":
		return a.plugin("seo", siteID)
	case "plost_get_revenue":
		return a.plugin("revenue", siteID)
	case "plost_get_goals", "plost_get_journeys":
		return a.plugin("product", siteID)
	case "plost_get_anomalies":
		return a.plugin("pulse", siteID)
	case "plost_get_web_vitals":
		return a.plugin("vitals", siteID)
	}
	return true
}
