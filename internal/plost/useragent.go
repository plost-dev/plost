package plost

import eventingest "github.com/plost-dev/plost/internal/ingest"

func parseUA(ua string) (browser, osName, device string) { return eventingest.ParseUA(ua) }
