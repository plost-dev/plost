package plost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Opt-in: writes several GiB in temporary directories, using only synthetic data.
// PLOST_LARGE_BACKUP_TEST=1 go test ./internal/plost -run '^TestLargeBackupEndToEnd$' -count=1 -timeout=30m
func TestLargeBackupEndToEnd(t *testing.T) {
	if os.Getenv("PLOST_LARGE_BACKUP_TEST") != "1" {
		t.Skip("set PLOST_LARGE_BACKUP_TEST=1 to run the real >1 GiB backup test")
	}
	const rows = 144
	const blobBytes = 8 << 20
	const payloadBytes int64 = rows * blobBytes // 1,152 MiB of live data survives VACUUM.
	x := newTestApp(t)
	x.useProbes(&probeFakes{})
	x.client.Timeout = 0
	if err := requireBackupSpace(x.app.cfg.DataDir, 8<<30); err != nil {
		t.Fatal("the opt-in large backup test needs at least 8 GiB of free temporary disk space")
	}
	// Replace the test server before login, so sessions use the new host/port.
	// Its short ordinary deadlines must be overridden by every backup route.
	x.server.Close()
	var validateRequests, validateBytes, restoreRequests, restoreBytes atomic.Int64
	handler := x.app.Handler()
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/backup/validate":
			validateRequests.Add(1)
			r.Body = &largeBackupCountBody{ReadCloser: r.Body, bytes: &validateBytes}
		case "/api/backup/restore":
			restoreRequests.Add(1)
			r.Body = &largeBackupCountBody{ReadCloser: r.Body, bytes: &restoreBytes}
		}
		handler.ServeHTTP(w, r)
	}))
	s.Config.ReadTimeout, s.Config.WriteTimeout = time.Second, time.Second
	s.Start()
	t.Cleanup(s.Close)
	x.server = s
	x.setup(t)
	x.addSite(t, "large-backup.example.test")
	x.event(t, "large-backup.example.test", "large-backup-visitor-001", "/saved")
	a := x.app
	// All background network work remains disabled in this longer-running test.
	if _, err := a.db.Exec("INSERT INTO settings(key,value) VALUES('geoip_source','off') ON CONFLICT(key) DO UPDATE SET value='off'; UPDATE site_check_settings SET enabled=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("CREATE TABLE large_backup_fixture(id INTEGER PRIMARY KEY, marker TEXT NOT NULL, payload BLOB NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Log("creating 1,152 MiB of synthetic live SQLite data")
	for first := 1; first <= rows; first += 8 {
		tx, err := a.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for id := first; id < first+8; id++ {
			if _, err = tx.Exec("INSERT INTO large_backup_fixture(id,marker,payload) VALUES(?,?,zeroblob(?))", id, fmt.Sprintf("synthetic-%03d", id), blobBytes); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	a.mu.RLock()
	wantedVisitorSecret := append([]byte(nil), a.secret...)
	a.mu.RUnlock()
	var wantedEmail, wantedName, wantedPasswordHash string
	if err := a.db.QueryRow("SELECT email,name,password_hash FROM users WHERE id=1").Scan(&wantedEmail, &wantedName, &wantedPasswordHash); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	credentials := map[string]string{"password": testBackupPassword, "currentPassword": testPassword}
	t.Log("streaming the legacy POST download and authenticating every encrypted frame")
	legacy := filepath.Join(dir, "legacy.plostbk")
	legacyBytes := largeBackupDownload(t, x, "POST", "/api/backup", credentials, legacy)
	largeBackupVerifyFrames(t, legacy, payloadBytes)
	if err := os.Remove(legacy); err != nil {
		t.Fatal(err)
	}

	t.Log("preparing and streaming the native ticket download")
	var prepared struct{ DownloadURL string }
	if err := json.Unmarshal(x.call(t, "POST", "/api/backup/download", credentials, 200), &prepared); err != nil || !strings.HasPrefix(prepared.DownloadURL, "/api/backup/download/") {
		t.Fatal("native download did not return a local download ticket")
	}
	native := filepath.Join(dir, "native.plostbk")
	nativeBytes := largeBackupDownload(t, x, "GET", prepared.DownloadURL, nil, native)
	largeBackupVerifyFrames(t, native, payloadBytes)
	x.call(t, "GET", prepared.DownloadURL, nil, http.StatusGone)
	if nativeBytes <= 1<<30 || legacyBytes <= 1<<30 {
		t.Fatal("both HTTP paths must transfer an actual backup larger than 1 GiB")
	}

	// The database will roll back to its snapshot, while these installation keys
	// and the env file must keep their current values.
	const currentMapbox = "pk.synthetic-current-installation"
	currentGoogle := "AIza" + strings.Repeat("B", 35)
	const currentAccess, currentSecret = "synthetic-current-access", "synthetic-current-secret"
	env := filepath.Join(dir, "plost.env")
	envContents := []byte("PLOST_MAPBOX_TOKEN=" + currentMapbox + "\nPLOST_GOOGLE_MAPS_KEY=" + currentGoogle + "\nPLOST_BACKUP_ACCESS_KEY=" + currentAccess + "\nPLOST_BACKUP_SECRET_KEY=" + currentSecret + "\nPLOST_BACKUP_PASSWORD=" + testBackupPassword + "\n")
	if err := os.WriteFile(env, envContents, 0600); err != nil {
		t.Fatal(err)
	}
	a.keysMu.Lock()
	a.cfg.EnvFile, a.cfg.MapboxToken, a.cfg.GoogleMapsKey = env, currentMapbox, currentGoogle
	a.cfg.BackupAccessKey, a.cfg.BackupSecretKey, a.cfg.BackupPassword = currentAccess, currentSecret, testBackupPassword
	a.keysMu.Unlock()
	x.addSite(t, "after-large-backup.example.test")
	a.mu.Lock()
	changedSecret := bytes.Repeat([]byte{0xe1}, 32)
	_, mutationErr := a.db.Exec("UPDATE users SET name='Changed after snapshot' WHERE id=1; UPDATE large_backup_fixture SET marker='Changed after snapshot' WHERE id=1; DELETE FROM large_backup_fixture WHERE id=144; UPDATE site_check_settings SET enabled=0")
	if mutationErr == nil {
		_, mutationErr = a.db.Exec("UPDATE settings SET value=? WHERE key='visitor_secret'", hex.EncodeToString(changedSecret))
		a.secret = changedSecret
	}
	a.mu.Unlock()
	if mutationErr != nil {
		t.Fatal(mutationErr)
	}
	base, _ := url.Parse(x.server.URL)
	var oldSession *http.Cookie
	for _, cookie := range x.client.Jar.Cookies(base) {
		if cookie.Name == sessionCookie {
			copy := *cookie
			oldSession = &copy
		}
	}
	if oldSession == nil {
		t.Fatal("the fixture has no authenticated session")
	}

	t.Log("uploading once, validating, then restoring with only the validation ticket")
	validated := largeBackupUpload(t, x, native)
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	for name, value := range map[string]string{"validationToken": validated, "currentPassword": testPassword, "confirmation": "RESTORE"} {
		if err := mw.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	if form.Len() >= 4096 {
		t.Fatal("ticket-only restore unexpectedly contains a large body")
	}
	req := largeBackupRequest(t, x, "POST", "/api/backup/restore", &form)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := x.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var restored struct {
		OK           bool
		SafetyBackup string
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&restored)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || decodeErr != nil || !restored.OK || filepath.Base(restored.SafetyBackup) != restored.SafetyBackup || restored.SafetyBackup == "" {
		t.Fatal("ticket-only restore failed or returned no safety snapshot")
	}
	if validateRequests.Load() != 1 || validateBytes.Load() < nativeBytes || restoreRequests.Load() != 1 || restoreBytes.Load() >= 4096 {
		t.Fatal("restore uploaded the large backup again instead of consuming its validation ticket")
	}
	if err := os.Remove(native); err != nil {
		t.Fatal(err)
	}

	// Replay the actual old session independently of the browser deleting it.
	// Never print credentials, cookies, hashes, or the visitor secret.
	stale := largeBackupRequest(t, x, "GET", "/api/sites", nil)
	stale.AddCookie(oldSession)
	noJar := &http.Client{Transport: x.client.Transport}
	staleResponse, err := noJar.Do(stale)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, staleResponse.Body)
	staleResponse.Body.Close()
	if staleResponse.StatusCode != http.StatusUnauthorized {
		t.Fatal("the pre-restore session remained valid")
	}
	x.call(t, "POST", "/api/login", map[string]string{"email": wantedEmail, "password": testPassword}, 200)
	var email, name, passwordHash string
	if err := a.db.QueryRow("SELECT email,name,password_hash FROM users WHERE id=1").Scan(&email, &name, &passwordHash); err != nil || email != wantedEmail || name != wantedName || passwordHash != wantedPasswordHash {
		t.Fatal("restore did not preserve the snapshot's administrator")
	}
	a.mu.RLock()
	secretKept := bytes.Equal(a.secret, wantedVisitorSecret)
	a.mu.RUnlock()
	if !secretKept {
		t.Fatal("restore did not reload the snapshot's visitor secret")
	}
	var sites, events int
	if err := a.db.QueryRow("SELECT count(*) FROM sites").Scan(&sites); err != nil || sites != 1 {
		t.Fatal("restore did not recover the original sites")
	}
	if err := a.db.QueryRow("SELECT count(*) FROM events_v2 WHERE pathname='/saved'").Scan(&events); err != nil || events != 1 {
		t.Fatal("restore lost the saved visitor event")
	}
	checkRows, err := a.db.Query("SELECT id,marker,payload FROM large_backup_fixture ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	wantedDigest := sha256.Sum256(make([]byte, blobBytes))
	count := 0
	for checkRows.Next() {
		var id int
		var marker string
		var payload []byte
		if err := checkRows.Scan(&id, &marker, &payload); err != nil {
			checkRows.Close()
			t.Fatal(err)
		}
		count++
		if id != count || marker != fmt.Sprintf("synthetic-%03d", id) || len(payload) != blobBytes || sha256.Sum256(payload) != wantedDigest {
			checkRows.Close()
			t.Fatal("restored synthetic data failed its full-content checksum")
		}
	}
	rowsErr := checkRows.Err()
	checkRows.Close()
	if rowsErr != nil || count != rows {
		t.Fatal("restore lost synthetic rows")
	}
	a.keysMu.RLock()
	keysKept := a.cfg.MapboxToken == currentMapbox && a.cfg.GoogleMapsKey == currentGoogle && a.cfg.BackupAccessKey == currentAccess && a.cfg.BackupSecretKey == currentSecret && a.cfg.BackupPassword == testBackupPassword
	a.keysMu.RUnlock()
	afterEnv, err := os.ReadFile(env)
	if err != nil || !keysKept || !bytes.Equal(afterEnv, envContents) {
		t.Fatal("restore replaced current installation keys or the env file")
	}
	safety := filepath.Join(a.cfg.DataDir, "backups", restored.SafetyBackup)
	if err := validateDatabase(t.Context(), safety); err != nil {
		t.Fatal("the automatically retained safety snapshot is invalid")
	}
	safetyDB, err := openReader(safety)
	if err != nil {
		t.Fatal(err)
	}
	var safetyRows int
	var safetyMarker string
	err = safetyDB.QueryRow("SELECT count(*) FROM large_backup_fixture").Scan(&safetyRows)
	if err == nil {
		err = safetyDB.QueryRow("SELECT marker FROM large_backup_fixture WHERE id=1").Scan(&safetyMarker)
	}
	safetyDB.Close()
	if err != nil || safetyRows != rows-1 || safetyMarker != "Changed after snapshot" {
		t.Fatal("the safety snapshot does not preserve the replaced database")
	}
	if err := os.Remove(safety); err != nil {
		t.Fatal(err)
	}

	t.Log("creating a scheduled-path backup larger than 1 GiB")
	if _, err := a.db.Exec("UPDATE backup_settings SET cloud_enabled=0,keep=1,schedule='off' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	jobName, err := a.writeBackup(context.Background(), "large-fixture")
	if err != nil {
		t.Fatal("scheduled-path large backup failed:", err)
	}
	largeBackupVerifyFrames(t, filepath.Join(a.scheduledDir(), jobName), payloadBytes)
	t.Logf("legacy and native downloads transferred %d and %d bytes; restore reused one upload", legacyBytes, nativeBytes)
}

type largeBackupCountBody struct {
	io.ReadCloser
	bytes *atomic.Int64
}

func (r *largeBackupCountBody) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.bytes.Add(int64(n))
	return n, err
}

func largeBackupRequest(t *testing.T, x *testApp, method, path string, body io.Reader) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, x.server.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Origin", x.server.URL)
	r.Header.Set("X-Plost-Request", "1")
	return r
}

func largeBackupDownload(t *testing.T, x *testApp, method, path string, data any, destination string) int64 {
	t.Helper()
	var body io.Reader
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(encoded)
	}
	r := largeBackupRequest(t, x, method, path, body)
	if data != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := x.client.Do(r)
	if err != nil {
		t.Fatal("large backup HTTP download failed:", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength <= 1<<30 || resp.Header.Get("Content-Type") != "application/octet-stream" || resp.Header.Get("Content-Disposition") == "" {
		t.Fatalf("large download status=%d content-length=%d", resp.StatusCode, resp.ContentLength)
	}
	// Fill the server's socket buffer while the client deliberately crosses the
	// ordinary WriteTimeout. The route must keep this response alive.
	time.Sleep(1100 * time.Millisecond)
	f, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	n, copyErr := io.CopyBuffer(f, resp.Body, make([]byte, chunkSize))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n != resp.ContentLength {
		t.Fatalf("large download truncated: copied=%d expected=%d copy-error=%v close-error=%v", n, resp.ContentLength, copyErr, closeErr)
	}
	return n
}

type largeBackupByteCount int64

func (c *largeBackupByteCount) Write(p []byte) (int, error) {
	*c += largeBackupByteCount(len(p))
	return len(p), nil
}

func largeBackupVerifyFrames(t *testing.T, path string, minimum int64) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var plain largeBackupByteCount
	if err := decryptBackup(&plain, f, testBackupPassword); err != nil {
		t.Fatal("large backup authentication or final-frame validation failed:", err)
	}
	if int64(plain) < minimum {
		t.Fatal("VACUUM removed the fixture's size; this is not a >1 GiB backup test")
	}
}

func largeBackupUpload(t *testing.T, x *testApp, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	mw := multipart.NewWriter(writer)
	done := make(chan error, 1)
	go func() {
		write := func() error {
			for name, value := range map[string]string{"currentPassword": testPassword, "password": testBackupPassword} {
				if err := mw.WriteField(name, value); err != nil {
					return err
				}
			}
			part, err := mw.CreateFormFile("file", "synthetic-large.plostbk")
			if err != nil {
				return err
			}
			if _, err = io.CopyN(part, f, 1); err != nil {
				return err
			}
			// Once headers and the first byte are delivered, exceed ReadTimeout.
			time.Sleep(1100 * time.Millisecond)
			if _, err = io.CopyBuffer(part, f, make([]byte, chunkSize)); err != nil {
				return err
			}
			return mw.Close()
		}
		err := write()
		_ = writer.CloseWithError(err)
		done <- err
	}()
	r := largeBackupRequest(t, x, "POST", "/api/backup/validate", reader)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := x.client.Do(r)
	if err != nil {
		_ = reader.CloseWithError(err)
		<-done
		t.Fatal("streamed large upload failed:", err)
	}
	var result struct {
		OK              bool
		ValidationToken string
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result)
	resp.Body.Close()
	reader.Close()
	writeErr := <-done
	if resp.StatusCode != http.StatusOK || decodeErr != nil || writeErr != nil || !result.OK || result.ValidationToken == "" {
		t.Fatalf("large upload validation failed: status=%d decode-error=%v upload-error=%v", resp.StatusCode, decodeErr, writeErr)
	}
	return result.ValidationToken
}
