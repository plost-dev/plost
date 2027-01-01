package plost

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

const (
	securityAuditSetting = "security_audit_v1"
	maxSecurityAudit     = 20
)

type securityAuditEvent struct {
	At     int64  `json:"at"`
	Action string `json:"action"`
	Detail string `json:"detail,omitempty"`
	Client string `json:"client,omitempty"`
}

func auditClient(r *http.Request) string {
	if r == nil {
		return ""
	}
	ua := strings.TrimSpace(r.UserAgent())
	if ua == "" {
		return ""
	}
	browser, osName, _ := parseUA(ua)
	parts := make([]string, 0, 2)
	if browser != "" && browser != "Other" {
		parts = append(parts, browser)
	}
	if osName != "" && osName != "Other" {
		parts = append(parts, osName)
	}
	return strings.Join(parts, " · ")
}

func readSecurityAuditDB(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) []securityAuditEvent {
	var raw string
	if db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", securityAuditSetting).Scan(&raw) != nil || raw == "" {
		return []securityAuditEvent{}
	}
	var events []securityAuditEvent
	if json.Unmarshal([]byte(raw), &events) != nil || events == nil {
		return []securityAuditEvent{}
	}
	return events
}

type sqlExecQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func recordSecurityAuditDB(ctx context.Context, db sqlExecQuerier, action, detail, client string) {
	events := readSecurityAuditDB(ctx, db)
	detail = strings.TrimSpace(detail)
	if len(detail) > 120 {
		detail = detail[:120]
	}
	client = strings.TrimSpace(client)
	if len(client) > 80 {
		client = client[:80]
	}
	entry := securityAuditEvent{
		At:     unixNow(),
		Action: action,
		Detail: detail,
		Client: client,
	}
	next := make([]securityAuditEvent, 0, min(len(events)+1, maxSecurityAudit))
	next = append(next, entry)
	for _, ev := range events {
		if len(next) >= maxSecurityAudit {
			break
		}
		next = append(next, ev)
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return
	}
	_, _ = db.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", securityAuditSetting, string(encoded))
}

func (a *App) recordSecurityAudit(ctx context.Context, r *http.Request, action, detail string) {
	a.auditMu.Lock()
	defer a.auditMu.Unlock()
	recordSecurityAuditDB(ctx, a.db, action, detail, auditClient(r))
}

func (a *App) accountAudit(w http.ResponseWriter, r *http.Request) error {
	a.auditMu.Lock()
	events := readSecurityAuditDB(r.Context(), a.db)
	a.auditMu.Unlock()
	return jsonResponse(w, map[string]any{"events": events})
}
