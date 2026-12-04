package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClickhousePreparedRowsPreserveColumnMapping(t *testing.T) {
	for _, mode := range []string{"append", "shuffled"} {
		rows := chProbeRows(100000, 100, 0, mode)
		width := len(strings.Split(chAllCols, ","))
		for i, row := range rows {
			if len(row) != width || row[0] != 100001+i {
				t.Fatalf("incorrect id or column mapping: %d", i)
			}
			if mode == "append" && row[2].(int64) != end+int64(i) {
				t.Fatal("append fixture is not time ordered")
			}
		}
		var decoded []any
		if err := json.Unmarshal([]byte(strings.SplitN(string(chEncoded(rows)), "\n", 2)[0]), &decoded); err != nil {
			t.Fatal(err)
		}
		if len(decoded) != width {
			t.Fatal("serialized column count differs")
		}
	}
}

func TestClickhouseReportBindingAndExactDistinct(t *testing.T) {
	for _, r := range studyReports(false) {
		q := chReport(r, "new_synthetic_table")
		if len(q.sql) != 1 || strings.Contains(q.sql[0], "?") {
			t.Fatal("report is not fully bound", r.name)
		}
		if strings.Contains(q.sql[0], "uniq(") || strings.Contains(q.sql[0], "any(") {
			t.Fatal("approximate/per-session visitor shortcut", r.name)
		}
		if strings.HasPrefix(r.name, "summary_") && !strings.Contains(q.sql[0], "uniqExact") {
			t.Fatal("summary is not exactly distinct")
		}
	}
}
