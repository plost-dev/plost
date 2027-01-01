package opendb

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestScanProjection(t *testing.T) {
	db := sqlDB(t)
	if _, err := db.Exec("CREATE TABLE projection(id INTEGER PRIMARY KEY, label TEXT)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	want := map[int64]string{}
	for i := int64(1); i <= 330; i++ {
		label := fmt.Sprintf("北京-%d", i/3)
		if i%11 == 0 {
			label = ""
		}
		want[i] = label
		if _, err := tx.Exec("INSERT INTO projection VALUES(?,?)", i, label); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var id int64
	var label string
	query := "SELECT id,label FROM projection"
	dest := []any{&id, &label}
	got := map[int64]string{}
	err = ScanProjection(t.Context(), db, query, nil, dest, func() error {
		if _, dup := got[id]; dup {
			return errors.New("row replayed")
		}
		got[id] = label
		return nil
	})
	if err != nil || len(got) != len(want) {
		t.Fatal(err, len(got))
	}
	for k, v := range want {
		if s, ok := got[k]; !ok || s != v {
			t.Fatal(k, s, v)
		}
	}
	stop := errors.New("stop")
	n := 0
	err = ScanProjection(t.Context(), db, query, nil, dest, func() error {
		n++
		if n == 139 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || n != 139 {
		t.Fatal(err, n)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = ScanProjection(ctx, db, query, nil, dest, func() error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
}

func TestScanProjectionReadyLargeBatch(t *testing.T) {
	db := sqlDB(t)
	if _, err := db.Exec("CREATE TABLE proj_big(id INTEGER PRIMARY KEY, label TEXT)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	const total = 1500
	for i := int64(1); i <= total; i++ {
		if _, err := tx.Exec("INSERT INTO proj_big VALUES(?,?)", i, fmt.Sprintf("v-%d", i%17)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var id int64
	var label string
	readyCalls := 0
	seen := 0
	err = ScanProjectionReady(t.Context(), db, "SELECT id,label FROM proj_big", nil, []any{&id, &label}, func() {
		readyCalls++
	}, func() error {
		seen++
		return nil
	})
	if err != nil || readyCalls != 1 || seen != total {
		t.Fatalf("err=%v ready=%d seen=%d", err, readyCalls, seen)
	}
	readyCalls = 0
	err = ScanProjectionReady(t.Context(), db, "SELECT missing FROM proj_big", nil, []any{&id}, func() {
		readyCalls++
	}, func() error { return nil })
	if err == nil || readyCalls != 1 {
		t.Fatalf("expected error and single onReady, err=%v ready=%d", err, readyCalls)
	}
}
