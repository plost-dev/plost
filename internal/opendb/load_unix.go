//go:build (darwin || linux) && (amd64 || arm64)

package opendb

import (
	"errors"
	"fmt"
	"github.com/ebitengine/purego"
	"path/filepath"
	"strings"
	"sync"
)

var libraries = struct {
	sync.Mutex
	entries map[string]*api
}{entries: make(map[string]*api)}

func load(path string) (*api, error) {
	if path == "" || strings.ContainsRune(path, 0) {
		return nil, errors.New("set an explicit OpenDB shared-library path")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	libraries.Lock()
	defer libraries.Unlock()
	if a := libraries.entries[path]; a != nil {
		return a, nil
	}
	h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, fmt.Errorf("load OpenDB library: %w", err)
	}
	a := new(api)
	bindings := []struct {
		name   string
		target any
	}{
		{"odb_create", &a.create}, {"odb_read_snapshot", &a.snapshot}, {"odb_open", &a.open}, {"odb_close", &a.close},
		{"odb_refresh_column_snapshot", &a.refreshColumns},
		{"odb_begin", &a.begin}, {"odb_commit", &a.commit}, {"odb_rollback", &a.rollback},
		{"odb_describe", &a.describe}, {"odb_execute_stream", &a.stream}, {"odb_execute_stream_spill", &a.streamSpill}, {"odb_cancellation_create", &a.cancelCreate}, {"odb_cancellation_cancel", &a.cancel}, {"odb_cancellation_free", &a.cancelFree}, {"odb_set_sql_sequence", &a.setSequence}, {"odb_backup", &a.backup}, {"odb_check", &a.integrity},
		{"odb_execute", &a.execute}, {"odb_info", &a.info}, {"odb_result_shape", &a.shape},
		{"odb_result_column", &a.column}, {"odb_result_row", &a.row}, {"odb_row_value", &a.rowValue},
		{"odb_row_free", &a.rowFree}, {"odb_result_free", &a.resultFree}, {"odb_error_message", &a.errorMessage},
	}
	for _, b := range bindings {
		sym, err := purego.Dlsym(h, b.name)
		if err != nil {
			purego.Dlclose(h)
			return nil, fmt.Errorf("OpenDB ABI is missing %s: %w", b.name, err)
		}
		purego.RegisterFunc(b.target, sym)
	}
	// Optional batch/open-options accessors keep older, format-compatible native libraries usable.
	if sym, err := purego.Dlsym(h, "odb_result_values"); err == nil {
		purego.RegisterFunc(&a.resultValues, sym)
	}
	if sym, err := purego.Dlsym(h, "odb_create_with_options"); err == nil {
		purego.RegisterFunc(&a.createWithOptions, sym)
	}
	if sym, err := purego.Dlsym(h, "odb_open_with_options"); err == nil {
		purego.RegisterFunc(&a.openWithOptions, sym)
	}
	if sym, err := purego.Dlsym(h, "odb_read_snapshot_with_budget"); err == nil {
		purego.RegisterFunc(&a.snapshotWithBudget, sym)
	}
	// Keep registered function pointers valid for the process lifetime. Loading
	// the same path is cached, so opening many databases does not leak dlopen refs.
	libraries.entries[path] = a
	return a, nil
}
