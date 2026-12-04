package plost

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

type nativeVerificationCookie struct{ Token, Host string }

// This root-operated deployment check creates only its own short-lived session.
// The token is written to a mode-600 file, never returned in logs or arguments.
func CreateNativeVerificationSession(ctx context.Context, target, library, host, cookiePath string) error {
	if host == "" || strings.ContainsAny(host, "\r\n /;") {
		return errors.New("invalid verification host")
	}
	dir, err := os.Stat(filepath.Dir(cookiePath))
	if err != nil {
		return err
	}
	if dir.Mode().Perm()&0077 != 0 {
		return errors.New("verification cookie requires a private directory")
	}
	if _, err = os.Lstat(cookiePath); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lock, err := lockDirectory(filepath.Dir(target))
	if err != nil {
		return err
	}
	defer unlockDirectory(lock)
	db, err := opendb.OpenSQL(library, target, false)
	if err != nil {
		return err
	}
	defer db.Close()
	random := make([]byte, 32)
	if _, err = rand.Read(random); err != nil {
		return err
	}
	token := hex.EncodeToString(random)
	if _, err = db.ExecContext(ctx, "INSERT INTO sessions(token_hash,user_id,host,expires,pending) VALUES(?,1,?,?,0)", digest(token), host, time.Now().Add(20*time.Minute).Unix()); err != nil {
		return err
	}
	if err = writePrivateMigrationJSON(cookiePath, nativeVerificationCookie{token, host}); err != nil {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM sessions WHERE token_hash=?", digest(token))
		return err
	}
	return nil
}

