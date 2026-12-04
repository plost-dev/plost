# Plost event SQL benchmark

This is a separate Go module. It does not add MySQL support to Plost or change the application dependencies. It only writes to an explicitly supplied **empty, disposable database**. Never supply a production database or an existing instance directory.

The run in `../../docs/benchmarks/2026-11-10/` used:

- Project SQLite driver `modernc.org/sqlite v1.61.0`, PostgreSQL driver `pgx v5.12.0`, experimental MySQL driver `go-sql-driver/mysql v1.9.3`.
- 100,000 / 1,000,000 / 3,000,000 deterministic events, seed 20261110. Every prefix covers 30 days. One event table and the five existing event indexes, rather than unrelated account/backup tables.
- Multiple sites; site 1 has 66% of rows. 90% of all events are pageviews. Each visit has 1/2/3/4 events, with repeat visitors. Generated identifiers are SHA-256-shaped synthetic strings, not actual users or IP addresses.
- Events are inserted in generated order, **not timestamp order**. This deliberately covers shuffled historical imports and can make timestamp-index table lookups much more expensive than append-only chronological traffic. These results must not be presented as the only production data layout.
- Existing indexes are present during bulk seeding (256 events per INSERT). SQL throughput excludes fixture generation. This is not the application's event ingestion throughput.
- Actual-style writes: one writer, at most 64 events per transaction, one session SELECT and one prepared INSERT per event. Each sample writes 2,048 events. This includes fixture generation/driver/commit time, excludes HTTP/GeoIP/4ms queue gathering, and is a **single finite-burst measurement**, not a stable capacity claim or a p95 estimate.
- Six direct read SQL families, copied from `internal/plost/report.go` and `ui.go`: overview, bounce/duration, page ranking, entry pages, calendar-bucket trend. One warmup, five timed samples, median and observed min/max. Result caches are bypassed; OS caches are warm. The 24h and 30d overview integer results are checked across engines.
- Mixed: six read workers, five 24h distinct-count queries each, overlapping one 2,048-row writer burst. It is not a sustained saturation test.
- Same desktop, engines timed sequentially; no CPU/RAM cgroup limits, no dedicated-machine guarantee, no cross-network latency, no OS-cold-cache eviction. Idle test server processes may coexist. Memory-rich desktop results are not small-VPS results.
- Baseline cache budgets intentionally match the project SQLite configuration and small server defaults, **not equal cache budgets**: SQLite 4 MiB per connection, PostgreSQL 128 MiB shared buffers / 4 MiB work_mem, MySQL 128 MiB InnoDB pool. These are stated-configuration results, not universal engine rankings.
- SQLite uses WAL/NORMAL, plus a separate FULL synchronous write probe. PostgreSQL uses synchronous_commit=on / fsync=on. MySQL uses innodb_flush_log_at_trx_commit=1 and binlog=off. These settings have different failure/durability guarantees. No crash or power-loss test was performed.
- MySQL has no SQLite/PostgreSQL-style partial indexes. The hash lookup index covers all rows; the source uniqueness index uses a generated `NULLIF(source_id,'')` column. Indexed strings use bounded VARCHAR and `utf8mb4_bin`; props/path/title/referrer remain TEXT. The tested fixture has ASCII dimensions and does not validate arbitrary Unicode/collation compatibility.
- Event table + index bytes only. MySQL uses approximate `information_schema.tables` sizes. SQLite includes free pages from the harness's synthetic write/delete probes. No byte-for-byte storage equivalence is claimed.

## Run

Start three new, isolated databases and create a new empty database named `plost_bench` in each server. Bind test servers to loopback only. Use an isolated file for SQLite. The harness refuses a database containing application tables; it never drops existing tables.

