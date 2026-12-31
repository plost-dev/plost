package plost

import (
	"database/sql"
	"errors"
	"github.com/plost-dev/plost/internal/opendb"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// OpenDBSource is where the native library's source is published.
const OpenDBSource = "https://github.com/gentpan/OpenDB"

// installedEngine names the engine a data directory already belongs to, or "" for a new installation.
// An existing installation keeps its engine: nothing is switched or migrated on its own.
func installedEngine(dir string) string {
	for _, known := range [][2]string{{"plost.odb", "opendb"}, {".plost-opendb", "opendb"}, {".plost-postgres", "postgres"}, {"plost.db", "sqlite"}} {
		if _, err := os.Stat(filepath.Join(dir, known[0])); err == nil {
			return known[1]
		}
	}
	return ""
}

// OpenDBLibraryName is the native library's file name on this system.
func OpenDBLibraryName() string {
	if runtime.GOOS == "darwin" {
		return "libopendb_ffi.dylib"
	}
	return "libopendb_ffi.so"
}

// FindOpenDBLibrary looks for the native library beside the program and in the working directory.
func FindOpenDBLibrary() string {
	dirs := []string{"."}
	if exe, err := os.Executable(); err == nil {
		dirs = append([]string{filepath.Dir(exe)}, dirs...)
	}
	for _, dir := range dirs {
		path, err := filepath.Abs(filepath.Join(dir, OpenDBLibraryName()))
		if err != nil {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func databaseEngine(engine, dsn string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "", "sqlite":
		if dsn != "" {
			return "", errors.New("a PostgreSQL URL requires PLOST_DATABASE_DRIVER=postgres")
		}
		return "sqlite", nil
	case "opendb":
		if dsn != "" {
			return "", errors.New("OpenDB uses PLOST_OPENDB_LIBRARY, not PLOST_DATABASE_URL")
		}
		return "opendb", nil
	case "postgres", "postgresql":
		u, err := url.Parse(dsn)
		if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || len(u.Path) < 2 {
			return "", errors.New("set PLOST_DATABASE_URL to a PostgreSQL connection URL naming a dedicated database")
		}
		return "postgres", nil
	default:
		return "", errors.New("unknown storage engine: choose sqlite, postgres or opendb")
	}
}

// DatabaseEnv reads only the database settings and settles the storage engine. Explicit flags and service
// environment take precedence over the installer's env file.
func DatabaseEnv(cfg *Config) error {
	const engineKey, urlKey, libraryKey = "PLOST_DATABASE_DRIVER", "PLOST_DATABASE_URL", "PLOST_OPENDB_LIBRARY"
	file := map[string]string{}
	if cfg.EnvFile != "" {
		b, err := os.ReadFile(cfg.EnvFile)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, line := range strings.Split(string(b), "\n") {
			key, val, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
			if !ok || (key != engineKey && key != urlKey && key != libraryKey) {
				continue
			}
			val = strings.TrimSpace(val)
			if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
				val = val[1 : len(val)-1]
			}
			file[key] = val
		}
	}
	value := func(key string) string {
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		return file[key]
	}
	if cfg.DatabaseEngine == "" {
		cfg.DatabaseEngine = value(engineKey)
	}
	if cfg.DatabaseURL == "" {
		cfg.DatabaseURL = value(urlKey)
	}
	if cfg.OpenDBLibrary == "" {
		cfg.OpenDBLibrary = value(libraryKey)
	}
	// With no engine chosen, a directory that already holds an installation keeps its engine and a new one
	// gets OpenDB. A PostgreSQL URL without a driver is left for databaseEngine to refuse.
	if strings.TrimSpace(cfg.DatabaseEngine) == "" && cfg.DatabaseURL == "" {
		switch installedEngine(cfg.DataDir) {
		case "sqlite", "postgres":
			cfg.DatabaseEngine = "sqlite" // openStorage names a PostgreSQL directory that lacks its connection
		default:
			cfg.DatabaseEngine = "opendb"
		}
	}
	var err error
	cfg.DatabaseEngine, err = databaseEngine(cfg.DatabaseEngine, cfg.DatabaseURL)
	if err == nil && cfg.DatabaseEngine == "opendb" && cfg.OpenDBLibrary == "" {
		cfg.OpenDBLibrary = FindOpenDBLibrary()
	}
	return err
}

func openStorage(cfg Config) (*sql.DB, *sql.DB, error) {
	path := filepath.Join(cfg.DataDir, "plost.db")
	marker := filepath.Join(cfg.DataDir, ".plost-postgres")
	nativePath := filepath.Join(cfg.DataDir, "plost.odb")
	if cfg.DatabaseEngine == "opendb" {
		for _, other := range []string{path, marker} {
			if _, err := os.Stat(other); err == nil {
				return nil, nil, errors.New("this directory belongs to another storage engine; select a separate OpenDB data directory")
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, nil, err
			}
		}
		if cfg.OpenDBLibrary == "" {
			return nil, nil, errors.New("OpenDB needs its native library: build " + OpenDBLibraryName() + " from " + OpenDBSource + " (cargo build --release -p opendb-ffi), then put it beside the plost program or pass -opendb-library (or PLOST_OPENDB_LIBRARY). A new installation can use -database sqlite instead")
		}
		_, statErr := os.Stat(nativePath)
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return nil, nil, statErr
		}
		if errors.Is(statErr, os.ErrNotExist) {
			if _, e := os.Stat(filepath.Join(cfg.DataDir, ".plost-opendb")); e == nil {
				return nil, nil, errors.New("OpenDB installation database is missing; refusing to create an empty replacement")
			} else if !errors.Is(e, os.ErrNotExist) {
				return nil, nil, e
			}
		}
		db, err := opendb.OpenSQL(cfg.OpenDBLibrary, nativePath, errors.Is(statErr, os.ErrNotExist))
		if err != nil {
			return nil, nil, err
		}
		if err = os.Chmod(nativePath, 0600); err == nil {
			err = configureOpenDB(db)
		}
		if err == nil {
			err = migrateOpenDB(db)
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(cfg.DataDir, ".plost-opendb"), []byte("opendb\n"), 0600)
		}
		if err != nil {
			db.Close()
			return nil, nil, err
		}
		reader, err := opendb.OpenSQLReader(db)
		if err != nil {
			db.Close()
			return nil, nil, err
		}
		return db, reader, nil
	}
	for _, other := range []string{nativePath, filepath.Join(cfg.DataDir, ".plost-opendb")} {
		if _, err := os.Stat(other); err == nil {
			return nil, nil, errors.New("this directory belongs to an OpenDB installation; select opendb or a separate data directory")
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
	}

	if cfg.DatabaseEngine == "postgres" {
		if _, err := os.Stat(path); err == nil {
			return nil, nil, errors.New("this directory contains a SQLite database; select a separate data directory for PostgreSQL")
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
		db, err := openPostgres(cfg.DatabaseURL, false)
		if err != nil {
			return nil, nil, err
		}
		if cfg.FreshInstall {
			// The writer already holds the Plost advisory lock. Check before any migration.
			var used bool
			err = db.QueryRow("SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_class WHERE relnamespace = 'public'::regnamespace)").Scan(&used)
			if err != nil || used {
				db.Close()
				return nil, nil, errors.New("installation requires an empty PostgreSQL public schema")
			}
		}
		if err = migratePostgres(db); err != nil {
			db.Close()
			return nil, nil, err
		}
		reader, err := openPostgres(cfg.DatabaseURL, true)
		if err != nil {
			db.Close()
			return nil, nil, err
		}
		if err = os.WriteFile(marker, []byte("postgres\n"), 0600); err != nil {
			reader.Close()
			db.Close()
			return nil, nil, err
		}
		return db, reader, nil
	}
	if _, err := os.Stat(marker); err == nil {
		return nil, nil, errors.New("this directory belongs to a PostgreSQL installation; configure its database connection")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, nil, err
	}
	err = f.Chmod(0600)
	f.Close()
	if err != nil {
		return nil, nil, err
	}
	db, err := openDB(path)
	if err != nil {
		return nil, nil, err
	}
	if err = migrate(db); err != nil {
		db.Close()
		return nil, nil, err
	}
	reader, err := openReader(path)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return db, reader, nil
}
