// Package opendb calls OpenDB's native C ABI. SQLite is not used to execute
// OpenDB statements. Each database has one serialized native handle.
package opendb

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"unsafe"
)

var ErrClosed = errors.New("OpenDB handle is closed")
var ErrRecoveryRequired = errors.New("OpenDB I/O state is uncertain; close and reopen the database")

type Error struct {
	Code    int32
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("OpenDB (%d): %s", e.Code, e.Message) }

type Result struct {
	Columns      []string
	Rows         [][]any
	AffectedRows uint64
}

// These pointer-only argument layouts follow OpenDB's experimental ABI v0.
// Values and column names are copied before native result/row handles are freed.
type nativeValue struct {
	Tag      uint32
	_        uint32
	Integer  int64
	Floating float64
	Data     *byte
	Len      uintptr
}
type nativeColumn struct {
	Name     *byte
	Len      uintptr
	Type     uint32
	Nullable uint32
}
type nativeInfo struct {
	ABI, Format, PageSize, Reserved uint32
	Pages, CatalogRoot, Generation  uint64
	UUID                            [16]byte
}
type nativeOpenOptions struct {
	StructSize       uint32
	CachePages       uint32
	ColumnCacheBytes uint64
	BusyTimeoutMs    uint64
	Passphrase       *byte
	RawKey           *byte
	RawKeyLen        uintptr
}
type api struct {
	resultValues       func(uintptr, uintptr, uintptr, *nativeValue, uintptr) int32
	create             func(string, *uintptr) int32
	createWithOptions  func(string, *nativeOpenOptions, *uintptr) int32
	snapshot           func(uintptr, *uintptr) int32
	snapshotWithBudget func(uintptr, uintptr, *uintptr) int32
	refreshColumns     func(uintptr, string) int32
	open               func(string, *uintptr) int32
	openWithOptions    func(string, *nativeOpenOptions, *uintptr) int32
	close              func(uintptr) int32
	begin              func(uintptr) int32
	commit             func(uintptr) int32
	rollback           func(uintptr) int32
	execute            func(uintptr, string, *nativeValue, uintptr, *uintptr) int32
	describe           func(uintptr, string, *nativeValue, uintptr, *uintptr) int32
	stream             func(uintptr, string, *nativeValue, uintptr, *nativeStreamOptions, *uint64) int32
	streamSpill        func(uintptr, string, *nativeValue, uintptr, *nativeStreamOptions, *nativeSpillOptions, *uint64) int32
	cancelCreate       func(*uintptr) int32
	cancel             func(uintptr) int32
	cancelFree         func(uintptr) int32
	setSequence        func(uintptr, string, int64) int32
	backup             func(uintptr, string) int32
	integrity          func(uintptr, *uint64) int32
	info               func(uintptr, *nativeInfo) int32
	shape              func(uintptr, *uintptr, *uintptr, *uint64) int32
	column             func(uintptr, uintptr, *nativeColumn) int32
	row                func(uintptr, uintptr, *uintptr) int32
	rowValue           func(uintptr, uintptr, *nativeValue) int32
	rowFree            func(uintptr) int32
	resultFree         func(uintptr) int32
	errorMessage       func(*byte, uintptr) uintptr
}

type DB struct {
	mu     sync.Mutex
	api    *api
	handle uintptr
	path   string
	failed bool
}

func defaultOpenOptions() nativeOpenOptions {
	var opts nativeOpenOptions
	opts.StructSize = uint32(unsafe.Sizeof(opts))
	opts.BusyTimeoutMs = 5000
	limit := debug.SetMemoryLimit(-1)
	switch {
	case limit > 0 && limit <= 128<<20:
		opts.CachePages = 1024
		opts.ColumnCacheBytes = 16 << 20
	case limit > 0 && limit < 512<<20:
		opts.CachePages = 2048
		opts.ColumnCacheBytes = 32 << 20
	default:
		opts.CachePages = 4096
		opts.ColumnCacheBytes = 64 << 20
	}
	return opts
}

// Open opens an existing file. Create refuses to overwrite an existing file.
// library must name a native OpenDB shared library for this OS/architecture.
func Open(library, path string) (*DB, error)   { return open(library, path, false) }
func Create(library, path string) (*DB, error) { return open(library, path, true) }
func open(library, path string, create bool) (*DB, error) {
	if path == "" || strings.ContainsRune(path, 0) {
		return nil, errors.New("invalid OpenDB file path")
	}
	a, err := load(library)
	if err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d := &DB{api: a, path: path}
	opts := defaultOpenOptions()
	var code int32
	if create {
		if a.createWithOptions != nil {
			code = a.createWithOptions(path, &opts, &d.handle)
		} else {
			code = a.create(path, &d.handle)
		}
	} else {
		if a.openWithOptions != nil {
			code = a.openWithOptions(path, &opts, &d.handle)
		} else {
			code = a.open(path, &d.handle)
		}
	}
	runtime.KeepAlive(opts)
	if err = a.check(code); err != nil {
		return nil, err
	}
	var info nativeInfo
	if err = a.check(a.info(d.handle, &info)); err != nil {
		a.close(d.handle)
		return nil, err
	}
	if info.ABI != 0 {
		a.close(d.handle)
		return nil, fmt.Errorf("unsupported OpenDB ABI %d", info.ABI)
	}
	return d, nil
}

