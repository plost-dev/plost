package plost

import eventingest "github.com/plost-dev/plost/internal/ingest"

const campaignPrefix = eventingest.CampaignPrefix

var (
	channelSQL         = eventingest.ChannelSQL
	postgresChannelSQL = eventingest.PostgresChannelSQL
)

func sourceName(site, utmSource string) string { return eventingest.SourceName(site, utmSource) }
