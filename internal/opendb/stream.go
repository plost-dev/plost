package opendb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

// Pointer-free ABI layout. The callback context is an integer registry key.
type nativeStreamOptions struct{ BatchRows, MemoryBudget, MaxBufferedRows, Cancellation, Callback, Context uintptr }
type streamCall struct {
	mu     sync.Mutex
	db     *DB
	ctx    context.Context
	accept func(Result) bool
	err    error
}

var streamCalls = struct {
	sync.Mutex
	calls map[uintptr]*streamCall
}{calls: map[uintptr]*streamCall{}}
var streamIDs atomic.Uint64
var callbackOnce sync.Once
var streamCallback uintptr

// Stream owns the native handle throughout its callbacks. Each batch is copied
// to Go-owned values before accept returns. A false accept stops successfully.
func (d *DB) Stream(ctx context.Context, query string, args []any, accept func(Result) bool) error {
	return d.streamWithOptions(ctx, query, args, accept, "")
}
func (d *DB) StreamSpill(ctx context.Context, query string, args []any, accept func(Result) bool) error {
	dir, err := os.MkdirTemp(filepath.Dir(d.path), ".opendb-query-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	return d.streamWithOptions(ctx, query, args, accept, dir)
}

type nativeSpillOptions struct {
	Directory  *byte
	MaxBytes   uint64
	MergeFanIn uintptr
}

func (d *DB) streamWithOptions(ctx context.Context, query string, args []any, accept func(Result) bool, spillDir string) error {
	if accept == nil {
		return errors.New("missing OpenDB stream callback")
	}
	if strings.ContainsRune(query, 0) {
		return errors.New("NUL in OpenDB SQL")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := d.usable(); err != nil {
		return err
	}
	values, buffers, err := encode(args)
	if err != nil {
		return err
	}
	var ptr *nativeValue
	if len(values) > 0 {
		ptr = &values[0]
	}
	callbackOnce.Do(func() { streamCallback = newStreamCallback(streamReceive) })
	id := uintptr(streamIDs.Add(1))
	call := &streamCall{db: d, ctx: ctx, accept: accept}
	streamCalls.Lock()
	streamCalls.calls[id] = call
	streamCalls.Unlock()
	defer func() { streamCalls.Lock(); delete(streamCalls.calls, id); streamCalls.Unlock() }()
	var token uintptr
	if err = d.api.check(d.api.cancelCreate(&token)); err != nil {
		return err
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			runtime.LockOSThread()
			d.api.cancel(token)
			runtime.UnlockOSThread()
		case <-stop:
		}
	}()
	options := nativeStreamOptions{BatchRows: 128, MemoryBudget: 1024 << 20, MaxBufferedRows: 8000000, Cancellation: token, Callback: streamCallback, Context: id}
	var delivered uint64
	var code int32
	var directory []byte
	if spillDir == "" {
		code = d.api.stream(d.handle, query, ptr, uintptr(len(values)), &options, &delivered)
	} else {
		directory = append([]byte(spillDir), 0)
		spill := nativeSpillOptions{Directory: &directory[0], MaxBytes: 4 << 30, MergeFanIn: 8}
		options.MemoryBudget = 64 << 20
		code = d.api.streamSpill(d.handle, query, ptr, uintptr(len(values)), &options, &spill, &delivered)
		runtime.KeepAlive(spill)
	}
	runtime.KeepAlive(directory)
	nativeErr := d.nativeError(code) // Copy thread-local error before freeing the token.
	close(stop)
	<-stopped
	freeErr := d.api.check(d.api.cancelFree(token))
	runtime.KeepAlive(values)
	runtime.KeepAlive(buffers)
	runtime.KeepAlive(options)
	if nativeErr != nil {
		if code == 7 && ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.Join(nativeErr, freeErr)
	}
	call.mu.Lock()
	receiveErr := call.err
	call.mu.Unlock()
	if receiveErr != nil {
		return errors.Join(receiveErr, freeErr)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return freeErr
}
func streamReceive(contextID, result uintptr) (status uintptr) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	streamCalls.Lock()
	call := streamCalls.calls[contextID]
	streamCalls.Unlock()
	if call == nil {
		return 1
	}
	defer func() {
		if p := recover(); p != nil {
			call.setErr(errors.New("OpenDB stream receiver panicked"))
			status = 1
		}
	}()
	if err := call.ctx.Err(); err != nil {
		call.setErr(err)
		return 1
	}
	var rows, cols uintptr
	var affected uint64
	if err := call.db.api.check(call.db.api.shape(result, &rows, &cols, &affected)); err != nil {
		call.setErr(err)
		return 1
	}
	batch := Result{Rows: make([][]any, 0, int(rows))}
	if call.db.api.resultValues != nil && cols > 0 && cols <= 65536 {
		batchRows := uintptr(65536) / cols
		for first := uintptr(0); first < rows; first += batchRows {
			n := rows - first
			if n > batchRows {
				n = batchRows
			}
			cells := make([]nativeValue, int(n*cols))
			if err := call.db.api.check(call.db.api.resultValues(result, first, n, &cells[0], uintptr(len(cells)))); err != nil {
				call.setErr(err)
				return 1
			}
			for i := uintptr(0); i < n; i++ {
				values := make([]any, int(cols))
				for j := range values {
					v := cells[i*cols+uintptr(j)]
					switch v.Tag {
					case 0:
					case 1:
						values[j] = v.Integer
					case 2:
						values[j] = v.Integer != 0
					case 3:
						values[j] = v.Floating
					case 4:
						values[j] = string(unsafe.Slice(v.Data, v.Len))
					case 5:
						values[j] = append([]byte{}, unsafe.Slice(v.Data, v.Len)...)
					default:
						call.setErr(fmt.Errorf("unsupported OpenDB value tag %d", v.Tag))
						return 1
					}
				}
				batch.Rows = append(batch.Rows, values)
			}
		}
		if !call.accept(batch) {
			return 1
		}
		return 0
	}
	for i := uintptr(0); i < rows; i++ {
		var row uintptr
		if err := call.db.api.check(call.db.api.row(result, i, &row)); err != nil {
			call.setErr(err)
			return 1
		}
		values, err := call.db.readRow(row, cols)
		call.db.api.rowFree(row)
		if err != nil {
			call.setErr(err)
			return 1
		}
		batch.Rows = append(batch.Rows, values)
	}
	if !call.accept(batch) {
		return 1
	}
	return 0
}

func (c *streamCall) setErr(err error) { c.mu.Lock(); c.err = err; c.mu.Unlock() }
