package plost

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// On a report page the first navigation can also carry the responses that
// its loaders would otherwise request after downloading and running the JS.
// The HTML is private to this request, including the current session check.
func (a *App) initialReportPage(r *http.Request, document []byte, users int, user *User) ([]byte, bool) {
	kind, identifier, ok := strings.Cut(strings.Trim(r.URL.Path, "/"), "/")
	if !ok || identifier == "" || strings.Contains(identifier, "/") || (kind != "sites" && kind != "share") || (kind == "sites" && identifier == "new") {
		return nil, false
	}
	initial := map[string]any{
		"/api/auth":        a.authInfo(r, users, user),
		"/api/preferences": a.uiPreferences(r.Context()),
	}
	if r.URL.RawQuery == "" {
		var site Site
		var err error
		readOnly := kind == "share" || user == nil
		if kind == "share" {
			site, err = a.sharedSite(r, identifier)
		} else {
			site, err = readSite(r.Context(), a.db, identifier)
		}
		if err == nil && (kind == "share" || user != nil || site.Public) {
			q := url.Values{"period": {"24h"}, "interval": {"hour"}}
			if summary, hit := a.warmSummary(site, q, readOnly); hit {
				key := "/api/" + kind + "/" + url.PathEscape(identifier) + "/summary?period=24h&interval=hour"
				initial[key] = summary
			}
		}
	}
	// json.Marshal escapes HTML-sensitive characters, including '<' inside
	// user-controlled strings. This script element contains data, never code.
	payload, err := json.Marshal(initial)
	if err != nil {
		return nil, false
	}
	var block bytes.Buffer
	block.WriteString(`<script id="plost-initial" type="application/json">`)
	block.Write(payload)
	block.WriteString(`</script></head>`)
	return bytes.Replace(document, []byte("</head>"), block.Bytes(), 1), true
}
