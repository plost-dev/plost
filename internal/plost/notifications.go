package plost

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

// Configuration, including credentials, lives only in the service env file.
type notificationSettings struct {
	Daily        bool   `json:"daily"`
	Provider     string `json:"provider"`
	From         string `json:"from"`
	To           string `json:"to"`
	Hour         int    `json:"hour"`
	Timezone     string `json:"timezone"`
	SMTPHost     string `json:"smtpHost"`
	SMTPPort     int    `json:"smtpPort"`
	SMTPUser     string `json:"smtpUser"`
	SMTPPassword string `json:"smtpPassword"`
	ResendKey    string `json:"resendKey"`
	Telegram     bool   `json:"telegram"`
	BotToken     string `json:"botToken"`
	ChatID       string `json:"chatId"`
	DownMinutes  int    `json:"downMinutes"`
}

func decodeNotifications(raw string) (notificationSettings, error) {
	c := notificationSettings{Provider: "smtp", SMTPPort: 587, Hour: 9, Timezone: "UTC", DownMinutes: 5}
	if raw == "" {
		return c, nil
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(b, &c)
	return c, err
}
func (a *App) notificationConfig() notificationSettings {
	a.keysMu.RLock()
	defer a.keysMu.RUnlock()
	c, _ := decodeNotifications(a.cfg.NotificationConfig)
	return c
}
func validateNotifications(c notificationSettings) error {
	bad := func() error { return failure(400, "请检查通知配置") }
	if c.Provider != "smtp" && c.Provider != "resend" {
		return bad()
	}
	if c.Hour < 0 || c.Hour > 23 || c.DownMinutes < 1 || c.DownMinutes > 120 {
		return bad()
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return bad()
	}
	for _, v := range []string{c.From, c.To, c.SMTPHost, c.SMTPUser, c.ChatID, c.BotToken, c.ResendKey, c.SMTPPassword} {
		if len(v) > 4096 || strings.ContainsAny(v, "\r\n\x00") {
			return bad()
		}
	}
	if c.Daily {
		for _, v := range []string{c.From, c.To} {
			if _, err := mail.ParseAddress(v); err != nil {
				return bad()
			}
		}
		if c.Provider == "resend" && c.ResendKey == "" {
			return bad()
		}
		if c.Provider == "smtp" && (c.SMTPHost == "" || strings.ContainsAny(c.SMTPHost, "/: ") || (c.SMTPPort != 465 && c.SMTPPort != 587)) {
			return bad()
		}
	}
	if c.Telegram && (c.BotToken == "" || strings.ContainsAny(c.BotToken, "/?# ") || c.ChatID == "") {
		return bad()
	}
	return nil
}
func (a *App) notificationsGet(w http.ResponseWriter, r *http.Request) error {
	c := a.notificationConfig()
	hasSMTP, hasResend, hasBot := c.SMTPPassword != "", c.ResendKey != "", c.BotToken != ""
	c.SMTPPassword, c.ResendKey, c.BotToken = "", "", ""
	var lastError string
	_ = a.db.QueryRowContext(r.Context(), "SELECT error FROM notification_delivery WHERE error<>'' ORDER BY attempt DESC LIMIT 1").Scan(&lastError)
	return jsonResponse(w, map[string]any{"settings": c, "hasSMTPPassword": hasSMTP, "hasResendKey": hasResend, "hasBotToken": hasBot, "editable": a.cfg.EnvFile != "", "lastError": lastError})
}
func (a *App) notificationsPut(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		notificationSettings
		ClearSecrets bool `json:"clearSecrets"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if a.cfg.EnvFile == "" {
		return failure(400, "请通过 -env-file 指定通知配置文件")
	}
	a.keysMu.Lock()
	defer a.keysMu.Unlock()
	old, _ := decodeNotifications(a.cfg.NotificationConfig)
	c := in.notificationSettings
	if !in.ClearSecrets {
		if c.SMTPPassword == "" {
			c.SMTPPassword = old.SMTPPassword
		}
		if c.ResendKey == "" {
			c.ResendKey = old.ResendKey
		}
		if c.BotToken == "" {
			c.BotToken = old.BotToken
		}
	}
	if err := validateNotifications(c); err != nil {
		return err
	}
	raw, _ := json.Marshal(c)
	encoded := base64.StdEncoding.EncodeToString(raw)
	if err := writeEnvKey(a.cfg.EnvFile, "PLOST_NOTIFICATION_CONFIG", encoded); err != nil {
		return failure(500, "无法保存通知配置")
	}
	a.cfg.NotificationConfig = encoded
	return jsonResponse(w, map[string]bool{"ok": true})
}
func (a *App) notificationsTest(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("notification-test", a.clientIP(r), 3, time.Minute) {
		return failure(429, "操作过于频繁")
	}
	var in struct {
		Channel string `json:"channel"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	c := a.notificationConfig()
	if err := validateNotifications(c); err != nil {
		return err
	}
	if (in.Channel == "email" && !c.Daily) || (in.Channel == "telegram" && !c.Telegram) || (in.Channel != "email" && in.Channel != "telegram") {
		return failure(400, "请先保存并开启通知")
	}
	if err := a.sendNotification(r.Context(), c, in.Channel, "Plost test / 测试通知", "Plost notification configured successfully. / Plost 通知配置成功。"); err != nil {
		return failure(502, "通知发送失败，请检查配置和网络")
	}
	return jsonResponse(w, map[string]bool{"ok": true})
}
func (a *App) sendNotification(ctx context.Context, c notificationSettings, channel, subject, body string) error {
	if a.notificationSend != nil {
		return a.notificationSend(ctx, c, channel, subject, body)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if channel == "email" && c.Provider == "smtp" {
		return a.sendSMTP(ctx, c, subject, body)
	}
	endpoint := "https://api.resend.com/emails"
	payload := map[string]any{"from": c.From, "to": []string{c.To}, "subject": subject, "text": body}
	if channel == "telegram" {
		endpoint = "https://api.telegram.org/bot" + c.BotToken + "/sendMessage"
		payload = map[string]any{"chat_id": c.ChatID, "text": subject + "\n\n" + body}
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(string(b)))
	if err != nil {
		return errors.New("notification request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	if channel == "email" {
		req.Header.Set("Authorization", "Bearer "+c.ResendKey)
	}
	client := newSiteHTTPClient(a.outboundAllow)
	if a.notificationHTTP != nil {
		client = a.notificationHTTP
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("notification request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("notification rejected")
	}
	if channel == "telegram" {
		var result struct {
			OK bool `json:"ok"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result) != nil || !result.OK {
			return errors.New("notification rejected")
		}
	}
	return nil
}
func (a *App) sendSMTP(ctx context.Context, c notificationSettings, subject, body string) error {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: outboundGuard(a.outboundAllow)}
	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(c.SMTPHost, fmt.Sprint(c.SMTPPort)))
	if err != nil {
		return err
	}
	defer raw.Close()
	deadline, _ := ctx.Deadline()
	_ = raw.SetDeadline(deadline)
	// Cancellation must also interrupt SMTP reads during shutdown.
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	tlsConfig := &tls.Config{ServerName: c.SMTPHost, MinVersion: tls.VersionTLS12}
	var conn net.Conn = raw
	if c.SMTPPort == 465 {
		secure := tls.Client(raw, tlsConfig)
		if err = secure.HandshakeContext(ctx); err != nil {
			return err
		}
		conn = secure
	}
	client, err := smtp.NewClient(conn, c.SMTPHost)
	if err != nil {
		return err
	}
	defer client.Close()
	if c.SMTPPort != 465 {
		if err = client.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if c.SMTPUser != "" {
		if err = client.Auth(smtp.PlainAuth("", c.SMTPUser, c.SMTPPassword, c.SMTPHost)); err != nil {
			return err
		}
	}
	from, err := mail.ParseAddress(c.From)
	if err != nil {
		return err
	}
	to, err := mail.ParseAddress(c.To)
	if err != nil {
		return err
	}
	if err = client.Mail(from.Address); err != nil {
		return err
	}
	if err = client.Rcpt(to.Address); err != nil {
		return err
	}
	out, err := client.Data()
	if err != nil {
		return err
	}
	msg := "Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\nFrom: " + from.String() + "\r\nTo: " + to.String() + "\r\nSubject: " + mime.QEncoding.Encode("UTF-8", subject) + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	for len(encoded) > 76 {
		msg += encoded[:76] + "\r\n"
		encoded = encoded[76:]
	}
	msg += encoded + "\r\n"
	if _, err = io.WriteString(out, msg); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return client.Quit()
}

// Jobs retry failures after five minutes; only accepted sends advance durable state.
func (a *App) deliverNotification(ctx context.Context, c notificationSettings, key, state, channel, subject, body string, now time.Time) bool {
	var sent, lastError string
	var attempt int64
	_ = a.db.QueryRowContext(ctx, "SELECT sent,attempt,error FROM notification_delivery WHERE key=?", key).Scan(&sent, &attempt, &lastError)
	if sent == state || (lastError != "" && now.Unix()-attempt < 300) {
		return false
	}
	if _, err := a.db.ExecContext(ctx, `INSERT INTO notification_delivery(key,attempt) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET attempt=excluded.attempt`, key, now.Unix()); err != nil {
		return false
	}
	err := a.sendNotification(ctx, c, channel, subject, body)
	if err != nil {
		_, _ = a.db.ExecContext(ctx, "UPDATE notification_delivery SET error=? WHERE key=?", "通知发送失败，请检查配置和网络", key)
		return false
	}
	_, err = a.db.ExecContext(ctx, "UPDATE notification_delivery SET sent=?,error='' WHERE key=?", state, key)
	return err == nil
}
func (a *App) runNotifications() {
	a.notificationMu.Lock()
	defer a.notificationMu.Unlock()
	a.mu.RLock()
	defer a.mu.RUnlock()
	ctx, cancel := context.WithTimeout(a.jobCtx, 2*time.Minute)
	defer cancel()
	c := a.notificationConfig()
	if validateNotifications(c) != nil {
		return
	}
	now := time.Now()
	if c.Telegram {
		a.runUptimeAlerts(ctx, c, now)
	}
	if !c.Daily {
		return
	}
	loc, _ := time.LoadLocation(c.Timezone)
	local := now.In(loc)
	if local.Hour() < c.Hour {
		return
	}
	day := local.Format("2006-01-02")
	var sent string
	var attempt int64
	_ = a.db.QueryRowContext(ctx, "SELECT sent,attempt FROM notification_delivery WHERE key='digest'").Scan(&sent, &attempt)
	if sent == day || now.Unix()-attempt < 300 {
		return
	}
	from := time.Date(local.Year(), local.Month(), local.Day()-1, 0, 0, 0, 0, loc)
	to := from.AddDate(0, 0, 1)
	rows, err := a.db.QueryContext(ctx, "SELECT id,domain FROM sites ORDER BY id")
	if err != nil {
		return
	}
	type entry struct {
		id     int64
		domain string
	}
	var sites []entry
	for rows.Next() {
		var s entry
		if rows.Scan(&s.id, &s.domain) != nil {
			rows.Close()
			return
		}
		sites = append(sites, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return
	}
	text := fmt.Sprintf("%s (%s)\n\n", from.Format("2006-01-02"), c.Timezone)
	for _, s := range sites {
		stats, err := a.rangeOverview(ctx, s.id, Range{From: from, To: to, Period: "custom"}, url.Values{})
		if err != nil {
			return
		}
		var total, failed int64
		if err := a.db.QueryRowContext(ctx, "SELECT count(*),COALESCE(SUM(CASE WHEN ok=0 THEN 1 ELSE 0 END),0) FROM site_check_results WHERE site_id=? AND checked_at>=? AND checked_at<?", s.id, from.Unix(), to.Unix()).Scan(&total, &failed); err != nil {
			return
		}
		text += fmt.Sprintf("%s\nVisitors / 访客: %d · Visits / 访问: %d · Pageviews / 浏览量: %d\nBounce / 跳出率: %.1f%% · Duration / 访问时长: %.0fs\n", s.domain, stats.Visitors, stats.Visits, stats.Pageviews, stats.BounceRate, stats.Duration)
		if total > 0 {
			text += fmt.Sprintf("Uptime / 在线率: %.2f%% (%d checks / 次检查)\n", 100*float64(total-failed)/float64(total), total)
		}
		text += "\n"
	}
	if len(sites) == 0 {
		text += "No sites / 尚无站点\n"
	}
	a.deliverNotification(ctx, c, "digest", day, "email", "Plost daily report / 每日汇总 · "+from.Format("2006-01-02"), text, now)
}
func (a *App) runUptimeAlerts(ctx context.Context, c notificationSettings, now time.Time) {
	rows, err := a.db.QueryContext(ctx, "SELECT c.site_id,c.version,s.domain,c.path FROM site_check_settings c JOIN sites s ON s.id=c.site_id WHERE c.enabled=1")
	if err != nil {
		return
	}
	type target struct {
		id, version  int64
		domain, path string
	}
	var targets []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.id, &t.version, &t.domain, &t.path) == nil {
			targets = append(targets, t)
		}
	}
	rows.Close()
	for _, t := range targets {
		u, err := siteCheckURL(t.domain, t.path)
		if err != nil {
			continue
		}
		checks, err := a.db.QueryContext(ctx, `SELECT checked_at,ok,error FROM site_check_results WHERE site_id=? AND target_url=? AND check_version=? ORDER BY checked_at DESC,id DESC LIMIT 1440`, t.id, u.String(), t.version)
		if err != nil {
			continue
		}
		var latest, first, previous int64
		var healthy bool
		var reason string
		for checks.Next() {
			var at int64
			var ok bool
			var message string
			if checks.Scan(&at, &ok, &message) != nil {
				break
			}
			if latest == 0 {
				latest, healthy, reason = at, ok, message
			}
			if ok || (previous > 0 && previous-at > 150) {
				break
			}
			first, previous = at, at
		}
		checks.Close()
		if latest == 0 || now.Unix()-latest > 150 {
			continue
		}
		key := fmt.Sprintf("uptime:%d:%d:%s", t.id, t.version, t.domain)
		var sent string
		_ = a.db.QueryRowContext(ctx, "SELECT sent FROM notification_delivery WHERE key=?", key).Scan(&sent)
		if healthy && sent == "down" {
			a.deliverNotification(ctx, c, key, "up", "telegram", "Plost · 网站已恢复 / Site recovered", u.String(), now)
		}
		if !healthy && first > 0 && latest-first >= int64(c.DownMinutes*60) && sent != "down" {
			a.deliverNotification(ctx, c, key, "down", "telegram", "Plost · 网站无法访问 / Site unavailable", fmt.Sprintf("%s\n%s\n持续异常 / Failing since: %s", u.String(), reason, time.Unix(first, 0).UTC().Format(time.RFC3339)), now)
		}
	}
}

// Notification delivery has its own worker so slow SMTP or API requests never delay site probes.
func (a *App) notificationLoop() {
	defer a.workers.Done()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-a.stop:
			return
		case <-timer.C:
			a.runNotifications()
			timer.Reset(30 * time.Second)
		}
	}
}
