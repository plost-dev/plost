package opendblab

import (
	"crypto/sha256"
	"fmt"
	"time"
)

var FixtureEnd = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

// Generate uses a deterministic slim numeric schema shared by every engine.
// Numeric visitor/session values are opaque identities, not a dense-array hint.
// It preserves the annual specimen's cardinalities, but is a NEW input format.
func Generate(n int, consume func([]Event) error) (string, error) {
	if n < 2200 || n%2200 != 0 {
		return "", fmt.Errorf("rows must be a positive multiple of 2200")
	}
	h := sha256.New()
	var buf [rowBytes]byte
	batch := make([]Event, 0, MaxBatch)
	pages := []int{3, 2, 2, 2, 1, 1}
	id := uint64(0)
	people := n * 808 / 2200
	for v := 0; v < n/11*6; v++ {
		person := v % people
		month := time.Date(2026, time.Month(5+person%6), 1, 0, 0, 0, 0, time.UTC)
		span := month.AddDate(0, 1, 0).Unix() - month.Unix() - 1800
		at := month.Unix() + int64((uint64(v)*104729+20261111)%uint64(span))
		for p := 0; p < pages[v%6]; p++ {
			id++
			e := Event{id, 1, at + int64(p*12), uint64(person)*104729 + 17, uint64(v)*130363 + 31, uint16(person % 200), uint32((person*31 + p*97) % 3000)}
			EncodeRow(buf[:], e)
			h.Write(buf[:])
			batch = append(batch, e)
			if len(batch) == cap(batch) {
				if err := consume(batch); err != nil {
					return "", err
				}
				batch = make([]Event, 0, MaxBatch)
			}
		}
	}
	if len(batch) > 0 {
		if err := consume(batch); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
