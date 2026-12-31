package opendb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
)

// OpenSQL owns one serialized native connection. A returned database/sql pool
// must remain at one open connection; transaction and stream ownership is real.
func OpenSQL(library, path string, create bool) (*sql.DB, error) {
	// Reject an incompatible library before touching the database. Direct
	// Open remains available for offline format/rollback checks.
	api, err := load(library)
	if err != nil {
		return nil, err
	}
	if api.snapshotWithBudget == nil {
		return nil, errSnapshotBudget
	}
	var native *DB
	if create {
		native, err = Create(library, path)
	} else {
		native, err = Open(library, path)
	}
	if err != nil {
		return nil, err
	}
	connector := &sqlConnector{native: native}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err = db.Ping(); err != nil {
		native.Close()
		db.Close()
		return nil, err
	}
	return db, nil
}
func IsSQL(db *sql.DB) bool { _, ok := db.Driver().(*sqlDriver); return ok }

type sqlDriver struct{}

func (*sqlDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use opendb.OpenSQL with an explicit native library and file")
}

type sqlConnector struct {
	native    *DB
	mu        sync.Mutex
	connected bool
}

func (c *sqlConnector) Driver() driver.Driver { return &sqlDriver{} }
func (c *sqlConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.connected {
		return nil, errors.New("OpenDB supports one database/sql connection; do not increase MaxOpenConns")
	}
	c.connected = true
	return &sqlConn{db: c.native}, nil
}

type sqlConn struct {
	db                     *DB
	source                 *sql.DB
	inTx, readOnly, closed bool
}

