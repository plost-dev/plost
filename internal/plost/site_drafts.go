package plost

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"
)

type siteDraft struct {
	Input     siteInput
	Expires   time.Time
	Seen      bool
	// Check is the wizard's choice for the availability check; a new site has it on unless turned off there.
	Check bool
	Committed string
}

// Drafts are deliberately memory-only. Leaving the wizard cannot leave a site, checks, or statistics behind.
func (a *App) prepareSiteDraft(w http.ResponseWriter, r *http.Request) error {
	var input struct {
		siteInput
		Replace string `json:"replace,omitempty"`
		Check   *bool  `json:"check,omitempty"`
	}
	if err := readJSON(w, r, &input); err != nil {
		return err
	}
	in, err := validateSite(input.siteInput)
	if err != nil {
		return err
	}
	if _, err = readSite(r.Context(), a.db, in.Domain); err == nil {
		return failure(409, "这个网站已经添加")
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	a.draftsMu.Lock()
	defer a.draftsMu.Unlock()
	now := time.Now()
	if a.siteDrafts == nil {
		a.siteDrafts = map[string]*siteDraft{}
	}
	for token, draft := range a.siteDrafts {
		if now.After(draft.Expires) {
			delete(a.siteDrafts, token)
		}
	}
	seen := false
	if old := a.siteDrafts[input.Replace]; old != nil && old.Committed == "" {
		seen = old.Input.Domain == in.Domain && old.Seen
		delete(a.siteDrafts, input.Replace)
	}
	if len(a.siteDrafts) >= 128 {
		return failure(429, "请关闭其他添加流程后重试")
	}
	token := randomHex(24)
	a.siteDrafts[token] = &siteDraft{Input: in, Expires: now.Add(30 * time.Minute), Seen: seen, Check: input.Check == nil || *input.Check}
	return jsonResponse(w, map[string]any{"draft": token, "domain": in.Domain, "name": in.Name, "timezone": in.Timezone})
}

func (a *App) readSiteDraft(w http.ResponseWriter, r *http.Request) error {
	a.draftsMu.Lock()
	defer a.draftsMu.Unlock()
	draft := a.siteDrafts[r.PathValue("draft")]
	if draft == nil || time.Now().After(draft.Expires) {
		return failure(410, "添加流程已过期，请返回第一步重试")
	}
	return jsonResponse(w, map[string]bool{"ready": draft.Seen})
}

func (a *App) cancelSiteDraft(w http.ResponseWriter, r *http.Request) error {
	a.draftsMu.Lock()
	delete(a.siteDrafts, r.PathValue("draft"))
	a.draftsMu.Unlock()
	return jsonResponse(w, map[string]bool{"ok": true})
}

func (a *App) noteSiteDraftVisit(domain string) {
	a.draftsMu.Lock()
	defer a.draftsMu.Unlock()
	now := time.Now()
	for token, draft := range a.siteDrafts {
		if now.After(draft.Expires) {
			delete(a.siteDrafts, token)
			continue
		}
		if draft.Input.Domain == domain && draft.Committed == "" {
			draft.Seen = true
		}
	}
}

func (a *App) commitSiteDraft(w http.ResponseWriter, r *http.Request) error {
	a.draftsMu.Lock()
	defer a.draftsMu.Unlock()
	draft := a.siteDrafts[r.PathValue("draft")]
	if draft == nil || time.Now().After(draft.Expires) {
		return failure(410, "添加流程已过期，请返回第一步重试")
	}
	if draft.Committed != "" {
		return jsonResponse(w, map[string]string{"domain": draft.Committed})
	}
	site, err := a.insertSite(r.Context(), draft.Input)
	if err != nil {
		return err
	}
	if !draft.Check {
		if err := a.saveSiteCheck(r.Context(), site, false, "/"); err != nil {
			return err
		}
	}
	draft.Committed = site.Domain
	return jsonResponse(w, map[string]string{"domain": site.Domain})
}

func (a *App) insertSite(ctx context.Context, in siteInput) (Site, error) {
	s := Site{Domain: in.Domain, Name: in.Name, Timezone: in.Timezone, Public: in.Public, CreatedAt: unixNow()}
	err := a.db.QueryRowContext(ctx, "INSERT INTO sites(domain,name,timezone,public,created_at) VALUES(?,?,?,?,?) RETURNING id", in.Domain, in.Name, in.Timezone, in.Public, s.CreatedAt).Scan(&s.ID)
	if err != nil {
		if _, e := readSite(ctx, a.db, in.Domain); e == nil {
			return Site{}, failure(409, "这个网站已经添加")
		}
		return Site{}, err
	}
	_ = a.saveSiteCheck(ctx, s, true, "/")
	a.invalidateSiteCache()
	return s, nil
}
