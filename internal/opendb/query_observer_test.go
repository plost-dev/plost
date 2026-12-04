package opendb

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSQLObservationContainsNoSQLOrParameters(t *testing.T) {
	db := sqlDB(t)
	events := make(chan QueryObservation, 1)
	ctx := ObserveSQLQueries(t.Context(), func(e QueryObservation) { events <- e })
	const statement = "SELECT ? AS private_label"
	const secret = "synthetic-private-marker"
	var result string
	if err := db.QueryRowContext(ctx, statement, secret).Scan(&result); err != nil || result != secret {
		t.Fatal("query failed", err)
	}
	select {
	case event := <-events:
		h := sha256.Sum256([]byte(statement))
		if event.SHA256 != fmt.Sprintf("%x", h) || event.Elapsed < 0 {
			t.Fatal("invalid query observation")
		}
		b, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) || strings.Contains(string(b), "private_label") || strings.Contains(string(b), "SELECT") {
			t.Fatal("diagnostic exposed statement or parameters")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing query observation")
	}
}