func (c *sqlConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}
func (c *sqlConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.closed {
		return nil, ErrClosed
	}
	return &sqlStatement{conn: c, query: query}, nil
}
func (c *sqlConn) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true
	if c.db == nil {
		return nil
	}
	return c.db.Close()
}
func (c *sqlConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}
func (c *sqlConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.inTx {
		return nil, errors.New("OpenDB transaction already active")
	}
	if options.Isolation != driver.IsolationLevel(sql.LevelDefault) && options.Isolation != driver.IsolationLevel(sql.LevelSerializable) && options.Isolation != driver.IsolationLevel(sql.LevelRepeatableRead) {
		return nil, errors.New("unsupported OpenDB transaction isolation")
	}
	if c.source != nil {
		snapshot, err := captureSQLSnapshot(ctx, c.source)
		if err != nil {
			return nil, err
		}
		c.db = snapshot
		options.ReadOnly = true
	}
	if _, err := c.db.Execute("BEGIN"); err != nil {
		if c.source != nil {
			c.db.Close()
			c.db = nil
		}
		return nil, err
	}
	c.inTx = true
	c.readOnly = options.ReadOnly
	return &sqlTransaction{conn: c}, nil
}
func (c *sqlConn) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.source != nil {
		snapshot, err := captureSQLSnapshot(ctx, c.source)
		if err != nil {
			return err
		}
		defer snapshot.Close()
		_, err = snapshot.Execute("SELECT 1")
		return err
	}
	_, err := c.db.Execute("SELECT 1")
	return err
}
func (c *sqlConn) CheckNamedValue(v *driver.NamedValue) error {
	// Plost stores boolean flags as INTEGER on all of its storage engines.
	if b, ok := v.Value.(bool); ok {
		if b {
			v.Value = int64(1)
		} else {
			v.Value = int64(0)
		}
		return nil
	}
	if v.Name != "" {
		return errors.New("OpenDB supports positional parameters only")
	}
	return driver.ErrSkip
}
func namedValues(values []driver.NamedValue) ([]any, error) {
	out := make([]any, len(values))
	for i, v := range values {
		if v.Name != "" {
			return nil, errors.New("OpenDB supports positional parameters only")
		}
		if b, ok := v.Value.([]byte); ok {
			out[i] = append([]byte(nil), b...)
		} else {
			out[i] = v.Value
		}
	}
	return out, nil
}
func (c *sqlConn) ExecContext(ctx context.Context, query string, values []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.readOnly || c.source != nil {
		return nil, errors.New("OpenDB read-only connection cannot execute mutations")
	}
	args, err := namedValues(values)
	if err != nil {
		return nil, err
	}
	statements, err := splitSQL(query)
	if err != nil {
		return nil, err
	}
	if len(statements) != 1 && len(args) > 0 {
		return nil, errors.New("parameters require one SQL statement")
	}
	var affected uint64
	for _, statement := range statements {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		result, e := c.db.Execute(statement, args...)
		if e != nil {
			return nil, e
		}
		affected += result.AffectedRows
	}
	return sqlResult(affected), nil
}
func (c *sqlConn) QueryContext(ctx context.Context, query string, values []driver.NamedValue) (driver.Rows, error) {
	if c.source != nil && !c.inTx {
		snapshot, err := captureSQLSnapshot(ctx, c.source)
		if err != nil {
			return nil, err
		}
		child := &sqlConn{db: snapshot, readOnly: true}
		rows, err := child.QueryContext(ctx, query, values)
		if err != nil {
			snapshot.Close()
			return nil, err
		}
		return &snapshotRows{Rows: rows, db: snapshot}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	args, err := namedValues(values)
	if err != nil {
		return nil, err
	}
	statements, err := splitSQL(query)
	if err != nil {
		return nil, err
	}
	if len(statements) != 1 {
		return nil, errors.New("Query requires exactly one SQL statement")
	}
	description, err := c.db.Describe(statements[0], args...)
	if err != nil {
		// Describe never executes mutations. DML RETURNING uses the normal atomic
		// execute API and is forbidden in a read-only transaction.
		if c.readOnly {
			return nil, err
		}
		var native *Error
		if !errors.As(err, &native) || native.Code != 5 || !strings.Contains(native.Message, "describe requires SELECT") {
			return nil, err
		}
		result, e := c.db.Execute(statements[0], args...)
		if e != nil {
			return nil, e
		}
		return &valueRows{columns: result.Columns, rows: result.Rows}, nil
	}
	streamCtx, cancel := context.WithCancel(ctx)
	observe := observeSQLQuery(ctx, statements[0])
	rows := &streamRows{cancel: cancel, columns: description.Columns, batches: make(chan Result), done: make(chan struct{}), finished: make(chan struct{}), ctx: ctx}
	go func() {
		defer close(rows.finished)
		defer close(rows.batches)
		sent := false
		accept := func(batch Result) bool {
			select {
			case rows.batches <- batch:
				sent = true
				return true
			case <-rows.done:
				return false
			case <-ctx.Done():
				return false
			}
		}
		err := c.db.Stream(streamCtx, statements[0], args, accept)
		var native *Error
		if !sent && streamCtx.Err() == nil && errors.As(err, &native) && native.Code == 1 && (strings.Contains(native.Message, "budget") || strings.Contains(native.Message, "buffered") || strings.Contains(native.Message, "retained")) {
			err = c.db.StreamSpill(streamCtx, statements[0], args, accept)
		}
		if observe != nil {
			observe(err)
		}
		rows.mu.Lock()
		rows.err = err
		rows.mu.Unlock()
	}()
	return rows, nil
}

type sqlStatement struct {
	conn  *sqlConn
	query string
}

func (s *sqlStatement) Close() error  { return nil }
func (s *sqlStatement) NumInput() int { return -1 }
func (s *sqlStatement) Exec(args []driver.Value) (driver.Result, error) {
	v := make([]driver.NamedValue, len(args))
	for i, a := range args {
		v[i] = driver.NamedValue{Ordinal: i + 1, Value: a}
	}
	return s.conn.ExecContext(context.Background(), s.query, v)
}
func (s *sqlStatement) Query(args []driver.Value) (driver.Rows, error) {
	v := make([]driver.NamedValue, len(args))
	for i, a := range args {
		v[i] = driver.NamedValue{Ordinal: i + 1, Value: a}
	}
	return s.conn.QueryContext(context.Background(), s.query, v)
}
func (s *sqlStatement) ExecContext(ctx context.Context, v []driver.NamedValue) (driver.Result, error) {
	return s.conn.ExecContext(ctx, s.query, v)
}
func (s *sqlStatement) QueryContext(ctx context.Context, v []driver.NamedValue) (driver.Rows, error) {
	return s.conn.QueryContext(ctx, s.query, v)
}

type sqlTransaction struct {
	conn *sqlConn
	done bool
}

func (t *sqlTransaction) finish(command string) error {
	if t.done {
		return sql.ErrTxDone
	}
	t.done = true
	_, err := t.conn.db.Execute(command)
	if t.conn.source != nil {
		err = errors.Join(err, t.conn.db.Close())
		t.conn.db = nil
	}
	t.conn.inTx = false
	t.conn.readOnly = false
	return err
}
func (t *sqlTransaction) Commit() error   { return t.finish("COMMIT") }
func (t *sqlTransaction) Rollback() error { return t.finish("ROLLBACK") }

type sqlResult uint64

func (sqlResult) LastInsertId() (int64, error) {
	return 0, errors.New("OpenDB uses INSERT RETURNING for generated IDs")
}
func (r sqlResult) RowsAffected() (int64, error) { return int64(r), nil }

type valueRows struct {
	columns  []string
	rows     [][]any
	position int
}

func (r *valueRows) Columns() []string { return r.columns }
func (r *valueRows) Close() error      { r.rows = nil; return nil }
func (r *valueRows) Next(dest []driver.Value) error {
	if r.position >= len(r.rows) {
		return io.EOF
	}
	for i, v := range r.rows[r.position] {
		dest[i] = v
	}
	r.position++
	return nil
}

type streamRows struct {
	cancel         context.CancelFunc
	columns        []string
	batches        chan Result
	done, finished chan struct{}
	once           sync.Once
	ctx            context.Context
	batch          [][]any
	position       int
	mu             sync.Mutex
	err            error
}

func (r *streamRows) Columns() []string { return r.columns }
func (r *streamRows) Close() error {
	r.once.Do(func() { r.cancel(); close(r.done) })
	<-r.finished
	r.batch = nil
	return nil
}
func (r *streamRows) Next(dest []driver.Value) error {
	for r.position >= len(r.batch) {
		batch, ok := <-r.batches
		if !ok {
			r.mu.Lock()
			err := r.err
			r.mu.Unlock()
			if err != nil {
				return err
			}
			return io.EOF
		}
		r.batch = batch.Rows
		r.position = 0
	}
	for i, v := range r.batch[r.position] {
		dest[i] = v
	}
	r.position++
	return nil
}

// splitSQL keeps strings, quoted identifiers and comments intact. It never
// substitutes parameters; each native statement performs its own binding.
func splitSQL(text string) ([]string, error) {
	var out []string
	start := 0
	var quote byte
	token := false
	block, line := false, false
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if line {
			if ch == '\n' {
				line = false
			}
			continue
		}
		if block {
			if ch == '*' && i+1 < len(text) && text[i+1] == '/' {
				block = false
				i++
			}
			continue
		}
		if quote != 0 {
			if ch == quote {
				if i+1 < len(text) && text[i+1] == quote {
					i++
					continue
				}
				quote = 0
			}
			continue
		}
		if ch == '-' && i+1 < len(text) && text[i+1] == '-' {
			line = true
			i++
			continue
		}
		if ch == '/' && i+1 < len(text) && text[i+1] == '*' {
			block = true
			i++
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			token = true
			quote = ch
			continue
		}
		if ch == '[' {
			token = true
			quote = ']'
			continue
		}
		if ch == ';' {
			if s := strings.TrimSpace(text[start:i]); s != "" && token {
				out = append(out, s)
			}
			start = i + 1
			token = false
		} else if ch != ' ' && ch != '\t' && ch != '\r' && ch != '\n' {
			token = true
		}
	}
	if quote != 0 || block {
		return nil, errors.New("unterminated SQL string/identifier/comment")
	}
	if s := strings.TrimSpace(text[start:]); s != "" && token {
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errors.New("empty SQL")
	}
	return out, nil
}

// WithNative reserves the pool's sole connection for native maintenance.
func WithNative(ctx context.Context, db *sql.DB, fn func(*DB) error) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(raw any) error {
		c, ok := raw.(*sqlConn)
		if !ok || c.source != nil || c.db == nil {
			return errors.New("native maintenance requires the OpenDB writer connection")
		}
		if c.inTx {
			return errors.New("native maintenance inside active transaction")
		}
		return fn(c.db)
	})
}

// Keep a healthy connection after database/sql cancels and rolls back a context
// transaction. Discarding the sole writer would otherwise close the native file.
func (c *sqlConn) ResetSession(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.IsValid() {
		return driver.ErrBadConn
	}
	return nil
}
func (c *sqlConn) IsValid() bool {
	if c.closed {
		return false
	}
	if c.source != nil {
		return true
	}
	if c.db == nil {
		return false
	}
	c.db.mu.Lock()
	defer c.db.mu.Unlock()
	return c.db.usable() == nil
}