```sh
cd self-hosted-go/tools/dbbench
go test ./...
go vet ./...
go build -o /tmp/plost-dbbench .

# Set only a disposable DSN. Supplying it through the environment keeps passwords out of command arguments.
export PLOST_BENCH_DSN='file:/absolute/path/to/new-test.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-4096)&_pragma=temp_store(FILE)'
/tmp/plost-dbbench -engine sqlite -out /absolute/path/to/raw/sqlite.jsonl

# Repeat separately for PostgreSQL and MySQL, with their isolated DSNs.
# MySQL run used interpolateParams=true, loopback TCP, six read connections and one write connection.
# PostgreSQL run used loopback TCP, six read connections and one write connection.
```

Default levels are `100000,1000000,3000000`. Run engines sequentially. Do not time engines simultaneously on the same machine. The program marks its synthetic table using SQLite application_id or a server table comment; probes refuse unmarked databases or databases containing any other application tables. The program writes JSONL (including EXPLAIN plans) and refuses to overwrite an existing output file. Temporary ingestion probes are removed by timestamp only inside the benchmark-created fixture, so the next seed level has exactly the requested row count.

Optional SQLite covering-index probe, only after the baseline run, on the **benchmark-created** 3m-row file:

```sh
/tmp/plost-dbbench -engine sqlite -covering-probe -out /absolute/path/to/raw/sqlite-covering.jsonl
```

This adds one benchmark-only partial covering index and repeats reads. It does not modify the Plost application or demonstrate net read/write benefit. Check index bytes and write cost before adopting it.

## Chart build

Install Chart.js 4.5.1 outside the application dependencies, then build the offline viewer. No fake scores or unmeasured engine values are filled in.

```sh
npm install --prefix /tmp/plost-chart-deps chart.js@4.5.1 --ignore-scripts
python3 build_view.py --raw ../../docs/benchmarks/2026-11-10/raw \
  --out ../../docs/benchmarks/2026-11-10 \
  --chartjs /tmp/plost-chart-deps/node_modules/chart.js/dist/chart.umd.min.js
```

The resulting `index.html` embeds Chart.js (MIT license) and observed results, so it can be opened offline or hosted as a static page. It supports Chinese/English, light/dark themes, event-count and workload selection, animated state transitions, reduced motion, exact values and PNG export.

Keep the chart's methodology, machine and experimental MySQL label when sharing. GitHub README cannot run Chart.js; embed the exported PNG and link to the hosted interactive page. Do not publish or deploy anything automatically.


### Recorded MySQL failures and isolated continuation

The 3m entry-page query exceeded 180 seconds twice at the stated 128 MiB buffer pool setting. Both the original partial run and same-setting retry are retained. Restarting the disposable server was required. The 3m trend was then measured separately with `-read-probe -only-metric trend_30d -query-timeout 30s`, and ingestion/mixed work with `-resume-at 3000000 -only-metric __none__`. These flags operate only on this harness's marked one-table fixture. `assemble_mysql.py <raw-dir>` combines successful observations and explicit failure metadata; timeout medians remain JSON null, never zero.

EXPLAIN statements are separately prepared diagnostic queries. Especially on PostgreSQL, generic prepared plans used by repeated parameterized execution can differ from the custom plan shown by a separately prepared EXPLAIN. Timed values and diagnostic-plan times must not be interchanged.

Only the two overview integer count vectors (visitors, visits, pageviews) are asserted equal across all engines/sizes/windows. This is not a full cross-backend correctness or Unicode compatibility certification.

## SQLite optimization study

The original three-engine `reads()` workload deliberately retains the original SQL for historical comparison. It does not silently switch old scores to new report definitions. The SQLite study shares the production SQL builders in `internal/reportquery`, so this module now expects its parent checkout (or the minimal parent module included in the new study delivery package).

```sh
# From self-hosted-go/tools/dbbench; provide a new directory that does not yet exist.
PLOST_BENCH_DSN= go run . -sqlite-study-dir /tmp/new-synthetic-study \
  -levels 100000,1000000,3000000 -out /absolute/path/to/new-results.jsonl
```

