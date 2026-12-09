package plost

import (
	"context"

	"github.com/plost-dev/plost/internal/sitecheck"
)

const whoisLimit = sitecheck.WhoisLimit

type whoisResult = sitecheck.WhoisResult

func whoisFailure(message string, retryable bool) whoisResult {
	return sitecheck.WhoisFailure(message, retryable)
}

func cnDomain(value string) string { return sitecheck.CnDomain(value) }

func cnExpirationDate(value string) string { return sitecheck.CnExpirationDate(value) }

func parseCnWhois(domain, response string) whoisResult {
	return sitecheck.ParseCnWhois(domain, response)
}

func inspectCnWhois(ctx context.Context, dial dialFunc, domain string) whoisResult {
	return sitecheck.InspectCnWhois(ctx, dial, domain)
}
