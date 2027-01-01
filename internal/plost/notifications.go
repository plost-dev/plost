package plost

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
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
	Daily            bool   `json:"daily"`
	Provider         string `json:"provider"`
	From             string `json:"from"`
	To               string `json:"to"`
	Hour             int    `json:"hour"`
	Timezone         string `json:"timezone"`
	SMTPHost         string `json:"smtpHost"`
	SMTPPort         int    `json:"smtpPort"`
	SMTPUser         string `json:"smtpUser"`
	SMTPPassword     string `json:"smtpPassword"`
	ResendKey        string `json:"resendKey"`
	Telegram         bool   `json:"telegram"`
	BotToken         string `json:"botToken"`
	ChatID           string `json:"chatId"`
	DownMinutes      int    `json:"downMinutes"`
	Webhook          bool   `json:"webhook"`
	WebhookURL       string `json:"webhookUrl"`
	WebhookSecret    string `json:"webhookSecret"`
	ExpiryAlerts     bool   `json:"expiryAlerts"`
	CertWarnDays     int    `json:"certWarnDays"`
	DomainWarnDays   int    `json:"domainWarnDays"`
	ZeroTrafficHours int    `json:"zeroTrafficHours"`
	DailyTelegram    bool   `json:"dailyTelegram,omitempty"`
	DailyWebhook     bool   `json:"dailyWebhook,omitempty"`
	SpikeMultiplier  int    `json:"spikeMultiplier,omitempty"`
	AnomalyAlerts    bool   `json:"anomalyAlerts,omitempty"`
	AIEnabled        bool   `json:"aiEnabled,omitempty"`
	AIBaseURL        string `json:"aiBaseUrl,omitempty"`
	AIModel          string `json:"aiModel,omitempty"`
	AIAPIKey         string `json:"aiApiKey,omitempty"`
}

