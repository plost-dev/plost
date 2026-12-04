package plost

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func prepareTicketBackup(t *testing.T, x *testApp) (string, string) {
	t.Helper()
	var result struct{ DownloadURL string }
	body := x.call(t, "POST", "/api/backup/download", map[string]string{
		"currentPassword": testPassword, "password": testBackupPassword,
	}, http.StatusOK)
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal("prepare did not return a JSON download URL")
	}
	parsed, err := url.Parse(result.DownloadURL)
	const prefix = "/api/backup/download/"
	if err != nil || parsed.IsAbs() || parsed.RawQuery != "" || parsed.Fragment != "" || !strings.HasPrefix(parsed.Path, prefix) {
		t.Fatal("prepare returned an unexpected download destination")
	}
	token := strings.TrimPrefix(parsed.Path, prefix)
	if token == "" || strings.Contains(token, "/") {
		t.Fatal("prepare returned no usable download ticket")
	}
	return parsed.Path, token
}

func inspectBackupTicket(t *testing.T, a *App, token string) backupTicket {
	t.Helper()
	a.backupFilesMu.Lock()
	defer a.backupFilesMu.Unlock()
	ticket, ok := a.backupFiles[token]
	if !ok {
		t.Fatal("expected a pending backup ticket")
	}
	return ticket
}

