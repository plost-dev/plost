package opendblab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestStorageQueriesRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.odb")
	s, e := Create(path)
	if e != nil {
		t.Fatal(e)
	}
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC).Unix()
	// One session crosses a month; visitors can change within a session and country.
	events := []Event{{1, 1, day - 10, 100, 9, 1, 1}, {2, 1, day + 10, 200, 9, 2, 1}, {3, 1, day + 30, 100, 10, 2, 2}, {4, 2, day, 999, 9, 1, 1}}
	if e = s.Append(events[:2]); e != nil {
		t.Fatal(e)
	}
	if e = s.Append(events[2:]); e != nil {
		t.Fatal(e)
	}
	f := Filter{Site: 1, From: day - 100, To: day + 100}
	want, e := s.Query(context.Background(), f)
	if e != nil {
		t.Fatal(e)
	}
	if want.Summary != (Summary{2, 2, 3, 1, 20}) || len(want.Months) != 2 || want.Months[0].Summary.Visits != 1 || want.Countries[1].Visitors != 2 {
		t.Fatalf("incorrect exact result: %+v", want)
	}
	if e = s.Append([]Event{{4, 1, day, 1, 1, 1, 1}}); e == nil {
		t.Fatal("duplicate ID accepted")
	}
	s.Close()
	s, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	got, e := s.Query(context.Background(), f)
	if e != nil || !reflect.DeepEqual(want, got) {
		t.Fatalf("reopen mismatch: %+v %v", got, e)
	}
	s.Close()
	original, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	torn := filepath.Join(t.TempDir(), "tail.odb")
	if e = os.WriteFile(torn, append(original, 1, 2, 3), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = Open(torn); !errors.Is(e, ErrTornTail) {
		t.Fatalf("truncated tail not rejected: %v", e)
	}
	repaired, e := Recover(torn)
	if e != nil || repaired.Rows() != 4 {
		t.Fatalf("tail recovery: %v", e)
	}
	repaired.Close()
	corrupt := append([]byte(nil), original...)
	corrupt[30] ^= 1
	bad := filepath.Join(t.TempDir(), "bad.odb")
	os.WriteFile(bad, corrupt, 0600)
	if _, e = Recover(bad); e == nil {
		t.Fatal("checksum failure silently discarded")
	}
}
func TestFixtureAndReadWriteConcurrency(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.odb")
	s, e := Create(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	hash, e := Generate(2200, s.Append)
	if e != nil {
		t.Fatal(e)
	}
	actual, e := s.InputHash()
	if e != nil || actual != hash {
		t.Fatal("round-trip input hash mismatch")
	}
	f := Filter{Site: 1, From: FixtureEnd.AddDate(-1, 0, 0).Unix(), To: FixtureEnd.Unix()}
	r, e := s.Query(context.Background(), f)
	if e != nil {
		t.Fatal(e)
	}
	if r.Summary.Visitors != 808 || r.Summary.Visits != 1200 || r.Summary.Pageviews != 2200 || len(r.Countries) != 200 {
		t.Fatalf("fixture mismatch: %+v", r.Summary)
	}
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Query(context.Background(), f); err != nil {
				t.Error(err)
			}
		}()
	}
	if e = s.Append([]Event{{2201, 2, FixtureEnd.Unix() - 1, 999, 999, 3, 0}}); e != nil {
		t.Fatal(e)
	}
	wg.Wait()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = s.Query(canceled, f); e == nil {
		t.Fatal("cancellation ignored")
	}
	country := uint16(65535)
	r, e = s.Query(context.Background(), Filter{Site: 1, From: f.From, To: f.To, Country: &country})
	if e != nil || r.Summary != (Summary{}) || len(r.Months) != 0 {
		t.Fatal("empty filter failed")
	}
}