func decodeNotifications(raw string) (notificationSettings, error) {
	c := notificationSettings{Provider: "smtp", SMTPPort: 587, Hour: 9, Timezone: "UTC", DownMinutes: 5, CertWarnDays: 14, DomainWarnDays: 30}
	if raw == "" {
		return c, nil
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(b, &c)
	if !c.ExpiryAlerts {
		if c.CertWarnDays == 0 {
			c.CertWarnDays = 14
		}
		if c.DomainWarnDays == 0 {
			c.DomainWarnDays = 30
		}
	}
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
	for _, v := range []string{c.From, c.To, c.SMTPHost, c.SMTPUser, c.ChatID, c.BotToken, c.ResendKey, c.SMTPPassword, c.WebhookURL, c.WebhookSecret, c.AIBaseURL, c.AIModel, c.AIAPIKey} {
		if len(v) > 4096 || strings.ContainsAny(v, "\r\n\x00") {
			return bad()
		}
	}
	if c.AIEnabled {
		u, err := url.Parse(strings.TrimSpace(c.AIBaseURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.TrimSpace(c.AIModel) == "" {
			return bad()
		}
	}
	if c.Webhook || c.DailyWebhook {
		u, err := url.Parse(c.WebhookURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return bad()
		}
	}
	if c.ExpiryAlerts && (c.CertWarnDays < 1 || c.CertWarnDays > 90 || c.DomainWarnDays < 1 || c.DomainWarnDays > 180) {
		return bad()
	}
	if c.ZeroTrafficHours < 0 || c.ZeroTrafficHours > 168 {
		return bad()
	}
	if c.SpikeMultiplier != 0 && (c.SpikeMultiplier < 2 || c.SpikeMultiplier > 20) {
		return bad()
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
	if (c.Telegram || c.DailyTelegram) && (c.BotToken == "" || strings.ContainsAny(c.BotToken, "/?# ") || c.ChatID == "") {
		return bad()
	}
	return nil
}
func (a *App) notificationsGet(w http.ResponseWriter, r *http.Request) error {
	c := a.notificationConfig()
	hasSMTP, hasResend, hasBot := c.SMTPPassword != "", c.ResendKey != "", c.BotToken != ""
	hasWebhookURL, hasWebhookSecret, hasAIKey := c.WebhookURL != "", c.WebhookSecret != "", c.AIAPIKey != ""
	c.SMTPPassword, c.ResendKey, c.BotToken, c.WebhookURL, c.WebhookSecret, c.AIAPIKey = "", "", "", "", "", ""
	var lastError string
	_ = a.db.QueryRowContext(r.Context(), "SELECT error FROM notification_delivery WHERE error<>'' ORDER BY attempt DESC LIMIT 1").Scan(&lastError)
	return jsonResponse(w, map[string]any{
		"settings": c, "hasSMTPPassword": hasSMTP, "hasResendKey": hasResend, "hasBotToken": hasBot,
		"hasWebhookUrl": hasWebhookURL, "hasWebhookSecret": hasWebhookSecret, "hasAIKey": hasAIKey,
		"editable": a.cfg.EnvFile != "", "lastError": lastError, "recent": a.readNotificationLog(r.Context()),
	})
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
	if !a.plugin("ai", 0) {
		c.AIEnabled, c.AIBaseURL, c.AIModel, c.AIAPIKey = old.AIEnabled, old.AIBaseURL, old.AIModel, old.AIAPIKey
	}
	if !a.plugin("pulse", 0) {
		c.AnomalyAlerts = old.AnomalyAlerts
	}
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
		if c.WebhookURL == "" {
			c.WebhookURL = old.WebhookURL
		}
		if c.WebhookSecret == "" {
			c.WebhookSecret = old.WebhookSecret
		}
		if c.AIAPIKey == "" {
			c.AIAPIKey = old.AIAPIKey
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

type aiConfigView struct {
	Enabled   bool   `json:"enabled"`
	BaseURL   string `json:"baseUrl"`
	Model     string `json:"model"`
	HasKey    bool   `json:"hasKey"`
	MaskedKey string `json:"maskedKey"`
	Editable  bool   `json:"editable"`
}

func (a *App) aiConfigGet(w http.ResponseWriter, r *http.Request) error {
	c := a.notificationConfig()
	return jsonResponse(w, aiConfigView{
		Enabled:   c.AIEnabled,
		BaseURL:   c.AIBaseURL,
		Model:     c.AIModel,
		HasKey:    c.AIAPIKey != "",
		MaskedKey: maskKey(c.AIAPIKey),
		Editable:  a.cfg.EnvFile != "",
	})
}

func (a *App) aiConfigPut(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Enabled  bool   `json:"enabled"`
		BaseURL  string `json:"baseUrl"`
		Model    string `json:"model"`
		APIKey   string `json:"apiKey"`
		ClearKey bool   `json:"clearKey"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if a.cfg.EnvFile == "" {
		return failure(400, "请通过 -env-file 指定配置文件")
	}
	a.keysMu.Lock()
	defer a.keysMu.Unlock()
	c, err := decodeNotifications(a.cfg.NotificationConfig)
	if err != nil {
		c, _ = decodeNotifications("")
	}
	c.AIEnabled = in.Enabled
	c.AIBaseURL = strings.TrimSpace(in.BaseURL)
	c.AIModel = strings.TrimSpace(in.Model)
	if in.ClearKey {
		c.AIAPIKey = ""
	} else if k := strings.TrimSpace(in.APIKey); k != "" {
		c.AIAPIKey = k
	}
	if err := validateNotifications(c); err != nil {
		return err
	}
	raw, _ := json.Marshal(c)
	encoded := base64.StdEncoding.EncodeToString(raw)
	if err := writeEnvKey(a.cfg.EnvFile, "PLOST_NOTIFICATION_CONFIG", encoded); err != nil {
		return failure(500, "无法保存 AI 接口配置")
	}
	a.cfg.NotificationConfig = encoded
	return jsonResponse(w, aiConfigView{
		Enabled:   c.AIEnabled,
		BaseURL:   c.AIBaseURL,
		Model:     c.AIModel,
		HasKey:    c.AIAPIKey != "",
		MaskedKey: maskKey(c.AIAPIKey),
		Editable:  true,
	})
}

func (a *App) aiConfigTest(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("ai-config-test", a.clientIP(r), 8, time.Minute) {
		return failure(429, "操作过于频繁")
	}
	var in struct {
		BaseURL string `json:"baseUrl"`
		Model   string `json:"model"`
		APIKey  string `json:"apiKey"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	cfg := a.notificationConfig()
	if base := strings.TrimSpace(in.BaseURL); base != "" {
		cfg.AIBaseURL = base
	}
	if model := strings.TrimSpace(in.Model); model != "" {
		cfg.AIModel = model
	}
	if key := strings.TrimSpace(in.APIKey); key != "" {
		cfg.AIAPIKey = key
	}
	cfg.AIEnabled = true

	u, err := url.Parse(strings.TrimSpace(cfg.AIBaseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.TrimSpace(cfg.AIModel) == "" {
		return failure(400, "请填写有效的接口地址和模型名称")
	}
	for _, v := range []string{cfg.AIBaseURL, cfg.AIModel, cfg.AIAPIKey} {
		if len(v) > 4096 || strings.ContainsAny(v, "\r\n\x00") {
			return failure(400, "请检查 AI 配置参数")
		}
	}

	start := time.Now()
	reply, err := a.callConfiguredLLM(r.Context(), cfg, "You are a connectivity probe. Reply with OK.", "ping")
	if err != nil {
		return failure(502, err.Error())
	}
	return jsonResponse(w, map[string]any{
		"ok":        true,
		"model":     cfg.AIModel,
		"endpoint":  normalizeLLMEndpoint(cfg.AIBaseURL),
		"latencyMs": time.Since(start).Milliseconds(),
		"reply":     short(reply, 80),
	})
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
	if (in.Channel == "email" && !c.Daily) || (in.Channel == "telegram" && !c.Telegram && !c.DailyTelegram) || (in.Channel == "webhook" && !c.Webhook && !c.DailyWebhook) || (in.Channel != "email" && in.Channel != "telegram" && in.Channel != "webhook") {
		return failure(400, "请先保存并开启通知")
	}
	if err := a.sendNotification(r.Context(), c, in.Channel, "Plost test / 测试通知", "Plost notification configured successfully. / Plost 通知配置成功。"); err != nil {
		a.mu.RLock()
		a.recordNotificationLog(r.Context(), "test", in.Channel, "测试通知", false, "通知发送失败，请检查配置和网络")
		a.mu.RUnlock()
		return failure(502, "通知发送失败，请检查配置和网络")
	}
	a.mu.RLock()
	a.recordNotificationLog(r.Context(), "test", in.Channel, "测试通知", true, "")
	a.mu.RUnlock()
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
	} else if channel == "webhook" {
		endpoint = c.WebhookURL
		payload = webhookPayload(c.WebhookURL, subject, body)
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(string(b)))
	if err != nil {
		return errors.New("notification request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	if channel == "email" {
		req.Header.Set("Authorization", "Bearer "+c.ResendKey)
	} else if channel == "webhook" && c.WebhookSecret != "" {
		mac := hmac.New(sha256.New, []byte(c.WebhookSecret))
		mac.Write(b)
		req.Header.Set("X-Plost-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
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

const (
	notificationLogSetting = "notification_log_v1"
	maxNotificationLog     = 20
)

type notificationLogEntry struct {
	At      int64  `json:"at"`
	Kind    string `json:"kind"`
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Summary string `json:"summary,omitempty"`
	Error   string `json:"error,omitempty"`
}

func notificationKind(key string) string {
	switch {
	case strings.HasPrefix(key, "daily"):
		return "daily"
	case strings.HasPrefix(key, "uptime"):
		return "uptime"
	case strings.HasPrefix(key, "expiry"):
		return "expiry"
	case strings.HasPrefix(key, "zero"):
		return "zero_traffic"
	case strings.HasPrefix(key, "spike"):
		return "spike"
	case strings.HasPrefix(key, "anomaly"):
		return "anomaly"
	default:
		return "alert"
	}
}

func (a *App) readNotificationLogLocked(ctx context.Context) []notificationLogEntry {
	var raw string
	if a.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", notificationLogSetting).Scan(&raw) != nil || raw == "" {
		return []notificationLogEntry{}
	}
	var entries []notificationLogEntry
	if json.Unmarshal([]byte(raw), &entries) != nil || entries == nil {
		return []notificationLogEntry{}
	}
	return entries
}

func (a *App) readNotificationLog(ctx context.Context) []notificationLogEntry {
	a.auditMu.Lock()
	defer a.auditMu.Unlock()
	return a.readNotificationLogLocked(ctx)
}

func (a *App) recordNotificationLog(ctx context.Context, kind, channel, summary string, ok bool, errMsg string) {
	a.auditMu.Lock()
	defer a.auditMu.Unlock()
	entries := a.readNotificationLogLocked(ctx)
	summary = strings.TrimSpace(summary)
	if len(summary) > 120 {
		summary = summary[:120]
	}
	next := make([]notificationLogEntry, 0, min(len(entries)+1, maxNotificationLog))
	next = append(next, notificationLogEntry{
		At:      unixNow(),
		Kind:    kind,
		Channel: channel,
		OK:      ok,
		Summary: summary,
		Error:   errMsg,
	})
	for _, entry := range entries {
		if len(next) >= maxNotificationLog {
			break
		}
		next = append(next, entry)
	}
	if encoded, err := json.Marshal(next); err == nil {
		_, _ = a.db.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", notificationLogSetting, string(encoded))
	}
}

// Jobs retry failures after five minutes; only accepted sends advance durable state.
func (a *App) deliverNotification(ctx context.Context, c notificationSettings, key, state, channel, subject, body string, now time.Time) bool {
	epoch, ready := func() (uint64, bool) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		var sent, lastError string
		var attempt int64
		_ = a.db.QueryRowContext(ctx, "SELECT sent,attempt,error FROM notification_delivery WHERE key=?", key).Scan(&sent, &attempt, &lastError)
		if sent == state || (lastError != "" && now.Unix()-attempt < 300) {
			return 0, false
		}
		if _, err := a.db.ExecContext(ctx, `INSERT INTO notification_delivery(key,attempt) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET attempt=excluded.attempt`, key, now.Unix()); err != nil {
			return 0, false
		}
		return a.epoch, true
	}()
	if !ready {
		return false
	}
	err := a.sendNotification(ctx, c, channel, subject, body)
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.epoch != epoch {
		return false
	}
	if err != nil {
		_, _ = a.db.ExecContext(ctx, "UPDATE notification_delivery SET error=? WHERE key=?", "通知发送失败，请检查配置和网络", key)
		a.recordNotificationLog(ctx, notificationKind(key), channel, subject, false, "通知发送失败，请检查配置和网络")
		return false
	}
	_, err = a.db.ExecContext(ctx, "UPDATE notification_delivery SET sent=?,error='' WHERE key=?", state, key)
	a.recordNotificationLog(ctx, notificationKind(key), channel, subject, true, "")
	return err == nil
}
func (a *App) runNotifications() {
	if !a.plugin("notifications", 0) {
		return
	}
	a.notificationMu.Lock()
	defer a.notificationMu.Unlock()
	ctx, cancel := context.WithTimeout(a.jobCtx, 2*time.Minute)
	defer cancel()
	c := a.notificationConfig()
	if validateNotifications(c) != nil {
		return
	}
	now := time.Now()
	if c.Telegram || c.Webhook {
		a.runUptimeAlerts(ctx, c, now)
	}
	if c.ExpiryAlerts && (c.Telegram || c.Webhook || c.Daily) {
		a.runExpiryAlerts(ctx, c, now)
	}
	if c.ZeroTrafficHours > 0 && (c.Telegram || c.Webhook || c.Daily) {
		a.runZeroTrafficAlerts(ctx, c, now)
	}
	if c.SpikeMultiplier >= 2 && (c.Telegram || c.Webhook || c.Daily) {
		a.runTrafficSpikeAlerts(ctx, c, now)
	}
	if a.plugin("pulse", 0) && c.AnomalyAlerts && (c.Telegram || c.Webhook || c.Daily) {
		a.runAnomalyAlerts(ctx, c, now)
	}
	type dailyTarget struct {
		channel string
		key     string
	}
	var dailyTargets []dailyTarget
	if c.Daily {
		dailyTargets = append(dailyTargets, dailyTarget{channel: "email", key: "digest"})
	}
	if c.DailyTelegram && c.BotToken != "" && c.ChatID != "" {
		dailyTargets = append(dailyTargets, dailyTarget{channel: "telegram", key: "digest:telegram"})
	}
	if c.DailyWebhook && c.WebhookURL != "" {
		dailyTargets = append(dailyTargets, dailyTarget{channel: "webhook", key: "digest:webhook"})
	}
	if len(dailyTargets) == 0 {
		return
	}
	loc, _ := time.LoadLocation(c.Timezone)
	local := now.In(loc)
	if local.Hour() < c.Hour {
		return
	}
	day := local.Format("2006-01-02")
	from := time.Date(local.Year(), local.Month(), local.Day()-1, 0, 0, 0, 0, loc)
	to := from.AddDate(0, 0, 1)
	pending, text := func() ([]dailyTarget, string) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		var need []dailyTarget
		for _, tgt := range dailyTargets {
			var sent string
			var attempt int64
			_ = a.db.QueryRowContext(ctx, "SELECT sent,attempt FROM notification_delivery WHERE key=?", tgt.key).Scan(&sent, &attempt)
			if sent == day || (attempt > 0 && now.Unix()-attempt < 300) {
				continue
			}
			need = append(need, tgt)
		}
		if len(need) == 0 {
			return nil, ""
		}
		rows, err := a.db.QueryContext(ctx, "SELECT id,domain FROM sites ORDER BY id")
		if err != nil {
			return nil, ""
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
				return nil, ""
			}
			sites = append(sites, s)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, ""
		}
		out := fmt.Sprintf("%s (%s)\n\n", from.Format("2006-01-02"), c.Timezone)
		for _, s := range sites {
			stats, err := a.rangeOverview(ctx, s.id, Range{From: from, To: to, Period: "custom"}, url.Values{})
			if err != nil {
				return nil, ""
			}
			var total, failed int64
			if err := a.db.QueryRowContext(ctx, "SELECT count(*),COALESCE(SUM(CASE WHEN ok=0 THEN 1 ELSE 0 END),0) FROM site_check_results WHERE site_id=? AND checked_at>=? AND checked_at<?", s.id, from.Unix(), to.Unix()).Scan(&total, &failed); err != nil {
				return nil, ""
			}
			out += fmt.Sprintf("%s\nVisitors / 访客: %d · Visits / 访问: %d · Pageviews / 浏览量: %d\nBounce / 跳出率: %.1f%% · Duration / 访问时长: %.0fs\n", s.domain, stats.Visitors, stats.Visits, stats.Pageviews, stats.BounceRate, stats.Duration)
			if total > 0 {
				out += fmt.Sprintf("Uptime / 在线率: %.2f%% (%d checks / 次检查)\n", 100*float64(total-failed)/float64(total), total)
			}
			out += "\n"
		}
		if len(sites) == 0 {
			out += "No sites / 尚无站点\n"
		}
		return need, out
	}()
	if len(pending) > 0 && c.AIEnabled && a.digestAIEnabled() {
		if insight := a.generateDigestInsight(ctx, c, text); insight != "" {
			text += "AI Insight:\n" + insight + "\n"
		}
	}
	for _, tgt := range pending {
		a.deliverNotification(ctx, c, tgt.key, day, tgt.channel, "Plost daily report / 每日汇总 · "+from.Format("2006-01-02"), text, now)
	}
}

func webhookPayload(webhookURL, subject, body string) map[string]any {
	u, _ := url.Parse(strings.TrimSpace(webhookURL))
	host := ""
	urlPath := ""
	if u != nil {
		host = strings.ToLower(u.Hostname())
		urlPath = strings.ToLower(u.Path)
	}
	switch {
	case (host == "discord.com" || host == "discordapp.com" || host == "canary.discord.com" || host == "ptb.discord.com") && strings.Contains(urlPath, "/api/webhooks/"):
		return map[string]any{"content": "**" + subject + "**\n" + body}
	case host == "open.feishu.cn" || host == "open.larksuite.com" || strings.HasSuffix(host, ".feishu.cn") || strings.HasSuffix(host, ".larksuite.com"):
		return map[string]any{"msg_type": "text", "content": map[string]string{"text": subject + "\n\n" + body}}
	case host == "oapi.dingtalk.com":
		return map[string]any{"msgtype": "text", "text": map[string]string{"content": subject + "\n\n" + body}}
	case host == "api.day.app":
		return map[string]any{"title": subject, "body": body}
	default:
		return map[string]any{"event": subject, "subject": subject, "body": body, "text": subject + "\n\n" + body, "sentAt": time.Now().UTC().Format(time.RFC3339)}
	}
}
func (a *App) runUptimeAlerts(ctx context.Context, c notificationSettings, now time.Time) {
	type uptimeNotice struct {
		key, state, channel, subject, body string
	}
	notices := func() []uptimeNotice {
		a.mu.RLock()
		defer a.mu.RUnlock()
		rows, err := a.db.QueryContext(ctx, "SELECT c.site_id,c.version,s.domain,c.path FROM site_check_settings c JOIN sites s ON s.id=c.site_id WHERE c.enabled=1")
		if err != nil {
			return nil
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
		var out []uptimeNotice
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
			for _, ch := range a.alertChannels(c, false) {
				prefix := "uptime:"
				if ch == "webhook" {
					prefix = "uptime-wh:"
				}
				key := fmt.Sprintf("%s%d:%d:%s", prefix, t.id, t.version, t.domain)
				var sent string
				_ = a.db.QueryRowContext(ctx, "SELECT sent FROM notification_delivery WHERE key=?", key).Scan(&sent)
				if healthy && sent == "down" {
					out = append(out, uptimeNotice{key: key, state: "up", channel: ch, subject: "Plost · 网站已恢复 / Site recovered", body: u.String()})
				}
				if !healthy && first > 0 && latest-first >= int64(c.DownMinutes*60) && sent != "down" {
					out = append(out, uptimeNotice{key: key, state: "down", channel: ch, subject: "Plost · 网站无法访问 / Site unavailable", body: fmt.Sprintf("%s\n%s\n持续异常 / Failing since: %s", u.String(), reason, time.Unix(first, 0).UTC().Format(time.RFC3339))})
				}
			}
		}
		return out
	}()
	for _, n := range notices {
		a.deliverNotification(ctx, c, n.key, n.state, n.channel, n.subject, n.body, now)
	}
}

func (a *App) alertChannels(c notificationSettings, includeEmail bool) []string {
	var channels []string
	if c.Telegram {
		channels = append(channels, "telegram")
	}
	if c.Webhook || c.DailyWebhook {
		channels = append(channels, "webhook")
	}
	if includeEmail && c.Daily {
		channels = append(channels, "email")
	}
	return channels
}

func expiryStage(daysLeft, warnDays int) string {
	if daysLeft > warnDays {
		return ""
	}
	switch {
	case daysLeft <= 0:
		return "expired"
	case daysLeft <= 1:
		return "1d"
	case daysLeft <= 3 && warnDays >= 3:
		return "3d"
	case daysLeft <= 7 && warnDays >= 7:
		return "7d"
	case daysLeft <= 14 && warnDays > 14:
		return "14d"
	default:
		return fmt.Sprintf("%dd", warnDays)
	}
}

func parseExpiryTime(raw string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	if t, err := time.ParseInLocation("2006-01-02", raw, time.UTC); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func (a *App) runExpiryAlerts(ctx context.Context, c notificationSettings, now time.Time) {
	type item struct {
		siteID int64
		domain string
		expiry string
	}
	items := func() []item {
		a.mu.RLock()
		defer a.mu.RUnlock()
		rows, err := a.db.QueryContext(ctx, "SELECT c.site_id,s.domain,c.expiry FROM site_check_settings c JOIN sites s ON s.id=c.site_id WHERE c.enabled=1 AND c.expiry<>'' AND c.expiry_host=s.domain")
		if err != nil {
			return nil
		}
		defer rows.Close()
		var out []item
		for rows.Next() {
			var it item
			if rows.Scan(&it.siteID, &it.domain, &it.expiry) == nil {
				out = append(out, it)
			}
		}
		if rows.Err() != nil {
			return nil
		}
		return out
	}()
	channels := a.alertChannels(c, true)
	for _, it := range items {
		snap := parseExpiry(it.expiry)
		if snap == nil {
			continue
		}
		checks := []struct {
			kind, label, at string
			warnDays        int
		}{
			{"cert", "SSL 证书", snap.Certificate.ExpiresAt, c.CertWarnDays},
			{"domain", "域名", snap.Domain.ExpiresAt, c.DomainWarnDays},
		}
		for _, chk := range checks {
			if chk.at == "" {
				continue
			}
			t, ok := parseExpiryTime(chk.at)
			if !ok {
				continue
			}
			daysLeft := int(math.Ceil(t.Sub(now).Hours() / 24))
			stage := expiryStage(daysLeft, chk.warnDays)
			if stage == "" {
				continue
			}
			subject := fmt.Sprintf("Plost · %s到期提醒 / Expiry alert · %s", chk.label, it.domain)
			var body string
			if daysLeft <= 0 {
				body = fmt.Sprintf("%s 的 %s 已到期（%s UTC）", it.domain, chk.label, t.UTC().Format("2006-01-02"))
			} else {
				body = fmt.Sprintf("%s 的 %s 剩余约 %d 天到期（%s UTC）", it.domain, chk.label, daysLeft, t.UTC().Format("2006-01-02"))
			}
			state := chk.at + ":" + stage
			for _, ch := range channels {
				key := fmt.Sprintf("expiry:%s:%d:%s", chk.kind, it.siteID, ch)
				a.deliverNotification(ctx, c, key, state, ch, subject, body, now)
			}
		}
	}
}

func (a *App) runZeroTrafficAlerts(ctx context.Context, c notificationSettings, now time.Time) {
	cutoff := now.Unix() - int64(c.ZeroTrafficHours)*3600
	priorStart := cutoff - 7*86400
	type siteRow struct {
		id     int64
		domain string
	}
	flagged := func() []siteRow {
		a.mu.RLock()
		defer a.mu.RUnlock()
		q := a.rdb
		if q == nil {
			q = a.db
		}
		rows, err := q.QueryContext(ctx, "SELECT id,domain,created_at FROM sites WHERE created_at<=?", cutoff)
		if err != nil {
			return nil
		}
		var sites []siteRow
		for rows.Next() {
			var s siteRow
			var createdAt int64
			if rows.Scan(&s.id, &s.domain, &createdAt) == nil {
				sites = append(sites, s)
			}
		}
		rows.Close()
		if rows.Err() != nil {
			return nil
		}
		var out []siteRow
		for _, s := range sites {
			var one int
			if err := q.QueryRowContext(ctx, "SELECT 1 FROM events_v2 WHERE site_id=? AND timestamp>=? AND timestamp<? LIMIT 1", s.id, priorStart, cutoff).Scan(&one); err != nil {
				continue
			}
			err := q.QueryRowContext(ctx, "SELECT 1 FROM events_v2 WHERE site_id=? AND timestamp>=? AND timestamp<=? LIMIT 1", s.id, cutoff, now.Unix()).Scan(&one)
			if err == nil || !errors.Is(err, sql.ErrNoRows) {
				continue
			}
			out = append(out, s)
		}
		return out
	}()
	channels := a.alertChannels(c, true)
	day := now.UTC().Format("2006-01-02")
	for _, s := range flagged {
		subject := fmt.Sprintf("Plost · 流量异常归零 / Zero traffic · %s", s.domain)
		body := fmt.Sprintf("%s 在过去 %d 小时内未收到任何访问事件（前 7 天有正常记录），请检查埋点脚本或服务状态。", s.domain, c.ZeroTrafficHours)
		for _, ch := range channels {
			key := fmt.Sprintf("zero-traffic:%d:%s", s.id, ch)
			a.deliverNotification(ctx, c, key, day, ch, subject, body, now)
		}
	}
}

func (a *App) runTrafficSpikeAlerts(ctx context.Context, c notificationSettings, now time.Time) {
	nowUnix := now.Unix()
	hourStart := nowUnix - 3600
	weekStart := hourStart - 7*86400
	type spikeSite struct {
		id       int64
		domain   string
		lastHour int64
		avgHour  float64
	}
	spiked := func() []spikeSite {
		a.mu.RLock()
		defer a.mu.RUnlock()
		q := a.rdb
		if q == nil {
			q = a.db
		}
		rows, err := q.QueryContext(ctx, "SELECT id,domain FROM sites WHERE created_at<=?", nowUnix-86400)
		if err != nil {
			return nil
		}
		type siteRow struct {
			id     int64
			domain string
		}
		var sites []siteRow
		for rows.Next() {
			var s siteRow
			if rows.Scan(&s.id, &s.domain) == nil {
				sites = append(sites, s)
			}
		}
		rows.Close()
		if rows.Err() != nil {
			return nil
		}
		var out []spikeSite
		for _, s := range sites {
			var lastHour, prior7d int64
			if err := q.QueryRowContext(ctx, "SELECT count(*) FROM events_v2 WHERE site_id=? AND name='pageview' AND timestamp>=? AND timestamp<=?", s.id, hourStart, nowUnix).Scan(&lastHour); err != nil || lastHour < 50 {
				continue
			}
			if err := q.QueryRowContext(ctx, "SELECT count(*) FROM events_v2 WHERE site_id=? AND name='pageview' AND timestamp>=? AND timestamp<?", s.id, weekStart, hourStart).Scan(&prior7d); err != nil || prior7d <= 0 {
				continue
			}
			avg := float64(prior7d) / 168.0
			if float64(lastHour) >= avg*float64(c.SpikeMultiplier) {
				out = append(out, spikeSite{id: s.id, domain: s.domain, lastHour: lastHour, avgHour: avg})
			}
		}
		return out
	}()
	channels := a.alertChannels(c, true)
	state := fmt.Sprintf("%s:%d", now.UTC().Format("2006-01-02"), now.UTC().Hour()/6)
	for _, s := range spiked {
		subject := fmt.Sprintf("Plost · 流量突增提醒 / Traffic spike · %s", s.domain)
		body := fmt.Sprintf("%s 最近 1 小时浏览量达 %d 次，超过近 7 天小时均值（%.1f 次/小时）的 %d 倍。", s.domain, s.lastHour, s.avgHour, c.SpikeMultiplier)
		for _, ch := range channels {
			key := fmt.Sprintf("spike:%d:%s", s.id, ch)
			a.deliverNotification(ctx, c, key, state, ch, subject, body, now)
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
