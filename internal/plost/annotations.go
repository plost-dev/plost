package plost

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const maxSiteAnnotations = 100

type siteAnnotation struct {
	ID   string `json:"id"`
	Date string `json:"date"`
	Note string `json:"note"`
}

func siteAnnotationsKey(siteID int64) string {
	return "site_annotations:" + strconvID(siteID)
}

func (a *App) loadSiteAnnotations(ctx context.Context, siteID int64) []siteAnnotation {
	raw := a.setting(ctx, siteAnnotationsKey(siteID), "")
	if raw == "" {
		return []siteAnnotation{}
	}
	var list []siteAnnotation
	if json.Unmarshal([]byte(raw), &list) != nil || list == nil {
		return []siteAnnotation{}
	}
	return list
}

func (a *App) saveSiteAnnotations(ctx context.Context, siteID int64, list []siteAnnotation) error {
	if len(list) == 0 {
		a.deleteSiteAnnotations(ctx, siteID)
		return nil
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Date != list[j].Date {
			return list[i].Date < list[j].Date
		}
		return list[i].ID < list[j].ID
	})
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return a.setSetting(ctx, siteAnnotationsKey(siteID), string(b))
}

func (a *App) deleteSiteAnnotations(ctx context.Context, siteID int64) {
	_, _ = a.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", siteAnnotationsKey(siteID))
}

func (a *App) siteAnnotationsGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"annotations": a.loadSiteAnnotations(r.Context(), s.ID)})
}

func (a *App) siteAnnotationsCreate(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("annotations", a.clientIP(r), 30, time.Minute) {
		return failure(429, "操作过于频繁")
	}
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	var in struct {
		Date string `json:"date"`
		Note string `json:"note"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	date := strings.TrimSpace(in.Date)
	if len(date) != 10 {
		return failure(400, "日期格式必须为 YYYY-MM-DD")
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return failure(400, "日期格式必须为 YYYY-MM-DD")
	}
	note := strings.TrimSpace(in.Note)
	if note == "" || strings.ContainsRune(note, 0) {
		return failure(400, "请输入备注内容")
	}
	if utf8.RuneCountInString(note) > 140 {
		return failure(400, "备注最多 140 个字")
	}

	a.annotationsMu.Lock()
	defer a.annotationsMu.Unlock()
	list := a.loadSiteAnnotations(r.Context(), s.ID)
	if len(list) >= maxSiteAnnotations {
		return failure(400, "每个站点最多保留 100 条趋势备注")
	}
	item := siteAnnotation{
		ID:   randomHex(8),
		Date: date,
		Note: note,
	}
	list = append(list, item)
	if err := a.saveSiteAnnotations(r.Context(), s.ID, list); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{
		"annotation":  item,
		"annotations": list,
	})
}

func (a *App) siteAnnotationsDelete(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return failure(400, "备注编号无效")
	}
	a.annotationsMu.Lock()
	defer a.annotationsMu.Unlock()
	list := a.loadSiteAnnotations(r.Context(), s.ID)
	next := make([]siteAnnotation, 0, len(list))
	found := false
	for _, item := range list {
		if item.ID == id {
			found = true
			continue
		}
		next = append(next, item)
	}
	if !found {
		return failure(404, "备注不存在")
	}
	if err := a.saveSiteAnnotations(r.Context(), s.ID, next); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"annotations": next})
}
