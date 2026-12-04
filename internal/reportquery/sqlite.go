// Package reportquery holds pure SQL builders shared by reports and their benchmark.
package reportquery

import "strings"

// SQLiteOverview reads the filtered pageviews once. Visit grouping supplies visit
// count and pageview totals without a second DISTINCT(session_id) temporary tree.
// Visitors stay independently distinct, even if imported events carry different
// visitor identifiers within the same visit.
func SQLiteOverview(where, visitor, visit string) string {
	return "WITH ev AS MATERIALIZED (SELECT " + visitor + " AS visitor," + visit + " AS visit,timestamp FROM events_v2 WHERE " + where + " AND name='pageview'), " +
		"visits AS (SELECT count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM ev GROUP BY visit) " +
		"SELECT u.visitors,v.visits,v.pageviews,v.bounce,v.duration FROM " +
		"(SELECT count(DISTINCT visitor) AS visitors FROM ev) AS u CROSS JOIN " +
		"(SELECT count(*) AS visits,COALESCE(sum(pv),0) AS pageviews," +
		"COALESCE(100.0*sum(CASE WHEN pv=1 THEN 1 ELSE 0 END)/count(*),0) AS bounce," +
		"COALESCE(avg(dur),0) AS duration FROM visits) AS v"
}

// MaterializeEvents stops SQLite from expanding the same filtered event range
// into each trend branch. Keep the narrow projection and calendar CASE unchanged.
func MaterializeEvents(query string) string {
	return strings.Replace(query, "WITH ev AS (", "WITH ev AS MATERIALIZED (", 1)
}
