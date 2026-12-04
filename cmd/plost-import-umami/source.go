package main

import (
	"context"

	"github.com/plost-dev/plost/internal/plost"
)

// The Umami reader lives in the main module, which the web import shares.
type umamiDB = plost.UmamiPostgres

func openUmami(ctx context.Context, dsn string) (*umamiDB, error) { return plost.OpenUmamiPostgres(ctx, dsn) }
