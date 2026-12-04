package plost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const backupTicketLifetime = 15 * time.Minute

type backupTicket struct {
	path, session, kind string
	epoch               uint64
	expires             time.Time
}

// Only authenticated backup operations opt out of the ordinary short request
// deadlines. Disconnecting or shutting down the app interrupts both disk and I/O.
func (a *App) backupAPI(fn endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		_, err := a.user(r)
		a.mu.RUnlock()
		if err != nil {
			writeError(w, failure(401, "请先登录"))
			return
		}
		a.jobsMu.Lock()
		if a.closing {
			a.jobsMu.Unlock()
			writeError(w, failure(503, "服务正在停止"))
			return
		}
		a.workers.Add(1)
		a.jobsMu.Unlock()
		defer a.workers.Done()
		ctx, cancel := context.WithCancel(r.Context())
		stopJob := context.AfterFunc(a.jobCtx, cancel)
		ctl := http.NewResponseController(w)
		_ = ctl.SetReadDeadline(time.Time{})
		_ = ctl.SetWriteDeadline(time.Time{})
		stopIO := context.AfterFunc(ctx, func() { _ = ctl.SetReadDeadline(time.Now()); _ = ctl.SetWriteDeadline(time.Now()) })
		defer func() { stopIO(); stopJob(); cancel() }()
		if err := fn(w, r.WithContext(ctx)); err != nil {
			var safe safeError
			if errors.As(err, &safe) {
				err = failure(400, safe.Error())
			}
			writeError(w, err)
		}
	}
}

func (a *App) backupUploadAPI(fn http.HandlerFunc) http.HandlerFunc {
	return a.backupAPI(func(w http.ResponseWriter, r *http.Request) error {
		if !a.restoreRunning.CompareAndSwap(false, true) {
			return failure(409, "已有备份校验或恢复正在执行，请稍后重试")
		}
		if a.umamiBusy() {
			a.restoreRunning.Store(false)
			return failure(409, "正在从 Umami 导入数据，请等导入结束后再恢复")
		}
		defer a.restoreRunning.Store(false)
		fn(w, r)
		return nil
	})
}

func backupSession(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(cookie.Value))
	return hex.EncodeToString(sum[:])
}

func (a *App) expireBackupTickets(now time.Time) {
	a.backupFilesMu.Lock()
	defer a.backupFilesMu.Unlock()
	for key, ticket := range a.backupFiles {
		if !now.Before(ticket.expires) {
			_ = os.Remove(ticket.path)
			delete(a.backupFiles, key)
		}
	}
}

func (a *App) clearBackupTickets() {
	a.backupFilesMu.Lock()
	defer a.backupFilesMu.Unlock()
	for key, ticket := range a.backupFiles {
		_ = os.Remove(ticket.path)
		delete(a.backupFiles, key)
	}
}

func (a *App) newBackupTicket(r *http.Request, path, kind string) (string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if _, err := a.user(r); err != nil {
		return "", failure(401, "请重新登录")
	}
	a.backupFilesMu.Lock()
	defer a.backupFilesMu.Unlock()
	if a.backupFiles == nil {
		a.backupFiles = make(map[string]backupTicket)
	}
	// At most one pending file of each kind; a new request replaces its predecessor.
	for key, ticket := range a.backupFiles {
		if ticket.kind == kind || !time.Now().Before(ticket.expires) {
			_ = os.Remove(ticket.path)
			delete(a.backupFiles, key)
		}
	}
	key := randomHex(32)
	a.backupFiles[key] = backupTicket{path: path, session: backupSession(r), kind: kind, epoch: a.epoch, expires: time.Now().Add(backupTicketLifetime)}
	return key, nil
}

func (a *App) takeBackupTicket(r *http.Request, key, kind string) (string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if _, err := a.user(r); err != nil {
		return "", failure(401, "请重新登录")
	}
	a.backupFilesMu.Lock()
	defer a.backupFilesMu.Unlock()
	ticket, ok := a.backupFiles[key]
	if !ok || ticket.kind != kind || ticket.session != backupSession(r) {
		return "", failure(410, "备份请求已过期，请重新操作")
	}
	delete(a.backupFiles, key)
	if !time.Now().Before(ticket.expires) || ticket.epoch != a.epoch {
		_ = os.Remove(ticket.path)
		return "", failure(410, "备份请求已过期，请重新操作")
	}
	return ticket.path, nil
}

func (a *App) prepareBackupDownload(w http.ResponseWriter, r *http.Request) error {
	if !a.beginBackup() {
		return failure(409, string(errBackupBusy))
	}
	defer a.backupRunning.Store(false)
	path, password, err := a.createDownloadSnapshot(w, r)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if err = requireBackupSpace(a.cfg.DataDir, backupEncryptedSize(info.Size())); err != nil {
		return err
	}
	file, err := temporaryPath(a.cfg.DataDir, ".backup-download-*.plostbk")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(file)
		}
	}()
	if err = encryptFile(r.Context(), path, file, password); err != nil {
		return err
	}
	token, err := a.newBackupTicket(r, file, "download")
	if err != nil {
		return err
	}
	keep = true
	return jsonResponse(w, map[string]string{"downloadUrl": "/api/backup/download/" + token})
}

func (a *App) downloadPreparedBackup(w http.ResponseWriter, r *http.Request) error {
	path, err := a.takeBackupTicket(r, r.PathValue("token"), "download")
	if err != nil {
		return err
	}
	defer os.Remove(path)
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="plost-go-`+time.Now().UTC().Format("20060102T150405Z")+`.plostbk"`)
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	// A failed connection must truncate the download, never append a JSON error.
	_, err = io.Copy(w, backupContextReader{r.Context(), f})
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	return nil
}

func cleanupBackupTemporaryFiles(dir string) {
	for _, pattern := range []string{".backup-upload-*", ".backup-download-*", ".restore-*.db"} {
		paths, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, p := range paths {
			_ = os.Remove(p)
		}
	}
}