// VerifyServedNativeReport compares the actual authenticated HTTP response with
// SQLite. Use a closed historical range so normal new collection cannot alter it.
func VerifyServedNativeReport(ctx context.Context, source, baseURL, domain, cookiePath, query string) (NativeReportAudit, error) {
	var out NativeReportAudit
	endpoint, err := url.Parse(baseURL)
	if err != nil {
		return out, err
	}
	if endpoint.Scheme != "http" || (endpoint.Hostname() != "127.0.0.1" && endpoint.Hostname() != "localhost" && endpoint.Hostname() != "::1") {
		return out, errors.New("verification endpoint must be loopback HTTP")
	}
	b, err := os.ReadFile(cookiePath)
	if err != nil {
		return out, err
	}
	var cookie nativeVerificationCookie
	if err = json.Unmarshal(b, &cookie); err != nil {
		return out, err
	}
	if cookie.Token == "" || strings.ContainsAny(cookie.Host, "\r\n") {
		return out, errors.New("invalid private verification session")
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		return out, err
	}
	if q.Get("period") != "yesterday" && q.Get("period") != "last_month" {
		return out, errors.New("HTTP verification requires yesterday or last_month")
	}
	src, err := readOnlyAuditDB(source)
	if err != nil {
		return out, err
	}
	defer src.Close()
	src.SetMaxOpenConns(readerConns())
	src.SetMaxIdleConns(readerConns())
	site, err := readSite(ctx, src, domain)
	if err != nil {
		return out, err
	}
	rng, err := parseRangeAt(q, site.Timezone, time.Now())
	if err != nil {
		return out, err
	}
	lite := &App{db: src, rdb: src, cfg: Config{DatabaseEngine: "sqlite"}}
	referenceCtx, cancelReference := context.WithTimeout(ctx, nativeReferenceTimeout(ctx))
	referenceStarted := time.Now()
	expected, err := lite.computeReport(referenceCtx, site, rng, q)
	var frozenAtUnix int64
	var frozenExpected map[string]any
	if err == nil {
		err = src.QueryRowContext(referenceCtx, "SELECT COALESCE(MAX(timestamp),1) FROM events_v2 WHERE site_id=?", site.ID).Scan(&frozenAtUnix)
	}
	if frozenAtUnix < 1 {
		frozenAtUnix = 1
	}
	if err == nil && frozenAtUnix > time.Now().Unix() {
		err = errors.New("frozen source has future event timestamps")
	}
	if err == nil {
		frozenRange, e := parseRangeAt(q, site.Timezone, time.Unix(frozenAtUnix, 0))
		if e != nil {
			err = e
		} else {
			frozenExpected, err = lite.selectedReportDetails(referenceCtx, site, frozenRange.asOf(time.Unix(frozenAtUnix, 0)), q, map[string]bool{"heatmap": true}, time.Unix(frozenAtUnix, 0), nil)
		}
	}
	referenceElapsed := time.Since(referenceStarted)
	cancelReference()
	if err != nil {
		return out, err
	}
	endpoint.Path = "/api/sites/" + domain + "/report"
	endpoint.RawQuery = q.Encode()
	servedCtx, cancelServed := context.WithTimeout(ctx, reportComputeMax+10*time.Second)
	defer cancelServed()
	req, err := http.NewRequestWithContext(servedCtx, "GET", endpoint.String(), nil)
	if err != nil {
		return out, err
	}
	req.Host = cookie.Host
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie.Token})
	client := &http.Client{Timeout: reportComputeMax + 10*time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	servedStarted := time.Now()
	var res *http.Response
	for {
		res, err = client.Do(req)
		if err != nil {
			return out, err
		}
		if res.StatusCode != http.StatusServiceUnavailable {
			break
		}
		// The existing legacy full-report route returns 503 while a cold
		// historical cache is filling. Wait for that same bounded computation;
		// do not change application deadlines or treat an incomplete body as data.
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 8192))
		res.Body.Close()
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-servedCtx.Done():
			timer.Stop()
			return out, servedCtx.Err()
		case <-timer.C:
		}
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return out, fmt.Errorf("served report status %d", res.StatusCode)
	}
	var actual Report
	if err = json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&actual); err != nil {
		return out, err
	}
	// The legacy complete report's heatmap is always the current seven days,
	// even for a closed historical period. Audit it separately through the real
	// authenticated parts endpoint at the stopped source's last event timestamp.
	// Normal post-cutover collection must not masquerade as a migration mismatch.
	partQuery, _ := url.ParseQuery(q.Encode())
	partQuery.Set("parts", "heatmap")
	partQuery.Set("asOf", strconv.FormatInt(frozenAtUnix, 10))
	partURL := *endpoint
	partURL.Path = "/api/sites/" + domain + "/parts"
	partURL.RawQuery = partQuery.Encode()
	partReq, err := http.NewRequestWithContext(servedCtx, "GET", partURL.String(), nil)
	if err != nil {
		return out, err
	}
	partReq.Host = cookie.Host
	partReq.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie.Token})
	partRes, err := client.Do(partReq)
	if err != nil {
		return out, err
	}
	defer partRes.Body.Close()
	if partRes.StatusCode != http.StatusOK {
		return out, fmt.Errorf("served frozen heatmap status %d", partRes.StatusCode)
	}
	var partActual struct {
		Details map[string]any `json:"details"`
	}
	if err = json.NewDecoder(io.LimitReader(partRes.Body, 32<<20)).Decode(&partActual); err != nil {
		return out, err
	}
	fx, err := json.Marshal(frozenExpected)
	if err != nil {
		return out, err
	}
	fy, err := json.Marshal(partActual.Details)
	if err != nil {
		return out, err
	}
	var fa, fb any
	if err = json.Unmarshal(fx, &fa); err != nil {
		return out, err
	}
	if err = json.Unmarshal(fy, &fb); err != nil {
		return out, err
	}
	if err = compareReportValues("servedFrozenHeatmap", fa, fb); err != nil {
		return out, err
	}
	for _, r := range []*Report{&expected, &actual} {
		r.Overview.Online = 0
		r.Previous.Online = 0
		r.Live = nil
		r.LiveRegions = nil
		r.LivePoints = nil
		delete(r.Details, "heatmapHour")
		delete(r.Details, "heatmap")
		delete(r.Details, "heatmapDays")
		// Browser map credentials come from the running service's environment,
		// which the isolated SQLite reference deliberately does not load. They
		// are deployment configuration, not statistical results.
		delete(r.Details, "mapboxToken")
		delete(r.Details, "googleMapsKey")
	}
	x, err := json.Marshal(expected)
	if err != nil {
		return out, err
	}
	y, err := json.Marshal(actual)
	if err != nil {
		return out, err
	}
	var a, c any
	if err = json.Unmarshal(x, &a); err != nil {
		return out, err
	}
	if err = json.Unmarshal(y, &c); err != nil {
		return out, err
	}
	if err = compareReportValues("servedReport", a, c); err != nil {
		return out, err
	}
	return NativeReportAudit{FrozenHeatmapVerified: true, FrozenHeatmapCutoffUnix: frozenAtUnix, SiteID: site.ID, Query: query, Visitors: actual.Overview.Visitors, Visits: actual.Overview.Visits, Pageviews: actual.Overview.Pageviews, SQLiteReferenceMilliseconds: referenceElapsed.Milliseconds(), OpenDBMilliseconds: time.Since(servedStarted).Milliseconds()}, nil
}
