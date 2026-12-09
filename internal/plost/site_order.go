package plost

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
)

// The personal instance has one owner. Store the shared card/list order as a preference,
// independent of creation time, domains, statistics, and manually uploaded icons.
func (a *App) applySiteOrder(ctx context.Context, sites []Site) {
	var ids []int64
	if json.Unmarshal([]byte(a.setting(ctx, "site_order", "[]")), &ids) != nil {
		return
	}
	rank := make(map[int64]int, len(ids))
	for i, id := range ids {
		if _, exists := rank[id]; !exists {
			rank[id] = i
		}
	}
	sort.SliceStable(sites, func(i, j int) bool {
		x, okX := rank[sites[i].ID]
		y, okY := rank[sites[j].ID]
		if okX != okY {
			return okX
		}
		return okX && x < y
	})
}

func (a *App) saveSiteOrder(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.IDs) > 10000 {
		return failure(400, "站点顺序无效")
	}
	rows, err := a.db.QueryContext(r.Context(), "SELECT id FROM sites")
	if err != nil {
		return err
	}
	existing := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		existing[id] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	for _, id := range in.IDs {
		if !existing[id] || seen[id] {
			return failure(400, "站点顺序无效")
		}
		seen[id] = true
	}
	data, err := json.Marshal(in.IDs)
	if err != nil {
		return err
	}
	if err := a.setSetting(r.Context(), "site_order", string(data)); err != nil {
		return err
	}
	return jsonResponse(w, map[string]bool{"saved": true})
}

func (a *App) removeSiteOrder(ctx context.Context, siteID int64) {
	var ids []int64
	if json.Unmarshal([]byte(a.setting(ctx, "site_order", "[]")), &ids) != nil || len(ids) == 0 {
		return
	}
	next := make([]int64, 0, len(ids))
	changed := false
	for _, id := range ids {
		if id == siteID {
			changed = true
			continue
		}
		next = append(next, id)
	}
	if !changed {
		return
	}
	data, err := json.Marshal(next)
	if err != nil {
		return
	}
	_ = a.setSetting(ctx, "site_order", string(data))
}
