package opendb

import (
	"context"
	"reflect"
	"testing"
)

func TestStreamBatchValuesMatchOwnedRowsAndLegacy(t *testing.T) {
	d, _, _ := newDB(t)
	if d.api.resultValues == nil {
		t.Skip("batch accessor requires current native library")
	}
	exec(t, d, "CREATE TABLE batch_values(id BIGINT PRIMARY KEY, label TEXT, flag BOOLEAN, score DOUBLE, payload BLOB, missing TEXT)")
	exec(t, d, "BEGIN")
	for i := 0; i < 301; i++ {
		exec(t, d, "INSERT INTO batch_values VALUES(?,?,?,?,?,?)", int64(i), "中文\x00text", i%2 == 0, float64(i)+0.125, []byte{0, 255}, nil)
	}
	exec(t, d, "COMMIT")
	want := exec(t, d, "SELECT * FROM batch_values ORDER BY id").Rows
	read := func() [][]any {
		t.Helper()
		var got [][]any
		err := d.Stream(context.Background(), "SELECT * FROM batch_values ORDER BY id", nil, func(r Result) bool { got = append(got, r.Rows...); return true })
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := read()
	// Change only this handle's API copy: other test handles keep the batch path.
	original := d.api
	legacy := *original
	legacy.resultValues = nil
	d.api = &legacy
	old := read()
	d.api = original
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(old, want) {
		t.Fatal("batch/legacy values differ or retain native memory")
	}
}
