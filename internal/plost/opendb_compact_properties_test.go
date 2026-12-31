package plost

import (
	"errors"
	"maps"
	"reflect"
	"strconv"
	"testing"
)

func TestCompactProperties(t *testing.T) {
	for _, raw := range []string{`{}`, `{"":0,"x":"text","path":"/a","n":999999999999999999}`, `{"x":"x","x":0}`, `{"x":01}`, `{"x":0,}`, `{"test":"a\nb"}`, `{"n":0.0}`, `{"n":-1}`, `{"a":1,"b":false}`, `{"é":"中文"}`, `["x","x"]`, `{"a":"b"}{}`, `{"x":}`, `{"a":1,"b":2,"c":3,"d":4,"e":5,"f":6,"g":7,"h":8,"i":9}`} {
		comparePropertyDecoders(t, raw)
	}
	app := newNativeTestApp(t)
	ctx := t.Context()
	observed := &propertyCounts{counts: map[string]int64{}, left: 1 << 20}
	c := newColdProperties(make([]byte, 256<<10), 2000)
	counts := map[string]int64{}
	for i := 0; i < 1000; i++ {
		key := strconv.Itoa(i)
		if !c.add(key, 1) || !c.add(key, int64(i%12+1)) {
			t.Fatal(i)
		}
		counts[key] = int64(i%12 + 2)
	}
	rows, err := c.rank(ctx, observed)
	if err != nil || !reflect.DeepEqual(rows, nativeRankedRows(counts, 200)) || observed.tail != 7 {
		t.Fatal("compact property rank", err)
	}
	runs := app.app.newNativeRuns(ctx)
	defer runs.close()
	if err := c.drain(ctx, runs); err != nil {
		t.Fatal(err)
	}
	if err := runs.addCount("1", "", 100); err != nil {
		t.Fatal(err)
	}
	counts["1"] += 100
	rebuilt, err := runs.rank(false, 200)
	if err != nil || !reflect.DeepEqual(rebuilt, nativeRankedRows(counts, 200)) {
		t.Fatal("transfer to merge", err)
	}
	stop := errors.New("stop")
	if ok, err := plainProperties("click", `{"x":"sample"}`, func(string) error { return stop }); !ok || err != stop {
		t.Fatal(ok, err)
	}
}

func comparePropertyDecoders(t *testing.T, raw string) {
	t.Helper()
	got, want := map[string]int{}, map[string]int{}
	ok, err := plainProperties("click", raw, func(key string) error { got[key]++; return nil })
	if !ok {
		if len(got) > 0 || err != nil {
			t.Fatal("partial output before fallback")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	err = eachProperty("click", raw, func(key string) error { want[key]++; return nil })
	if err != nil || !maps.Equal(got, want) {
		t.Fatal("different property counts", err)
	}
}

func FuzzPlainProperties(f *testing.F) {
	for _, s := range []string{`{"x":42,"b":"sample"}`, `{"x":-0}`, `{"x":"中文"}`, `{"a":1,"a":2}`, `{}`, `{"":""}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) { comparePropertyDecoders(t, raw) })
}