func getTicketBackup(t *testing.T, x *testApp, path string, expected int) (http.Header, []byte) {
	t.Helper()
	// Native downloads have the session cookie but no custom request header.
	resp, err := x.client.Get(x.server.URL + path)
	if err != nil {
		t.Fatal("backup download request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal("backup download was truncated")
	}
	if resp.StatusCode != expected {
		t.Fatalf("backup download status = %d, want %d", resp.StatusCode, expected)
	}
	return resp.Header, body
}

func postTicketRestore(t *testing.T, x *testApp, token, password string, expected int) []byte {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for name, value := range map[string]string{
		"validationToken": token, "currentPassword": password, "confirmation": "RESTORE",
	} {
		if err := w.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if body.Len() > 1024 {
		t.Fatal("ticket restore unexpectedly includes a large request body")
	}
	req, err := http.NewRequest("POST", x.server.URL+"/api/backup/restore", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-Plost-Request", "1")
	req.Header.Set("Origin", x.server.URL)
	resp, err := x.client.Do(req)
	if err != nil {
		t.Fatal("ticket restore request failed")
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != expected {
		t.Fatalf("ticket restore status = %d, want %d", resp.StatusCode, expected)
	}
	return out
}

func anotherBackupSession(t *testing.T, x *testApp) *testApp {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	other := &testApp{x.app, x.server, &http.Client{Jar: jar, Timeout: 15 * time.Second}}
	other.call(t, "POST", "/api/login", map[string]string{"email": "owner@example.test", "password": testPassword}, http.StatusOK)
	return other
}

func backupTicketRequest(t *testing.T, x *testApp) *http.Request {
	t.Helper()
	req, err := http.NewRequest("GET", x.server.URL+"/api/backup/local", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range x.client.Jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}
	return req
}

func requireBackupTicketRemoved(t *testing.T, a *App, token, path string) {
	t.Helper()
	a.backupFilesMu.Lock()
	_, exists := a.backupFiles[token]
	a.backupFilesMu.Unlock()
	if exists {
		t.Error("used or expired backup ticket is still pending")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("used or expired backup temporary file was not removed")
	}
}

func TestBackupTicketPreparedDownloadSessionAndSingleUse(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "saved.example")
	path, token := prepareTicketBackup(t, x)
	ticket := inspectBackupTicket(t, x.app, token)
	if info, err := os.Stat(ticket.path); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("prepared backup is missing or accessible to other OS users")
	}
	other := anotherBackupSession(t, x)
	getTicketBackup(t, other, path, http.StatusGone)
	if inspectBackupTicket(t, x.app, token).path != ticket.path {
		t.Fatal("another session changed the owner's ticket")
	}
	// Wrong-kind redemption does not consume the owner's download ticket.
	postTicketRestore(t, x, token, testPassword, http.StatusGone)
	inspectBackupTicket(t, x.app, token)
	headers, encrypted := getTicketBackup(t, x, path, http.StatusOK)
	if headers.Get("Content-Type") != "application/octet-stream" || !strings.Contains(headers.Get("Content-Disposition"), "attachment;") {
		t.Fatal("prepared response is not a native downloadable attachment")
	}
	if headers.Get("Content-Length") != strconv.Itoa(len(encrypted)) || !bytes.HasPrefix(encrypted, []byte(backupMagic)) {
		t.Fatal("prepared backup length or format is invalid")
	}
	var plain bytes.Buffer
	if err := decryptBackup(&plain, bytes.NewReader(encrypted), testBackupPassword); err != nil {
		t.Fatal("prepared backup could not be decrypted")
	}
	snapshot := filepath.Join(t.TempDir(), "downloaded.db")
	if err := os.WriteFile(snapshot, plain.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := validateDatabase(t.Context(), snapshot); err != nil {
		t.Fatal("prepared download did not contain a restorable database")
	}
	requireBackupTicketRemoved(t, x.app, token, ticket.path)
	getTicketBackup(t, x, path, http.StatusGone)
}

func TestBackupTicketExpiryRemovesTemporaryFile(t *testing.T) {
	for _, cleanup := range []string{"request", "janitor"} {
		t.Run(cleanup, func(t *testing.T) {
			x := newTestApp(t)
			x.setup(t)
			path, token := prepareTicketBackup(t, x)
			ticket := inspectBackupTicket(t, x.app, token)
			x.app.backupFilesMu.Lock()
			expired := x.app.backupFiles[token]
			expired.expires = time.Now().Add(-time.Second)
			x.app.backupFiles[token] = expired
			x.app.backupFilesMu.Unlock()
			if cleanup == "janitor" {
				x.app.expireBackupTickets(time.Now())
			}
			getTicketBackup(t, x, path, http.StatusGone)
			requireBackupTicketRemoved(t, x.app, token, ticket.path)
		})
	}
}

func TestBackupTicketRestoreWithoutReuploadAndPasswordRetry(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "saved.example")
	backup := backupForRestore(t, x)
	var validated struct{ ValidationToken string }
	if err := json.Unmarshal(x.upload(t, "/api/backup/validate", backup, "", http.StatusOK), &validated); err != nil || validated.ValidationToken == "" {
		t.Fatal("validation did not return a staged restore ticket")
	}
	token := validated.ValidationToken
	ticket := inspectBackupTicket(t, x.app, token)
	if paths, err := filepath.Glob(filepath.Join(x.app.cfg.DataDir, ".backup-upload-*")); err != nil || len(paths) != 0 {
		t.Fatal("validation retained the encrypted upload after staging the database")
	}
	other := anotherBackupSession(t, x)
	postTicketRestore(t, other, token, testPassword, http.StatusGone)
	inspectBackupTicket(t, x.app, token)
	postTicketRestore(t, x, token, "incorrect-current-password", http.StatusBadRequest)
	inspectBackupTicket(t, x.app, token)
	if _, err := os.Stat(ticket.path); err != nil {
		t.Fatal("incorrect current password consumed the validated database")
	}
	// A pending download must also become unusable after changing databases.
	oldDownloadPath, oldDownloadToken := prepareTicketBackup(t, x)
	oldDownload := inspectBackupTicket(t, x.app, oldDownloadToken)
	x.addSite(t, "after-snapshot.example")
	postTicketRestore(t, x, token, testPassword, http.StatusOK)
	requireBackupTicketRemoved(t, x.app, token, ticket.path)
	requireBackupTicketRemoved(t, x.app, oldDownloadToken, oldDownload.path)
	x.call(t, "GET", "/api/sites", nil, http.StatusUnauthorized)
	x.call(t, "POST", "/api/login", map[string]string{"email": "owner@example.test", "password": testPassword}, http.StatusOK)
	var sites []struct{ Site Site }
	if err := json.Unmarshal(x.call(t, "GET", "/api/sites", nil, http.StatusOK), &sites); err != nil || len(sites) != 1 || sites[0].Site.Domain != "saved.example" {
		t.Fatal("ticket restore did not use the earlier validated snapshot")
	}
	postTicketRestore(t, x, token, testPassword, http.StatusGone)
	getTicketBackup(t, x, oldDownloadPath, http.StatusGone)
}

func TestBackupTicketRejectsPreviousDatabaseEpoch(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	path := filepath.Join(x.app.cfg.DataDir, ".restore-epoch.db")
	if err := os.WriteFile(path, []byte("test-only-staged-data"), 0600); err != nil {
		t.Fatal(err)
	}
	req := backupTicketRequest(t, x)
	token, err := x.app.newBackupTicket(req, path, "restore")
	if err != nil {
		t.Fatal("could not stage epoch test ticket")
	}
	x.app.mu.Lock()
	x.app.epoch++
	x.app.mu.Unlock()
	_, err = x.app.takeBackupTicket(req, token, "restore")
	var apiErr *apiError
	if !errors.As(err, &apiErr) || apiErr.status != http.StatusGone {
		t.Fatal("ticket from the previous database epoch was accepted")
	}
	requireBackupTicketRemoved(t, x.app, token, path)
}

func TestBackupTicketCloseCleansPendingTemporaryFiles(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	req := backupTicketRequest(t, x)
	tickets := make(map[string]string)
	for _, kind := range []string{"download", "restore"} {
		path := filepath.Join(x.app.cfg.DataDir, ".backup-"+kind+"-close-test")
		if err := os.WriteFile(path, []byte("test-only-staged-data"), 0600); err != nil {
			t.Fatal(err)
		}
		token, err := x.app.newBackupTicket(req, path, kind)
		if err != nil {
			t.Fatal("could not stage shutdown test ticket")
		}
		tickets[token] = path
	}
	keep := filepath.Join(x.app.cfg.DataDir, "unrelated-note.txt")
	if err := os.WriteFile(keep, []byte("keep this file"), 0600); err != nil {
		t.Fatal(err)
	}
	x.server.Close()
	if err := x.app.Close(); err != nil {
		t.Fatal(err)
	}
	for token, path := range tickets {
		requireBackupTicketRemoved(t, x.app, token, path)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("shutdown deleted an unrelated file")
	}
}
