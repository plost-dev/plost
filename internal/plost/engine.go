package plost

import "context"

func (a *App) isOpenDB() bool { return a.cfg.DatabaseEngine == "opendb" }

func (a *App) isPostgres() bool { return a.cfg.DatabaseEngine == "postgres" }

func (a *App) isSQLite() bool { return !a.isOpenDB() && !a.isPostgres() }

func (a *App) deleteBatchSize() int {
	if a.isOpenDB() {
		return 64
	}
	return 500
}

func (a *App) channelSQLExpr() string {
	if a.isPostgres() {
		return postgresChannelSQL
	}
	return channelSQL
}

// frozenRange pins maxEventID for report and calendar-index queries across all engines.
func (a *App) frozenRange(ctx context.Context, r Range) (Range, error) {
	if a.isOpenDB() {
		return a.nativeFrozenRange(ctx, r)
	}
	if r.maxEventID == nil {
		var maxID int64
		if err := a.rdb.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM events_v2").Scan(&maxID); err != nil {
			return r, err
		}
		r.maxEventID = &maxID
	}
	return r, nil
}
