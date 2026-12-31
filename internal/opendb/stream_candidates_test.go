package opendb

import "testing"

func TestTextCandidatesKeepAllPossibleMatches(t *testing.T) {
	db := sqlDB(t)
	if _, err := db.Exec("CREATE TABLE sample(id INTEGER PRIMARY KEY,a TEXT,b TEXT); INSERT INTO sample VALUES(1,'','one'),(2,'二','three'),(3,'abc','four')"); err != nil {
		t.Fatal(err)
	}
	q := "SELECT id,a,b FROM sample"
	keys := map[string]bool{"": true, "二": true}
	rows, err := QueryTextCandidates(t.Context(), db, q, nil, TextCandidate{1, keys}, TextCandidate{2, map[string]bool{"four": true}})
	if err != nil {
		t.Fatal(err)
	}
	clear(keys)
	defer rows.Close()
	seen := map[int]bool{}
	for rows.Next() {
		var id int
		var a, b string
		if err := rows.Scan(&id, &a, &b); err != nil {
			t.Fatal(err)
		}
		seen[id] = true
	}
	if err := rows.Err(); err != nil || len(seen) != 3 {
		t.Fatal(seen, err)
	}
	if !candidateRow([]nativeValue{{Tag: 0}}, []TextCandidate{{0, nil}}) || candidateRow([]nativeValue{{Tag: 4}}, []TextCandidate{{0, nil}}) {
		t.Fatal("invalid fallback")
	}
}
