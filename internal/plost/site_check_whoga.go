package plost

import (
	"context"

	"github.com/plost-dev/plost/internal/sitecheck"
)

func whoisDate(value string) string { return sitecheck.WhoisDate(value) }

func (l *domainLookup) whoga(ctx context.Context, domain string) DomainExpiry {
	return l.initCore().Whoga(ctx, domain)
}
