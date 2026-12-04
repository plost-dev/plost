package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	lab "github.com/plost-dev/plost/tools/opendblab"
	"os"
)

func main() {
	path := flag.String("file", "", "existing OpenDB lab file")
	flag.Parse()
	if *path == "" {
		fmt.Fprintln(os.Stderr, "-file is required")
		os.Exit(2)
	}
	s, e := lab.Open(*path)
	if e != nil {
		panic(e)
	}
	defer s.Close()
	now := lab.FixtureEnd
	result, e := s.Query(context.Background(), lab.Filter{Site: 1, From: now.AddDate(-1, 0, 0).Unix(), To: now.Unix()})
	if e != nil {
		panic(e)
	}
	json.NewEncoder(os.Stdout).Encode(result)
}
