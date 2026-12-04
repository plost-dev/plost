package main

import (
	"database/sql"
	"math/rand"
	"testing"
)

func TestFixtureHasComparableWindowsAndVisitShapes(t *testing.T) {
	r := rand.New(rand.NewSource(20261110))
	visits := map[string]int{}
	recent := 0
	for i := 0; i < 100000; i++ {
		e := event(i, 3000000, r)
		at := e[1].(int64)
		if at < end-30*86400 || at >= end {
			t.Fatalf("event outside reference window: %d", at)
		}
		if at >= end-86400 {
			recent++
		}
		if e[2] == "pageview" {
			visits[e[8].(string)]++
		}
	}
	if recent < 2500 || recent > 4000 {
		t.Fatalf("prefix does not cover a representative 24h: %d", recent)
	}
	singles, multis := 0, 0
	for _, n := range visits {
		if n == 1 {
			singles++
		} else {
			multis++
		}
	}
	if singles == 0 || multis == 0 {
		t.Fatal("fixture must contain bounced and non-bounced visits")
	}
}

func TestProbeRejectsUnmarkedAndApplicationDatabases(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE TABLE events_v2(id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	b := Bench{engine: "sqlite", db: db, writer: db}
	if b.requireFixture() == nil {
		t.Fatal("probe accepted an unmarked database")
	}
	if _, err = db.Exec("PRAGMA application_id=1347174990"); err != nil {
		t.Fatal(err)
	}
	if err = b.requireFixture(); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE users(id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if b.requireFixture() == nil {
		t.Fatal("probe accepted application tables")
	}
}

func TestStudyMedianUsesBothCentralSamplesWithoutReorderingInput(t *testing.T) {
	values := []float64{8, 1, 5, 2}
	if got := studyMedian(values); got != 3.5 {
		t.Fatalf("even median %v", got)
	}
	if values[0] != 8 || values[1] != 1 {
		t.Fatal("median reordered recorded samples")
	}
	if got := studyMedian([]float64{9, 2, 4}); got != 4 {
		t.Fatalf("odd median %v", got)
	}
}
