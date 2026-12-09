package plost

import eventingest "github.com/plost-dev/plost/internal/ingest"

func parseOS(ua string) string { return eventingest.ParseOS(ua) }

func parseUA(ua string) (browser, osName, device string) { return eventingest.ParseUA(ua) }
