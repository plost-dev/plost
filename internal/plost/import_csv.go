package plost

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	csvMaxBytes    = 10 << 20
	csvMaxRows     = 100_000
	csvBatchEvents = 500
)

type csvEventRow struct {
	ev       Event
	sourceID string
}

func readCSVImportPayload(w http.ResponseWriter, r *http.Request) (domain, csvData string, err error) {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if ct == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, csvMaxBytes+1<<20)
		if err := r.ParseMultipartForm(csvMaxBytes); err != nil {
			return "", "", failure(400, "上传文件格式无效或超过 10 MB")
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		domain, normErr := normalizeDomain(r.FormValue("domain"))
		if normErr != nil || domain == "" {
			return "", "", failure(400, "请选择目标站点")
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return "", "", failure(400, "请选择要导入的 CSV 文件")
		}
		defer file.Close()
		b, err := io.ReadAll(io.LimitReader(file, csvMaxBytes+1))
		if err != nil {
			return "", "", failure(400, "读取 CSV 文件失败")
		}
		if len(b) > csvMaxBytes {
			return "", "", failure(413, "CSV 文件不能超过 10 MB")
		}
		return domain, string(b), nil
	}

	r.Body = http.MaxBytesReader(w, r.Body, csvMaxBytes+2<<20)
	var in struct {
		Domain string `json:"domain"`
		CSV    string `json:"csv"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return "", "", failure(400, "请求格式无效或超过 10 MB")
	}
	if d.Decode(new(any)) != io.EOF {
		return "", "", failure(400, "请求格式无效")
	}
	if len(in.CSV) > csvMaxBytes {
		return "", "", failure(413, "CSV 内容不能超过 10 MB")
	}
	normDomain, err := normalizeDomain(in.Domain)
	if err != nil || normDomain == "" {
		return "", "", failure(400, "请选择目标站点")
	}
	return normDomain, in.CSV, nil
}

const insertImportedCSV = `INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,referrer_source,referrer,user_id,session_id,country_code,region,city,city_zh,browser,os,device,language,screen,title,utm_source,utm_medium,utm_campaign,props,source_id)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(site_id,source_id) WHERE source_id<>'' DO NOTHING`

func parseCSVTimestamp(raw string, loc *time.Location) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n < 0 {
			return 0, false
		}
		if n >= 1_000_000_000_000 {
			n /= 1000
		}
		return n, true
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix(), true
		}
	}
	if loc == nil {
		loc = time.UTC
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006/01/02 15:04:05", "2006-01-02", "2006/01/02"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t.Unix(), true
		}
	}
	return 0, false
}

func normalizeCSVPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "/"
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		if u, err := url.Parse(s); err == nil {
			s = u.Path
		}
	}
	if s == "" {
		return "/"
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return short(s, 512)
}

func csvField(rec []string, idx map[string]int, keys ...string) string {
	for _, k := range keys {
		if pos, ok := idx[k]; ok && pos < len(rec) {
			if v := strings.TrimSpace(rec[pos]); v != "" {
				return v
			}
		}
	}
	return ""
}

func parseCSVEvents(site Site, rawCSV string) ([]csvEventRow, int, error) {
	cleaned := strings.ReplaceAll(strings.TrimPrefix(rawCSV, "\xef\xbb\xbf"), "\x00", "")
	if strings.TrimSpace(cleaned) == "" {
		return nil, 0, failure(400, "CSV 内容为空")
	}
	reader := csv.NewReader(strings.NewReader(cleaned))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true

	headers, err := reader.Read()
	if err != nil {
		return nil, 0, failure(400, "CSV 表头格式无效")
	}
	cols := make(map[string]int, len(headers))
	for i, h := range headers {
		name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\xef\xbb\xbf")))
		if name != "" {
			if _, exists := cols[name]; !exists {
				cols[name] = i
			}
		}
	}
	hasTime := false
	for _, k := range []string{"timestamp", "time", "date", "datetime", "created_at"} {
		if _, ok := cols[k]; ok {
			hasTime = true
			break
		}
	}
	if !hasTime {
		return nil, 0, failure(400, "CSV 缺少时间列（timestamp 或 date）")
	}

	loc, err := uiLocation(site.Timezone)
	if err != nil {
		loc = time.UTC
	}

	seen := make(map[string]int)
	rows := make([]csvEventRow, 0, 256)
	var skipped, count int
	for {
		rec, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, failure(400, "CSV 数据格式无效")
		}
		count++
		if count > csvMaxRows {
			return nil, 0, failure(400, "单次最多导入 100,000 行 CSV 数据")
		}
		ts, ok := parseCSVTimestamp(csvField(rec, cols, "timestamp", "time", "date", "datetime", "created_at"), loc)
		if !ok {
			skipped++
			continue
		}

		name := short(csvField(rec, cols, "name", "event", "event_name"), 128)
		if name == "" {
			name = "pageview"
		}
		pathname := normalizeCSVPath(csvField(rec, cols, "pathname", "path", "page", "url", "url_path"))
		host := canonicalHost(csvField(rec, cols, "hostname", "domain", "host"))
		if host == "" {
			host = site.Domain
		}
		host = short(host, 253)

		utmSource := short(csvField(rec, cols, "utm_source"), 255)
		utmMedium := short(csvField(rec, cols, "utm_medium"), 255)
		utmCampaign := short(csvField(rec, cols, "utm_campaign"), 255)

		ref := csvField(rec, cols, "referrer", "referrer_url")
		source := csvField(rec, cols, "referrer_source", "source")
		if parsed, err := url.Parse(ref); err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https") {
			refHost := canonicalHost(parsed.Hostname())
			parsed.User = nil
			parsed.RawQuery = ""
			parsed.Fragment = ""
			ref = parsed.String()
			if source == "" {
				source = refHost
			}
		} else if !strings.HasPrefix(ref, "http://") && !strings.HasPrefix(ref, "https://") {
			if source == "" && ref != "" {
				source = ref
			}
			ref = ""
		}
		if source == "" || strings.EqualFold(canonicalHost(source), site.Domain) {
			source = "Direct"
		}
		source = short(sourceName(source, utmSource), 255)
		ref = short(ref, 2048)

		country := strings.ToUpper(csvField(rec, cols, "country_code", "country"))
		if !countryPattern.MatchString(country) {
			country = ""
		}
		region := short(csvField(rec, cols, "region", "state", "province"), 64)
		city := short(csvField(rec, cols, "city"), 128)
		cityZh := short(csvField(rec, cols, "city_zh", "city_label"), 128)
		browser := short(csvField(rec, cols, "browser"), 64)
		osName := short(csvField(rec, cols, "os", "operating_system"), 64)
		device := short(csvField(rec, cols, "device", "device_type"), 64)
		language := short(csvField(rec, cols, "language", "lang"), 32)
		screen := short(csvField(rec, cols, "screen", "screen_size"), 32)
		title := short(csvField(rec, cols, "title", "page_title"), 512)

		visitor := short(csvField(rec, cols, "visitor", "user_id", "visitor_id"), 64)
		if visitor == "" {
			dayStr := time.Unix(ts, 0).UTC().Format("2006-01-02")
			sum := sha256.Sum256([]byte(fmt.Sprintf("csv-v|%d|%s|%d", site.ID, dayStr, count)))
			visitor = hex.EncodeToString(sum[:16])
		}
		session := short(csvField(rec, cols, "session", "session_id"), 64)
		if session == "" {
			sum := sha256.Sum256([]byte(fmt.Sprintf("csv-s|%d|%s|%d", site.ID, visitor, ts/1800)))
			session = hex.EncodeToString(sum[:16])
		}

		baseKey := fmt.Sprintf("%d|%d|%s|%s|%s|%s|%s|%s", site.ID, ts, name, host, pathname, source, visitor, session)
		occ := seen[baseKey]
		seen[baseKey] = occ + 1
		idSum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d", baseKey, occ)))
		sourceID := "csv:" + hex.EncodeToString(idSum[:16])

		rows = append(rows, csvEventRow{
			ev: Event{
				SiteID:      site.ID,
				At:          ts,
				Name:        name,
				Hostname:    host,
				Path:        pathname,
				Source:      source,
				Referrer:    ref,
				UserID:      visitor,
				SessionID:   session,
				Country:     country,
				Region:      region,
				City:        city,
				CityZh:      cityZh,
				Browser:     browser,
				OS:          osName,
				Device:      device,
				Language:    language,
				Screen:      screen,
				Title:       title,
				UTMSource:   utmSource,
				UTMMedium:   utmMedium,
				UTMCampaign: utmCampaign,
				Props:       "{}",
			},
			sourceID: sourceID,
		})
	}
	return rows, skipped, nil
}

func (a *App) writeCSVBatch(ctx context.Context, epoch uint64, batch []csvEventRow) (int64, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.epoch != epoch {
		return 0, failure(409, "数据库在导入期间被恢复，导入已停止")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, insertImportedCSV)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	var inserted int64
	for _, r := range batch {
		ev := r.ev
		res, err := stmt.ExecContext(ctx, ev.SiteID, ev.At, ev.Name, ev.Hostname, ev.Path, ev.Source, ev.Referrer, ev.UserID, ev.SessionID, ev.Country,
			ev.Region, ev.City, ev.CityZh, ev.Browser, ev.OS, ev.Device, ev.Language, ev.Screen, ev.Title, ev.UTMSource, ev.UTMMedium, ev.UTMCampaign, ev.Props, r.sourceID)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			inserted++
		}
	}
	return inserted, tx.Commit()
}

func (a *App) csvImport(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("import-csv", a.clientIP(r), 10, 10*time.Minute) {
		return failure(429, "导入请求过于频繁，请稍后再试")
	}
	domain, rawCSV, err := readCSVImportPayload(w, r)
	if err != nil {
		return err
	}

	a.mu.RLock()
	epoch := a.epoch
	site, err := readSite(r.Context(), a.db, domain)
	a.mu.RUnlock()
	if err != nil {
		return failure(404, "网站不存在")
	}

	rows, skipped, err := parseCSVEvents(site, rawCSV)
	if err != nil {
		return err
	}

	var imported int64
	defer func() {
		if imported > 0 {
			a.importedHistoryChanged()
		}
	}()
	for start := 0; start < len(rows); start += csvBatchEvents {
		end := min(start+csvBatchEvents, len(rows))
		n, err := a.writeCSVBatch(r.Context(), epoch, rows[start:end])
		imported += n
		if err != nil {
			return err
		}
	}
	alreadyImported := int64(len(rows)) - imported
	return jsonResponse(w, map[string]any{
		"ok":              true,
		"imported":        imported,
		"alreadyImported": alreadyImported,
		"skipped":         skipped,
		"total":           int64(len(rows)) + int64(skipped),
	})
}
