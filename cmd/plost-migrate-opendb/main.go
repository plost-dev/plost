// Explicit offline migration. No default path points at an existing installation.
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/plost-dev/plost/internal/plost"
	"os"
	"os/signal"
)

func main() {
	source := flag.String("source", "", "SQLite plost.db from a stopped installation (read only)")
	destination := flag.String("data", "", "new empty destination directory")
	library := flag.String("opendb-library", "", "native OpenDB shared library")
	flag.Parse()
	if *source == "" || *destination == "" || *library == "" {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := plost.ConvertSQLiteToOpenDB(ctx, *source, plost.Config{DataDir: *destination, OpenDBLibrary: *library, MigrationProgress: func(table string, rows int64) { fmt.Fprintf(os.Stderr, "staged %s %d rows\n", table, rows) }}); err != nil {
		fmt.Fprintln(os.Stderr, "Migration failed:", err)
		os.Exit(1)
	}
	fmt.Println("Verified OpenDB database created. The SQLite source was preserved.")
}
