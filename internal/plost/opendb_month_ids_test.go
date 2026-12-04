package plost

import (
	"fmt"
	"testing"
)

func TestMonthIDsExactThroughGrowth(t *testing.T) {
	var dict monthIDs
	var bytes int64
	keys := []string{"", "\x00", "e\u0301", "é", "ab", "ab\x00", "\xff", "0", "00"}
	for i := 0; i < 20000; i++ {
		keys = append(keys, fmt.Sprintf("shared-prefix-%08x", i))
	}
	for i, key := range keys {
		if id := dict.intern(key, &bytes); int(id) != i {
			t.Fatalf("first insertion at %d returned %d", i, id)
		}
	}
	used := bytes
	for i := len(keys) - 1; i >= 0; i-- {
		if id := dict.intern(keys[i], &bytes); int(id) != i {
			t.Fatalf("lookup at %d returned %d", i, id)
		}
	}
	if dict.count() != len(keys) || bytes != used || bytes != int64(cap(dict.keys)+4*cap(dict.ends)+4*cap(dict.slots)) {
		t.Fatal("dictionary cardinality or allocated capacity accounting changed")
	}
}
