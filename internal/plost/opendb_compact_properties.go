package plost

import (
	"context"
	"math/bits"
)

// Count scalar labels exactly in the same bounded workspace used earlier
// for visitors. If the index fills, transfer every partial count once to
// the ordinary external sorter and continue there without rereading events.
type coldProperties struct {
	index coldIndex
	pool  []byte
}

func newColdProperties(scratch []byte, maxID int64) *coldProperties {
	slots := 1 << min(23, bits.Len64(uint64(maxID)))
	if len(scratch) <= 4*slots {
		return nil
	}
	c := &coldProperties{pool: scratch[4*slots:][:1]}
	c.index.reset(scratch[:4*slots], 8)
	return c
}

func (c *coldProperties) add(label string, n int64) bool {
	_, data, _ := c.index.lookup(&c.pool, label)
	if data == nil {
		return false
	}
	coldOrder.PutUint64(data, coldOrder.Uint64(data)+uint64(n))
	return true
}

func (c *coldProperties) drain(ctx context.Context, runs *nativeRuns) error {
	var failure error
	err := c.index.each(ctx, c.pool, func(key, data []byte) {
		if failure == nil {
			failure = runs.addCount(string(key), "", int64(coldOrder.Uint64(data)))
		}
	})
	if err != nil {
		return err
	}
	return failure
}

func (c *coldProperties) rank(ctx context.Context, observed *propertyCounts) ([]Row, error) {
	top := make([]Row, 0, 200)
	err := c.index.each(ctx, c.pool, func(key, data []byte) {
		n := int64(coldOrder.Uint64(data))
		if n < 8 && observed != nil {
			observed.tail = max(n, observed.tail)
		} else {
			observed.observe(Row{Name: string(key), Value: n})
		}
		if len(top) == cap(top) {
			last := top[len(top)-1]
			if n < last.Value || n == last.Value && string(key) >= last.Name {
				return
			}
		}
		top = insertNativeRank(top, Row{Name: string(key), Value: n}, 200)
	})
	return top, err
}

// Accept only compact, unescaped ASCII objects of strings and canonical
// nonnegative integers. Validate the entire object before emitting anything.
// Duplicate keys, escapes, Unicode and all other JSON use the normal decoder.
func plainProperties(name, raw string, add func(string) error) (bool, error) {
	if len(raw) < 2 || raw[0] != '{' || raw[len(raw)-1] != '}' {
		return false, nil
	}
	var fields [8][2]string
	count := 0
	pos := 1
	readString := func() (string, bool) {
		if pos >= len(raw) || raw[pos] != '"' {
			return "", false
		}
		pos++
		start := pos
		for ; pos < len(raw); pos++ {
			b := raw[pos]
			if b == '"' {
				pos++
				return raw[start : pos-1], true
			}
			if b < ' ' || b >= 128 || b == '\\' {
				return "", false
			}
		}
		return "", false
	}
	for pos < len(raw)-1 {
		if count == len(fields) {
			return false, nil
		}
		if count > 0 {
			if raw[pos] != ',' {
				return false, nil
			}
			pos++
		}
		key, ok := readString()
		if !ok || pos >= len(raw)-1 || raw[pos] != ':' {
			return false, nil
		}
		for i := 0; i < count; i++ {
			if fields[i][0] == key {
				return false, nil
			}
		}
		pos++
		var value string
		if raw[pos] == '"' {
			value, ok = readString()
			if !ok {
				return false, nil
			}
		} else {
			start := pos
			for raw[pos] >= '0' && raw[pos] <= '9' {
				pos++
			}
			value = raw[start:pos]
			if len(value) == 0 || len(value) > 18 || len(value) > 1 && value[0] == '0' {
				return false, nil
			}
		}
		fields[count] = [2]string{key, value}
		count++
	}
	if pos != len(raw)-1 {
		return false, nil
	}
	for _, pair := range fields[:count] {
		if err := add(name + " · " + pair[0] + " · " + pair[1]); err != nil {
			return true, err
		}
	}
	return true, nil
}
