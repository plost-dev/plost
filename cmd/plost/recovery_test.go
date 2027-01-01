package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestReadRecoveryPasswordNonTTY(t *testing.T) {
	pw, err := readRecoveryPassword(strings.NewReader("my-secret-password\n"), &bytes.Buffer{}, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if pw != "my-secret-password" {
		t.Fatalf("got %q want %q", pw, "my-secret-password")
	}
	if _, err := readRecoveryPassword(strings.NewReader(""), &bytes.Buffer{}, false, 0); err == nil {
		t.Fatal("expected error on empty stdin")
	}
}
