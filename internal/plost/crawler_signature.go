package plost

import (
	"encoding/json"
	"net/http"
	"net/url"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

func matchesCleanIPCrawler(domain, ua, hints, language, screen string) bool {
	return eventingest.MatchesCleanIPCrawler(domain, ua, hints, language, screen)
}

func matchesCleanIPTraversal(r *http.Request, domain, language, screen string, page *url.URL, data map[string]json.RawMessage) bool {
	return eventingest.MatchesCleanIPTraversal(r, domain, language, screen, page, data)
}
