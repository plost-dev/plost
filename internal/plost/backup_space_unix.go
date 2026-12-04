//go:build darwin || linux

package plost

import (
	"context"
	"io"
	"math"
	"os"
	"syscall"
)

const backupDiskReserve int64 = 64 << 20

func backupEncryptedSize(size int64) int64 {
	frames := size/chunkSize + 1
	if size%chunkSize != 0 {
		frames++
	}
	if size < 0 || size > math.MaxInt64-28-frames*20 {
		return math.MaxInt64
	}
	return size + 28 + frames*20
}

func requireBackupSpace(dir string, bytes int64) error {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return safeError("无法检查备份目录的可用空间")
	}
	available := uint64(stat.Bavail) * uint64(stat.Bsize)
	if bytes < 0 || available < uint64(backupDiskReserve) || uint64(bytes) > available-uint64(backupDiskReserve) {
		return safeError("磁盘空间不足，请为备份、上传临时文件和恢复前快照腾出空间")
	}
	return nil
}

// Caller holds a.mu while consulting the current database.
func (a *App) backupDatabaseBytes(ctx context.Context) (int64, error) {
	if a.cfg.DatabaseEngine == "postgres" {
		var size int64
		err := a.db.QueryRowContext(ctx, "SELECT pg_database_size(current_database())").Scan(&size)
		return size, err
	}
	var pages, size int64
	if a.cfg.DatabaseEngine == "opendb" {
		err := a.db.QueryRowContext(ctx, "SELECT page_count,page_size FROM opendb_info()").Scan(&pages, &size)
		if err != nil {
			return 0, err
		}
		if pages < 0 || size <= 0 || pages > math.MaxInt64/size {
			return 0, safeError("数据库大小无效")
		}
		return pages * size, nil
	}
	if err := a.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
		return 0, err
	}
	if err := a.db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size); err != nil {
		return 0, err
	}
	if pages < 0 || size <= 0 || pages > math.MaxInt64/size {
		return 0, safeError("数据库大小无效")
	}
	return pages * size, nil
}

type backupContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r backupContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// Recheck while streaming, including unknown-length browser uploads. Keep enough
// space for the old database's safety snapshot, besides normal operation.
type backupSpaceWriter struct {
	file               *os.File
	dir                string
	reserve, remaining int64
}

func (w *backupSpaceWriter) Write(p []byte) (int, error) {
	if w.remaining < int64(len(p)) {
		const window int64 = 8 << 20
		if err := requireBackupSpace(w.dir, w.reserve+window+int64(len(p))); err != nil {
			return 0, err
		}
		w.remaining = window
	}
	n, err := w.file.Write(p)
	w.remaining -= int64(n)
	return n, err
}