The study cannot take a DSN or reuse a directory. For each scale it generates a fresh marked database, checkpoints and closes it, and makes independent copies for baseline / SQL-only / SQL+compact expression index / SQL+wide field index. All five report families are compared by canonical result checksums (numeric values rounded to six decimals), not only overview counts. Each read has one warmup and five timed samples; ingestion has five bursts and bulk insertion has three. Mixed writes remain a single finite burst. No production or existing instance file is opened.

A **complete summary** in this study includes visitors, visits, pageviews, bounce rate and visit duration. The baseline performs two SQL statements; optimized variants use one filtered materialized projection. Its summary timings therefore must not be compared as if they were the older three-field `overview_24h` / `overview_30d` benchmark.

Ingestion adds rows throughout each profile; counts, batch latencies and actual post-probe row totals are retained. Same-count index-space comparisons use `storage_before`, before these inserts. `storage_after` is measured after a WAL checkpoint, with no delete/vacuum. Peak query temporary-file space is not measured. Indexes in this study are experimental; the production migration is not changed.

## ClickHouse statistics study

This adds an isolated statistics-table experiment, **not a ClickHouse backend for Plost**. It remeasures optimized SQLite using exactly the same newly generated 27-column rows, then checks all five complete report outputs against ClickHouse with query thread caps 1 and 6. PostgreSQL/MySQL results from the earlier study stay separate. No existing instance data is used.

Obtain ClickHouse from the official release site for your platform. This run used the native macOS ARM binary from `v26.10.2.103-stable/clickhouse-macos-aarch64.zip`, SHA-256 `992a893f01bba4419a50b50d2ce4557e9e0c2f9f7f3ae344dd5a4361cb81ba88`. The server is not installed globally. Choose a new parent directory, and let the launcher create it:

```sh
python3 start_clickhouse_study.py --binary /absolute/path/to/clickhouse \
  --root /tmp/new-plost-clickhouse-study
# Wait until this returns Ok. Ports 58123/59000 must be free.
curl --fail http://127.0.0.1:58123/ping

go test -race ./...
go vet ./...
CGO_ENABLED=0 go build -o /tmp/plost-dbbench .
PLOST_BENCH_DSN= /tmp/plost-dbbench \
  -clickhouse-study-dir /tmp/new-plost-clickhouse-study/fixtures \
  -levels 100000,1000000,3000000 \
  -out /absolute/path/to/new-results.jsonl
```

The harness allows only `http://127.0.0.1:58123`, rejects DSNs, refuses an existing fixture directory and refuses a server data path other than the new fixture parent's `serverdata`. It creates a uniquely named database and drops only that database on successful completion. The launcher binds loopback only and creates owner-only configuration; its empty test password is for this private disposable server only. On failure, stop this test server and inspect its own files; do not redirect the harness to an existing service. Fixture files are intentionally retained until validation/cleanup so write totals can be checked.

Read samples include local HTTP request/response and result decoding for ClickHouse, versus the in-process SQLite driver. Writes are matched synchronous logical batches 64/256/16384, with append and shuffled timestamps, three finite samples each. Both use preassigned visitor/session IDs; this differs from the earlier application-style per-event lookup path. Event generation is outside timing. ClickHouse JSON payloads are preencoded; SQLite parameter/SQL packing remains timed. Thus client preparation and durability guarantees are **not equal**. CH uses `max_insert_threads=1`, reads 1/6 threads, query memory cap 4 GiB/server cap 8 GiB and 128 MiB mark cache; SQLite uses 4 MiB/connection. No production capacity or RSS measurement is claimed.

After the run, shut down only the private study server:

```sh
curl --request POST 'http://127.0.0.1:58123/?query=SYSTEM%20SHUTDOWN'
```

A connection close during shutdown is normal. Verify the test process exited before removing only the newly created study directory. Never use global service shutdown or wildcard data cleanup.

Build the offline viewer and report (install JS dependencies in a temporary directory, not the application):