// Error strings are thread-local in OpenDB. All calls which can fail, including
// copying their errors, run on the same locked OS thread.
func (a *api) check(code int32) error {
	if code == 0 {
		return nil
	}
	n := a.errorMessage(nil, 0)
	if n == 0 || n > 65536 {
		return &Error{Code: code, Message: "native operation failed"}
	}
	b := make([]byte, int(n))
	a.errorMessage(&b[0], n)
	return &Error{Code: code, Message: strings.TrimRight(string(b), "\x00")}
}

func (d *DB) usable() error {
	if d.handle == 0 {
		return ErrClosed
	}
	if d.failed {
		return ErrRecoveryRequired
	}
	return nil
}

// Execute is synchronous. It does not claim that in-flight native I/O can be
// interrupted by a Go context; OpenDB's streaming cancellation is a separate API.
func (d *DB) Execute(query string, args ...any) (Result, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := d.usable(); err != nil {
		return Result{}, err
	}
	return d.execute(query, args)
}

type Tx struct {
	db     *DB
	mu     sync.Mutex
	active bool
}

// Transaction owns the handle until fn returns. Use tx.Execute, not db.Execute,
// inside fn. A failed statement can be caught without discarding prior work.
func (d *DB) Transaction(fn func(*Tx) error) (err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err = d.usable(); err != nil {
		return err
	}
	if err = d.nativeError(d.api.begin(d.handle)); err != nil {
		return err
	}
	tx := &Tx{db: d, active: true}
	committed := false
	defer func() {
		tx.mu.Lock()
		defer tx.mu.Unlock()
		tx.active = false
		if !committed && !d.failed {
			if rollbackErr := d.nativeError(d.api.rollback(d.handle)); rollbackErr != nil {
				d.failed = true
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	tx.mu.Lock()
	tx.active = false
	err = d.nativeError(d.api.commit(d.handle))
	tx.mu.Unlock()
	if err != nil {
		return err
	}
	committed = true
	return nil
}
func (t *Tx) Execute(query string, args ...any) (Result, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !t.active {
		return Result{}, errors.New("OpenDB transaction has ended")
	}
	if err := t.db.usable(); err != nil {
		return Result{}, err
	}
	return t.db.execute(query, args)
}

func (d *DB) nativeError(code int32) error {
	err := d.api.check(code)
	// Do not continue to write after an uncertain commit, corrupt state or panic.
	if code == 2 || code == 4 || code == 6 {
		d.failed = true
	}
	return err
}

func encode(args []any) ([]nativeValue, [][]byte, error) {
	v := make([]nativeValue, len(args))
	buffers := make([][]byte, len(args))
	for i, arg := range args {
		switch x := arg.(type) {
		case nil:
		case int:
			v[i].Tag = 1
			v[i].Integer = int64(x)
		case int64:
			v[i].Tag = 1
			v[i].Integer = x
		case int32:
			v[i].Tag = 1
			v[i].Integer = int64(x)
		case bool:
			v[i].Tag = 2
			if x {
				v[i].Integer = 1
			}
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return nil, nil, errors.New("OpenDB requires finite floating point values")
			}
			v[i].Tag = 3
			v[i].Floating = x
		case string:
			v[i].Tag = 4
			buffers[i] = []byte(x)
		case []byte:
			v[i].Tag = 5
			buffers[i] = x
		default:
			return nil, nil, fmt.Errorf("unsupported OpenDB parameter type %T", arg)
		}
		if len(buffers[i]) > 0 {
			v[i].Data = &buffers[i][0]
			v[i].Len = uintptr(len(buffers[i]))
		}
	}
	return v, buffers, nil
}

func (d *DB) execute(query string, args []any) (Result, error) {
	return d.call(d.api.execute, query, args)
}
func (d *DB) call(fn func(uintptr, string, *nativeValue, uintptr, *uintptr) int32, query string, args []any) (result Result, err error) {
	if strings.ContainsRune(query, 0) {
		return result, errors.New("NUL is not allowed in OpenDB SQL")
	}
	values, buffers, err := encode(args)
	if err != nil {
		return result, err
	}
	var ptr *nativeValue
	if len(values) > 0 {
		ptr = &values[0]
	}
	var handle uintptr
	code := fn(d.handle, query, ptr, uintptr(len(values)), &handle)
	runtime.KeepAlive(buffers)
	runtime.KeepAlive(values)
	if err = d.nativeError(code); err != nil {
		return result, err
	}
	defer d.api.resultFree(handle)
	var rows, cols uintptr
	if err = d.nativeError(d.api.shape(handle, &rows, &cols, &result.AffectedRows)); err != nil {
		return result, err
	}
	result.Columns = make([]string, int(cols))
	result.Rows = make([][]any, 0, int(rows))
	for i := range result.Columns {
		var col nativeColumn
		if err = d.nativeError(d.api.column(handle, uintptr(i), &col)); err != nil {
			return Result{}, err
		}
		result.Columns[i] = string(unsafe.Slice(col.Name, col.Len))
	}
	for i := uintptr(0); i < rows; i++ {
		var row uintptr
		if err = d.nativeError(d.api.row(handle, i, &row)); err != nil {
			return Result{}, err
		}
		cells, readErr := d.readRow(row, cols)
		d.api.rowFree(row)
		if readErr != nil {
			return Result{}, readErr
		}
		result.Rows = append(result.Rows, cells)
	}
	return result, nil
}
func (d *DB) readRow(row, cols uintptr) ([]any, error) {
	cells := make([]any, int(cols))
	for j := range cells {
		var v nativeValue
		if err := d.api.check(d.api.rowValue(row, uintptr(j), &v)); err != nil {
			return nil, err
		}
		switch v.Tag {
		case 0:
		case 1:
			cells[j] = v.Integer
		case 2:
			cells[j] = v.Integer != 0
		case 3:
			cells[j] = v.Floating
		case 4:
			cells[j] = string(unsafe.Slice(v.Data, v.Len))
		case 5:
			cells[j] = append([]byte{}, unsafe.Slice(v.Data, v.Len)...)
		default:
			return nil, fmt.Errorf("unsupported OpenDB value tag %d", v.Tag)
		}
	}
	return cells, nil
}
func (d *DB) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.handle == 0 {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := d.handle
	d.handle = 0
	return d.api.check(d.api.close(h))
}

// Describe returns real native SELECT column names without scanning base data.
func (d *DB) Describe(query string, args ...any) (Result, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := d.usable(); err != nil {
		return Result{}, err
	}
	return d.call(d.api.describe, query, args)
}
func (d *DB) SetSequence(table string, sequence int64) error {
	if sequence < 0 || strings.ContainsRune(table, 0) {
		return errors.New("invalid OpenDB sequence")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := d.usable(); err != nil {
		return err
	}
	return d.nativeError(d.api.setSequence(d.handle, table, sequence))
}
func (d *DB) Backup(path string) error {
	if path == "" || strings.ContainsRune(path, 0) {
		return errors.New("invalid OpenDB backup path")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := d.usable(); err != nil {
		return err
	}
	return d.nativeError(d.api.backup(d.handle, path))
}

func (d *DB) Check() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := d.usable(); err != nil {
		return err
	}
	var pages uint64
	return d.nativeError(d.api.integrity(d.handle, &pages))
}

// RefreshColumnSnapshot explicitly publishes an analytical copy. The native
// engine accounts for subsequent append tails and bounded update overlays;
// unsupported mutations invalidate selection rather than return stale rows.
// Construction is synchronous maintenance and must not run in collection.
func (d *DB) RefreshColumnSnapshot(table string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := d.usable(); err != nil {
		return err
	}
	return d.nativeError(d.api.refreshColumns(d.handle, table))
}

// ReadSnapshot captures committed pages without holding the writer during reads.
func (d *DB) ReadSnapshot() (*DB, error) {
	return d.readSnapshot(0)
}

var errSnapshotBudget = errors.New("OpenDB is missing odb_read_snapshot_with_budget; install the matching libopendb_ffi before starting Plost")

func (d *DB) readSnapshot(budget uintptr) (*DB, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := d.usable(); err != nil {
		return nil, err
	}
	var handle uintptr
	var code int32
	if budget != 0 {
		if d.api.snapshotWithBudget == nil {
			return nil, errSnapshotBudget
		}
		code = d.api.snapshotWithBudget(d.handle, budget, &handle)
	} else {
		code = d.api.snapshot(d.handle, &handle)
	}
	if err := d.nativeError(code); err != nil {
		return nil, err
	}
	return &DB{api: d.api, handle: handle, path: d.path}, nil
}

// Identity pins a private migration candidate to its durable UUID/generation.
func (d *DB) Identity() (string, uint64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := d.usable(); err != nil {
		return "", 0, err
	}
	var info nativeInfo
	if err := d.nativeError(d.api.info(d.handle, &info)); err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%x", info.UUID), info.Generation, nil
}