```sh
npm install --prefix /tmp/plost-study-js chart.js@4.5.1 playwright --ignore-scripts
python3 build_clickhouse_view.py --input /absolute/path/to/new-results.jsonl \
  --out /absolute/path/to/new-report \
  --chartjs /tmp/plost-study-js/node_modules/chart.js/dist/chart.umd.min.js
python3 report_clickhouse.py /absolute/path/to/new-report
PLOST_PLAYWRIGHT_MODULE=/tmp/plost-study-js/node_modules/playwright/index.mjs \
  node capture_clickhouse.mjs /absolute/path/to/new-report
```

Create the report output directory and copy the raw file there as `results.jsonl` first. The builder checks expected scales/report hashes and refuses missing metrics; scripts target the recorded 100k/1m/3m run. The report generator's narrative describes this recorded run, so revise narrative and hardware/version metadata before publishing a different machine's run. Captures use installed **Google Chrome** only; no Safari or downloaded browser. The captured export includes active-part bytes and all-part bytes including inactive parts awaiting cleanup. `system.parts` is not the service's entire disk footprint, and merge quiescence does not imply old-part cleanup. Full methodology and observed values are in the generated report.

## Four-engine / personal SQLite–DuckDB study (2026-11-11)

The application dependencies and supported backends are unchanged. DuckDB lives behind the benchmark-only `duckdb_bench` build tag. Its official Go client v2.20000.0 embeds DuckDB 2.0.0 via cgo. The default benchmark build still works with `CGO_ENABLED=0`; the tagged DuckDB build requires a C compiler. This is an in-process experiment, not Quack or DuckLake.

The main SQLite/DuckDB fixture uses the same generator, seed, explicit IDs and 27 columns as the ClickHouse study. SQLite retains its five current indexes. DuckDB has an id primary key, four full indexes on corresponding column sets and a unique `(site_id, NULLIF(source_id,''))` expression index. Full indexes replace SQLite partial indexes; the native physical structures are not equivalent. DuckDB reads cap threads at 1/6 and memory at 4 GiB. The separately recorded 3m native-lookup probe adds a single-column `session_visitor_id` index without silently changing main scores.

Use a new generated root, no DSNs or existing database files:

```sh
cd self-hosted-go/tools/dbbench
go test -race ./...
go test -race -tags duckdb_bench ./...
go vet -tags duckdb_bench ./...
go build -tags duckdb_bench -o /tmp/plost-embedded-study .
CGO_ENABLED=0 go build -o /tmp/plost-pg-study .

task_root=$(mktemp -d /tmp/plost-duckdb-study.XXXXXX)
# Create a separate new output folder yourself. Never reuse an existing results.jsonl.
PLOST_BENCH_DSN= /tmp/plost-embedded-study \
  -duckdb-study-dir "$task_root/fixtures" -keep-study-input \
  -levels 100000,1000000,3000000 -out /absolute/path/to/new-report/results.jsonl
```

At successful completion, temporary database copies and original event inputs are removed; `-keep-study-input` retains only a new `shared-events-3000000.jsonl` in the parent root for sequential comparisons. Per-query diagnostic JSON files remain inside `fixtures`; copy those to the report's `profiles/`. DuckDB 2.0 profiling uses nested `/system/peak_buffer_memory`; the viewer builder parses these retained files. The diagnostic execution is outside timed samples and is not process RSS. Never fabricate a SQLite RSS equivalent from its cache setting.

Wait for one engine study to finish before starting the next; do not run browser QA or Go compilation during timed samples. The recorded 100k personal case was repeated once after noticing setup verification overlapped the beginning of the first pass. Both raw passes and selection reason are retained; 1m/3m use the first complete pass. Results are desktop warm-cache samples, not exclusive-machine or VPS capacity measurements.

Run the separate DuckDB native lookup probe sequentially:

```sh
PLOST_BENCH_DSN= /tmp/plost-embedded-study \
  -duckdb-lookup-probe-root "$task_root" \
  -out /absolute/path/to/new-report/duckdb-native-index.jsonl
```

For the refreshed PostgreSQL comparison, use an installed PostgreSQL **binary directory**, not a running global service:

```sh
python3 start_postgres_study.py --bin /absolute/path/to/postgresql/bin --root "$task_root"
PLOST_BENCH_DSN= /tmp/plost-pg-study -postgres-study-root "$task_root" \
  -levels 100000,1000000,3000000 \
  -out /absolute/path/to/new-report/postgres-results.jsonl
# Stop only this private data directory, after all samples finish:
/absolute/path/to/postgresql/bin/pg_ctl -D "$task_root/pgdata" -m fast -w stop
```

The launcher refuses an existing `pgdata`; the harness connects only to loopback port 55467, verifies `SHOW data_directory` against this study root before creating anything, uses a unique database and drops only that database. Initial COPY loading is outside write timing. Timed PG writes use synchronous logical transactions, statements capped at 512 rows, indexes enabled, SQL packing included. Settings: shared_buffers 128 MiB, work_mem 4 MiB, max_parallel_workers_per_gather 6, max_parallel_workers 8, fsync on, synchronous_commit on. These are not the DuckDB/CH memory budgets or an equal per-query CPU cap.

For ClickHouse, either run the earlier isolated ClickHouse procedure separately or explicitly identify a prior run with matching input and full report hashes. The recorded delivery reuses the earlier run completed on 2026-11-11; it does not pretend this was a new run. `build_four_engine_view.py` refuses any mismatch in all three input hashes or any of the five report outputs at any scale.

```sh
npm install --prefix /tmp/plost-study-js chart.js@4.5.1 playwright --ignore-scripts
python3 build_duckdb_view.py \
  --input /absolute/path/to/new-report/results.jsonl \
  --profiles /absolute/path/to/new-report/profiles \
  --out /absolute/path/to/new-report \
  --chartjs /tmp/plost-study-js/node_modules/chart.js/dist/chart.umd.min.js
python3 build_four_engine_view.py --dir /absolute/path/to/new-report \
  --clickhouse-raw /absolute/path/to/new-report/clickhouse-reused-results.jsonl
python3 report_four_databases.py /absolute/path/to/new-report
PLOST_PLAYWRIGHT_MODULE=/tmp/plost-study-js/node_modules/playwright/index.mjs \
  node capture_four_databases.mjs /absolute/path/to/new-report
```

Run builders in that order: the first writes the personal viewer as index.html, the second preserves it as personal.html and writes the four-engine index.html. Builders/report narrative target the recorded scales and machine; revise dates, machine facts, version facts and narrative before sharing another machine's run. Chrome only, no Safari. Generated HTML embeds Chart.js (MIT license) and measurements, so it works offline; GitHub uses PNG exports. No publication is automatic.

Direct Appender/batch writing preassigns IDs and excludes per-event session lookup. The separate `app_ingest_64` case executes that lookup and one prepared INSERT per event, with 64-event transactions and three 512-event bursts. It excludes generation/HTTP/GeoIP, and is not a long-duration capacity test. The mixed case is one reader performing four complete 30d summaries overlapping one 8192-event writer burst. All successful write probes validate final count and sum of IDs. After stopping only the task-private servers, remove only the newly created study root; no existing instance is read, backed up or altered.

## Annual dashboard specimen (2026-11-11)

`annual_study.go` (build tag `duckdb_bench`) fixes 2.2m pageviews, 1.2m visits, 808k visitor IDs and 200 countries across six active months within a 12-month window. It compares current report SQL, a DuckDB analytical replica, independent query rewrites, and exact persisted report snapshots. The read-only supplemental probe tests sequential SQLite scans and DuckDB with one thread per query. All result rows must agree; dataset hashes match between engines. These are isolated analytical experiments, not a production engine change or a complete browser/TinyTraffic/Umami benchmark.

See [the annual method and commands](../../docs/benchmarks/2026-11-11/annual-report/METHOD.md) and [recorded results](../../docs/benchmarks/2026-11-11/annual-report/README.md). The opt-in `annual_bench` application test separately measures current `cachedReport` against the validated task-created specimen. No normal instance/DSN is accepted; no automatic deployment or publication.
